// SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
)

func TestScopedWorkspaceVolumesRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	for _, dir := range []string{"site", "other", ".zakura/acp/codex/managed/abc"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "other"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".zakura", "acp", "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := docker.Volume{HostPath: root, ContainerPath: "/workspace"}
	opened, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	for _, sub := range []string{"site", ".zakura/acp/codex/managed/abc"} {
		if err := realWorkspaceDirectory(opened, sub); err != nil {
			t.Fatal(sub, err)
		}
	}
	ctx := context.Background()
	if docker.SupportsVolumeSubpath(ctx) {
		got, err := hostWorkspaceSubpaths(ctx, []docker.Volume{base}, []string{"site", ".zakura/acp/codex/managed/abc"})
		if err != nil || len(got) != 2 || got[0].HostPath != "" || !strings.HasPrefix(got[0].VolumeName, "zakura-ws-") || got[0].VolumeSubpath != "site" || got[0].ContainerPath != "/workspace/site" || got[1].VolumeSubpath != ".zakura/acp/codex/managed/abc" {
			t.Fatalf("scoped volumes %#v %v", got, err)
		}
		t.Cleanup(func() { _ = docker.CommandContext(context.Background(), "volume", "rm", "-f", got[0].VolumeName).Run() })
	}
	for _, subpaths := range [][]string{
		{"escape"}, {"alias"}, {".zakura/acp/linked"}, {".zakura/acp/linked/x"}, {"file"}, {"missing"},
		{"../outside"}, {"/abs"}, {"site/../other"}, {"."}, {""}, {"site", "site/inner"}, {"site", "site"},
		{"a", "b", "c", "d", "e"},
	} {
		if volumes, err := hostWorkspaceSubpaths(ctx, []docker.Volume{base}, subpaths); err == nil {
			t.Errorf("%q accepted: %#v", subpaths, volumes)
		}
	}
	volume := docker.Volume{VolumeName: "zakura-disk", VolumeSubpath: "data", ContainerPath: "/workspace"}
	if docker.SupportsVolumeSubpath(ctx) {
		got, err := scopedWorkspaceVolumes(ctx, opened, volume, []string{"site"})
		if err != nil || len(got) != 1 || got[0].VolumeName != "zakura-disk" || got[0].VolumeSubpath != "data/site" || got[0].ContainerPath != "/workspace/site" {
			t.Fatalf("volume subpath %#v %v", got, err)
		}
	}
	if _, err := hostWorkspaceSubpaths(ctx, []docker.Volume{{HostPath: root, ContainerPath: "/data"}}, []string{"site"}); err == nil {
		t.Fatal("non-workspace mount scoped")
	}
}
