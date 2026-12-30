// SPDX-License-Identifier: AGPL-3.0-or-later
package docker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCheckMountinfo(t *testing.T) {
	info := `3903 3891 0:38 /docker/volumes/zakura-ws-x/_data/site /workspace/site rw - btrfs /dev/vdb1 rw
3904 3891 0:38 /docker/volumes/zakura-ws-x/_data/.zakura/acp/codex/managed/abc /workspace/.zakura/acp/codex/managed/abc rw - btrfs /dev/vdb1 rw
3905 3891 0:38 /srv/my\040root/other /workspace/other rw - ext4 /dev/sda1 rw`
	if err := checkMountinfo(info, []string{"site", ".zakura/acp/codex/managed/abc"}); err != nil {
		t.Fatal(err)
	}
	if err := checkMountinfo(info, []string{"other"}); err != nil {
		t.Fatal("escaped root path:", err)
	}
	swapped := `3903 3891 0:38 /docker/volumes/zakura-ws-x/_data/other /workspace/site rw - btrfs /dev/vdb1 rw`
	if err := checkMountinfo(swapped, []string{"site"}); err == nil {
		t.Fatal("a project swapped for a link to a sibling passed")
	}
	if err := checkMountinfo(swapped+"\n1 1 0:1 / /workspace rw - ext4 x rw", []string{"other"}); err == nil {
		t.Fatal("whole workspace mount passed")
	}
	if err := checkMountinfo("", []string{"site"}); err == nil {
		t.Fatal("missing mount passed")
	}
	for _, tc := range []struct {
		v    string
		want bool
	}{{"1.45", true}, {"1.56", true}, {"2.0", true}, {"1.44", false}, {"1", false}, {"", false}} {
		if apiAtLeast(tc.v, 1, 45) != tc.want {
			t.Errorf("api %q", tc.v)
		}
	}
}

// Docker resolves a volume subpath inside the volume without following links
// out of it: a project swapped for a link to / is refused, and one swapped
// for a link to a sibling project is caught by VerifyWorkspaceMounts.
func TestWorkspaceVolumeSubpathSymlinkSwap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if !Probe().OK || !SupportsVolumeSubpath(ctx) {
		t.Skip("requires Docker Engine 26+")
	}
	if exec.Command(Binary(), "image", "inspect", "alpine").Run() != nil {
		t.Skip("requires a local alpine image")
	}
	docker := func(args ...string) (string, error) {
		out, err := CommandContext(ctx, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	name := fmt.Sprintf("zakura-subpath-test-%d", time.Now().UnixNano())
	t.Cleanup(func() { // ctx is already cancelled when cleanups run
		_ = CommandContext(context.Background(), "rm", "-f", name+"-c").Run()
		_ = CommandContext(context.Background(), "volume", "rm", "-f", name).Run()
	})
	if _, err := docker("volume", "create", "--label", "zakura.test=subpath", name); err != nil {
		t.Fatal(err)
	}
	shell := func(script string) {
		t.Helper()
		if out, err := docker("run", "--rm", "-v", name+":/v", "alpine", "sh", "-c", script); err != nil {
			t.Fatal(out)
		}
	}
	shell(`mkdir -p /v/site /v/other && echo site > /v/site/f && echo other > /v/other/f`)
	start := func() error {
		_, _ = docker("rm", "-f", name+"-c")
		out, err := docker("run", "-d", "--name", name+"-c", "--label", "zakura.purpose=acp-adapter", "--mount", "type=volume,source="+name+",target=/workspace/site,volume-subpath=site", "alpine", "sleep", "30")
		if err != nil {
			return fmt.Errorf("%s", out)
		}
		return VerifyWorkspaceMounts(ctx, strings.TrimSpace(out), []string{"site"})
	}
	if err := start(); err != nil {
		t.Fatalf("real project: %v", err)
	}
	shell(`mv /v/site /v/site.real && ln -s / /v/site`)
	if err := start(); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("link to / mounted: %v", err)
	}
	shell(`rm /v/site && ln -s ../../../.. /v/site`)
	if err := start(); err == nil {
		t.Fatal("link out of the volume mounted")
	}
	shell(`rm /v/site && ln -s other /v/site`)
	if err := start(); err == nil || !strings.Contains(err.Error(), "not mounted as itself") {
		t.Fatalf("link to a sibling project accepted: %v", err)
	}
}

func TestEnsureWorkspaceVolumeReusesOnlyItsOwn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !Probe().OK || !SupportsVolumeSubpath(ctx) {
		t.Skip("requires Docker Engine 26+")
	}
	root, err := os.MkdirTemp("", "zakura-ws-root")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	first, err := EnsureWorkspaceVolume(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CommandContext(context.Background(), "volume", "rm", "-f", first).Run() })
	if again, err := EnsureWorkspaceVolume(ctx, root); err != nil || again != first {
		t.Fatalf("reuse %q %v", again, err)
	}
	// A volume of that name that Zakura did not create is never adopted.
	other, err := os.MkdirTemp("", "zakura-ws-other")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(other)
	if err := CommandContext(ctx, "volume", "rm", "-f", first).Run(); err != nil {
		t.Fatal(err)
	}
	if err := CommandContext(ctx, "volume", "create", "--driver", "local", "--opt", "type=none", "--opt", "o=bind", "--opt", "device="+other, first).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureWorkspaceVolume(ctx, root); err == nil {
		t.Fatal("adopted a foreign volume")
	}
	if _, err := EnsureWorkspaceVolume(ctx, "relative/root"); err == nil {
		t.Fatal("relative root accepted")
	}
}
