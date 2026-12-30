// SPDX-License-Identifier: AGPL-3.0-or-later
package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Project-scoped ACP mounts never bind an agent-writable host path directly:
// a symlink swapped in after a check would make Docker bind an arbitrary host
// path. They use a named volume over the workspace root plus a volume subpath.
// moby resolves a subpath with openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS)
// (or a no-follow openat walk), refuses one that escapes the volume, and bind
// mounts the opened descriptor, so the directory is pinned until the container
// starts (daemon/volume/safepath, Engine >= 26, API >= 1.45). It does follow a
// symlink that stays inside the volume, which VerifyWorkspaceMounts detects.

const workspaceVolumeLabel = "zakura.workspace-root"

var apiVersion struct {
	sync.Mutex
	value   string
	checked time.Time
}

// APIVersion is the daemon's API version, cached for a minute.
func APIVersion(ctx context.Context) (string, error) {
	apiVersion.Lock()
	defer apiVersion.Unlock()
	if apiVersion.value != "" && time.Since(apiVersion.checked) < time.Minute {
		return apiVersion.value, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, errOut, err := runDockerOutput(CommandContext(ctx, "version", "--format", "{{.Server.APIVersion}}"))
	if err != nil {
		return "", fmt.Errorf("docker version: %s", combineDockerError(out, errOut))
	}
	apiVersion.value, apiVersion.checked = strings.TrimSpace(string(out)), time.Now()
	return apiVersion.value, nil
}

// apiAtLeast compares "major.minor" API versions.
func apiAtLeast(version string, major, minor int) bool {
	left, right, ok := strings.Cut(strings.TrimSpace(version), ".")
	a, errA := strconv.Atoi(left)
	b, errB := strconv.Atoi(right)
	if !ok || errA != nil || errB != nil {
		return false
	}
	return a > major || a == major && b >= minor
}

// SupportsVolumeSubpath reports whether the daemon resolves volume subpaths
// safely (API 1.45, Docker Engine 26).
func SupportsVolumeSubpath(ctx context.Context) bool {
	version, err := APIVersion(ctx)
	return err == nil && apiAtLeast(version, 1, 45)
}

var workspaceVolumeMu sync.Mutex

// EnsureWorkspaceVolume returns Zakura's named volume over a workspace root,
// creating it once per root. An existing volume is reused only when its
// label, driver and options name exactly this root.
func EnsureWorkspaceVolume(ctx context.Context, root string) (string, error) {
	if !filepath.IsAbs(root) || hasControlChar(root) || strings.Contains(root, ",") {
		return "", fmt.Errorf("invalid workspace root")
	}
	root = filepath.Clean(root)
	sum := sha256.Sum256([]byte(root))
	digest := hex.EncodeToString(sum[:])
	name := "zakura-ws-" + digest[:32]
	workspaceVolumeMu.Lock()
	defer workspaceVolumeMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for attempt := 0; attempt < 2; attempt++ {
		ok, err := workspaceVolumeMatches(ctx, name, root, digest)
		if err != nil {
			return "", err
		}
		if ok {
			return name, nil
		}
		if attempt == 0 {
			out, errOut, err := runDockerOutput(CommandContext(ctx, "volume", "create", "--driver", "local",
				"--opt", "type=none", "--opt", "o=bind", "--opt", "device="+root,
				"--label", workspaceVolumeLabel+"="+digest, "--label", "zakura.purpose=workspace-root", name))
			if err != nil && !strings.Contains(combineDockerError(out, errOut), "already exists") {
				return "", fmt.Errorf("docker volume create: %s", combineDockerError(out, errOut))
			}
		}
	}
	return "", fmt.Errorf("workspace volume %s does not match its root", name)
}

func workspaceVolumeMatches(ctx context.Context, name, root, digest string) (bool, error) {
	out, errOut, err := runDockerOutput(CommandContext(ctx, "volume", "inspect", name))
	if err != nil {
		if strings.Contains(strings.ToLower(combineDockerError(out, errOut)), "no such volume") {
			return false, nil
		}
		return false, fmt.Errorf("docker volume inspect: %s", combineDockerError(out, errOut))
	}
	var rows []struct {
		Driver  string            `json:"Driver"`
		Labels  map[string]string `json:"Labels"`
		Options map[string]string `json:"Options"`
	}
	if json.Unmarshal(out, &rows) != nil || len(rows) != 1 {
		return false, fmt.Errorf("docker volume inspect returned no data")
	}
	v := rows[0]
	if v.Driver != "local" || v.Labels[workspaceVolumeLabel] != digest || v.Options["type"] != "none" || v.Options["o"] != "bind" || v.Options["device"] != root {
		return false, fmt.Errorf("volume %s is not Zakura's workspace volume for this root", name)
	}
	return true, nil
}

// VerifyWorkspaceMounts checks, inside a started container, that each
// /workspace/<subpath> mount is the directory of that name. moby follows a
// symlink that stays inside the volume, so a project swapped for a link to a
// sibling would otherwise be mounted.
func VerifyWorkspaceMounts(ctx context.Context, id string, subpaths []string) error {
	if !ValidateArgToken(id) || len(subpaths) == 0 {
		return fmt.Errorf("invalid mount verification")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, errOut, err := runDockerOutput(CommandContext(ctx, "exec", id, "cat", "/proc/self/mountinfo"))
	if err != nil {
		return fmt.Errorf("workspace subpath verification failed: %s", combineDockerError(out, errOut))
	}
	return checkMountinfo(string(out), subpaths)
}

func checkMountinfo(mountinfo string, subpaths []string) error {
	roots := map[string]string{}
	for _, line := range strings.Split(mountinfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		roots[unescapeMountinfo(fields[4])] = unescapeMountinfo(fields[3])
	}
	for _, sub := range subpaths {
		root, ok := roots["/workspace/"+sub]
		if !ok || !(root == "/"+sub || strings.HasSuffix(root, "/"+sub)) {
			return fmt.Errorf("workspace subpath %q is not mounted as itself", sub)
		}
	}
	if _, whole := roots["/workspace"]; whole {
		return fmt.Errorf("workspace subpath mount also exposes /workspace")
	}
	return nil
}

func unescapeMountinfo(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+3 < len(value) {
			if n, err := strconv.ParseUint(value[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(value[i])
	}
	return b.String()
}
