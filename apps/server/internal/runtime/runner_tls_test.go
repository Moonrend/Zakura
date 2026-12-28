package runtime

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/config"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
)

type testNodePKI struct {
	dir, trust  string
	issuer      tls.Certificate
	public, hub *tls.Config
}

func newNodePKI(t *testing.T) testNodePKI {
	t.Helper()
	return newInstallationPKI(t, "fixture-install")
}

func newInstallationPKI(t *testing.T, installation string) testNodePKI {
	t.Helper()
	p := testNodePKI{dir: t.TempDir()}
	for _, d := range []string{"issuer", "server", "web", "node", "postgres", "redis"} {
		if err := os.Mkdir(filepath.Join(p.dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := localpki.Provision(p.dir, installation, false); err != nil {
		t.Fatal(err)
	}
	pair := func(name string) tls.Certificate {
		path := filepath.Join(p.dir, name)
		cert, err := tls.LoadX509KeyPair(path, path)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	p.trust = filepath.Join(p.dir, "node/ca.pem")
	p.issuer = pair("issuer/authority.pem")
	p.public = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair("server/identity.pem")}}
	var err error
	p.hub, err = config.RunnerTLS(p.public, p.trust, "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (p testNodePKI) client(t *testing.T, id string, until time.Time) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{NotBefore: time.Now().Add(-time.Hour), NotAfter: until, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{{Scheme: "spiffe", Host: "zakura", Path: "/node/" + id}}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, p.issuer.Leaf, &key.PublicKey, p.issuer.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})...)
	file := filepath.Join(t.TempDir(), "node.pem")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		t.Fatal(err)
	}
	return pair, file
}

func testTLSServer(t *testing.T, h http.Handler, cfg *tls.Config) *httptest.Server {
	s := httptest.NewUnstartedServer(h)
	s.TLS = cfg.Clone()
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func TestRunnerTLSAdmission(t *testing.T) {
	d := testDeps(t)
	d.DevHTTP = false
	seedTenant(t, d, "tenant")
	const token = "rnr_credential-fixture"
	sum := sha256.Sum256([]byte(token))
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('fixture','tenant','fixture','fixture','computer','offline',?,'unused','before','before')`, hex.EncodeToString(sum[:])).Error; err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	p, other := newNodePKI(t), newNodePKI(t)
	good, _ := p.client(t, "fixture", time.Now().Add(time.Hour))
	wrong, _ := p.client(t, "other", time.Now().Add(time.Hour))
	unknown, _ := other.client(t, "fixture", time.Now().Add(time.Hour))
	expired, _ := p.client(t, "fixture", time.Now().Add(-time.Minute))
	revoked, err := config.RunnerTLS(p.public, p.trust, good.Leaf.SerialNumber.Text(16))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                  string
		server                *tls.Config
		cert                  tls.Certificate
		ca, host, query, auth string
		status                int
	}{
		{"missing", p.hub, tls.Certificate{}, p.trust, "", "", token, 0},
		{"expired", p.hub, expired, p.trust, "", "", token, 0},
		{"untrusted-client", p.hub, unknown, p.trust, "", "", token, 0},
		{"untrusted-server", p.hub, good, other.trust, "", "", token, 0},
		{"hostname", p.hub, good, p.trust, "invalid.example", "", token, 0},
		{"revoked", revoked, good, p.trust, "", "", token, 0},
		{"wrong-id", p.hub, wrong, p.trust, "", "", token, 403},
		{"public-no-forwarded-bypass", p.public, good, p.trust, "", "", token, 403},
		{"wrong-token", p.hub, good, p.trust, "", "", "rnr_wrong", 401},
		{"url-only", p.hub, good, p.trust, "", "?token=" + token, "", 401},
		{"conflicting-url", p.hub, good, p.trust, "", "?token=bad", token, 401},
		{"valid-missing-ws-key", p.hub, good, p.trust, "", "", token, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testTLSServer(t, http.HandlerFunc(h.runnerHubHTTP), tc.server)
			roots, err := transport.Roots(tc.ca)
			if err != nil {
				t.Fatal(err)
			}
			c := &tls.Config{RootCAs: roots, ServerName: tc.host}
			if tc.cert.PrivateKey != nil {
				c.Certificates = []tls.Certificate{tc.cert}
			}
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: c}, Timeout: 3 * time.Second}
			defer client.CloseIdleConnections()
			req, _ := http.NewRequest(http.MethodGet, s.URL+"/api/runtime-nodes/hub"+tc.query, nil)
			req.Header.Set("X-Forwarded-Client-Cert", "spiffe://zakura/node/fixture")
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Upgrade", "websocket")
			if tc.auth != "" {
				req.Header.Set("Authorization", "Bearer "+tc.auth)
			}
			res, err := client.Do(req)
			if err != nil {
				if tc.status != 0 {
					t.Fatal(err)
				}
				return
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status || res.TLS.Version != tls.VersionTLS13 {
				t.Fatalf("unexpected status %d or TLS %x", res.StatusCode, res.TLS.Version)
			}
		})
	}
}
