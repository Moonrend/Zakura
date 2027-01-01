package runtime

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
	"github.com/go-chi/chi/v5"
)

type reissueFixture struct {
	h        *handler
	api      chi.Router
	owner    httpx.Principal
	oldToken string
	pki      testNodePKI
}

func newReissueFixture(t *testing.T) *reissueFixture {
	return reissueFixtureWithDB(t, testDeps(t))
}

func reissueFixtureWithDB(t *testing.T, d *appdeps.Dependencies) *reissueFixture {
	t.Helper()
	t.Setenv("ZAKURA_RUNNER_REVOKED_SERIALS", "")
	d.DevHTTP = false
	d.RunnerURL = "https://hub.example.test"
	p := newNodePKI(t)
	var err error
	d.DeviceIssuer, err = localpki.LoadDeviceIssuer(filepath.Join(p.dir, "server/device-issuer.pem"), p.trust)
	if err != nil {
		t.Fatal(err)
	}
	seedTenant(t, d, "tenant")
	old, hash, err := newRunnerToken()
	if err != nil {
		t.Fatal(err)
	}
	now := runtimeTimeString(d.Clock())
	_, err = d.DB.Exec(d.Rebind(`INSERT INTO runtime_nodes(id,tenant_id,kind,name,slug,storage_root,labels_json,token_hash,status,incarnation,connection_generation,last_seen_at,created_at,updated_at)
 VALUES('original','tenant','computer','Office','office','/keep','{"zone":"west"}',?,'offline','keep-storage',7,?,?,?)`), hash, now, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.DB.Exec(d.Rebind(`INSERT INTO spaces(id,tenant_id,name,slug,runtime_node_id,created_at,updated_at) VALUES('space','tenant','Space','space','original',?,?)`), now, now); err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	api := chi.NewRouter()
	api.Route("/api", h.registerWorkspace)
	api.Get("/api/runtime-nodes/{id}/install.sh", h.runtimeInstallSh)
	api.Get("/api/runtime-nodes/{id}/install.ps1", h.runtimeInstallPS)
	api.Post("/api/runtime-nodes/{id}/certificate", h.deviceCertificate)
	return &reissueFixture{h, api, httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user", SessionID: "session"}, old, p}
}

func (f *reissueFixture) request(p httpx.Principal, body string) *httptest.ResponseRecorder {
	method, path := "GET", "/api/runtime-nodes/original/install"
	if body != "" {
		method, path = "POST", path+"/reissue"
	}
	r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), p)))
	return w
}

func (f *reissueFixture) confirmation(t *testing.T) string {
	t.Helper()
	w := f.request(f.owner, "")
	var result struct{ Revision string }
	readReissue(t, w)
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Revision) != 64 || strings.Contains(w.Body.String(), f.oldToken) {
		t.Fatalf("expected a read-only offline grant: %d", w.Code)
	}
	return `{"confirm":true,"revision":"` + result.Revision + `"}`
}

func readReissue(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Install struct {
			NodeID, InstallToken, InstallCurl, InstallPs1 string
			InstallExpires                                int64
		}
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("no installation bundle: %d", w.Code)
	}
	pkg := out.Install
	for _, cmd := range []string{pkg.InstallCurl, pkg.InstallPs1} {
		if strings.Count(cmd, pkg.InstallToken) != 1 || strings.ContainsAny(cmd, "\r\n") || strings.Contains(cmd, "?token=") {
			t.Fatal("expected one self-contained command")
		}
	}
	if pkg.NodeID != "original" || !strings.HasPrefix(pkg.InstallToken, "ins_") || pkg.InstallExpires <= time.Now().Unix() || strings.Contains(w.Body.String(), `"token_hash"`) || strings.Contains(w.Body.String(), `"token":"rnr_`) {
		t.Fatal("wrong identity, missing commands, or exposed runtime material")
	}
	return pkg.InstallToken
}

