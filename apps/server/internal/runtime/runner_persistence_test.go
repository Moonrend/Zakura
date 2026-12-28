package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Count executed UPDATE statements, including attempts that matched zero rows.
// Keep column names only, never the expanded parameters of an enrollment query.
type runnerSQLTrace struct {
	logger.Interface
	mu            sync.Mutex
	updates, rows int64
	fields        map[string]int
}

var runnerAssignment = regexp.MustCompile(`(?:^|,)\s*([a-z_]+)\s*=`)

func (l *runnerSQLTrace) Trace(ctx context.Context, at time.Time, query func() (string, int64), err error) {
	sql, rows := query()
	sql = strings.ToLower(strings.NewReplacer("`", "", `"`, "").Replace(sql))
	set, ok := strings.CutPrefix(sql, "update runtime_nodes set ")
	if !ok {
		return
	}
	set, _, _ = strings.Cut(set, " where ")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.updates++
	l.rows += rows
	for _, match := range runnerAssignment.FindAllStringSubmatch(set, -1) {
		l.fields[match[1]]++
	}
}

func (l *runnerSQLTrace) report(t *testing.T, scenario string, wantFields ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	t.Logf("%s: UPDATE=%d rows=%d fields=%v", scenario, l.updates, l.rows, l.fields)
	want := map[string]int{}
	var count int64
	for _, key := range wantFields {
		want[key]++
		count = 1
	}
	if l.updates != count || l.rows != count || !maps.Equal(want, l.fields) {
		t.Errorf("%s: want %d UPDATE with %v, got %d (%d rows) with %v", scenario, count, want, l.updates, l.rows, l.fields)
	}
	l.updates, l.rows, l.fields = 0, 0, map[string]int{}
}

const presenceToken = "rnr_presence_test"

