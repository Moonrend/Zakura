package device

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/install"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
)

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInstallPlanIsolatesServersAndOnlyRetiresVerifiedComputers(t *testing.T) {
	base := privateDir(t)
	prefix := "zakura-agent-"
	if runtime.GOOS == "windows" {
		prefix = "bin-"
	}
	computer := Target{"https://control.test", "https://hub.test", "one", "computer"}
	server := computer
	server.Kind = "server"
	other := server
	other.ID = "two"
	old := computer
	old.Control = "https://old.test"
	prepare := func(target Target, name string) {
		t.Helper()
		dir := filepath.Join(base, prefix+name, "device")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := Prepare(t.Context(), dir, target, strings.NewReader("ins_123_"+strings.Repeat("a", 43))); err != nil {
			t.Fatal(err)
		}
	}
	prepare(server, "control.test")
	prepare(old, "old.test")
	manual := computer
	manual.Control = "https://manual.test"
	prepare(manual, "manual.test")
	if err := os.WriteFile(filepath.Join(base, prefix+"manual.test", "agent.token"), []byte("manual"), 0600); err != nil {
		t.Fatal(err)
	}
	prepare(computer, "unverified.test")
	prepare(other, install.NodeInstance(other.Control, other.ID, other.Kind))
	for _, tc := range []struct {
		target Target
		want   string
	}{
		{server, "control.test"}, {other, install.NodeInstance(other.Control, other.ID, other.Kind)},
		{old, "old.test"}, {computer, install.NodeInstance(computer.Control, computer.ID, computer.Kind) + ",old.test"},
	} {
		got, err := InstallPlan(t.Context(), base, tc.target)
		if err != nil || strings.Join(got, ",") != tc.want {
			t.Fatalf("plan %v: %v %v", tc.target, got, err)
		}
	}
}

func TestPrivateDeviceState(t *testing.T) {
	dir := privateDir(t)
	ctx := context.Background()
	target := Target{"https://control.test", "https://runner.test", "one", "computer"}
	grant := "ins_123_" + strings.Repeat("a", 43)
	prepare := func(d string, target Target) error { return Prepare(ctx, d, target, strings.NewReader(grant+"\r\n")) }
	read := func(d string) record {
		t.Helper()
		var s record
		raw, err := os.ReadFile(filepath.Join(d, filename))
		if err != nil || json.Unmarshal(raw, &s) != nil {
			t.Fatal("invalid state", err)
		}
		return s
	}
	if err := prepare(dir, target); err != nil {
		t.Fatal(err)
	}
	before := read(dir)
	second := privateDir(t)
	if err := prepare(second, target); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before.PrivateKey, read(second).PrivateKey) || before.Token == read(second).Token {
		t.Fatal("cloned devices")
	}
	if err := prepare(dir, target); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Target{{"https://other.test", target.Server, target.ID, target.Kind}, {target.Control, target.Server, "two", target.Kind}, {target.Control, target.Server, target.ID, "server"}, {target.Control, "http://127.0.0.1", target.ID, target.Kind}} {
		if prepare(dir, bad) == nil {
			t.Fatal("rebound existing identity")
		}
	}
	if after := read(dir); after.Token != before.Token || !bytes.Equal(after.PrivateKey, before.PrivateKey) {
		t.Fatal("replaced key on retry")
	}
	if runtime.GOOS != "windows" {
		file := filepath.Join(dir, filename)
		if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0600 {
			t.Fatal("unsafe device record")
		}
		if os.Chmod(file, 0644) != nil || prepare(dir, target) == nil {
			t.Fatal("accepted insecure credentials")
		}
		link := privateDir(t)
		if os.Symlink(file, filepath.Join(link, filename)) != nil || prepare(link, target) == nil {
			t.Fatal("followed symlink")
		}
	}
}

