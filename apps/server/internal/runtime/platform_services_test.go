// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
)

func TestCatalogContainerPorts(t *testing.T) {
	want := map[string]int{"searxng": 8080, "jina-reader": 8081, "crawl4ai": 11235, "firecrawl": 3002}
	for key, port := range want {
		if got := catalogContainerPort(key); got != port {
			t.Fatalf("catalogContainerPort(%q) = %d, want %d", key, got, port)
		}
	}
	if got := catalogContainerPort("unknown"); got != 0 {
		t.Fatalf("catalogContainerPort(unknown) = %d, want 0", got)
	}
}

func TestContainerRuntimeDetected(t *testing.T) {
	detect := func(paths ...string) bool {
		return containerRuntimeDetected(func(p string) bool {
			for _, x := range paths {
				if x == p {
					return true
				}
			}
			return false
		})
	}
	if !detect("/.dockerenv") {
		t.Fatal("expected /.dockerenv to be detected")
	}
	if !detect("/run/.containerenv") {
		t.Fatal("expected /run/.containerenv to be detected")
	}
	if detect() {
		t.Fatal("expected no detection without marker files")
	}
}

func TestEndpointModeFor(t *testing.T) {
	if got := endpointModeFor(true); got != "network" {
		t.Fatalf("endpointModeFor(true) = %q, want network", got)
	}
	if got := endpointModeFor(false); got != "published" {
		t.Fatalf("endpointModeFor(false) = %q, want published", got)
	}
}

func TestPlatformServiceNetworkName(t *testing.T) {
	t.Setenv("ZAKURA_DOCKER_NETWORK", "")
	if got := platformServiceNetworkName(); got != "zakura" {
		t.Fatalf("default network = %q, want zakura", got)
	}
	t.Setenv("ZAKURA_DOCKER_NETWORK", "  custom-net  ")
	if got := platformServiceNetworkName(); got != "custom-net" {
		t.Fatalf("custom network = %q, want custom-net", got)
	}
}

func TestPlatformServiceHostPort(t *testing.T) {
	meta := catalogService("searxng")
	if got := platformServiceHostPort(map[string]any{}, meta); got != 18080 {
		t.Fatalf("default host port = %d, want 18080", got)
	}
	if got := platformServiceHostPort(map[string]any{"hostPort": float64(19000)}, meta); got != 19000 {
		t.Fatalf("configured host port = %d, want 19000", got)
	}
	if got := platformServiceHostPort(map[string]any{"hostPort": json.Number("19001")}, meta); got != 19001 {
		t.Fatalf("json.Number host port = %d, want 19001", got)
	}
	if got := platformServiceHostPort(map[string]any{"hostPort": float64(0)}, meta); got != 18080 {
		t.Fatalf("zero host port falls back = %d, want 18080", got)
	}
}

func TestManagedServiceEndpoint(t *testing.T) {
	cases := []struct {
		mode          string
		name          string
		containerPort int
		hostPort      int
		want          string
	}{
		{"published", "zakura-service-searxng", 8080, 18080, "http://127.0.0.1:18080"},
		{"network", "zakura-service-searxng", 8080, 18080, "http://zakura-service-searxng:8080"},
		{"network", "zakura-service-firecrawl", 3002, 13002, "http://zakura-service-firecrawl:3002"},
		{"published", "zakura-service-jina-reader", 8081, 0, ""},
		{"network", "zakura-service-jina-reader", 0, 18081, ""},
	}
	for _, c := range cases {
		if got := managedServiceEndpoint(c.mode, c.name, c.containerPort, c.hostPort); got != c.want {
			t.Fatalf("managedServiceEndpoint(%q,%q,%d,%d) = %q, want %q", c.mode, c.name, c.containerPort, c.hostPort, got, c.want)
		}
	}
}

