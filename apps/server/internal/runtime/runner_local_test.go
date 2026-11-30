package runtime

import (
	"context"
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

func TestRunnerReconnectOwnershipAndDurableHeartbeat(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,created_at,updated_at) VALUES('remote','tenant','remote','remote','computer','online','/tmp','before','before')`).Error; err != nil {
		t.Fatal(err)
	}
	hub := newRunnerHub(d)
	makeSession := func() *runnerSession {
		return &runnerSession{hub: hub, nodeID: "remote", done: make(chan struct{}), pending: map[string]chan runnerReply{}}
	}
	old, current := makeSession(), makeSession()
	hub.install(old)
	hub.install(current)
	defer current.close(errors.New("test done"))
	hub.remove(old)
	var status, seen string
	if err := d.Gorm.Raw(`SELECT status FROM runtime_nodes WHERE id='remote'`).Row().Scan(&status); err != nil || status != "online" {
		t.Fatalf("old connection overwrote new: %s %v", status, err)
	}
	now := time.Now().UnixMilli()
	current.lastSeen.Store(now)
	if err := hub.persistHeartbeat(current); err != nil {
		t.Fatal(err)
	}
	if err := d.Gorm.Raw(`SELECT last_seen_at FROM runtime_nodes WHERE id='remote'`).Row().Scan(&seen); err != nil || seen != runtimeTimeString(time.UnixMilli(now).UTC()) {
		t.Fatalf("heartbeat not durable: %s %v", seen, err)
	}
	if err := hub.persistHeartbeat(old); err == nil {
		t.Fatal("replaced connection wrote heartbeat")
	}
	hub.remove(current)
	if err := d.Gorm.Raw(`SELECT status FROM runtime_nodes WHERE id='remote'`).Row().Scan(&status); err != nil || status != "offline" {
		t.Fatalf("current disconnect not offline: %s %v", status, err)
	}
}
