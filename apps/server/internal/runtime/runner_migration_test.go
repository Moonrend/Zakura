package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
)

// Drive the real Agent enrollment client against the TLS listener and database.
// Only the pre-upgrade URL is a fixture. The original credential is issued by
// this installation and must survive migration without changing any field.
func TestManagedMigrationOverMTLS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	h := installationHandler(t)
	h.deps.DevHTTP = false
	t.Setenv("ZAKURA_DEV_HTTP", "")
	setupInstallation(t, h)
	boot := t.TempDir()
	installation, err := bootstrap.Initialize(ctx, boot)
	if err != nil {
		t.Fatal(err)
	}
	h.nodeInstallation = &installation
	p := newInstallationPKI(t, installation.ID)
	key := filepath.Join(p.dir, "node", "identity.pem")
	t.Setenv("ZAKURA_AGENT_CA_FILE", p.trust)
	t.Setenv("ZAKURA_AGENT_CERT_FILE", key)
	t.Setenv("ZAKURA_AGENT_KEY_FILE", key)
	endpoint := httpx.TransportBoundary()(http.HandlerFunc(h.enrollComposeNode))
	server := testTLSServer(t, endpoint, p.hub)
	const incarnation = "original-device"
	first, err := bootstrap.Wait(ctx, server.URL, boot, t.TempDir(), incarnation)
	if err != nil {
		t.Fatal(err)
	}
	const previous = "http://server:8787"
	t.Setenv("ZAKURA_AGENT_MIGRATE_FROM", previous)
	record := func() string {
		dir := t.TempDir()
		b, err := json.Marshal(map[string]any{"serverUrl": previous, "credential": first})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "node-credential.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	state := record()
	if _, err := bootstrap.Wait(ctx, server.URL, boot, state, "another-device"); err == nil {
		t.Fatal("accepted another device")
	}
	_, manual := p.client(t, first.NodeID, time.Now().Add(time.Hour))
	t.Setenv("ZAKURA_AGENT_CERT_FILE", manual)
	t.Setenv("ZAKURA_AGENT_KEY_FILE", manual)
	if _, err := bootstrap.Wait(ctx, server.URL, boot, state, incarnation); err == nil {
		t.Fatal("manual certificate authorized a managed enrollment")
	}
	t.Setenv("ZAKURA_AGENT_CERT_FILE", key)
	t.Setenv("ZAKURA_AGENT_KEY_FILE", key)
	if err := localpki.Provision(p.dir, installation.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, err := bootstrap.Wait(ctx, server.URL, boot, state, incarnation); err != nil || got != first {
		t.Fatalf("re-enrollment after leaf renewal: %v", err)
	}
	if _, err := h.deps.DB.Exec(`UPDATE node_installations SET revoked=TRUE`); err != nil {
		t.Fatal(err)
	}
	if _, err := bootstrap.Wait(ctx, server.URL, boot, record(), incarnation); err == nil {
		t.Fatal("migration bypassed installation revocation")
	}
}
