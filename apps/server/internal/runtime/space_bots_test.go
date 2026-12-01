package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestSpaceBotDirectoryAndGroupBoundaries(t *testing.T) {
	d := testDeps(t)
	seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	h := &handler{deps: d, store: store, service: NewService(store)}
	actor := httpx.Principal{TenantID: "tenant", UserID: "provider-admin-tenant", Role: "owner"}
	ctx := httpx.WithPrincipal(context.Background(), actor)
	createSpace := func(name string) Space {
		s, err := store.CreateSpace(ctx, "tenant", Space{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	createAgent := func(space Space, name string) Agent {
		a, err := store.CreateAgent(ctx, "tenant", Agent{Name: name, SpaceID: space.ID})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	space := createSpace("First")
	a := createAgent(space, "Coordinator")
	b := createAgent(space, "Designer")
	other := createAgent(createSpace("Second"), "Private")
	session, err := store.CreateSession(ctx, "tenant", actor.UserID, a.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(action map[string]any) (json.RawMessage, error) {
		raw, _ := json.Marshal(action)
		return h.runSpaceBots(ctx, "tenant", a.ID, session.ID, raw)
	}
	listing, err := call(map[string]any{"action": "list"})
	var bots []struct{ ID string }
	if err != nil || json.Unmarshal(listing, &bots) != nil || len(bots) != 2 {
		t.Fatalf("unexpected directory: %s %v", listing, err)
	}
	for _, row := range bots {
		if row.ID == other.ID {
			t.Fatal("another Space was listed")
		}
	}
	for _, action := range []map[string]any{{"action": "group", "name": "Invalid", "members": []string{b.ID, other.ID}}, {"action": "send", "target": other.ID, "message": "hello"}, {"action": "rename", "target": other.ID, "name": "Other"}} {
		if _, err := call(action); err == nil {
			t.Fatalf("cross-space operation allowed: %v", action)
		}
	}
	result, err := call(map[string]any{"action": "group", "name": "Design team", "members": []string{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var group struct{ ID string }
	if err := json.Unmarshal(result, &group); err != nil {
		t.Fatal(err)
	}
	agent, err := store.GetAgent(ctx, "tenant", group.ID)
	if err != nil || agent.SpaceID != space.ID {
		t.Fatal("group not in requested Space", err)
	}
	_, bindings, err := h.zakuraSpaceRoster(ctx, actor, space.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, err := h.zakuraBotSession(ctx, actor, group.ID, bindings[group.ID])
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.zakuraBotSession(ctx, actor, group.ID, bindings[group.ID])
	if err != nil || first != second {
		t.Fatal("devices received different threads", err)
	}
}
