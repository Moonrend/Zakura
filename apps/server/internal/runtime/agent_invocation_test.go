// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/go-chi/chi/v5"
)

func TestAgentIgnoresLegacyInvocationError(t *testing.T) {
	checkLegacyAgentError(t, testDeps(t))
}

func TestPostgresAgentIgnoresLegacyInvocationError(t *testing.T) {
	checkLegacyAgentError(t, runtimePostgresDeps(t))
}

func checkLegacyAgentError(t *testing.T, d *appdeps.Dependencies) {
	token := seedProviderAdmin(t, d, "tenant")
	other := seedTenant(t, d, "other")
	store := NewStore(d)
	ctx := context.Background()
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space", EnableComputer: true, WorkspaceStatus: "running"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Bot", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `{"lastError":"old-root","cloud":{"last_error":"old-cloud","model":"m"},"custom":{"lastError":"keep","large":9007199254740993}}`
	if _, err = d.DB.Exec(d.Rebind(`UPDATE agents SET last_error='old-run',config_json=? WHERE id=?`), legacy, a.ID); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	srv := httptest.NewServer(router)
	defer srv.Close()
	client := srv.Client()
	base := srv.URL + "/api/agents/" + a.ID
	check := func(where string, obj map[string]any) {
		t.Helper()
		if v, ok := obj["lastError"]; !ok || v != nil || strings.Contains(string(raw(obj)), "old-") {
			t.Errorf("%s exposed a legacy error or dropped the nullable field: %v", where, obj["lastError"])
		}
	}
	for _, query := range []string{"", "?spaceId=" + space.ID, "?ref=" + a.Slug} {
		code, rows := doArray(t, client, "GET", srv.URL+"/api/agents"+query, token)
		if code != 200 || len(rows) != 1 {
			t.Fatalf("list %s: %d %v", query, code, rows)
		}
		check("list"+query, rows[0].(map[string]any))
	}
	if code, rows := doArray(t, client, "GET", srv.URL+"/api/agents", other); code != 200 || len(rows) != 0 {
		t.Fatalf("cross-tenant list: %d %v", code, rows)
	}
	if code, _ := doJSON(t, client, "GET", base+"/progress", other, nil); code != 404 {
		t.Fatalf("cross-tenant progress: %d", code)
	}
	code, detail := doJSON(t, client, "GET", base, token, nil)
	if code != 200 {
		t.Fatalf("detail: %d %v", code, detail)
	}
	check("detail", detail)
	if code, cfg := doJSON(t, client, "GET", base+"/cloud/config", token, nil); code != 200 || string(raw(cfg["cloud"])) != `{"model":"m"}` {
		t.Errorf("cloud config: %d %v", code, cfg)
	}
	code, roster := doJSON(t, client, "GET", srv.URL+"/api/zakurabot/bots?spaceId="+space.ID, token, nil)
	bots, _ := roster["bots"].([]any)
	if code != 200 || len(bots) != 1 || strings.Contains(string(raw(bots)), "old-") || bots[0].(map[string]any)["status"] != "idle" {
		t.Errorf("bot roster: %d %v", code, bots)
	}
	code, copy := doJSON(t, client, "POST", base+"/duplicate", token, nil)
	if code != 201 {
		t.Fatalf("duplicate: %d", code)
	}
	check("duplicate", copy)
	var last sql.NullString
	var cfg string
	if err = d.DB.QueryRow(d.Rebind(`SELECT last_error,config_json FROM agents WHERE id=?`), copy["id"]).Scan(&last, &cfg); err != nil || last.Valid || cfg != `{"cloud":{"model":"m"},"custom":{"large":9007199254740993,"lastError":"keep"}}` {
		t.Errorf("copied state: %v %s %v", last, cfg, err)
	}
	if err = d.DB.QueryRow(d.Rebind(`SELECT last_error,config_json FROM agents WHERE id=?`), a.ID).Scan(&last, &cfg); err != nil || last.String != "old-run" || cfg != legacy {
		t.Fatalf("source was rewritten by a read or copy: %v %s %v", last, cfg, err)
	}
	key := copy["apiKey"].(map[string]any)["rawKey"].(string)
	if code, _ := doJSON(t, client, "GET", base+"/progress", key, nil); code != 404 {
		t.Fatalf("another Agent's bound key read the original's progress: %d", code)
	}
	// Older clients may echo fields from a previously loaded record on save.
	input := map[string]any{"name": "Echo", "spaceId": space.ID, "lastError": "old-input", "config": map[string]any{"last_error": "old-input"}}
	code, created := doJSON(t, client, "POST", srv.URL+"/api/agents", token, input)
	if code != 201 {
		t.Fatalf("legacy create: %d", code)
	}
	check("create", created)
	createdURL := srv.URL + "/api/agents/" + created["id"].(string)
	code, updated := doJSON(t, client, "PATCH", createdURL, token, map[string]any{"lastError": "old-patch", "config": map[string]any{"lastError": "old-patch"}})
	if code != 200 {
		t.Fatalf("legacy patch: %d", code)
	}
	check("patch", updated)
	code, cloud := doJSON(t, client, "PUT", createdURL+"/cloud/config", token, map[string]any{"lastError": "old-cloud", "model": "valid"})
	if code != 200 || string(raw(cloud["cloud"])) != `{"model":"valid"}` {
		t.Errorf("legacy cloud save: %d %v", code, cloud)
	}
	if err = d.DB.QueryRow(d.Rebind(`SELECT last_error,config_json FROM agents WHERE id=?`), created["id"]).Scan(&last, &cfg); err != nil || last.Valid || cfg != `{"cloud":{"model":"valid"}}` {
		t.Errorf("legacy save wrote invocation state: %v %s %v", last, cfg, err)
	}
	// Neither a component nor a retired instance can dictate workspace readiness.
	if _, err = d.DB.Exec(d.Rebind(`INSERT INTO managed_containers(id,tenant_id,space_id,name,image,purpose,status,created_at,updated_at,workspace_instance_id) VALUES
		('mcp','tenant',?,'tool','image','component','running','now','now',NULL),
		('old','tenant',?,'previous','image','workspace','running','now','now','retired')`), space.ID, space.ID); err != nil {
		t.Fatal(err)
	}
	if code, detail := doJSON(t, client, "GET", base, token, nil); code != 200 || detail["workspaceContainer"] != nil {
		t.Errorf("returned an unrelated container: %d %v", code, detail["workspaceContainer"])
	}
	for status, phase := range map[string]string{"running": "ready", "starting": "starting", "stopped": "idle", "error": "error"} {
		if _, err = d.DB.Exec(d.Rebind(`UPDATE spaces SET workspace_status=?,last_error='private workspace diagnostic' WHERE id=?`), status, space.ID); err != nil {
			t.Fatal(err)
		}
		code, state := doJSON(t, client, "GET", base+"/progress", token, nil)
		if code != 200 {
			t.Fatalf("progress: %d %v", code, state)
		}
		check("progress agent", state["agent"].(map[string]any))
		progress := state["progress"].(map[string]any)
		if progress["phase"] != phase || progress["done"] != (phase == "ready") || (progress["error"] != nil) != (phase == "error") || strings.Contains(string(raw(state)), "old-") || strings.Contains(string(raw(state)), "private workspace diagnostic") {
			t.Errorf("%s progress: %v", status, state)
		}
	}
}

