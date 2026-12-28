package rediscache

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestCacheRoundtrip(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "")
	s := httptest.NewTLSServer(nil)
	cert := s.TLS.Certificates[0]
	s.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_REDIS_CA_FILE", ca)
	mr, err := miniredis.RunTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	endpoint := "rediss://" + mr.Addr()
	if Open(t.Context(), endpoint+"?skip_verify=true").Enabled() {
		t.Fatal("accepted disabled server verification")
	}
	c := Open(context.Background(), endpoint)
	if !c.Enabled() {
		t.Fatal("expected enabled cache")
	}
	ctx := context.Background()
	c.Set(ctx, "zakura:roundtrip", []byte("value"), time.Minute)
	if got, ok := c.Get(ctx, "zakura:roundtrip"); !ok || string(got) != "value" {
		t.Fatalf("get = %q ok=%v", got, ok)
	}
	c.Del(ctx, "zakura:roundtrip")
	if got, ok := c.Get(ctx, "zakura:roundtrip"); ok {
		t.Fatalf("expected miss after del, got %q", got)
	}
}

func TestCacheBadURLDisabled(t *testing.T) {
	c := Open(context.Background(), "not-a-redis-url")
	if c.Enabled() {
		t.Fatal("expected disabled cache for bad url")
	}
	ctx := context.Background()
	if _, ok := c.Get(ctx, "zakura:x"); ok {
		t.Fatal("disabled get should miss")
	}
	c.Set(ctx, "zakura:x", []byte("v"), time.Second)
	c.Del(ctx, "zakura:x")
}

func TestCachePlaintextOnlyForLoopbackDevelopment(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	t.Setenv("ZAKURA_DEV_HTTP", "")
	if Open(t.Context(), "redis://"+mr.Addr()).Enabled() {
		t.Fatal("connected to an existing plaintext setting")
	}
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	if !Open(t.Context(), "redis://"+mr.Addr()).Enabled() {
		t.Fatal("expected loopback development cache")
	}
}

func TestCacheUnreachableDisabled(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	addr := mr.Addr()
	mr.Close()
	c := Open(context.Background(), "redis://"+addr)
	if c.Enabled() {
		t.Fatal("expected disabled cache for unreachable url")
	}
	if _, ok := c.Get(context.Background(), "zakura:x"); ok {
		t.Fatal("unreachable get should miss")
	}
}
