package runtime

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// The runtime integration suite uses ephemeral loopback httptest peers.
	os.Setenv("ZAKURA_DEV_HTTP", "1")
	os.Exit(m.Run())
}

func TestModelTransport(t *testing.T) {
	g := Gateway{allowPrivate: true}
	for _, dev := range []string{"", "1"} {
		t.Setenv("ZAKURA_DEV_HTTP", dev)
		for _, raw := range []string{"http://gateway:8000", "http://10.1.2.3", "https://user@provider.example"} {
			if _, err := g.providerURL(raw, "/v1/models"); err == nil {
				t.Fatal("accepted insecure model endpoint")
			}
		}
		if _, err := g.providerURL("http://127.0.0.1:8000", "/v1/models"); (err == nil) != (dev == "1") {
			t.Fatal("unexpected development exception")
		}
		if _, err := g.providerURL("https://provider.example", "/v1/models"); err != nil {
			t.Fatal(err)
		}
	}
}
