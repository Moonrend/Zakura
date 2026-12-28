package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/go-chi/chi/v5"
)

func TestRunnerCrossHubReplacement(t *testing.T)         { checkCrossHub(t, testDeps(t)) }
func TestPostgresRunnerCrossHubReplacement(t *testing.T) { checkCrossHub(t, runtimePostgresDeps(t)) }

func checkCrossHub(t *testing.T, d *appdeps.Dependencies) {
	// Identical clocks and credentials must still result in distinct generations.
	now := d.Clock()
	d.Clock = func() time.Time { return now }
	seedPresenceNode(t, d)
	second := *d
	a := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	b := &handler{deps: &second, store: NewStore(&second), hub: newRunnerHub(&second)}
	blocked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	var delay atomic.Bool
	old, stopOld := connectPresenceRunner(t, a, func(method string, _ map[string]any) (any, error) {
		info := codemodeInfo()
		if delay.Load() {
			close(blocked)
			<-release
			info["version"] = "obsolete"
		}
		return info, nil
	})
	defer resume()
	delay.Store(true)
	finished := make(chan error, 1)
	go func() { finished <- a.refreshRunnerSession(t.Context(), old) }()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("old probe never started")
	}
	current, stop := connectPresenceRunner(t, b, func(string, map[string]any) (any, error) {
		info := codemodeInfo()
		info["version"] = "replacement"
		return info, nil
	})
	resume()
	if err := <-finished; !errors.Is(err, errInstallationRevoked) {
		t.Fatalf("late refresh: %v", err)
	}
	if err := a.refreshRunnerSession(t.Context(), old); !errors.Is(err, errInstallationRevoked) {
		t.Fatalf("stale generation: %v", err)
	}
	read := func() runnerRecord {
		t.Helper()
		row, err := a.runnerRecord(t.Context(), "node", old.tokenHash)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	row := read()
	if row.Generation != current.generation || row.Generation == old.generation || a.projectRuntimeNode(row)["executable"] != false || b.projectRuntimeNode(row)["executable"] != true {
		t.Fatal("presence did not follow generation")
	}
	for _, view := range []struct {
		deps *appdeps.Dependencies
		want string
	}{{d, "offline"}, {&second, "online"}} {
		var status, seen string
		if err := view.deps.RunnerRows(t.Context()).Select("status,last_seen_at").Where("id=?", "node").Row().Scan(&status, &seen); err != nil || status != view.want || status == "online" && seen != runtimeTimeString(time.UnixMilli(current.lastSeen.Load())) {
			t.Fatalf("projected status=%s seen=%s want=%s err=%v", status, seen, view.want, err)
		}
	}
	delay.Store(false)
	if err := old.call(t.Context(), "host.fs.list", map[string]any{}, nil); !errors.Is(err, errInstallationRevoked) {
		t.Fatalf("stale replica dispatched to a replaced socket: %v", err)
	}
	stopOld()
	after := read()
	if after.Status != "online" || *after.AgentVersion != "replacement" || *after.LastSeenAt != *row.LastSeenAt {
		t.Fatal("stale disconnect or refresh overwrote replacement")
	}
	// A process with no execution channel must not dispatch from a stale SQL flag.
	restarted := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	if got := restarted.projectRuntimeNode(after); got["status"] != "offline" || got["executable"] != false {
		t.Fatal(got)
	}
	if _, err := d.DB.Exec(`UPDATE runtime_nodes SET status='draining' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if err := b.refreshRunnerSession(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if got := b.projectRuntimeNode(read()); got["status"] != "draining" || got["executable"] != true {
		t.Fatal(got)
	}
	stop()
	if got := b.projectRuntimeNode(read()); got["status"] != "draining" || got["executable"] != false {
		t.Fatal(got)
	}
}

func TestRunnerHandshakeComparesMetadataAtClaim(t *testing.T) {
	d := testDeps(t)
	seedPresenceNode(t, d)
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	if _, err := d.DB.Exec(`UPDATE runtime_nodes SET agent_version='test'`); err != nil {
		t.Fatal(err)
	}
	s, _ := connectPresenceRunner(t, h, func(string, map[string]any) (any, error) {
		// An HTTP report or the previous owner can change the durable fields
		// while this candidate is waiting for a remote probe.
		_, err := d.DB.Exec(`UPDATE runtime_nodes SET endpoint='http://old',agent_version='obsolete'`)
		return codemodeInfo(), err
	})
	row, err := h.runnerRecord(t.Context(), "node", s.tokenHash)
	if err != nil || row.Endpoint != nil || row.AgentVersion == nil || *row.AgentVersion != "test" {
		t.Fatalf("admitted an out-of-date report: %v", err)
	}
}

func TestRunnerHeartbeatRejectsRevocationAndIdentityDrift(t *testing.T) {
	for _, change := range []string{"revoked", "token", "storage", "identity", "installation", "removed"} {
		t.Run(change, func(t *testing.T) {
			d := testDeps(t)
			seedPresenceNode(t, d)
			if _, err := d.DB.Exec(`UPDATE runtime_nodes SET incarnation='storage-v1'; INSERT INTO node_installations(id,tenant_id,node_id,node_incarnation,bootstrap_hash,credential_nonce,created_at) VALUES('installation','tenant','node','storage-v1','fixture','fixture','before')`); err != nil {
				t.Fatal(err)
			}
			h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d),
				nodeInstallation: &bootstrap.Installation{ID: "installation"},
			}
			var wrongIdentity atomic.Bool
			var calls atomic.Int64
			s, _ := connectPresenceRunner(t, h, func(method string, _ map[string]any) (any, error) {
				calls.Add(1)
				switch method {
				case "sys.info":
					return map[string]any{"kind": "server", "storageRoot": "/data", "capabilities": map[string]bool{"workspaceProtocolV2": false}}, nil
				case "workspace.identity":
					value := "storage-v1"
					if wrongIdentity.Load() {
						value = "storage-v2"
					}
					return map[string]any{"version": 1, "incarnation": value}, nil
				}
				return nil, fmt.Errorf("unexpected method %s", method)
			})
			if err := h.refreshRunnerSession(t.Context(), s); err != nil {
				t.Fatal(err)
			}
			before := calls.Load()
			if change == "identity" {
				wrongIdentity.Store(true)
			} else {
				q := map[string]string{"revoked": `UPDATE node_installations SET revoked=TRUE`, "token": `UPDATE runtime_nodes SET token_hash='rotated'`, "storage": `UPDATE runtime_nodes SET incarnation='storage-v2'`, "installation": `UPDATE node_installations SET node_incarnation='storage-v2'`, "removed": `DELETE FROM runtime_nodes`}[change]
				if _, err := d.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.refreshRunnerSession(t.Context(), s); !errors.Is(err, errInstallationRevoked) {
				t.Fatalf("refresh after %s: %v", change, err)
			}
			if change != "identity" && before != calls.Load() {
				t.Fatal("probed a revoked connection")
			}
		})
	}
}

func TestRunnerFailedProbeAndLegacyReportsDoNotOverwriteSession(t *testing.T) {
	d := testDeps(t)
	seedPresenceNode(t, d)
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	var fail atomic.Bool
	s, _ := connectPresenceRunner(t, h, func(string, map[string]any) (any, error) {
		if fail.Load() {
			return nil, errors.New("probe failed")
		}
		return codemodeInfo(), nil
	})
	before, err := h.runnerRecord(t.Context(), "node", s.tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	for range 3 {
		if err := h.refreshRunnerSession(t.Context(), s); err == nil || errors.Is(err, errInstallationRevoked) {
			t.Fatalf("probe error: %v", err)
		}
	}
	r := chi.NewRouter()
	r.Post("/nodes/{id}/heartbeat", h.runtimeHeartbeat)
	req := httptest.NewRequest("POST", "/nodes/node/heartbeat", strings.NewReader(`{"agentVersion":"old","hostInfo":{"hostname":"old"}}`))
	req.Header.Set("Authorization", "Bearer "+presenceToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"agentVersion":"test"`) {
		t.Fatalf("heartbeat: %s", w.Body.String())
	}
	after, err := h.runnerRecord(t.Context(), "node", s.tokenHash)
	if err != nil || before.UpdatedAt != after.UpdatedAt || *before.LastSeenAt != *after.LastSeenAt || after.metadata() != before.metadata() || !s.online() {
		t.Fatalf("state changed on failure: %v", err)
	}
}

