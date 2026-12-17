package docker

import (
	"context"
	"encoding/json"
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
	return discoverDarwinUnixSocketWithUsersDir(getenv, "/Users")
}

func discoverDarwinUnixSocketWithUsersDir(getenv func(string) string, usersDir string) string {
	homes := darwinCandidateHomesWithUsersDir(getenv, usersDir)
	if getenv != nil {
		if cfgDir := strings.TrimSpace(getenv("DOCKER_CONFIG")); cfgDir != "" {
			if sock := dockerContextUnixSocketFromDir(cfgDir, strings.TrimSpace(getenv("DOCKER_CONTEXT"))); sock != "" {
				return sock
			}
		}
	}
	for _, home := range homes {
		if getenv != nil {
			if sock := dockerContextUnixSocketFromDir(filepath.Join(home, ".docker"), strings.TrimSpace(getenv("DOCKER_CONTEXT"))); sock != "" {
				return sock
			}
		}
		for _, candidate := range darwinSocketCandidatesForHome(home) {
			if isUnixSocket(candidate) {
				return "unix://" + candidate
			}
		}
	}
	return ""
}

func darwinSocketCandidatesForHome(home string) []string {
	relatives := []string{
		filepath.Join(".orbstack", "run", "docker.sock"),
		filepath.Join(".docker", "run", "docker.sock"),
		filepath.Join("Library", "Containers", "com.docker.docker", "Data", "docker.raw.sock"),
		filepath.Join("Library", "Containers", "com.docker.docker", "Data", "docker-cli.sock"),
		filepath.Join(".colima", "default", "docker.sock"),
		filepath.Join(".config", "colima", "default", "docker.sock"),
		filepath.Join(".rd", "docker.sock"),
		filepath.Join(".lima", "docker", "sock", "docker.sock"),
		filepath.Join(".lima", "default", "sock", "docker.sock"),
		filepath.Join(".local", "share", "containers", "podman", "machine", "podman.sock"),
		filepath.Join(".local", "share", "containers", "podman", "machine", "applehv", "podman.sock"),
		filepath.Join(".local", "share", "containers", "podman", "machine", "libkrun", "podman.sock"),
		filepath.Join(".local", "share", "containers", "podman", "machine", "qemu", "podman.sock"),
	}
	candidates := make([]string, 0, len(relatives)+4)
	for _, rel := range relatives {
		candidates = append(candidates, filepath.Join(home, rel))
	}
	for _, colimaRoot := range []string{
		filepath.Join(home, ".colima"),
		filepath.Join(home, ".config", "colima"),
	} {
		entries, err := os.ReadDir(colimaRoot)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || name == "default" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
				continue
			}
			candidates = append(candidates, filepath.Join(colimaRoot, name, "docker.sock"))
		}
	}
	return candidates
}

func dockerContextUnixSocketFromDir(configDir, explicitCtx string) string {
	ctxName := explicitCtx
	if ctxName == "" {
		raw, err := os.ReadFile(filepath.Join(configDir, "config.json"))
		if err != nil {
			return ""
		}
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			return ""
		}
		ctxName = strings.TrimSpace(cfg.CurrentContext)
	}
	if ctxName == "" || ctxName == "default" {
		return ""
	}
	host := lookupDockerContextHost(configDir, ctxName)
	if path, ok := strings.CutPrefix(host, "unix://"); ok && isUnixSocket(path) {
		return "unix://" + path
	}
	return ""
}

func lookupDockerContextHost(configDir, contextName string) string {
	metaRoot := filepath.Join(configDir, "contexts", "meta")
	entries, err := os.ReadDir(metaRoot)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(metaRoot, entry.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var meta struct {
			Name      string `json:"Name"`
			Endpoints map[string]struct {
				Host string `json:"Host"`
			} `json:"Endpoints"`
		}
		if json.Unmarshal(raw, &meta) != nil || meta.Name != contextName {
			continue
		}
		if ep, ok := meta.Endpoints["docker"]; ok {
			return strings.TrimSpace(ep.Host)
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
	return darwinCandidateHomesWithUsersDir(getenv, "/Users")
}

func darwinCandidateHomesWithUsersDir(getenv func(string) string, usersDir string) []string {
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
		if sudoUser := strings.TrimSpace(getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" && !strings.ContainsAny(sudoUser, `/\`) && usersDir != "" {
			add(filepath.Join(usersDir, sudoUser))
		}
	}
	if usersDir != "" {
		if entries, err := os.ReadDir(usersDir); err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !entry.IsDir() || name == "Shared" || strings.HasPrefix(name, ".") {
					continue
				}
				add(filepath.Join(usersDir, name))
			}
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
