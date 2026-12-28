package localpki

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestComposeRenewalAndBridgePin(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"issuer", "server", "node", "web", "postgres", "redis"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(file string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := Provision(dir, "first", false); err != nil {
		t.Fatal(err)
	}
	root, identity := read("node/ca.pem"), read("node/identity.pem")
	device := read("server/device-issuer.pem")
	t.Setenv("ZAKURA_RUNNER_URL", "https://external.test:443")
	if err := Provision(dir, "first", false); err != nil {
		t.Fatal(err)
	}
	serverFile := filepath.Join(dir, "server/identity.pem")
	server, err := tls.LoadX509KeyPair(serverFile, serverFile)
	if err != nil || server.Leaf.VerifyHostname("external.test") != nil || server.Leaf.VerifyHostname("server") != nil || server.Leaf.VerifyHostname("127.0.0.1") != nil {
		t.Fatal("runner hostname rotation dropped server SANs")
	}
	if _, err := LoadDeviceIssuer(filepath.Join(dir, "issuer/authority.pem"), ""); err == nil {
		t.Fatal("accepted unrestricted installation CA")
	}
	if !bytes.Equal(device, read("server/device-issuer.pem")) || bytes.Contains(read("issuer/device-issuer.crt"), []byte("PRIVATE")) {
		t.Fatal("unexpected signing material rotation or disclosure")
	}
	if bytes.Contains(root, []byte("PRIVATE")) {
		t.Fatal("leaked issuer key")
	}
	if err := Provision(dir, "first", false); err != nil || !bytes.Equal(read("node/identity.pem"), identity) {
		t.Fatal("unexpected key change", err)
	}
	if err := Provision(dir, "first", true); err != nil || !bytes.Equal(root, read("node/ca.pem")) || bytes.Equal(identity, read("node/identity.pem")) {
		t.Fatal("renew failed", err)
	}
	if Provision(dir, "replacement", true) == nil {
		t.Fatal("renewal silently rebound a device")
	}
	if err := os.Remove(filepath.Join(dir, "server/device-issuer.pem")); err != nil {
		t.Fatal(err)
	}
	if Provision(dir, "first", false) == nil {
		t.Fatal("recreated missing device issuer")
	}
	cfg, err := Bridge(filepath.Join(dir, "bridge"), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	// Some curl versions reject a self-signed leaf with an empty issuer.
	if cfg.Certificates[0].Leaf.Issuer.String() == "" {
		t.Fatal("bridge certificate requires a named issuer")
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	s.TLS = cfg
	s.StartTLS()
	defer s.Close()
	pin := read("bridge/server.crt")
	roots := x509.NewCertPool()
	if bytes.Contains(pin, []byte("PRIVATE")) || !roots.AppendCertsFromPEM(pin) {
		t.Fatal("invalid public pin")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	defer client.CloseIdleConnections()
	res, err := client.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.TLS.Version != tls.VersionTLS13 || res.StatusCode != 204 {
		t.Fatal("insecure bridge")
	}
}
