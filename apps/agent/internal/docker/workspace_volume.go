package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// VerifyWorkspaceVolume proves that the node sees the same named volume the
// daemon will mount into workspaces. Container-local paths are not host paths.
func VerifyWorkspaceVolume(ctx context.Context, name, dataRoot string) error {
	if !createName.MatchString(name) || !path.IsAbs(dataRoot) || path.Clean(dataRoot) != dataRoot {
		return fmt.Errorf("invalid workspace volume configuration")
	}
	version, err := CommandContext(ctx, "version", "--format", "{{json .}}").Output()
	if err != nil {
		return fmt.Errorf("workspace Docker version preflight failed: %s", commandFailure(err))
	}
	var versions struct {
		Client struct {
			APIVersion string `json:"ApiVersion"`
		} `json:"Client"`
		Server struct {
			APIVersion string `json:"ApiVersion"`
			OS         string `json:"Os"`
		} `json:"Server"`
	}
	if json.Unmarshal(version, &versions) != nil || !supportsVolumeSubpath(versions.Client.APIVersion) || !supportsVolumeSubpath(versions.Server.APIVersion) || versions.Server.OS != "linux" {
		return fmt.Errorf("workspace named volumes require Linux Docker with client and server API 1.45 or newer")
	}
	type inspectedContainer struct {
		ID     string `json:"Id"`
		Config struct {
			Hostname string `json:"Hostname"`
		} `json:"Config"`
		Mounts []struct {
			Type, Name, Destination string
			RW                      bool
		} `json:"Mounts"`
	}
	inspect := func(ref string) ([]inspectedContainer, error) {
		out, err := CommandContext(ctx, "container", "inspect", ref).Output()
		if err != nil {
			return nil, fmt.Errorf("docker container inspect %s: %s", ref, commandFailure(err))
		}
		var rows []inspectedContainer
		if json.Unmarshal(out, &rows) != nil || len(rows) != 1 {
			return nil, fmt.Errorf("docker container inspect %s returned an unexpected result", ref)
		}
		return rows, nil
	}
	// The kernel mount table names this container's own runtime directory and
	// stays correct when the hostname was customized or copied from an older
	// container during recreation. The default hostname remains a fallback.
	var containers []inspectedContainer
	var failures []string
	if id := selfContainerID(); id != "" {
		rows, err := inspect(id)
		if err == nil && rows[0].ID == id {
			containers = rows
		} else if err != nil {
			failures = append(failures, err.Error())
		} else {
			failures = append(failures, "container ID from mountinfo did not match inspect result")
		}
	}
	if containers == nil {
		hostname, err := os.Hostname()
		if err != nil || !createName.MatchString(hostname) {
			failures = append(failures, "node hostname is not a container identity")
		} else if rows, err := inspect(hostname); err != nil {
			failures = append(failures, err.Error())
		} else if rows[0].Config.Hostname != hostname || !strings.HasPrefix(rows[0].ID, hostname) {
			failures = append(failures, "hostname "+hostname+" is not this container's ID; it may have been copied from an older container")
		} else {
			containers = rows
		}
	}
	if containers == nil {
		return fmt.Errorf("cannot identify the node container through Docker (%s)", strings.Join(failures, "; "))
	}
	matched := false
	for _, mount := range containers[0].Mounts {
		if mount.Destination == dataRoot {
			if mount.Type != "volume" || mount.Name != name || !mount.RW {
				return fmt.Errorf("node workspace mount does not match the configured named volume")
			}
			matched = true
		} else if strings.HasPrefix(dataRoot, strings.TrimRight(mount.Destination, "/")+"/") || strings.HasPrefix(mount.Destination, dataRoot+"/") {
			return fmt.Errorf("workspace pool must use one exact volume mount without overlapping mounts")
		}
	}
	if !matched {
		return fmt.Errorf("node is not mounted on the configured workspace volume")
	}
	raw, err := CommandContext(ctx, "volume", "inspect", name).Output()
	if err != nil {
		return fmt.Errorf("workspace volume inspection failed")
	}
	var volumes []struct {
		Name, Driver, Scope string
		Options             map[string]string
	}
	if json.Unmarshal(raw, &volumes) != nil || len(volumes) != 1 || volumes[0].Name != name || volumes[0].Driver != "local" || volumes[0].Scope != "local" || len(volumes[0].Options) != 0 {
		return fmt.Errorf("workspace pool requires a local Docker named volume without driver options")
	}
	return nil
}

func supportsVolumeSubpath(api string) bool {
	major, minor, ok := strings.Cut(api, ".")
	if !ok {
		return false
	}
	a, errA := strconv.Atoi(major)
	b, errB := strconv.Atoi(minor)
	return errA == nil && errB == nil && (a > 1 || a == 1 && b >= 45)
}

var containerIDPattern = regexp.MustCompile(`/containers/([0-9a-f]{64})/(?:hostname|hosts|resolv\.conf) /etc/(?:hostname|hosts|resolv\.conf) `)

var mountInfoPath = "/proc/self/mountinfo"

// selfContainerID reads the Docker-managed /etc/hostname bind mount source.
func selfContainerID() string {
	raw, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return ""
	}
	return parseSelfContainerID(string(raw))
}

func parseSelfContainerID(mountinfo string) string {
	found := ""
	for _, line := range strings.Split(mountinfo, "\n") {
		m := containerIDPattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if found != "" && found != m[1] {
			return ""
		}
		found = m[1]
	}
	return found
}

func commandFailure(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if detail := strings.TrimSpace(string(exitErr.Stderr)); detail != "" {
			return detail
		}
	}
	return err.Error()
}
