package runtime

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
)

func TestDeviceTunnelBehindProxy(t *testing.T) {
	d := testDeps(t)
	d.DevHTTP = false
	seedTenant(t, d, "tenant")
	p, edge := newNodePKI(t), newNodePKI(t)
	var err error
	d.DeviceIssuer, err = localpki.LoadDeviceIssuer(filepath.Join(p.dir, "server/device-issuer.pem"), p.trust)
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	router := chi.NewRouter()
	router.Use(httpx.TransportBoundary())
	// Issue a near-expiry fixture to exercise automatic renewal on the first run.
	issuerFile := filepath.Join(p.dir, "server/device-issuer.pem")
	issuer, err := tls.LoadX509KeyPair(issuerFile, issuerFile)
	if err != nil {
		t.Fatal(err)
	}
	router.Post("/api/runtime-nodes/{id}/certificate", func(w http.ResponseWriter, r *http.Request) {
		reply := httptest.NewRecorder()
		h.deviceCertificate(reply, r)
		var data map[string]string
		if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &data) != nil {
			t.Errorf("initial issuance failed: %d", reply.Code)
			w.WriteHeader(500)
			return
		}
		leaf := activeRunnerCertificate(data["certificate"])
		if leaf == nil {
			t.Error("missing device certificate")
			return
		}
		leaf.NotAfter = time.Now().Add(time.Hour)
		short, err := x509.CreateCertificate(rand.Reader, leaf, issuer.Leaf, leaf.PublicKey, issuer.PrivateKey)
		if err != nil {
			t.Error(err)
			return
		}
		data["certificate"] = base64.StdEncoding.EncodeToString(short)
		if _, err := d.DB.Exec(`UPDATE runtime_nodes SET device_certificate=? WHERE id='fixture'`, data["certificate"]); err != nil {
			t.Error(err)
			return
		}
		_ = json.NewEncoder(w).Encode(data)
	})
	router.Get("/api/runtime-nodes/{id}/certificate", h.recoverDeviceCertificate)
	router.Post("/api/runtime-nodes/{id}/certificate/renew", h.deviceCertificate)
	router.Post("/api/runtime-nodes/register", h.registerRuntimeNode)
	router.Get("/api/runtime-nodes/hub", h.runnerHubHTTP)
	router.Get(transport.DeviceTunnelPath, h.deviceTunnel)
	p.hub.ClientCAs.AddCert(d.DeviceIssuer.Authority())
	hub := testTLSServer(t, router, p.hub)
	d.RunnerURL, d.RunnerListener = "https://server:8788", hub.Listener.Addr()
	api := testTLSServer(t, router, p.public)
	upstream, _ := url.Parse(api.URL)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	proxy.Transport = api.Client().Transport
	var tunnels atomic.Int32
	public := testTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == transport.DeviceTunnelPath {
			tunnels.Add(1)
		} else if r.URL.Path != "/api/runtime-nodes/fixture/certificate" {
			t.Errorf("unexpected public request: %s", r.URL.Path)
		}
		if len(r.TLS.PeerCertificates) != 0 || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer rnr_") || r.URL.RawQuery != "" {
			t.Error("runtime credential reached proxy")
		}
		proxy.ServeHTTP(w, r)
	}), edge.public)
	d.PublicURL = public.URL
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('fixture','tenant','fixture','fixture','computer','offline','pending','unused','before','before')`).Error; err != nil {
		t.Fatal(err)
	}
	grant, err := h.issueRunnerGrant(t.Context(), httpx.Principal{TenantID: "tenant", Role: "owner"}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := public.URL + transport.DeviceTunnelPath
	pkg := h.runnerInstallPackage(map[string]any{"id": "fixture"}, grant, "")
	for _, field := range []string{"installCurl", "installPs1", "script"} {
		value, _ := pkg[field].(string)
		if !strings.Contains(value, public.URL) || strings.Contains(value, "server:8788") || strings.Contains(value, grant) != (field != "script") || field == "script" && !strings.Contains(value, endpoint) {
			t.Fatalf("incorrect %s target", field)
		}
	}
	bin := filepath.Join(t.TempDir(), "agent.test")
	build := exec.Command("go", "test", "-c", "-buildvcs=false", "-o", bin, "./cmd/zakura-agent")
	build.Dir = filepath.Join("..", "..", "..", "agent")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("agent build: %v %s", err, out)
	}
	ctx, stop := context.WithTimeout(t.Context(), 25*time.Second)
	defer stop()
	root := t.TempDir()
	identity := filepath.Join(root, "device")
	if err := os.Mkdir(identity, 0700); err != nil {
		t.Fatal(err)
	}
	agent := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, append([]string{"-test.run=^TestDeviceTunnelProcess$", "--", "-server", endpoint, "-kind", "computer", "-data", filepath.Join(root, "data")}, args...)...)
		cmd.Env = append(os.Environ(), "GODEBUG=x509usefallbackroots=1", "ZAKURA_TEST_PUBLIC_ROOT="+edge.trust, "ZAKURA_AGENT_DEVICE_DIR="+identity, "ZAKURA_AGENT_TOKEN=", "ZAKURA_AGENT_CA_FILE=", "ZAKURA_AGENT_CERT_FILE=", "ZAKURA_AGENT_KEY_FILE=", "ZAKURA_SANDBOX_ENABLED=0", "ZAKURA_DOCKER="+filepath.Join(root, "no-docker"))
		return cmd
	}
	prepare := agent("-prepare-device", identity, "-node-id", "fixture", "-control", public.URL)
	prepare.Stdin = strings.NewReader(grant + "\n")
	if out, err := prepare.CombinedOutput(); err != nil {
		t.Fatalf("prepare: %v %s", err, out)
	}
	proc := agent()
	proc.Stderr = os.Stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stop(); _ = proc.Wait() }()
	var prev *runnerSession
	for i := 0; i < 2; i++ {
		for {
			s, err := h.hub.get("fixture")
			if err == nil && s != prev {
				var info struct{ Kind string }
				if err := s.call(ctx, "sys.info", map[string]any{}, &info); err != nil || info.Kind != "computer" {
					t.Fatalf("RPC over tunnel: %v", err)
				}
				prev = s
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("device did not connect")
			case <-time.After(20 * time.Millisecond):
			}
		}
		if i == 0 {
			prev.close(errors.New("simulate disconnect"))
		}
	}
	if tunnels.Load() < 4 {
		t.Fatal("expected renewal, registration and two Hub tunnels")
	}
	before := prev.lastSeen.Load()
	time.Sleep(2 * time.Millisecond)
	if err := prev.writeJSON(runnerFrame{Type: "ping", ID: "tunnel-heartbeat"}); err != nil {
		t.Fatal(err)
	}
	for prev.lastSeen.Load() <= before {
		select {
		case <-ctx.Done():
			t.Fatal("missing tunnel heartbeat")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := h.currentRunnerGrant(ctx, "fixture"); err == nil {
		t.Fatal("grant still valid after issuance")
	}
	check := agent("-check-device", identity, "-node-id", "fixture", "-control", public.URL)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("repeat installation check: %v %s", err, out)
	}
	// A different key cannot open a relay even with the right node ID.
	ws, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: public.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_, challenge, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	digest := transport.TunnelDigest("fixture", challenge)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, ws, transport.TunnelProof{ID: "fixture", Signature: sig}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("invalid proof was not immediately refused")
	}
	var encoded string
	if err = d.DB.QueryRow(`SELECT device_certificate FROM runtime_nodes WHERE id='fixture'`).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	leaf := activeRunnerCertificate(encoded)
	if leaf == nil || time.Until(leaf.NotAfter) < 20*24*time.Hour {
		t.Fatal("certificate was not renewed")
	}
	t.Setenv("ZAKURA_RUNNER_REVOKED_SERIALS", leaf.SerialNumber.Text(16))
	if err = agent("-check-device", identity, "-node-id", "fixture", "-control", public.URL).Run(); err == nil || ctx.Err() != nil {
		t.Fatal("revoked certificate admitted")
	}
}
