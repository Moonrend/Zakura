package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunnerLegacyAndRemoteNeverExecuteInsideServer(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sentinel"), []byte("local-content"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, kind, version string
		token             any
	}{{"legacy", "local", "embedded", nil}, {"remote", "computer", "embedded", nil}, {"untrusted", "local", "dev", nil}, {"token-local", "local", "embedded", "hash"}} {
		if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,agent_version,token_hash,created_at,updated_at) VALUES(?,'tenant',?,?,?,'online',?,?,?,'before','before')`, row.id, row.id, row.id, row.kind, root, row.version, row.token).Error; err != nil {
			t.Fatal(err)
		}
	}
	hub := newRunnerHub(d)
	for _, id := range []string{"legacy", "remote", "untrusted", "token-local"} {
		if _, err := hub.get(id); err == nil {
			t.Fatalf("offline node %s executed inside server", id)
		}
	}
}

func TestRunnerReconnectOwnershipAndDisconnectCheckpoint(t *testing.T) {
	d := testDeps(t)
	seedPresenceNode(t, d)
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	call := func(string, map[string]any) (any, error) { return codemodeInfo(), nil }
	old, stopOld := connectPresenceRunner(t, h, call)
	current, stop := connectPresenceRunner(t, h, call)
	stopOld()
	if err := h.refreshRunnerSession(t.Context(), old); !errors.Is(err, errInstallationRevoked) {
		t.Fatalf("replaced socket: %v", err)
	}
	var status, seen string
	if err := d.DB.QueryRow(`SELECT status,last_seen_at FROM runtime_nodes WHERE id='node'`).Scan(&status, &seen); err != nil || status != "online" {
		t.Fatalf("old disconnect overwrote replacement: %s %v", status, err)
	}
	current.lastSeen.Store(time.Now().Add(-61 * time.Second).UnixMilli())
	if _, err := h.hub.get("node"); err == nil {
		t.Fatal("stale socket still dispatchable")
	}
	current.lastSeen.Store(time.Now().UnixMilli())
	stop()
	if err := d.DB.QueryRow(`SELECT status,last_seen_at FROM runtime_nodes WHERE id='node'`).Scan(&status, &seen); err != nil || status != "offline" || seen != runtimeTimeString(time.UnixMilli(current.lastSeen.Load())) {
		t.Fatalf("disconnect checkpoint: %s %s %v", status, seen, err)
	}
}
