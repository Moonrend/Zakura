// SPDX-License-Identifier: AGPL-3.0-or-later
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	publicNetwork     = "zakura-public-v1"
	publicBridge      = "zakura-public-transport-v1"
	networkOwnerImage = "alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"
	networkOwnerLabel = "com.zakura.network-owner"
)

// Only the pinned, mount-free namespace owner gets NET_ADMIN. It never runs
// workspace code. Docker's embedded resolver lives on loopback. Install policy
// ahead of the main routing table, including directly connected peer routes.
// Private sources must be rejected before local delivery (including UDP).
const networkInit = `
set -eu
ip route add prohibit default table 101
ip rule add pref 2 lookup local
ip rule del pref 0
for block in 0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 168.63.129.16/32 169.254.0.0/16 172.16.0.0/12 192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24 203.0.113.0/24 224.0.0.0/4 240.0.0.0/4; do
  ip route add prohibit "$block" table 100
  ip rule add pref 1 iif eth0 from "$block" lookup 101
done
ip rule add pref 10 lookup 100
if [ -e /proc/net/if_inet6 ]; then
  ip -6 route add prohibit default table 100
  ip -6 rule add pref 2 lookup local
  ip -6 rule del pref 0
  ip -6 rule add pref 1 iif eth0 lookup 100
  ip -6 rule add pref 10 lookup 100
fi
touch /run/ready
exec sleep infinity`

var fullContainerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ensurePublicBridge(ctx context.Context) error {
	check := func() bool {
		out, err := CommandContext(ctx, "network", "inspect", "--format", `{{.Driver}} {{.Internal}} {{index .Labels "com.zakura.transport"}}`, publicBridge).Output()
		return err == nil && strings.TrimSpace(string(out)) == "bridge false v1"
	}
	if check() {
		return nil
	}
	out, err := CommandContext(ctx, "network", "create", "--driver=bridge", "--label=com.zakura.transport=v1", "--opt=com.docker.network.bridge.enable_icc=false", publicBridge).CombinedOutput()
	if !check() { // A concurrent create is fine, a foreign bridge is not.
		return fmt.Errorf("public egress network unavailable: %s (%v)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func createPublicNetwork(ctx context.Context, publish []string) (string, error) {
	if err := ensurePublicBridge(ctx); err != nil {
		return "", err
	}
	args := []string{"run", "-d", "--network", publicBridge, "--label", networkOwnerLabel + "=v1",
		"--cap-drop=ALL", "--cap-add=NET_ADMIN", "--security-opt=no-new-privileges:true", "--read-only",
		"--tmpfs=/run:rw,noexec,nosuid,nodev,size=64k", "--pids-limit=16", "--memory=32m", "--cpus=0.25",
		"--restart=no", "--stop-timeout=1", "--ipc=none"}
	if scope := instance(); scope != "" {
		args = append(args, "--label", instanceLabel+"="+scope)
	}
	args = append(args, publish...)
	args = append(args, networkOwnerImage, "sh", "-c", networkInit)
	out, stderr, err := runDockerOutput(CommandContext(ctx, args...))
	id := strings.TrimSpace(string(out))
	if err != nil || !fullContainerID.MatchString(id) {
		return "", fmt.Errorf("create public network namespace: %s", combineDockerError(out, stderr))
	}
	if err := waitNetworkReady(ctx, id); err != nil {
		removeNetworkOwner(id)
		return "", err
	}
	return id, nil
}

func waitNetworkReady(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := CommandContext(ctx, "exec", id, "sh", "-ec", `until test -f /run/ready; do sleep .05; done`).CombinedOutput()
	if err != nil {
		logs, _ := CommandContext(ctx, "logs", "--tail=4", id).CombinedOutput()
		return fmt.Errorf("public egress policy not ready: %s %s: %w", out, logs, err)
	}
	return nil
}

// Discover ownership from Docker's actual namespace reference, never a tenant
// label. Verify the target before starting, executing in or removing it.
func networkOwnerState(ctx context.Context, ids []string) (map[string]bool, error) {
	out, err := CommandContext(ctx, append([]string{"inspect", "--type=container", "--format={{.HostConfig.NetworkMode}}"}, ids...)...).Output()
	if err != nil {
		return nil, err
	}
	var owners []string
	for _, mode := range strings.Fields(string(out)) {
		if id, ok := strings.CutPrefix(mode, "container:"); ok && fullContainerID.MatchString(id) {
			owners = append(owners, id)
		}
	}
	if len(owners) == 0 {
		return nil, nil
	}
	out, err = CommandContext(ctx, append([]string{"inspect", "--type=container"}, owners...)...).Output()
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID     string
		Config struct {
			Image  string
			Labels map[string]string
		}
		HostConfig struct{ NetworkMode string }
		State      struct{ Running bool }
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, err
	}
	result := make(map[string]bool)
	for _, row := range rows {
		if row.Config.Labels[instanceLabel] == instance() && row.Config.Image == networkOwnerImage && row.Config.Labels[networkOwnerLabel] == "v1" && row.HostConfig.NetworkMode == publicBridge && fullContainerID.MatchString(row.ID) {
			result[row.ID] = row.State.Running
		}
	}
	return result, nil
}

func resumePublicNetwork(ctx context.Context, id string) error {
	owners, err := networkOwnerState(ctx, []string{id})
	if err != nil {
		return fmt.Errorf("inspect network before docker start: %w", err)
	}
	for owner, running := range owners {
		if !running {
			if out, err := CommandContext(ctx, "start", owner).CombinedOutput(); err != nil {
				return fmt.Errorf("restart public network: %s: %w", out, err)
			}
		}
		return waitNetworkReady(ctx, owner)
	}
	return nil
}

func publicNetworkOwners(ctx context.Context, ids []string) []string {
	owners, _ := networkOwnerState(ctx, ids)
	var result []string
	for owner := range owners {
		result = append(result, owner)
	}
	return result
}

func removeNetworkOwner(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = CommandContext(ctx, "rm", "-f", id).Run()
}