func (f *reissueFixture) enableMesh(t *testing.T) {
	t.Helper()
	d := f.h.deps
	key, err := secretBox(d.Secret, "platform:network:headscale:apikey", []byte("test-only"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.h.savePlatformHeadscale(t.Context(), platformHeadscaleStored{Enabled: true, URL: "https://mesh.example.test", APIKeyEnc: key}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.DB.Exec(`INSERT INTO network_integrations(id,tenant_id,kind,status,credentials_enc,meta_json,created_at,updated_at) VALUES('mesh','tenant','headscale-platform','connected','{}','{}','before','before')`); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerInstallReissueMeshAndLegacy(t *testing.T) {
	f := newReissueFixture(t)
	f.enableMesh(t)
	f.owner.Role = "admin"
	if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET kind='runner', last_seen_at=NULL, connection_generation=0 WHERE id='original'`); err != nil {
		t.Fatal(err)
	}
	body := f.confirmation(t)
	w := f.request(f.owner, body)
	grant := readReissue(t, w)
	var out struct {
		InstallTailscale struct {
			EnableTailscale            bool
			InstallToken, InstallShURL string
		}
	}
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.InstallTailscale.EnableTailscale || out.InstallTailscale.InstallToken != grant || !strings.Contains(out.InstallTailscale.InstallShURL, "kind=computer&tailscale=1") {
		t.Fatal("mesh and direct installation must share one grant for the original device")
	}
}

func TestRunnerInstallReissueConcurrent(t *testing.T) {
	f := newReissueFixture(t)
	body := f.confirmation(t)
	if body != f.confirmation(t) {
		t.Fatal("GET changed credentials")
	}
	for _, invalid := range []string{`{}`, strings.Replace(body, "true", "false", 1), strings.Replace(body, "revision", "nodeId", 1)} {
		if w := f.request(f.owner, invalid); w.Code != 400 {
			t.Fatalf("missing explicit confirmation: %d", w.Code)
		}
	}
	results := make(chan *httptest.ResponseRecorder, 8)
	for range cap(results) {
		go func() { results <- f.request(f.owner, body) }()
	}
	winners := 0
	var issued string
	for range cap(results) {
		w := <-results
		if w.Code == 200 {
			winners++
			issued = readReissue(t, w)
		} else if w.Code != 409 || strings.Contains(w.Body.String(), "ins_") {
			t.Fatalf("losing request: %d", w.Code)
		}
	}
	if winners != 1 || readReissue(t, f.request(f.owner, "")) != issued || f.request(f.owner, body).Code != 409 {
		t.Fatal("concurrent issuance or retry rotated a live grant")
	}
	if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET install_expires=1 WHERE id='original'`); err != nil {
		t.Fatal(err)
	}
	if f.request(f.owner, body).Code != 409 {
		t.Fatal("stale confirmation reused after expiry")
	}
	if next := readReissue(t, f.request(f.owner, f.confirmation(t))); next == issued {
		t.Fatal("expired capability reused")
	}
}

func TestDevRunnerReissueAfterDisconnect(t *testing.T) {
	testDevRunnerReissue(t, newReissueFixture(t))
}

func TestPostgresDevRunnerReissueAfterDisconnect(t *testing.T) {
	testDevRunnerReissue(t, reissueFixtureWithDB(t, runtimePostgresDeps(t)))
}

func testDevRunnerReissue(t *testing.T, f *reissueFixture) {
	t.Helper()
	f.h.deps.DevHTTP, f.h.deps.RunnerURL, f.h.deps.DeviceIssuer = true, "", nil
	f.h.deps.PublicURL = "http://localhost:8787"
	t.Cleanup(func() { runnerTokenCache.Delete("original") })
	// A terminated dev server never got to checkpoint the disconnect.
	if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET status='online' WHERE id='original'`); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		w := f.request(f.owner, "")
		var out struct{ Code, Revision string }
		if w.Code != 409 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Code != codeRunnerDevReconnect || len(out.Revision) != 64 || strings.Contains(w.Body.String(), "rnr_") {
			t.Fatalf("missing dev confirmation: %d", w.Code)
		}
		return `{"confirm":true,"revision":"` + out.Revision + `"}`
	}
	body := read()
	other := f.owner
	other.UserID = "another"
	if f.request(other, body).Code != 409 || read() != body {
		t.Fatal("reading or using someone else's confirmation rotated credentials")
	}
	s := &runnerSession{nodeID: "original", generation: 7, done: make(chan struct{})}
	s.ready.Store(true)
	s.lastSeen.Store(time.Now().UnixMilli())
	f.h.hub.install(s)
	if f.request(f.owner, body).Code != 409 || f.request(f.owner, "").Code != 409 {
		t.Fatal("live node allowed reissue")
	}
	s.ready.Store(false)
	if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET connection_generation=8 WHERE id='original'`); err != nil {
		t.Fatal(err)
	}
	if f.request(f.owner, body).Code != 409 {
		t.Fatal("stale confirmation survived reconnect")
	}
	body = read()
	command := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var out struct {
			Install struct{ Mode, DevToken, DevCommand string }
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Install.Mode != "dev" ||
			!strings.HasPrefix(out.Install.DevToken, "rnr_") || out.Install.DevToken == f.oldToken || !strings.Contains(out.Install.DevCommand, out.Install.DevToken) || !strings.Contains(out.Install.DevCommand, "'original'") {
			t.Fatalf("invalid new dev command: %d", w.Code)
		}
		return out.Install.DevCommand
	}
	issued := command(f.request(f.owner, body))
	if f.request(f.owner, body).Code != 409 || command(f.request(f.owner, "")) != issued {
		t.Fatal("repeated confirmation rotated a pending command")
	}
}

func TestOfflineGrantTracksActualConnection(t *testing.T) {
	f := newReissueFixture(t)
	for _, status := range []string{"online", "offline", "draining"} {
		if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET status=?,kind='runner',install_nonce='old',install_expires=1 WHERE id='original'`, status); err != nil {
			t.Fatal(err)
		}
		grant := readReissue(t, f.request(f.owner, ""))
		r := httptest.NewRequest("GET", "https://example.test/api/runtime-nodes/original/install.sh?kind=computer", nil)
		r.Header.Set("Authorization", "Bearer "+grant)
		if _, ok := f.h.validGrant(r, "original"); !ok {
			t.Fatal("offline grant unusable", status)
		}
		if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET connection_generation=connection_generation+1 WHERE id='original'`); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.h.validGrant(r, "original"); ok {
			t.Fatal("grant survived reconnect")
		}
	}
	s := &runnerSession{nodeID: "original", generation: 10, done: make(chan struct{})}
	s.ready.Store(true)
	s.lastSeen.Store(time.Now().UnixMilli())
	f.h.hub.install(s)
	if w := f.request(f.owner, ""); w.Code != 409 || strings.Contains(w.Body.String(), "ins_") {
		t.Fatal("live session exposed a grant", w.Code)
	}
}

func TestRunnerInstallReissueScope(t *testing.T) {
	f := newReissueFixture(t)
	body := f.confirmation(t)
	for _, actor := range []httpx.Principal{{TenantID: "tenant", Role: "member"}, {TenantID: "tenant", Role: "owner", APIKey: true}, {TenantID: "tenant", Role: "owner", OAuth: true}, {TenantID: "tenant", Role: "admin", SpaceID: "space"}, {TenantID: "tenant", Role: "owner", AgentID: "agent"}, {TenantID: "other", IsPlatformAdmin: true}} {
		for _, b := range []string{"", body} {
			w := f.request(actor, b)
			if (w.Code != 403 && w.Code != 404) || strings.Contains(w.Body.String(), "revision") || strings.Contains(w.Body.String(), "ins_") {
				t.Fatalf("out of scope: %d", w.Code)
			}
		}
	}
	other := f.owner
	other.UserID = "other"
	if f.request(other, body).Code != 409 {
		t.Fatal("confirmation was not bound to the user")
	}
	if f.confirmation(t) != body {
		t.Fatal("denied requests changed credentials")
	}
	for _, tc := range []struct {
		change string
		status int
	}{
		{"connection_generation=8", 409}, {"is_shared=TRUE", 403}, {"status='online'", 409}, {"status='disabled'", 403}, {"status='draining'", 403}, {"token_hash=NULL", 403}, {"token_hash='revoked'", 403}, {"device_certificate='invalid'", 403}, {"kind='local'", 404},
	} {
		t.Run(tc.change, func(t *testing.T) {
			f := newReissueFixture(t)
			body := f.confirmation(t)
			if _, err := f.h.deps.DB.Exec(`UPDATE runtime_nodes SET ` + tc.change + ` WHERE id='original'`); err != nil {
				t.Fatal(err)
			}
			if w := f.request(f.owner, body); w.Code != tc.status || strings.Contains(w.Body.String(), "ins_") {
				t.Fatalf("changed binding: %d", w.Code)
			}
		})
	}
	if _, err := f.h.deps.DB.Exec(`INSERT INTO node_installations VALUES('managed','tenant','original','keep-storage','hash','nonce',TRUE,'before')`); err != nil {
		t.Fatal(err)
	}
	if f.request(f.owner, body).Code != 403 || f.request(f.owner, "").Code != 403 {
		t.Fatal("revoked Compose identity was reset")
	}
}

func TestRunnerInstallReissueRegistration(t *testing.T) {
	testOfflineRegistration(t, newReissueFixture(t))
}

func TestPostgresOfflineRegistration(t *testing.T) {
	testOfflineRegistration(t, reissueFixtureWithDB(t, runtimePostgresDeps(t)))
}

func testOfflineRegistration(t *testing.T, f *reissueFixture) {
	p := f.pki
	p.hub.ClientCAs.AddCert(f.h.deps.DeviceIssuer.Authority())
	server := testTLSServer(t, http.HandlerFunc(f.h.registerRuntimeNode), p.hub)
	roots := x509.NewCertPool()
	roots.AddCert(p.issuer.Leaf)
	register := func(cert tls.Certificate, token string) int {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequest("POST", server.URL+"/api/runtime-nodes/register", strings.NewReader(`{"id":"original","endpoint":"https://device.example.test"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	oldCert, _ := p.client(t, "original", time.Now().Add(time.Hour))
	_ = f.confirmation(t)
	if register(oldCert, f.oldToken) != 200 {
		t.Fatal("read invalidated the working device")
	}
	grant := readReissue(t, f.request(f.owner, ""))
	download := func(file, token string) int {
		req := httptest.NewRequest("GET", "https://example.test/api/runtime-nodes/original/"+file+"?kind=computer", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, req)
		return w.Code
	}
	for _, name := range []string{"install.sh", "install.ps1"} {
		if download(name, grant) != 200 {
			t.Fatal("installer authorization mismatch")
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	token, hash, err := newRunnerToken()
	if err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(map[string]any{"csr": csr, "tokenHash": hash, "kind": "computer"})
	exchange := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://example.test/api/runtime-nodes/original/certificate", bytes.NewReader(request))
		r.Header.Set("Authorization", "Bearer "+grant)
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		return w
	}
	w := exchange()
	var result struct{ Certificate []byte }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || exchange().Code != 403 || download("install.sh", grant) != 401 {
		t.Fatalf("one-time grant exchange: %d", w.Code)
	}
	cert := tls.Certificate{Certificate: [][]byte{result.Certificate}, PrivateKey: key}
	if register(cert, token) != 200 || register(oldCert, token) == 200 || register(oldCert, f.oldToken) == 200 || download("install.sh", f.oldToken) != 401 {
		t.Fatal("new mTLS binding not enforced")
	}
	var count int
	err = f.h.deps.DB.QueryRow(`SELECT COUNT(*) FROM runtime_nodes n JOIN spaces s ON s.runtime_node_id=n.id WHERE n.id='original' AND n.tenant_id='tenant' AND n.is_shared=FALSE AND n.name='Office' AND n.slug='office' AND n.kind='computer' AND n.storage_root='/keep' AND n.labels_json='{"zone":"west"}' AND n.incarnation='keep-storage' AND n.connection_generation=7 AND s.id='space'`).Scan(&count)
	if err != nil || count != 1 {
		t.Fatal("device identity, configuration or workspace binding changed")
	}
	body := f.confirmation(t)
	leaf, err := x509.ParseCertificate(result.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_RUNNER_REVOKED_SERIALS", leaf.SerialNumber.Text(16))
	if f.request(f.owner, body).Code != 403 || f.request(f.owner, "").Code != 403 {
		t.Fatal("revoked certificate was replaceable")
	}
}