func TestRenewOnRestartAndReuse(t *testing.T) {
	now := time.Now()
	makeKey := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	caKey := makeKey()
	serverKey := makeKey()
	ca := &x509.Certificate{Subject: pkix.Name{CommonName: "fixture"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	issue := func(leaf *x509.Certificate, pub any) []byte {
		der, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	var err error
	ca, err = x509.ParseCertificate(issue(ca, &caKey.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	server := issue(&x509.Certificate{NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, &serverKey.PublicKey)
	var count atomic.Int32
	var unavailable, offline atomic.Bool
	var old, newLeaf []byte
	var token string
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.TLS.PeerCertificates[0].Raw
		if r.TLS.Version != tls.VersionTLS13 || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing mTLS or bearer")
		}
		switch r.URL.Path {
		case "/api/runtime-nodes/node/certificate/renew":
			var body map[string][]byte
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || !bytes.Equal(raw, old) {
				t.Error("unexpected renewal payload")
				w.WriteHeader(400)
				return
			}
			csr, e := x509.ParseCertificateRequest(body["csr"])
			if e != nil || csr.CheckSignature() != nil || !r.TLS.PeerCertificates[0].PublicKey.(*ecdsa.PublicKey).Equal(csr.PublicKey) {
				t.Error("invalid CSR")
				w.WriteHeader(400)
				return
			}
			count.Add(1)
			_ = json.NewEncoder(w).Encode(certificate{Certificate: newLeaf, Issuer: ca.Raw, ServerRoots: bundle})
		case "/api/runtime-nodes/register":
			if unavailable.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if !bytes.Equal(raw, newLeaf) {
				t.Error("registration used stale leaf")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"node": map[string]any{"id": "node", "kind": "computer", "executable": !offline.Load()}})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{server}, PrivateKey: serverKey}}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, MinVersion: tls.VersionTLS13}
	// Initialize the fixture before accepting any requests.
	dir := privateDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := Target{"https://127.0.0.1:1", "https://" + hub.Listener.Addr().String(), "node", "computer"}
	grant := "ins_123_" + strings.Repeat("b", 43)
	if err = Prepare(ctx, dir, target, strings.NewReader(grant)); err != nil {
		t.Fatal(err)
	}
	err = locked(ctx, dir, func(root *os.Root, r *record, _ bool) error {
		key, e := x509.ParseECPrivateKey(r.PrivateKey)
		if e != nil {
			return e
		}
		cert := &x509.Certificate{NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{{Scheme: "spiffe", Host: "zakura", Path: "/node/node"}}}
		old = issue(cert, &key.PublicKey)
		cert.NotAfter = now.Add(30 * 24 * time.Hour)
		newLeaf = issue(cert, &key.PublicKey)
		token = r.Token
		r.Grant = ""
		r.Issued = certificate{Certificate: old, Issuer: ca.Raw, ServerRoots: bundle}
		return statefs.Write(root, filename, r, true)
	})
	if err != nil {
		t.Fatal(err)
	}
	hub.StartTLS()
	defer hub.Close()
	for attempt := range 2 {
		run, stop := context.WithCancel(ctx)
		connected := false
		Run(run, dir, target.Server, target.Kind, func(_ context.Context, got string, cfg *tls.Config) {
			connected = got == token && bytes.Equal(cfg.Certificates[0].Leaf.Raw, newLeaf)
			stop()
		})
		stop()
		if !connected || count.Load() != 1 {
			t.Fatal("expected one automatic renewal and stable identity")
		}
		if err := Check(ctx, dir, target); err != nil {
			t.Fatal(err)
		}
		offline.Store(true)
		if err := Check(ctx, dir, target); err == nil {
			t.Fatal("registration without an active Hub connection accepted")
		}
		offline.Store(false)
		// An outage while retrying installation must not strand a working
		// identity when the public exchange is also unavailable on restart.
		unavailable.Store(attempt == 0)
		if err := Prepare(ctx, dir, target, strings.NewReader(grant)); err != nil {
			t.Fatal(err)
		}
		unavailable.Store(false)
		if err := Check(ctx, dir, target); (err != nil) != (attempt == 0) {
			t.Fatal("unexpected pending installation state")
		}
	}
}
