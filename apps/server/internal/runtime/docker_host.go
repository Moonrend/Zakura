// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"time"
)

type dockerEndpoint struct {
	baseURL    string
	unixSocket string
}

func resolveDockerEndpoint(goos string, getenv func(string) string) (dockerEndpoint, error) {
	return resolveDockerEndpointWithRoots(goos, getenv, "/var/run/docker.sock", "/Users")
}

func resolveDockerEndpointWithRoots(goos string, getenv func(string) string, defaultSock, usersDir string) (dockerEndpoint, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if host := strings.TrimSpace(getenv("DOCKER_HOST")); host != "" {
		return parseExplicitDockerHost(host)
	}
	explicitCtx := strings.TrimSpace(getenv("DOCKER_CONTEXT"))
	if cfgDir := strings.TrimSpace(getenv("DOCKER_CONFIG")); cfgDir != "" {
		if ep, ok := dockerContextEndpointFromDir(cfgDir, explicitCtx); ok {
			return ep, nil
		}
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		if ep, ok := dockerContextEndpointFromDir(filepath.Join(home, ".docker"), explicitCtx); ok {
			return ep, nil
		}
	}
	if defaultSock != "" && isDockerUnixSocket(defaultSock) {
		return dockerEndpoint{baseURL: "http://docker", unixSocket: defaultSock}, nil
	}
	if goos == "darwin" {
		for _, home := range darwinCandidateHomesWithUsersDir(getenv, usersDir) {
			if ep, ok := dockerContextEndpointFromDir(filepath.Join(home, ".docker"), explicitCtx); ok {
				return ep, nil
			}
			for _, candidate := range darwinSocketCandidatesForHome(home) {
				if isDockerUnixSocket(candidate) {
					return dockerEndpoint{baseURL: "http://docker", unixSocket: candidate}, nil
				}
			}
		}
		return dockerEndpoint{}, errors.New("未检测到可用的本机 Docker Socket（已检查 /var/run/docker.sock 及 macOS 用户态 OrbStack / Docker Desktop / Colima / Rancher Desktop / Lima / Podman 路径）；请先启动 Docker 或配置 DOCKER_HOST")
	}
	if defaultSock == "" {
		return dockerEndpoint{}, errors.New("docker socket is not configured")
	}
	if _, err := os.Stat(defaultSock); err != nil {
		return dockerEndpoint{}, err
	}
	return dockerEndpoint{}, fmt.Errorf("%s is not a unix socket", defaultSock)
}

func parseExplicitDockerHost(raw string) (dockerEndpoint, error) {
	raw = strings.TrimSpace(raw)
	if sock, ok := strings.CutPrefix(raw, "unix://"); ok {
		return validatedUnixSocketEndpoint(sock)
	}
	if strings.HasPrefix(raw, "/") {
		return validatedUnixSocketEndpoint(raw)
	}
	if addr, ok := strings.CutPrefix(raw, "tcp://"); ok {
		u, err := url.Parse("http://" + addr)
		if err != nil || u.Host == "" {
			return dockerEndpoint{}, fmt.Errorf("invalid DOCKER_HOST %q", raw)
		}
		return dockerEndpoint{baseURL: strings.TrimRight(u.String(), "/")}, nil
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return dockerEndpoint{}, fmt.Errorf("invalid DOCKER_HOST %q", raw)
		}
		return dockerEndpoint{baseURL: strings.TrimRight(u.String(), "/")}, nil
	}
	return dockerEndpoint{}, fmt.Errorf("unsupported DOCKER_HOST %q", raw)
}

func validatedUnixSocketEndpoint(sock string) (dockerEndpoint, error) {
	info, err := os.Stat(sock)
	if err != nil {
		return dockerEndpoint{}, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return dockerEndpoint{}, fmt.Errorf("%s is not a unix socket", sock)
	}
	return dockerEndpoint{baseURL: "http://docker", unixSocket: sock}, nil
}

func isDockerUnixSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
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

func dockerContextEndpointFromDir(configDir, explicitCtx string) (dockerEndpoint, bool) {
	ctxName := explicitCtx
	if ctxName == "" {
		raw, err := os.ReadFile(filepath.Join(configDir, "config.json"))
		if err != nil {
			return dockerEndpoint{}, false
		}
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		if json.Unmarshal(raw, &cfg) != nil {
			return dockerEndpoint{}, false
		}
		ctxName = strings.TrimSpace(cfg.CurrentContext)
	}
	if ctxName == "" || ctxName == "default" {
		return dockerEndpoint{}, false
	}
	host := lookupDockerContextEndpointHost(configDir, ctxName)
	if host == "" {
		return dockerEndpoint{}, false
	}
	ep, err := parseExplicitDockerHost(host)
	if err != nil {
		return dockerEndpoint{}, false
	}
	return ep, true
}

func lookupDockerContextEndpointHost(configDir, contextName string) string {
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

func dockerHTTPClient(timeout time.Duration) (*http.Client, string, error) {
	ep, err := resolveDockerEndpoint(stdruntime.GOOS, os.Getenv)
	if err != nil {
		return nil, "", err
	}
	tr := &http.Transport{
		ResponseHeaderTimeout: 30 * time.Second,
	}
	if ep.unixSocket != "" {
		sock := ep.unixSocket
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", sock)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}, ep.baseURL, nil
}

func dockerHTTP() (*http.Client, error) {
	client, _, err := dockerHTTPClient(2 * time.Minute)
	return client, err
}

func dockerCall(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	client, baseURL, err := dockerHTTPClient(2 * time.Minute)
	if err != nil {
		return nil, 0, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return raw, resp.StatusCode, fmt.Errorf("docker status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, resp.StatusCode, nil
}

func dockerPullStream(ctx context.Context, path string) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Minute)
		defer cancel()
	}
	client, baseURL, err := dockerHTTPClient(0)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("docker status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 64<<20))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var evt struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal(line, &evt) == nil {
			msg := strings.TrimSpace(evt.ErrorDetail.Message)
			if msg == "" {
				msg = strings.TrimSpace(evt.Error)
			}
			if msg != "" {
				return fmt.Errorf("docker pull: %s", msg)
			}
		}
	}
	return scanner.Err()
}

// demuxDockerLogs strips Docker's 8-byte multiplexed stream headers when
// present on non-TTY container log responses, leaving plain text logs intact.
func demuxDockerLogs(raw []byte) string {
	if len(raw) < 8 || raw[0] > 2 || raw[1] != 0 || raw[2] != 0 || raw[3] != 0 {
		return string(raw)
	}
	var out bytes.Buffer
	pos := 0
	for pos < len(raw) {
		if len(raw)-pos < 8 {
			return string(raw)
		}
		header := raw[pos : pos+8]
		if header[0] > 2 || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return string(raw)
		}
		size := int(binary.BigEndian.Uint32(header[4:8]))
		pos += 8
		if size < 0 || len(raw)-pos < size {
			return string(raw)
		}
		out.Write(raw[pos : pos+size])
		pos += size
	}
	return out.String()
}
