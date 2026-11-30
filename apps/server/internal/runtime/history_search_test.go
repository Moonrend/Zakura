// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
)

func TestScopedHistorySearch(t *testing.T) { checkHistorySearch(t, testDeps(t), false) }
func TestPostgresScopedHistorySearch(t *testing.T) {
	checkHistorySearch(t, runtimePostgresDeps(t), true)
}

func checkHistorySearch(t *testing.T, d *appdeps.Dependencies, fuzzy bool) {
	t.Helper()
	ctx := context.Background()
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	create := func(name string) (Agent, Session) {
		t.Helper()
		space, err := store.CreateSpace(ctx, "tenant", Space{Name: name, WorkspaceKind: "local"})
		if err != nil {
			t.Fatal(err)
		}
		agent, err := store.CreateAgent(ctx, "tenant", Agent{Name: name, SpaceID: space.ID})
		if err != nil {
			t.Fatal(err)
		}
		session, err := store.CreateSession(ctx, "tenant", "", agent.ID, Session{Title: "Notes"})
		if err != nil {
			t.Fatal(err)
		}
		return agent, session
	}
	owner, session := create("Owner")
	foreign, private := create("Elsewhere")
	appendEvent := func(agent Agent, session Session, typ string, payload map[string]any) {
		t.Helper()
		if _, err := store.AppendEvent(ctx, "tenant", agent.ID, session.ID, typ, nil, payload); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent(owner, session, "user_message", map[string]any{"content": "部署 authentication service", "messageId": "invisiblemetadata"})
	appendEvent(owner, session, "tool_call_args", map[string]any{"arguments": `{"path":"src/auth.go"}`})
	appendEvent(owner, session, "tool_call_result", map[string]any{"resultText": "permission denied", "isError": true})
	appendEvent(foreign, private, "run_error", map[string]any{"message": "permission denied"})
	for _, tc := range []struct {
		q, kind, typ string
		seq          int64
	}{{"部署", "message", "user_message", 1}, {"src/auth.go", "tool", "tool_call_args", 2}, {"", "error", "tool_call_result", 3}} {
		got, err := store.searchHistory(ctx, "tenant", owner.ID, tc.q, tc.kind, "", 20)
		if err != nil || len(got) != 1 || got[0].ID != session.ID || got[0].MatchSeq != tc.seq || got[0].MatchType != tc.typ || !strings.Contains(got[0].Snippet, tc.q) {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
	}
	for _, query := range []string{"invisiblemetadata", "%_"} {
		got, err := store.SearchSessions(ctx, "tenant", owner.ID, query, 5)
		if err != nil || len(got) != 0 {
			t.Fatalf("unexpected hit %q: %+v %v", query, got, err)
		}
	}
	got, err := store.searchHistory(ctx, "tenant", owner.ID, "", "error", private.ID, 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("foreign session: %+v %v", got, err)
	}
	if fuzzy {
		got, err = store.searchHistory(ctx, "tenant", owner.ID, "authenticaton", "message", session.ID, 5)
		if err != nil || len(got) != 1 || got[0].MatchSeq != 1 {
			t.Fatalf("typo: %+v %v", got, err)
		}
	}
}