func TestAgentFailureIsRunScoped(t *testing.T) {
	t.Run("agent", func(t *testing.T) { checkRunScopedFailure(t, false) })
	t.Run("bot", func(t *testing.T) { checkRunScopedFailure(t, true) })
}

func checkRunScopedFailure(t *testing.T, bot bool) {
	var fail atomic.Bool
	fail.Store(true)
	model := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if fail.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"private provider diagnostic"}}`)
			return
		}
		_, _ = io.WriteString(w, textCompletion("success"))
	}
	ctx := context.Background()
	var service *Service
	var session Session
	if bot {
		h, actor, main := botWorkHarness(t, model)
		service, ctx, session = h.service, actor, main
	} else {
		service, _, session = loopHarness(t, model)
	}
	s := service.store
	if _, err := s.deps.DB.Exec(`UPDATE agents SET last_error='old-run' WHERE id=?`, session.AgentID); err != nil {
		t.Fatal(err)
	}
	// Count committed SQL writes, including any transient set-then-clear pair.
	if _, err := s.deps.DB.Exec(`CREATE TABLE agent_writes(id TEXT);
		CREATE TRIGGER audit_agent_writes AFTER UPDATE ON agents BEGIN INSERT INTO agent_writes VALUES(NEW.id); END;`); err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSession(ctx, "tenant", "", session.AgentID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	parallel, err := s.StartRun(ctx, "tenant", session.AgentID, other.ID, "independent", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, retry := range []bool{false, true} {
		run, _, err := service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: session.AgentID, Session: session.ID, Content: "question", Retry: retry})
		if err != nil {
			t.Fatal(err)
		}
		if live := service.lookupRun(run.ID); live != nil {
			select {
			case <-live.done:
			case <-time.After(5 * time.Second):
				t.Fatal("turn did not settle")
			}
		}
		got, err := s.GetRun(ctx, "tenant", session.AgentID, session.ID, run.ID)
		if err != nil || !retry && (got.Status != "failed" || got.Error == nil) || retry && (got.Status != "completed" || got.Error != nil) {
			t.Fatalf("retry=%v run=%+v err=%v", retry, got, err)
		}
		current, err := s.GetRun(ctx, "tenant", session.AgentID, other.ID, parallel.ID)
		if err != nil || current.Status != "running" || current.Error != nil {
			t.Fatalf("other session changed: %+v %v", current, err)
		}
		fail.Store(false)
	}
	if err := s.FinishRun(ctx, "tenant", session.AgentID, other.ID, parallel.ID, "completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(s.deps)
	for _, sid := range []string{session.ID, other.ID} {
		events, err := reopened.ListEvents(ctx, "tenant", session.AgentID, sid, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var failures, messages, replies int
		for _, event := range events {
			switch event.Type {
			case "run_error":
				failures++
			case "user_message":
				messages++
			case "bot_message":
				replies++
			}
		}
		if messages != 1 || (sid == session.ID && failures != 1) || (sid == other.ID && failures != 0) {
			t.Fatalf("session %s has %d messages and %d failure events", sid, messages, failures)
		}
		if bot && sid == session.ID && replies != 1 {
			t.Fatalf("got %d delivered replies after successful retry", replies)
		}
	}
	var writes int
	if err := s.deps.DB.QueryRow(`SELECT COUNT(*) FROM agent_writes`).Scan(&writes); err != nil || writes != 0 {
		t.Errorf("turns wrote agents %d times: %v", writes, err)
	}
}