func TestPlatformServiceContainerBodyPublished(t *testing.T) {
	body := platformServiceContainerBody("searxng/searxng:latest", []string{"A=B"}, "searxng", "published", "zakura", 8080, 18080)
	if body["Image"] != "searxng/searxng:latest" {
		t.Fatalf("image = %v", body["Image"])
	}
	if _, ok := body["NetworkingConfig"]; ok {
		t.Fatal("published body must not carry NetworkingConfig")
	}
	exposed, ok := body["ExposedPorts"].(map[string]any)
	if !ok {
		t.Fatalf("ExposedPorts missing: %#v", body["ExposedPorts"])
	}
	if _, ok := exposed["8080/tcp"]; !ok {
		t.Fatalf("ExposedPorts missing 8080/tcp: %#v", exposed)
	}
	hc, ok := body["HostConfig"].(map[string]any)
	if !ok {
		t.Fatalf("HostConfig missing: %#v", body["HostConfig"])
	}
	bindings, ok := hc["PortBindings"].(map[string]any)
	if !ok {
		t.Fatalf("PortBindings missing: %#v", hc["PortBindings"])
	}
	entry, ok := bindings["8080/tcp"].([]map[string]string)
	if !ok || len(entry) != 1 {
		t.Fatalf("port binding shape: %#v", bindings["8080/tcp"])
	}
	if entry[0]["HostIp"] != "127.0.0.1" || entry[0]["HostPort"] != "18080" {
		t.Fatalf("port binding = %#v", entry[0])
	}
}

func TestPlatformServiceContainerBodyNetwork(t *testing.T) {
	body := platformServiceContainerBody("searxng/searxng:latest", nil, "searxng", "network", "zakura", 8080, 18080)
	if _, ok := body["HostConfig"]; ok {
		t.Fatal("network body must not carry HostConfig port bindings")
	}
	nc, ok := body["NetworkingConfig"].(map[string]any)
	if !ok {
		t.Fatalf("NetworkingConfig missing: %#v", body["NetworkingConfig"])
	}
	endpoints, ok := nc["EndpointsConfig"].(map[string]any)
	if !ok {
		t.Fatalf("EndpointsConfig missing: %#v", nc["EndpointsConfig"])
	}
	if _, ok := endpoints["zakura"]; !ok {
		t.Fatalf("EndpointsConfig missing network: %#v", endpoints)
	}
}

func TestPlatformServiceContainerBodyNoPort(t *testing.T) {
	body := platformServiceContainerBody("img", nil, "unknown", "published", "zakura", 0, 0)
	if _, ok := body["ExposedPorts"]; ok {
		t.Fatal("body without container port must not expose ports")
	}
	if _, ok := body["HostConfig"]; ok {
		t.Fatal("body without container port must not bind ports")
	}
	if body["Labels"].(map[string]string)["com.zakura.platform-service"] != "unknown" {
		t.Fatalf("labels = %#v", body["Labels"])
	}
}

func makeShortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "zkps-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func listenUnixSocket(t *testing.T, path string) net.Listener {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestResolveDockerEndpointDarwinUserSpaceSocketsAndDanglingDefault(t *testing.T) {
	if stdruntime.GOOS == "windows" {
		t.Skip("unix domain sockets")
	}
	root := makeShortSocketDir(t)
	usersDir := filepath.Join(root, "Users")
	home := filepath.Join(usersDir, "alice")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}

	// Simulate macOS where /var/run/docker.sock is either absent or a dangling symlink.
	danglingDefault := filepath.Join(root, "dangling-docker.sock")
	_ = os.Symlink(filepath.Join(root, "nonexistent.sock"), danglingDefault)

	// No socket anywhere yet -> helpful diagnostic instead of bare stat /var/run/docker.sock.
	if _, err := resolveDockerEndpointWithRoots("darwin", func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, danglingDefault, usersDir); err == nil || strings.HasPrefix(err.Error(), "stat ") {
		t.Fatalf("expected descriptive darwin missing-socket error, got: %v", err)
	}

	// OrbStack / Docker Desktop user-space socket discovered automatically.
	orbSock := filepath.Join(home, ".orbstack", "run", "docker.sock")
	listenUnixSocket(t, orbSock)
	ep, err := resolveDockerEndpointWithRoots("darwin", func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, danglingDefault, usersDir)
	if err != nil {
		t.Fatalf("resolveDockerEndpointWithRoots darwin: %v", err)
	}
	if ep.unixSocket != orbSock || ep.baseURL != "http://docker" {
		t.Fatalf("unexpected endpoint: %+v, want unixSocket=%q", ep, orbSock)
	}

	// Active Docker CLI context takes precedence over fallback runtime scan.
	colimaSock := filepath.Join(home, ".colima", "dev", "docker.sock")
	listenUnixSocket(t, colimaSock)
	cfgDir := filepath.Join(home, ".docker")
	metaDir := filepath.Join(cfgDir, "contexts", "meta", "c1")
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"currentContext":"colima-dev"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), []byte(`{"Name":"colima-dev","Endpoints":{"docker":{"Host":"unix://`+colimaSock+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	epCtx, err := resolveDockerEndpointWithRoots("darwin", func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}, danglingDefault, usersDir)
	if err != nil || epCtx.unixSocket != colimaSock {
		t.Fatalf("expected active context socket %q, got %+v (err=%v)", colimaSock, epCtx, err)
	}

	// Explicit DOCKER_HOST tcp:// is supported without os.Stat failing.
	epTCP, err := resolveDockerEndpointWithRoots("darwin", func(k string) string {
		if k == "DOCKER_HOST" {
			return "tcp://127.0.0.1:2375"
		}
		return ""
	}, danglingDefault, usersDir)
	if err != nil || epTCP.baseURL != "http://127.0.0.1:2375" || epTCP.unixSocket != "" {
		t.Fatalf("expected tcp DOCKER_HOST endpoint, got %+v (err=%v)", epTCP, err)
	}
}