func seedPresenceNode(t *testing.T, d *appdeps.Dependencies) {
	t.Helper()
	seedTenant(t, d, "tenant")
	sum := sha256.Sum256([]byte(presenceToken))
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('node','tenant','Runner','runner','server','offline',?,'/data',?,?)`), hex.EncodeToString(sum[:]), runtimeTimeString(d.Clock()), runtimeTimeString(d.Clock())); err != nil {
		t.Fatal(err)
	}
}

func connectPresenceRunner(t *testing.T, h *handler, call func(string, map[string]any) (any, error)) (*runnerSession, func()) {
	t.Helper()
	return connectTestRunner(t, h, presenceToken, call)
}

func connectTestRunner(t *testing.T, h *handler, token string, call func(string, map[string]any) (any, error)) (*runnerSession, func()) {
	t.Helper()
	ended := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		h.runnerHubHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	previous, _ := h.hub.get("node")
	startMigrationRunner(t, server.URL, token, call)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := h.hub.get("node"); err == nil && s != previous {
			stop := func() {
				s.close(fmt.Errorf("fixture disconnect"))
				select {
				case <-ended:
				case <-time.After(3 * time.Second):
					t.Fatal("runner did not disconnect")
				}
			}
			t.Cleanup(stop)
			return s, stop
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("runner did not connect")
	return nil, nil
}

func traceRunnerUpdates(d *appdeps.Dependencies) *runnerSQLTrace {
	trace := &runnerSQLTrace{Interface: logger.Discard, fields: map[string]int{}}
	d.Gorm = d.Gorm.Session(&gorm.Session{Logger: trace})
	return trace
}

func TestRunnerPersistenceSQL(t *testing.T)         { exerciseRunnerSQL(t, testDeps(t)) }
func TestPostgresRunnerPersistenceSQL(t *testing.T) { exerciseRunnerSQL(t, runtimePostgresDeps(t)) }

func exerciseRunnerSQL(t *testing.T, d *appdeps.Dependencies) {
	base := time.Now().UTC()
	var elapsed atomic.Int64
	d.Clock = func() time.Time { return base.Add(time.Duration(elapsed.Load())) }
	seedPresenceNode(t, d)
	trace := traceRunnerUpdates(d)
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	var free, probes atomic.Int64
	var receipts, docker atomic.Bool
	info := func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			probes.Add(1)
			return map[string]any{"version": "1.2", "binPath": "/bin/agent", "kind": "server", "storageRoot": "/data", "hostInfo": map[string]any{"hostname": "test", "primaryIp": "127.0.0.1", "disk": map[string]any{"freeBytes": free.Load(), "totalBytes": 2048}}, "capabilities": map[string]bool{"host": true, "workspaceProtocolV2": true, "docker": docker.Load(), "dockerCreateReceipts": receipts.Load()}}, nil
		case "workspace.identity":
			return map[string]any{"version": 1, "incarnation": "fixture-node"}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	}
	s, stop := connectPresenceRunner(t, h, info)
	trace.report(t, "connect", "connection_generation", "status", "last_seen_at", "updated_at", "incarnation", "agent_version", "capabilities_json", "host_info_json")
	beat := func() {
		t.Helper()
		elapsed.Add(int64(20 * time.Second))
		if err := h.refreshRunnerSession(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	for range 30 {
		beat()
	}
	trace.report(t, "idle x30")
	for range 10 {
		free.Add(1)
		beat()
	}
	trace.report(t, "free disk changes x10")
	router := chi.NewRouter()
	router.Get("/nodes", h.listRuntimeNodes)
	router.Get("/nodes/{id}", h.getRuntimeNode)
	router.Get("/nodes/{id}/detail", h.runtimeNodeDetail)
	router.Get("/nodes/{id}/version", h.runtimeNodeVersion)
	actor := httpx.Principal{TenantID: "tenant", Role: "owner"}
	before := probes.Load()
	for range 10 {
		elapsed.Add(int64(4 * time.Second))
		for _, route := range []string{"/nodes", "/nodes/node", "/nodes/node/detail", "/nodes/node/version"} {
			w := serveAs(router, actor, http.MethodGet, route, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
			}
		}
	}
	trace.report(t, fmt.Sprintf("GET x40 (sys.info x%d)", probes.Load()-before))
	if probes.Load() != before {
		t.Fatal("polling triggered runner probes")
	}
	docker.Store(true)
	for range 10 {
		beat()
	}
	trace.report(t, "Docker starts once x10")
	receipts.Store(true)
	for range 10 {
		beat()
	}
	trace.report(t, "stable capability changes once x10", "capabilities_json", "updated_at")
	var host, caps string
	if err := d.DB.QueryRow(`SELECT host_info_json,capabilities_json FROM runtime_nodes WHERE id='node'`).Scan(&host, &caps); err != nil || host != `{"hostname":"test","primaryIp":"127.0.0.1"}` || caps != `{"dockerCreateReceipts":true,"host":true}` {
		t.Fatalf("unexpected durable fields %s %s %v", host, caps, err)
	}
	w := serveAs(router, actor, http.MethodGet, "/nodes/node/detail", nil)
	for _, value := range []string{`"freeBytes":10`, `"docker":true`, `"workspaceProtocolV2":true`, runtimeTimeString(time.UnixMilli(s.lastSeen.Load()))} {
		if !strings.Contains(w.Body.String(), value) {
			t.Fatalf("missing %s in %s", value, w.Body.String())
		}
	}
	stop()
	trace.report(t, "disconnect", "status", "last_seen_at", "updated_at")
	_, stopAgain := connectPresenceRunner(t, h, info)
	trace.report(t, "reconnect", "connection_generation", "last_seen_at", "status", "updated_at")
	stopAgain()
	trace.report(t, "disconnect again", "status", "last_seen_at", "updated_at")
	router.Post("/nodes/{id}/heartbeat", h.runtimeHeartbeat)
	router.Post("/register", h.registerRuntimeNode)
	for _, route := range []string{"/register", "/nodes/node/heartbeat"} {
		for range 10 {
			elapsed.Add(int64(20 * time.Second))
			body := `"agentVersion":"1.2","capabilities":{"host":true},"hostInfo":{"hostname":"test"}`
			if route == "/register" {
				body = `"endpoint":"http://127.0.0.1",` + body
			}
			r := httptest.NewRequest(http.MethodPost, route, strings.NewReader("{"+body+"}"))
			r.Header.Set("Authorization", "Bearer "+presenceToken)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
			}
		}
		if route == "/register" {
			trace.report(t, route+" x10", "endpoint", "updated_at")
		} else {
			trace.report(t, route+" x10")
		}
	}
	var newHost, newCaps string
	if err := d.DB.QueryRow(`SELECT host_info_json,capabilities_json FROM runtime_nodes WHERE id='node'`).Scan(&newHost, &newCaps); err != nil || newHost != host || newCaps != caps {
		t.Fatalf("incomplete reports replaced known fields: %v", err)
	}
}
