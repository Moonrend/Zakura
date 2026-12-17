package docker

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDockerBinaryHonorsOverride(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "missing-docker")
	t.Setenv("ZAKURA_DOCKER", bin)
	if got := Binary(); got != bin {
		t.Fatalf("override replaced: %q", got)
	}
	if p := Probe(); p.OK || p.Error != ErrUnavailable.Error() {
		t.Fatalf("missing binary: %+v", p)
	}
}

func TestDockerBinaryUsesPath(t *testing.T) {
	root := t.TempDir()
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(root, name)
	if err := os.WriteFile(bin, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_DOCKER", "")
	t.Setenv("PATH", root)
	if got := Binary(); got != bin {
		t.Fatalf("PATH binary: %q, want %q", got, bin)
	}
}

func TestDockerBinaryFindsDesktopWithoutPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Desktop service PATH regression")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "Docker", "Docker", "resources", "bin", "docker.exe")
	if err := os.MkdirAll(filepath.Dir(bin), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_DOCKER", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ProgramW6432", root)
	if got := Binary(); got != bin {
		t.Fatalf("Desktop not found: %q, want %q", got, bin)
	}
}

func TestDockerProbePreservesDaemonError(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_DOCKER", bin)
	t.Setenv("ZAKURA_TEST_CREATE_DOCKER_LOG", filepath.Join(t.TempDir(), "calls.jsonl"))
	for _, detail := range []string{"Cannot connect to the Docker daemon", "permission denied while trying to connect to the Docker API"} {
		t.Run(detail, func(t *testing.T) {
			t.Setenv("ZAKURA_TEST_DOCKER_VERSION_ERROR", detail)
			p := Probe()
			if p.OK || !strings.Contains(p.Error, detail) || strings.Contains(p.Error, "未检测到") {
				t.Fatalf("daemon error masked as missing Docker: %+v", p)
			}
			if err := Require(); err == nil || !strings.Contains(err.Error(), detail) {
				t.Fatalf("Require dropped diagnostic: %v", err)
			}
		})
	}
}

func TestDarwinCandidatesIncludeOrbStackAndSudoUser(t *testing.T) {
	env := map[string]string{
		"HOME":      "/var/root",
		"SUDO_USER": "alice",
	}
	candidates := dockerCandidates("darwin", func(k string) string { return env[k] })
	foundOrbApp, foundSudoOrb := false, false
	for _, c := range candidates {
		if c == "/Applications/OrbStack.app/Contents/MacOS/xbin/docker" {
			foundOrbApp = true
		}
		if c == filepath.Join("/Users", "alice", ".orbstack", "bin", "docker") {
			foundSudoOrb = true
		}
	}
	if !foundOrbApp || !foundSudoOrb {
		t.Fatalf("missing macOS OrbStack/SUDO_USER candidates: %v", candidates)
	}
}

func TestDockerCreateIgnoresPlatformWarningOnStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake docker script")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "docker")
	script := `#!/bin/sh
case "$1" in
  version)
    echo "29.8.2"
    ;;
  run)
    echo "WARNING: The requested image's platform (linux/amd64) does not match the detected host platform (linux/arm64/v8) and no specific platform was requested" >&2
    echo "5bd67e3665fa0000000000000000000000000000000000000000000000000000"
    ;;
  inspect)
    if [ "$2" != "5bd67e3665fa0000000000000000000000000000000000000000000000000000" ]; then
      echo "unexpected inspect arg: $2" >&2
      exit 1
    fi
    echo '[{"Id":"5bd67e3665fa0000000000000000000000000000000000000000000000000000","Name":"/zakura-ws-test","State":{"Status":"running"},"Config":{"Image":"sunwuyuan/zakura-workspace-dev:latest","Labels":{}},"NetworkSettings":{"Ports":{}}}]'
    ;;
  *)
    exit 1
    ;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_DOCKER", fake)
	info, err := Create(t.Context(), RunSpec{Name: "zakura-ws-test", Image: "sunwuyuan/zakura-workspace-dev:latest"})
	if err != nil {
		t.Fatalf("Create failed with stderr platform warning: %v", err)
	}
	if info.DockerID != "5bd67e3665fa0000000000000000000000000000000000000000000000000000" || info.Name != "zakura-ws-test" {
		t.Fatalf("unexpected container info: %+v", info)
	}
}

func makeTestUnixSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
}

func makeShortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "zkd-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestDiscoverDarwinUnixSocketFindsColimaCustomProfileAndContext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix domain sockets")
	}
	root := makeShortTempDir(t)
	usersDir := filepath.Join(root, "Users")
	home := filepath.Join(usersDir, "alice")
	profileSock := filepath.Join(home, ".colima", "work", "docker.sock")
	makeTestUnixSocket(t, profileSock)

	got := discoverDarwinUnixSocketWithUsersDir(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, usersDir)
	if got != "unix://"+profileSock {
		t.Fatalf("Colima custom profile socket = %q, want %q", got, "unix://"+profileSock)
	}

	ctxSock := filepath.Join(home, "ctx.sock")
	makeTestUnixSocket(t, ctxSock)
	cfgDir := filepath.Join(home, ".docker")
	metaDir := filepath.Join(cfgDir, "contexts", "meta", "abc123")
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"currentContext":"custom-mac"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), []byte(`{"Name":"custom-mac","Endpoints":{"docker":{"Host":"unix://`+ctxSock+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	gotCtx := discoverDarwinUnixSocketWithUsersDir(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, usersDir)
	if gotCtx != "unix://"+ctxSock {
		t.Fatalf("context socket = %q, want %q", gotCtx, "unix://"+ctxSock)
	}
}