func TestDemuxDockerLogs(t *testing.T) {
	makeFrame := func(stream byte, text string) []byte {
		buf := make([]byte, 8+len(text))
		buf[0] = stream
		binary.BigEndian.PutUint32(buf[4:8], uint32(len(text)))
		copy(buf[8:], text)
		return buf
	}
	framed := append(makeFrame(1, "hello stdout\n"), makeFrame(2, "hello stderr\n")...)
	if got := demuxDockerLogs(framed); got != "hello stdout\nhello stderr\n" {
		t.Fatalf("demuxDockerLogs(framed) = %q", got)
	}
	if got := demuxDockerLogs([]byte("plain tty logs\n")); got != "plain tty logs\n" {
		t.Fatalf("demuxDockerLogs(plain) = %q", got)
	}
}

func seedPlatformServiceAdmin(t testing.TB, d *appdeps.Dependencies, tenant string) string {
	t.Helper()
	seedTenant(t, d, tenant)
	now := d.Clock().UTC()
	expires := now.Add(time.Hour)
	userID := "platform-admin-" + tenant
	sessionID := "platform-session-" + tenant
	email := "platform-admin-" + tenant + "@example.test"
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO users(id,email,password_hash,name,status,is_platform_admin,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`), userID, email, "unused", "Platform Admin", "active", true, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`), "platform-membership-"+tenant, tenant, userID, "owner", "active", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": userID, "tenantId": tenant, "email": email, "role": "owner", "sid": sessionID, "isPlatformAdmin": true, "iat": now.Unix(), "exp": expires.Unix()}).SignedString(d.Secret)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(token))
	if _, err = d.DB.Exec(d.Rebind(`INSERT INTO user_sessions(id,user_id,tenant_id,email,role,is_platform_admin,token_hash,expires_at,last_seen_at,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`), sessionID, userID, tenant, email, "owner", true, hex.EncodeToString(sum[:]), expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestPlatformServiceLifecycleOverUserSpaceUnixSocket(t *testing.T) {
	if stdruntime.GOOS == "windows" {
		t.Skip("unix domain sockets")
	}
	root := makeShortSocketDir(t)
	sockPath := filepath.Join(root, ".docker", "run", "docker.sock")
	ln := listenUnixSocket(t, sockPath)

	var (
		mu         sync.Mutex
		requests   []string
		failPull   bool
		missingSto bool
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"Version": "29.8.2", "ApiVersion": "1.49"})
	})
	mux.HandleFunc("/images/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		shouldFail := failPull
		mu.Unlock()
		if r.Method == http.MethodGet {
			http.Error(w, `{"message":"No such image"}`, http.StatusNotFound)
			return
		}
		if r.URL.Path == "/images/create" {
			w.WriteHeader(http.StatusOK)
			if shouldFail {
				_, _ = w.Write([]byte(`{"status":"Pulling"}` + "\n" + `{"errorDetail":{"message":"pull access denied"},"error":"pull access denied"}` + "\n"))
				return
			}
			_, _ = w.Write([]byte(`{"status":"Pulling from searxng/searxng"}` + "\n" + `{"status":"Status: Downloaded newer image"}` + "\n"))
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]any{})
	})
	mux.HandleFunc("/containers/create", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": "abcdef1234567890"})
	})
	mux.HandleFunc("/containers/abcdef1234567890/start", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/abcdef1234567890/restart", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/abcdef1234567890/stop", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		absent := missingSto
		mu.Unlock()
		if absent {
			http.Error(w, `{"message":"No such container"}`, http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/containers/abcdef1234567890/logs", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		msg := "searxng ready\n"
		frame := make([]byte, 8+len(msg))
		frame[0] = 1
		binary.BigEndian.PutUint32(frame[4:8], uint32(len(msg)))
		copy(frame[8:], msg)
		_, _ = w.Write(frame)
	})
	fakeDaemon := &http.Server{Handler: mux}
	go func() { _ = fakeDaemon.Serve(ln) }()
	t.Cleanup(func() { _ = fakeDaemon.Close() })

	t.Setenv("DOCKER_HOST", "unix://"+sockPath)

	d := testDeps(t)
	token := seedPlatformServiceAdmin(t, d, "tenant-ps")
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	callRouter := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.NewDecoder(rec.Body).Decode(&out)
		return rec.Code, out
	}

	// 1. /api/runtime/docker succeeds against user-space socket
	code, dockerInfo := callRouter(http.MethodGet, "/api/runtime/docker", nil)
	if code != http.StatusOK || dockerInfo["available"] != true {
		t.Fatalf("/api/runtime/docker failed: %d %#v", code, dockerInfo)
	}

	// 2. Streamed pull failure is surfaced instead of silently succeeding
	mu.Lock()
	failPull = true
	mu.Unlock()
	code, failOut := callRouter(http.MethodPost, "/api/platform-services/searxng/deploy", map[string]any{})
	if code != http.StatusBadGateway || !strings.Contains(failOut["error"].(string), "pull access denied") {
		t.Fatalf("expected streamed pull failure, got %d %#v", code, failOut)
	}
	mu.Lock()
	failPull = false
	mu.Unlock()

	// 3. Deploy succeeds with unversioned Docker API paths
	code, deployed := callRouter(http.MethodPost, "/api/platform-services/searxng/deploy", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("deploy failed: %d %#v", code, deployed)
	}
	svc := deployed["service"].(map[string]any)
	if svc["mode"] != "managed" || svc["status"] != "running" {
		t.Fatalf("unexpected deployed service state: %#v", svc)
	}

	// 4. Logs demux 8-byte Docker stream headers cleanly
	code, logsOut := callRouter(http.MethodGet, "/api/platform-services/searxng/logs", nil)
	if code != http.StatusOK || !strings.Contains(logsOut["logs"].(string), "searxng ready\n") || strings.ContainsRune(logsOut["logs"].(string), '\x01') {
		t.Fatalf("unexpected logs output: %d %#v", code, logsOut)
	}

	// 5. Restart succeeds
	code, _ = callRouter(http.MethodPost, "/api/platform-services/searxng/restart", nil)
	if code != http.StatusOK {
		t.Fatalf("restart failed: %d", code)
	}

	// 6. Stop/disable tolerates 404 when container was already removed externally
	mu.Lock()
	missingSto = true
	mu.Unlock()
	code, disabled := callRouter(http.MethodPost, "/api/platform-services/searxng/disable", nil)
	if code != http.StatusOK || disabled["service"].(map[string]any)["mode"] != "disabled" {
		t.Fatalf("disable failed when container already removed: %d %#v", code, disabled)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, req := range requests {
		if strings.Contains(req, "/v1.43/") {
			t.Fatalf("legacy /v1.43 path still called: %s", req)
		}
	}
}
