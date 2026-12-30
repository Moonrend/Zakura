// SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
)

const maxWorkspaceSubpaths = 4

// validWorkspaceSubpath accepts a relative, already clean path of up to eight
// non-dot components, e.g. "site" or ".zakura/acp/codex/managed/abc".
func validWorkspaceSubpath(sub string) bool {
	if sub == "" || len(sub) > 512 || strings.ContainsAny(sub, "\\\x00") || path.Clean(sub) != sub || path.IsAbs(sub) {
		return false
	}
	parts := strings.Split(sub, "/")
	if len(parts) > 8 {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// scopedWorkspaceVolumes replaces a whole-workspace mount with one volume
// subpath mount per subpath at /workspace/<subpath>. Agent-writable host paths
// are never bound directly: a host root becomes Zakura's named workspace
// volume, and Docker resolves each subpath inside that volume without
// following symlinks out of it and pins it until start (see
// docker.EnsureWorkspaceVolume). The checks below reject links up front; a
// link swapped in afterwards can only point inside the volume, which
// docker.VerifyWorkspaceMounts catches after start.
func scopedWorkspaceVolumes(ctx context.Context, root *os.Root, base docker.Volume, subpaths []string) ([]docker.Volume, error) {
	if len(subpaths) == 0 || len(subpaths) > maxWorkspaceSubpaths || base.ContainerPath != "/workspace" || base.ReadOnly {
		return nil, fmt.Errorf("invalid workspace subpath request")
	}
	if !docker.SupportsVolumeSubpath(ctx) {
		return nil, fmt.Errorf("workspace subpaths require Docker Engine 26 or later")
	}
	if base.HostPath != "" {
		name, err := docker.EnsureWorkspaceVolume(ctx, base.HostPath)
		if err != nil {
			return nil, err
		}
		base = docker.Volume{VolumeName: name, ContainerPath: base.ContainerPath}
	}
	out := make([]docker.Volume, 0, len(subpaths))
	for i, sub := range subpaths {
		if !validWorkspaceSubpath(sub) {
			return nil, fmt.Errorf("invalid workspace subpath")
		}
		for _, other := range subpaths[:i] {
			if other == sub || strings.HasPrefix(sub, other+"/") || strings.HasPrefix(other, sub+"/") {
				return nil, fmt.Errorf("overlapping workspace subpaths")
			}
		}
		if err := realWorkspaceDirectory(root, sub); err != nil {
			return nil, err
		}
		if base.VolumeName == "" {
			return nil, fmt.Errorf("invalid workspace mount")
		}
		volume := base
		volume.ContainerPath = "/workspace/" + sub
		volume.VolumeSubpath = path.Join(base.VolumeSubpath, sub)
		out = append(out, volume)
	}
	return out, nil
}

func realWorkspaceDirectory(root *os.Root, sub string) error {
	current := root
	defer func() {
		if current != root {
			current.Close()
		}
	}()
	for _, part := range strings.Split(sub, "/") {
		child, err := statefs.Child(current, part)
		if err != nil {
			return fmt.Errorf("workspace subpath %q is not a real directory", sub)
		}
		if current != root {
			current.Close()
		}
		current = child
	}
	return nil
}

// hostWorkspaceSubpaths scopes a legacy host-root mount (no workspace binding).
func hostWorkspaceSubpaths(ctx context.Context, volumes []docker.Volume, subpaths []string) ([]docker.Volume, error) {
	if len(volumes) != 1 || volumes[0].HostPath == "" || volumes[0].VolumeName != "" || volumes[0].ContainerPath != "/workspace" {
		return nil, fmt.Errorf("workspace subpaths require one workspace mount")
	}
	// The configured root is trusted as is; only the subpath components below
	// it are checked, without following symlinks.
	root, err := os.OpenRoot(volumes[0].HostPath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return scopedWorkspaceVolumes(ctx, root, volumes[0], subpaths)
}

// verifyWorkspaceMounts runs after a project-scoped ACP container starts and
// before the ACP handshake. Only Zakura's ACP adapter containers qualify.
func (h *Handler) verifyWorkspaceMounts(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID       string   `json:"id"`
		Subpaths []string `json:"subpaths"`
	}
	if err := decodeDockerCreate(raw, &p); err != nil {
		return nil, err
	}
	if len(p.Subpaths) == 0 || len(p.Subpaths) > maxWorkspaceSubpaths {
		return nil, fmt.Errorf("invalid workspace subpath request")
	}
	for _, sub := range p.Subpaths {
		if !validWorkspaceSubpath(sub) {
			return nil, fmt.Errorf("invalid workspace subpath")
		}
	}
	c, err := docker.Inspect(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if c.DockerID != p.ID || c.Labels["zakura.purpose"] != "acp-adapter" {
		return nil, fmt.Errorf("not an ACP adapter container")
	}
	if err := docker.VerifyWorkspaceMounts(ctx, p.ID, p.Subpaths); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}
