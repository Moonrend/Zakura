package dial

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
)

func TestHubServerCertificateExpiry(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{NotBefore: now.Add(-time.Minute), NotAfter: now.Add(3 * time.Second), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_AGENT_CA_FILE", ca)
	t.Setenv("ZAKURA_AGENT_CERT_FILE", "")
	t.Setenv("ZAKURA_AGENT_KEY_FILE", "")
	opened := make(chan bool, 1)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		var hello rpc.Msg
		if err := c.ReadJSON(&hello); err != nil {
			t.Error(err)
			return
		}
		opened <- hello.Type == "hello" && r.TLS.Version == tls.VersionTLS13
		_, _, _ = c.ReadMessage()
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s.StartTLS()
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	cfg := Config{ServerURL: s.URL, Token: "fixture", Kind: "server", Handler: rpc.New("server", t.TempDir())}
	if err := connectOnce(ctx, cfg); err == nil || ctx.Err() != nil || time.Now().Before(cert.NotAfter) {
		t.Fatalf("expected disconnect at certificate expiry, got %v, context %v", err, ctx.Err())
	}
	select {
	case ok := <-opened:
		if !ok {
			t.Fatal("expected TLS 1.3 hello")
		}
	default:
		t.Fatal("missing successful upgrade before expiry")
	}
	var invalid x509.CertificateInvalidError
	if err := connectOnce(ctx, cfg); !errors.As(err, &invalid) || invalid.Reason != x509.Expired {
		t.Fatalf("expected expired server certificate on reconnect, got %v", err)
	}
}
