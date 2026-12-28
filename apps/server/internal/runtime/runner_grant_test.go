package runtime

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/config"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
	"github.com/go-chi/chi/v5"
)

func TestDeviceGrant(t *testing.T)         { testDeviceGrant(t, testDeps(t)) }
func TestPostgresDeviceGrant(t *testing.T) { testDeviceGrant(t, runtimePostgresDeps(t)) }
func testDeviceGrant(t *testing.T, d *appdeps.Dependencies) {
	ctx := context.Background()
	seedTenant(t, d, "tenant")
	seedTenant(t, d, "other")
	d.DevHTTP = false
	p := newNodePKI(t)
	path := filepath.Join(p.dir, "server/device-issuer.pem")
	issuer, err := localpki.LoadDeviceIssuer(path, p.trust)
	if err != nil {
		t.Fatal(err)
	}
	d.DeviceIssuer = issuer
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	router := chi.NewRouter()
	router.Use(httpx.TransportBoundary())
	router.Post("/api/runtime-nodes/{id}/certificate", h.deviceCertificate)
	router.Get("/api/runtime-nodes/{id}/certificate", h.recoverDeviceCertificate)
	router.Post("/api/runtime-nodes/{id}/certificate/renew", h.deviceCertificate)
	router.Post("/api/runtime-nodes/register", h.registerRuntimeNode)
	router.Post("/api/runtime-nodes/{id}/heartbeat", h.runtimeHeartbeat)
	router.Get("/api/runtime-nodes/{id}/install.sh", h.runtimeInstallSh)
	router.Get("/api/runtime-nodes/{id}/install.ps1", h.runtimeInstallPS)
	router.Get("/api/runtime-nodes/agent-binaries/{os}/{arch}", h.runtimeAgentBinary)
	pub := testTLSServer(t, router, p.public)
	d.PublicURL = pub.URL
	p.hub.ClientCAs.AddCert(issuer.Authority())
	hub := testTLSServer(t, router, p.hub)
	d.RunnerURL = hub.URL
	exec := func(q string, values ...any) {
		t.Helper()
		if _, err := d.DB.Exec(d.Rebind(q), values...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('fixture','tenant','node','node','computer','offline','placeholder','unused','before','before')`)
	actor := httpx.Principal{TenantID: "tenant", Role: "owner"}
	if _, err := h.issueRunnerGrant(ctx, httpx.Principal{TenantID: "other", Role: "owner", IsPlatformAdmin: true}, "fixture"); err == nil {
		t.Fatal("foreign grant")
	}
	grant, err := h.issueRunnerGrant(ctx, actor, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.currentRunnerGrant(ctx, "fixture"); err != nil || got != grant {
		t.Fatal("pending grant did not survive read")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	makeCSR := func(k *ecdsa.PrivateKey, c x509.CertificateRequest) []byte {
		raw, err := x509.CreateCertificateRequest(rand.Reader, &c, k)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	csr := makeCSR(key, x509.CertificateRequest{})
	token, hash, err := newRunnerToken()
	if err != nil {
		t.Fatal(err)
	}
	type response struct{ Certificate, Issuer, ServerRoots []byte }
	call := func(client *http.Client, endpoint, auth string, body any, want int) response {
		t.Helper()
		var reply response
		var buf bytes.Buffer
		method := "GET"
		if body != nil {
			method = "POST"
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, endpoint, &buf)
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		r, e := client.Do(req)
		if e != nil {
			if want != 0 {
				t.Errorf("request failed: %v", e)
			}
			return reply
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		if want != -1 && r.StatusCode != want || want == -1 && r.StatusCode != 403 && r.StatusCode != 200 {
			t.Errorf("%s expected %d, got %d", req.URL.Path, want, r.StatusCode)
		}
		if bytes.Contains(raw, []byte(grant)) || bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
			t.Error("credential leaked")
		}
		if r.StatusCode == 200 {
			_ = json.Unmarshal(raw, &reply)
		}
		return reply
	}
	base := "/api/runtime-nodes/fixture"
	endpoint := pub.URL + base + "/certificate"
	auth := "Bearer " + grant
	in := func(raw []byte) any { return map[string]any{"csr": raw, "tokenHash": hash, "kind": "computer"} }
	c := pub.Client()
	for _, script := range []string{"install.sh", "install.ps1"} {
		call(c, pub.URL+base+"/"+script+"?kind=computer", auth, nil, 200)
		call(c, pub.URL+base+"/"+script+"?kind=server", auth, nil, 401)
	}
	call(c, endpoint, "Bearer ins_invalid", in(csr), 403)
	call(c, endpoint+"/renew", auth, in(csr), 404)
	call(c, pub.URL+"/api/runtime-nodes/register", auth, in(csr), 404)
	call(c, pub.URL+"/api/runtime-nodes/wrong/certificate", auth, in(csr), 403)
	call(c, endpoint, auth, in(makeCSR(key, x509.CertificateRequest{DNSNames: []string{"server"}})), 400)
	broken := bytes.Clone(csr)
	broken[len(broken)-1] ^= 1
	call(c, endpoint, auth, in(broken), 400)
	exec(`UPDATE runtime_nodes SET tenant_id='other' WHERE id='fixture'`)
	call(c, endpoint, auth, in(csr), 403)
	exec(`UPDATE runtime_nodes SET tenant_id='tenant', install_expires=1 WHERE id='fixture'`)
	call(c, endpoint, auth, in(csr), 403)
	// Also try a correctly authenticated but expired grant, not just a stale MAC.
	expired := runnerGrant{ID: "fixture", Tenant: "tenant", Kind: "computer", TokenHash: "placeholder", Until: 1}
	if err = d.DB.QueryRow(`SELECT install_nonce FROM runtime_nodes WHERE id='fixture'`).Scan(&expired.Nonce); err != nil {
		t.Fatal(err)
	}
	call(c, endpoint, "Bearer "+h.grantToken(expired), in(csr), 403)
	grant, err = h.issueRunnerGrant(ctx, actor, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	call(c, endpoint, auth, in(csr), 403)
	auth = "Bearer " + grant
	var wg sync.WaitGroup
	results := make(chan response, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- call(c, endpoint, auth, in(csr), -1) }()
	}
	wg.Wait()
	close(results)
	var issued response
	wins := 0
	for result := range results {
		if len(result.Certificate) > 0 {
			issued = result
			wins++
		}
	}
	if wins != 1 || !bytes.Equal(issued.Issuer, issuer.Authority().Raw) || !bytes.Equal(issued.ServerRoots, issuer.ServerRoots) {
		t.Fatalf("unexpected issuance: %d winners", wins)
	}
	call(c, endpoint, auth, in(csr), 403)
	call(c, pub.URL+base+"/install.sh?kind=computer", auth, nil, 401)
	if _, e := h.issueRunnerGrant(ctx, actor, "fixture"); e == nil {
		t.Fatal("existing identity replaced")
	}
	proof := sha256.Sum256([]byte("runner-recovery-v1/fixture/" + hash))
	recovery := "Recovery " + hex.EncodeToString(proof[:])
	call(c, endpoint, auth, nil, 403)
	if got := call(c, endpoint, recovery, nil, 200); !bytes.Equal(got.Certificate, issued.Certificate) {
		t.Fatal("lost-response recovery changed the issued leaf")
	}
	leaf, err := x509.ParseCertificate(issued.Certificate)
	if err != nil || !key.PublicKey.Equal(leaf.PublicKey) || leaf.IsCA || len(leaf.URIs) != 1 || leaf.URIs[0].String() != "spiffe://zakura/node/fixture" || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatal("invalid device certificate")
	}
	roots, err := transport.Roots(p.trust)
	if err != nil {
		t.Fatal(err)
	}
	client := func(der []byte) *http.Client {
		return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}}}
	}
	live := client(issued.Certificate)
	runtimeAuth := "Bearer " + token
	for _, path := range []string{base + "/install.sh?kind=computer", base + "/install.ps1?kind=computer", "/api/runtime-nodes/agent-binaries/linux/arm64"} {
		call(c, pub.URL+path, runtimeAuth, nil, http.StatusUnauthorized)
	}
	call(live, hub.URL+"/api/runtime-nodes/register", runtimeAuth, map[string]any{"id": "fixture", "endpoint": "hub"}, 200)
	call(live, hub.URL+base+"/heartbeat", runtimeAuth, map[string]any{}, 200)
	renew := hub.URL + base + "/certificate/renew"
	renewBody := map[string]any{"csr": csr}
	call(live, renew, runtimeAuth, renewBody, 403)
	// Simulate the last day without weakening production lifetimes or TLS checks.
	pair, err := tls.LoadX509KeyPair(path, path)
	if err != nil {
		t.Fatal(err)
	}
	due := &x509.Certificate{NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{leaf.URIs[0]}}
	der, err := x509.CreateCertificate(rand.Reader, due, pair.Leaf, &key.PublicKey, pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE runtime_nodes SET device_certificate=? WHERE id='fixture'`, base64.StdEncoding.EncodeToString(der))
	live = client(der)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	call(live, renew, runtimeAuth, map[string]any{"csr": makeCSR(other, x509.CertificateRequest{})}, 400)
	call(live, renew, "Bearer rnr_invalid", renewBody, 403)
	dueLeaf, _ := x509.ParseCertificate(der)
	serial := dueLeaf.SerialNumber.Text(16)
	blocked, err := config.RunnerTLS(p.public, p.trust, serial)
	if err != nil {
		t.Fatal(err)
	}
	blocked.ClientCAs.AddCert(issuer.Authority())
	deny := testTLSServer(t, router, blocked)
	call(live, deny.URL+base+"/certificate/renew", runtimeAuth, renewBody, 0)
	t.Setenv("ZAKURA_RUNNER_REVOKED_SERIALS", serial)
	call(c, endpoint, recovery, nil, 403)
	t.Setenv("ZAKURA_RUNNER_REVOKED_SERIALS", "")
	renewed := call(live, renew, runtimeAuth, renewBody, 200)
	call(live, renew, runtimeAuth, renewBody, 403)
	call(live, hub.URL+base+"/heartbeat", runtimeAuth, map[string]any{}, 401)
	call(client(renewed.Certificate), hub.URL+base+"/heartbeat", runtimeAuth, map[string]any{}, 200)
}
