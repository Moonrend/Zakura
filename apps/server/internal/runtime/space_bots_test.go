package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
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
	created, err := call(map[string]any{"action": "create", "name": "Editor", "instructions": "Review drafts for clarity."})
	var editor struct{ ID string }
	if err != nil || json.Unmarshal(created, &editor) != nil {
		t.Fatalf("create editor: %s %v", created, err)
	}
	saved, err := store.GetAgent(ctx, "tenant", editor.ID)
	if err != nil || parseCloudConfig(saved.Config).SystemPrompt != "Review drafts for clarity." {
		t.Fatal("missing bot assignment", err)
	}
	result, err := call(map[string]any{"action": "group", "name": "Design team", "members": []string{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var group struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(result, &group); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetAgent(ctx, "tenant", group.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("group chat must not create a special moderator Agent, got err=%v", err)
	}
	botGroup, err := store.GetBotGroup(ctx, "tenant", group.ID)
	if err != nil || botGroup.SpaceID != space.ID || group.Kind != "group" || len(botGroup.Members) != 2 {
		t.Fatalf("group not properly created in requested Space: %+v err=%v", botGroup, err)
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
	peer, err := store.peerInbox(ctx, "tenant", a, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.peerInbox(ctx, "tenant", a, b.ID)
	if err != nil || peer != again {
		t.Fatal("peer conversation did not persist", err)
	}
	human, err := h.zakuraBotSession(ctx, actor, b.ID, bindings[b.ID])
	if err != nil || human == peer {
		t.Fatal("peer and human threads collided", err)
	}
	_, err = store.StartRunWith(ctx, "tenant", b.ID, peer, runStartSpec{MessageID: "peer-test", Content: "private handoff"})
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.ListEvents(ctx, "tenant", b.ID, peer, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Type == "user_message" {
			t.Fatal("peer recorded as a user")
		}
		if e.Type == "agent_message" {
			var payload map[string]any
			if json.Unmarshal(e.Payload, &payload) != nil || payload["senderAgentId"] != a.ID || payload["userId"] != nil {
				t.Fatal("wrong peer identity")
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing private delivery")
	}
	var leaked int64
	if err = d.Gorm.Table("zakurabot_messages").Where("agent_id=?", b.ID).Count(&leaked).Error; err != nil || leaked != 0 {
		t.Fatal("peer message reached a device", err)
	}
}

func TestSessionEventsPaginationAndSpaceIsolationHTTP(t *testing.T) {
	d := testDeps(t)
	seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	owner := httpx.Principal{TenantID: "tenant", UserID: "provider-admin-tenant", Role: "owner"}

	spaceA, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space A"})
	if err != nil {
		t.Fatal(err)
	}
	spaceB, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space B"})
	if err != nil {
		t.Fatal(err)
	}
	botA1, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Alpha", SpaceID: spaceA.ID})
	if err != nil {
		t.Fatal(err)
	}
	botA2, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Beta", SpaceID: spaceA.ID})
	if err != nil {
		t.Fatal(err)
	}
	botB1, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Gamma", SpaceID: spaceB.ID})
	if err != nil {
		t.Fatal(err)
	}

	h := &handler{deps: d, store: store, service: NewService(store)}
	router := chi.NewRouter()
	router.Post("/api/agents", h.createAgent)
	router.Get("/api/agents/{id}", h.getAgent)
	router.Patch("/api/agents/{id}", h.patchAgent)
	router.Post("/api/zakurabot/groups", h.createBotGroup)
	router.Get("/api/zakurabot/bots", h.zakuraBotBots)
	router.Get("/api/agents/{id}/cloud/sessions/{sid}", h.getSession)
	serveJSON := func(method, path string, payload any) (int, map[string]any) {
		var reqBody *bytes.Reader
		if payload != nil {
			raw, _ := json.Marshal(payload)
			reqBody = bytes.NewReader(raw)
		} else {
			reqBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, reqBody)
		req = req.WithContext(httpx.WithPrincipal(req.Context(), owner))
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Cross-space group creation or missing spaceId must be rejected.
	code, _ := serveJSON(http.MethodPost, "/api/zakurabot/groups", map[string]any{
		"spaceId": "",
		"name":    "NoSpaceGroup",
		"members": []string{botA1.ID, botB1.ID},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty spaceId group, got %d", code)
	}
	code, _ = serveJSON(http.MethodPost, "/api/zakurabot/groups", map[string]any{
		"spaceId": spaceA.ID,
		"name":    "CrossSpaceGroup",
		"members": []string{botA1.ID, botB1.ID},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-space group, got %d", code)
	}
	code, _ = serveJSON(http.MethodPost, "/api/zakurabot/groups", map[string]any{
		"spaceId": spaceA.ID,
		"name":    "SameSpaceGroup",
		"members": []string{botA1.ID, botA2.ID},
	})
	if code != http.StatusCreated {
		t.Fatalf("expected 201 for same-space group, got %d", code)
	}

	// Space-filtered bot list only returns bots in spaceA.
	code, body := serveJSON(http.MethodGet, "/api/zakurabot/bots?spaceId="+spaceA.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("bots list status: %d", code)
	}
	rawBots, _ := body["bots"].([]any)
	for _, item := range rawBots {
		m, _ := item.(map[string]any)
		if m["spaceId"] != spaceA.ID || m["id"] == botB1.ID {
			t.Fatalf("cross-space bot leaked into spaceA list: %#v", m)
		}
	}

	// Session event pagination: seed 12 events and page backwards in chunks of 5.
	sess, err := store.CreateSession(ctx, "tenant", "", botA1.ID, Session{Title: "History"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 12; i++ {
		if _, err := store.AppendEvent(ctx, "tenant", botA1.ID, sess.ID, "user_message", nil, map[string]any{
			"messageId": fmt.Sprintf("m-%d", i),
			"content":   fmt.Sprintf("msg-%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	code, page1 := serveJSON(http.MethodGet, fmt.Sprintf("/api/agents/%s/cloud/sessions/%s?afterSeq=0&limit=5", botA1.ID, sess.ID), nil)
	if code != http.StatusOK || page1["hasMore"] != true {
		t.Fatalf("expected tail page with hasMore=true: %d %#v", code, page1)
	}
	ev1, _ := page1["events"].([]any)
	if len(ev1) != 5 {
		t.Fatalf("expected 5 events in page1, got %d", len(ev1))
	}
	firstSeq1 := int(ev1[0].(map[string]any)["seq"].(float64))
	lastSeq1 := int(ev1[len(ev1)-1].(map[string]any)["seq"].(float64))
	if firstSeq1 != 8 || lastSeq1 != 12 {
		t.Fatalf("expected seq 8..12, got %d..%d", firstSeq1, lastSeq1)
	}

	code, page2 := serveJSON(http.MethodGet, fmt.Sprintf("/api/agents/%s/cloud/sessions/%s?beforeSeq=%d&limit=5", botA1.ID, sess.ID, firstSeq1), nil)
	if code != http.StatusOK || page2["hasMore"] != true {
		t.Fatalf("expected page2 with hasMore=true: %d %#v", code, page2)
	}
	ev2, _ := page2["events"].([]any)
	firstSeq2 := int(ev2[0].(map[string]any)["seq"].(float64))
	lastSeq2 := int(ev2[len(ev2)-1].(map[string]any)["seq"].(float64))
	if len(ev2) != 5 || firstSeq2 != 3 || lastSeq2 != 7 {
		t.Fatalf("expected seq 3..7, got len=%d %d..%d", len(ev2), firstSeq2, lastSeq2)
	}

	code, page3 := serveJSON(http.MethodGet, fmt.Sprintf("/api/agents/%s/cloud/sessions/%s?beforeSeq=%d&limit=5", botA1.ID, sess.ID, firstSeq2), nil)
	if code != http.StatusOK || page3["hasMore"] != false {
		t.Fatalf("expected final page3 with hasMore=false: %d %#v", code, page3)
	}
	ev3, _ := page3["events"].([]any)
	firstSeq3 := int(ev3[0].(map[string]any)["seq"].(float64))
	lastSeq3 := int(ev3[len(ev3)-1].(map[string]any)["seq"].(float64))
	if len(ev3) != 2 || firstSeq3 != 1 || lastSeq3 != 2 {
		t.Fatalf("expected seq 1..2, got len=%d %d..%d", len(ev3), firstSeq3, lastSeq3)
	}

	// Updating and resetting agent avatarColor & avatarShape persists and reflects in bots roster.
	code, patched := serveJSON(http.MethodPatch, "/api/agents/"+botA1.ID, map[string]any{
		"avatarColor": "#00c972",
		"avatarShape": "cloud",
	})
	if code != http.StatusOK || patched["avatarColor"] != "#00c972" || patched["avatarShape"] != "cloud" {
		t.Fatalf("expected patched avatar appearance, got %d %#v", code, patched)
	}
	code, rosterRes := serveJSON(http.MethodGet, "/api/zakurabot/bots?spaceId="+spaceA.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("roster fetch failed: %d", code)
	}
	foundUpdated := false
	for _, item := range rosterRes["bots"].([]any) {
		m := item.(map[string]any)
		if m["id"] == botA1.ID {
			foundUpdated = true
			if m["avatarColor"] != "#00c972" || m["avatarShape"] != "cloud" {
				t.Fatalf("roster did not reflect updated avatar appearance: %#v", m)
			}
		}
	}
	if !foundUpdated {
		t.Fatal("botA1 missing from roster")
	}
	code, cleared := serveJSON(http.MethodPatch, "/api/agents/"+botA1.ID, map[string]any{
		"avatarColor": nil,
		"avatarShape": "",
	})
	if code != http.StatusOK || cleared["avatarColor"] != nil || cleared["avatarShape"] != nil {
		t.Fatalf("expected cleared avatar appearance, got %d %#v", code, cleared)
	}
}

func TestSpaceBotsListIncludesGroupsAndResolvesMemberNames(t *testing.T) {
	d := testDeps(t)
	seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	h := &handler{deps: d, store: store, service: NewService(store)}
	actor := httpx.Principal{TenantID: "tenant", UserID: "provider-admin-tenant", Role: "owner"}
	ctx := httpx.WithPrincipal(context.Background(), actor)

	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	otherSpace, err := store.CreateSpace(ctx, "tenant", Space{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	selfBot, err := store.CreateAgent(ctx, "tenant", Agent{Name: "悟元喵", Slug: "wuyuan-miao", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	peerBot, err := store.CreateAgent(ctx, "tenant", Agent{Name: "local", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Outsider", SpaceID: otherSpace.ID}); err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateSession(ctx, "tenant", actor.UserID, selfBot.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	call := func(payload map[string]any) (json.RawMessage, error) {
		raw, _ := json.Marshal(payload)
		return h.runSpaceBots(ctx, "tenant", selfBot.ID, session.ID, raw)
	}

	// Bare {"action":"group"} returns actionable guidance distinguishing group creation from listing.
	if _, err := call(map[string]any{"action": "group"}); err == nil || !bytes.Contains([]byte(err.Error()), []byte(`use action "list"`)) {
		t.Fatalf("expected actionable group error, got %v", err)
	}

	// Creating a group supports resolving unique bot names within the Space.
	createdRaw, err := call(map[string]any{
		"action":  "group",
		"name":    "全员群",
		"members": []string{"悟元喵", "local"},
	})
	if err != nil {
		t.Fatalf("create group by bot names failed: %v", err)
	}
	var created struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Members []struct {
			ID string `json:"id"`
		} `json:"members"`
	}
	if err := json.Unmarshal(createdRaw, &created); err != nil || created.ID == "" || created.Kind != "group" || len(created.Members) != 2 || created.Members[1].ID != peerBot.ID {
		t.Fatalf("unexpected group result: %s %v", createdRaw, err)
	}

	// Rejecting cross-space bot names or group names in members still holds.
	if _, err := call(map[string]any{"action": "group", "name": "Bad1", "members": []string{"悟元喵", "Outsider"}}); err == nil {
		t.Fatal("expected cross-space bot name to be rejected")
	}
	if _, err := call(map[string]any{"action": "group", "name": "Bad2", "members": []string{"悟元喵", "全员群"}}); err == nil {
		t.Fatal("expected group name in members to be rejected")
	}

	// Listing returns both bots (with isSelf marker) and existing groups in the Space.
	listRaw, err := call(map[string]any{"action": "list"})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(listRaw, &entries); err != nil {
		t.Fatal(err)
	}
	sawSelf, sawGroup := false, false
	for _, entry := range entries {
		if entry["id"] == selfBot.ID && entry["isSelf"] == true {
			sawSelf = true
		}
		if entry["id"] == created.ID && entry["kind"] == "group" && entry["isGroup"] == true {
			sawGroup = true
		}
	}
	if !sawSelf || !sawGroup {
		t.Fatalf("expected self marker and group entry in space_bots list, got %s", listRaw)
	}
}