func TestRunnerStableReportChangesOneColumnAtATime(t *testing.T) {
	d := testDeps(t)
	seedPresenceNode(t, d)
	var version, host, storage atomic.Int32
	call := func(string, map[string]any) (any, error) {
		return map[string]any{
			"version": fmt.Sprint(version.Load()), "storageRoot": fmt.Sprintf("/data-%d", storage.Load()),
			"hostInfo": map[string]any{"hostname": fmt.Sprintf("runner-%d", host.Load()), "busy": true},
		}, nil
	}
	trace := traceRunnerUpdates(d)
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	s, _ := connectPresenceRunner(t, h, call)
	trace.report(t, "initial", "connection_generation", "last_seen_at", "status", "updated_at", "host_info_json", "agent_version", "storage_root")
	for column, field := range map[string]*atomic.Int32{"agent_version": &version, "host_info_json": &host, "storage_root": &storage} {
		field.Add(1)
		for range 3 {
			if err := h.refreshRunnerSession(t.Context(), s); err != nil {
				t.Fatal(err)
			}
		}
		trace.report(t, column+" changed once", column, "updated_at")
	}
}

func TestRunnerProjectionIgnoresLegacyProbeFieldsAndJSONOrder(t *testing.T) {
	var row runnerRecord
	row.HostInfoJSON = `{"disk":{"freeBytes":900},"hostname":"host","arch":"arm64","uptime":33}`
	row.CapabilitiesJSON = `{"docker":true,"pty":true,"host":true,"busy":false}`
	info := runnerInfo{HostInfo: json.RawMessage(`{ "arch":"arm64", "hostname":"host", "disk":{"freeBytes":100} }`), Capabilities: json.RawMessage(`{"host":true,"busy":true,"pty":true,"docker":false}`)}
	if updates := info.changes(row.metadata()); len(updates) != 0 {
		t.Fatal(updates)
	}
	partial := runnerInfo{HostInfo: json.RawMessage(`{"disk":{"freeBytes":1}}`), Capabilities: json.RawMessage(`{"docker":false}`)}
	if updates := partial.changes(row.metadata()); len(updates) != 0 || partial.stable != row.metadata() {
		t.Fatal("probe-only report cleared stable fields", updates)
	}
	info.HostInfo = json.RawMessage(`{"arch":"arm64","hostname":"other","disk":{"freeBytes":8}}`)
	if updates := info.changes(row.metadata()); len(updates) != 1 || updates["host_info_json"] != `{"arch":"arm64","hostname":"other"}` {
		t.Fatal(updates)
	}
}
