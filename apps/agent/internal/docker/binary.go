package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Binary also finds Desktop/OrbStack installations when a service inherited a minimal PATH.
// An explicit override is authoritative, including when it is unavailable.
func Binary() string {
	if override := strings.TrimSpace(os.Getenv("ZAKURA_DOCKER")); override != "" {
		return override
	}
	if bin, err := exec.LookPath("docker"); err == nil {
		return bin
	}
	for _, bin := range dockerCandidates(runtime.GOOS, os.Getenv) {
		if info, err := os.Stat(bin); err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0) {
			return bin
		}
	}
	return "docker"
}

// DiscoverSocket locates user-space macOS Docker daemon sockets (OrbStack,
// Docker Desktop, Colima, Rancher Desktop, Podman) when /var/run/docker.sock
// is absent and no explicit DOCKER_HOST or ZAKURA_DOCKER test override is set.
func DiscoverSocket() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	if strings.TrimSpace(os.Getenv("DOCKER_HOST")) != "" || strings.TrimSpace(os.Getenv("ZAKURA_DOCKER")) != "" {
		return ""
	}
	if isUnixSocket("/var/run/docker.sock") {
		return ""
	}
	return DiscoverDarwinUnixSocket(os.Getenv)
}

// DiscoverDarwinUnixSocket returns a unix:// socket URI for common macOS
// container runtimes when /var/run/docker.sock is absent.
func DiscoverDarwinUnixSocket(getenv func(string) string) string {
	relatives := []string{
		filepath.Join(".orbstack", "run", "docker.sock"),
		filepath.Join(".docker", "run", "docker.sock"),
		filepath.Join(".colima", "default", "docker.sock"),
		filepath.Join(".rd", "docker.sock"),
		filepath.Join(".local", "share", "containers", "podman", "machine", "podman.sock"),
	}
	for _, home := range darwinCandidateHomes(getenv) {
		for _, rel := range relatives {
			candidate := filepath.Join(home, rel)
			if isUnixSocket(candidate) {
				return "unix://" + candidate
			}
		}
	}
	return ""
}

// CommandContext invokes the resolved Docker CLI and injects DOCKER_HOST on
// macOS when the daemon listens on a user-space socket instead of /var/run/docker.sock.
func CommandContext(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, Binary(), args...)
	if sock := DiscoverSocket(); sock != "" {
		cmd.Env = append(os.Environ(), "DOCKER_HOST="+sock)
	}
	return cmd
}

func isUnixSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func darwinCandidateHomes(getenv func(string) string) []string {
	seen := map[string]bool{}
	var homes []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		homes = append(homes, dir)
	}
	if getenv != nil {
		add(getenv("HOME"))
		if sudoUser := strings.TrimSpace(getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" && !strings.ContainsAny(sudoUser, `/\`) {
			add(filepath.Join("/Users", sudoUser))
		}
	}
	if entries, err := os.ReadDir("/Users"); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || name == "Shared" || strings.HasPrefix(name, ".") {
				continue
			}
			add(filepath.Join("/Users", name))
		}
	}
	return homes
}

func dockerCandidates(platform string, getenv func(string) string) []string {
	switch platform {
	case "windows":
		var paths []string
		for _, key := range []string{"ProgramW6432", "ProgramFiles", "LOCALAPPDATA"} {
			if root := getenv(key); root != "" {
				paths = append(paths, filepath.Join(root, "Docker", "Docker", "resources", "bin", "docker.exe"))
			}
		}
		if root := getenv("LOCALAPPDATA"); root != "" {
			paths = append(paths, filepath.Join(root, "Programs", "DockerDesktop", "resources", "bin", "docker.exe"))
		}
		return append(paths, `C:\Program Files\Docker\Docker\resources\bin\docker.exe`)
	case "darwin":
		paths := []string{
			"/usr/local/bin/docker",
			"/opt/homebrew/bin/docker",
			"/Applications/OrbStack.app/Contents/MacOS/xbin/docker",
			"/Applications/Docker.app/Contents/Resources/bin/docker",
		}
		for _, home := range darwinCandidateHomes(getenv) {
			paths = append(paths,
				filepath.Join(home, ".orbstack", "bin", "docker"),
				filepath.Join(home, ".docker", "bin", "docker"),
			)
		}
		return paths
	default:
		return []string{"/usr/bin/docker", "/usr/local/bin/docker", "/snap/bin/docker"}
	}
}
