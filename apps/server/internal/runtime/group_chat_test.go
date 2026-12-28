// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newInMemoryGroupHarness(t *testing.T, modelHandler func(reqBody map[string]any) string) (*handler, *Store, Space, httpx.Principal, *chi.Mux) {
	t.Helper()
	d := testDeps(t)
	seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	owner := httpx.Principal{TenantID: "tenant", UserID: "provider-admin-tenant", Email: "alice@example.test", Role: "owner"}

	now := runtimeTimeString(store.now())
	_ = d.Gorm.Exec(`INSERT INTO users(id,email,password_hash,name,status,created_at,updated_at) VALUES('provider-admin-tenant','alice@example.test','unused','Alice','active',?,?) ON CONFLICT(id) DO NOTHING`, now, now).Error
	_ = d.Gorm.Exec(`INSERT INTO users(id,email,password_hash,name,status,created_at,updated_at) VALUES('user-bob','bob@example.test','unused','Bob','active',?,?) ON CONFLICT(id) DO NOTHING`, now, now).Error

	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "Product Space", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	up, err := store.CreateUpstream(ctx, "tenant", Upstream{
		Name:     "inmem-model",
		Protocol: "openai",
		Config:   raw(map[string]any{"baseUrl": "https://inmem.model.local"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRoute(ctx, "tenant", ModelRoute{
		Name:       "default",
		Capability: "chat",
		UpstreamID: up.ID,
		Model:      "mock-gpt",
		Priority:   100,
		Weight:     100,
		IsDefault:  true,
	}); err != nil {
		t.Fatal(err)
	}

	service := NewService(store)
	service.retryBackoff = time.Millisecond
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var parsed map[string]any
		if r.Body != nil {
			bodyBytes, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(bodyBytes, &parsed)
		}
		respJSON := modelHandler(parsed)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(respJSON)),
		}, nil
	})
	service.gateway.client = &http.Client{Transport: rt}
	service.gateway.providerClient = &http.Client{Transport: rt}
	service.gateway.allowPrivate = true

	h := &handler{deps: d, store: store, service: service}
	h.wireAgentService()
	service.catalogProvider = h.agentToolCatalog
	service.toolAuthorizer = h.authorizeAgentTool
	service.toolRunner = h.dispatchAgentTool

	router := chi.NewRouter()
	router.Route("/api", func(api chi.Router) {
		api.Get("/agents", h.listAgents)
		h.registerZakuraBotApp(api)
	})
	return h, store, space, owner, router
}

func toolCallCompletion(callID, name string, args any) string {
	encodedArgs, _ := json.Marshal(args)
	resp, _ := json.Marshal(map[string]any{
		"id":    "cmpl-" + callID,
		"model": "mock-gpt",
		"choices": []map[string]any{{
			"index":         0,
			"finish_reason": "tool_calls",
			"message": map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []map[string]any{{
					"id":   callID,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": string(encodedArgs),
					},
				}},
			},
		}},
	})
	return string(resp)
}

func extractPromptSystem(reqBody map[string]any) string {
	msgs, _ := reqBody["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		if mm["role"] == "system" {
			s, _ := mm["content"].(string)
			return s
		}
	}
	return ""
}

func extractAllMessagesText(reqBody map[string]any) string {
	var sb strings.Builder
	msgs, _ := reqBody["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		switch c := mm["content"].(type) {
		case string:
			sb.WriteString(c)
			sb.WriteByte('\n')
		default:
			rawBytes, _ := json.Marshal(c)
			sb.Write(rawBytes)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func TestDecentralizedGroupHasNoModeratorAgentAndSupportsCRUD(t *testing.T) {
	h, store, space, owner, router := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		return textCompletion(`{"decision":"silent","relevance":0.1}`)
	})
	ctx := httpx.WithPrincipal(context.Background(), owner)
	bot1, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Designer", SpaceID: space.ID, Description: "UI/UX 设计师"})
	if err != nil {
		t.Fatal(err)
	}
	bot2, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Backend", SpaceID: space.ID, Description: "Go 后端工程师"})
	if err != nil {
		t.Fatal(err)
	}
	bot3, err := store.CreateAgent(ctx, "tenant", Agent{Name: "QA", SpaceID: space.ID, Description: "测试工程师"})
	if err != nil {
		t.Fatal(err)
	}

	serve := func(method, path string, payload any) (int, map[string]any) {
		var body io.Reader
		if payload != nil {
			rawBytes, _ := json.Marshal(payload)
			body = bytes.NewReader(rawBytes)
		}
		req := httptest.NewRequest(method, path, body).WithContext(ctx)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, created := serve(http.MethodPost, "/api/zakurabot/groups", map[string]any{
		"spaceId":     space.ID,
		"name":        "产品研发群",
		"description": "无主持人自由讨论",
		"members":     []string{bot1.ID, bot2.ID},
	})
	if code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%#v", code, created)
	}
	groupID := gwStr(created["id"])
	if !strings.HasPrefix(groupID, "grp_") || gwStr(created["kind"]) != "group" {
		t.Fatalf("expected decentralized grp_ id and kind=group, got %#v", created)
	}

	// Verify group is NOT in agents table and never pollutes /api/agents!
	if _, err := store.GetAgent(ctx, "tenant", groupID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("group must not exist in agents table: err=%v", err)
	}
	agentsList, err := store.ListAgents(ctx, "tenant")
	if err != nil || len(agentsList) != 3 {
		t.Fatalf("expected exactly 3 real agents (no coordinator agent), got %d err=%v", len(agentsList), err)
	}

	// Verify /api/zakurabot/agents strictly returns ONLY real agents (never groups),
	// and /api/zakurabot/bots cleanly separates "bots" (3 real bots with sharedGroups) and "groups" (1 group room).
	code, zbAgentsBody := serve(http.MethodGet, "/api/zakurabot/agents?spaceId="+space.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("zakurabot agents status=%d", code)
	}
	zbAgentsArr, _ := zbAgentsBody["agents"].([]any)
	if len(zbAgentsArr) != 3 {
		t.Fatalf("expected strictly 3 real bots in /api/zakurabot/agents (0 groups), got %d: %#v", len(zbAgentsArr), zbAgentsArr)
	}

	code, rosterBody := serve(http.MethodGet, "/api/zakurabot/bots?spaceId="+space.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("bots roster status=%d", code)
	}
	botsArr, _ := rosterBody["bots"].([]any)
	groupsArr, _ := rosterBody["groups"].([]any)
	if len(botsArr) != 3 || len(groupsArr) != 1 {
		t.Fatalf("expected 3 real bots and 1 separate group room in /api/zakurabot/bots, got bots=%d groups=%d", len(botsArr), len(groupsArr))
	}
	firstBotMap := gwMap(botsArr[0])
	sharedGroupsOnBot, _ := firstBotMap["sharedGroups"].([]any)
	if len(sharedGroupsOnBot) != 1 || gwStr(gwMap(sharedGroupsOnBot[0])["id"]) != groupID {
		t.Fatalf("expected real bot entry to include sharedGroups link to %s, got %#v", groupID, firstBotMap["sharedGroups"])
	}

	// Patch group name and add bot3.
	code, patched := serve(http.MethodPatch, "/api/zakurabot/groups/"+groupID, map[string]any{
		"name":    "核心攻坚群",
		"members": []string{bot1.ID, bot2.ID, bot3.ID},
	})
	if code != http.StatusOK {
		t.Fatalf("patch group failed: %d %#v", code, patched)
	}
	grpObj := gwMap(patched["group"])
	if gwStr(grpObj["name"]) != "核心攻坚群" || len(grpObj["members"].([]any)) != 3 {
		t.Fatalf("unexpected patched group: %#v", patched)
	}

	// Upload and download group file via forwarded /api/zakurabot/agents/{groupId}/files route.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	part, _ := mw.CreateFormFile("file", "spec.md")
	_, _ = part.Write([]byte("# Group Spec"))
	_ = mw.Close()
	upReq := httptest.NewRequest(http.MethodPost, "/api/zakurabot/agents/"+groupID+"/files", &mpBuf).WithContext(ctx)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	router.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("group file upload failed: %d %s", upRec.Code, upRec.Body.String())
	}
	var upOut map[string]any
	_ = json.Unmarshal(upRec.Body.Bytes(), &upOut)
	fileID := gwStr(gwMap(upOut["file"])["id"])

	dlReq := httptest.NewRequest(http.MethodGet, "/api/zakurabot/agents/"+groupID+"/files/"+fileID, nil).WithContext(ctx)
	dlRec := httptest.NewRecorder()
	router.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "# Group Spec" {
		t.Fatalf("group file download mismatch: %d %q", dlRec.Code, dlRec.Body.String())
	}
	_ = h
}

func TestDecentralizedGroupAutonomousSpeakReactAndSilent(t *testing.T) {
	var mu sync.Mutex
	spokeOnce := map[string]bool{}

	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		sys := extractPromptSystem(reqBody)
		allText := extractAllMessagesText(reqBody)

		// Post-run memory extraction call
		if strings.Contains(sys, "Extract durable memories") {
			return textCompletion(`[]`)
		}
		// Lightweight autonomous social impulse judge call (no tools declared)
		if _, hasTools := reqBody["tools"]; !hasTools && strings.Contains(sys, "独立 Bot 成员") {
			_, trigPart, _ := strings.Cut(allText, "当前触发消息：")
			isUserTrigger := strings.Contains(trigPart, "msgId=msg-user-1")
			switch {
			case isUserTrigger && strings.Contains(sys, "「Backend」"):
				return textCompletion(`{"decision":"speak","relevance":0.95,"intent":"解答数据库索引问题"}`)
			case isUserTrigger && strings.Contains(sys, "「Designer」"):
				return textCompletion(`{"decision":"react","relevance":0.3,"emoji":"🎉"}`)
			default:
				return textCompletion(`{"decision":"silent","relevance":0.05}`)
			}
		}

		// Full member turn for Backend
		mu.Lock()
		alreadySpoke := spokeOnce["Backend"]
		if !alreadySpoke && strings.Contains(sys, "独立成员「Backend」") {
			spokeOnce["Backend"] = true
			mu.Unlock()
			if !strings.Contains(allText, "无群聊主持人") && !strings.Contains(sys, "群内没有群聊主持人") {
				t.Errorf("expected decentralized no-moderator prompt, got: %s", sys)
			}
			return toolCallCompletion("call-backend-1", "chat_reply", map[string]any{
				"text": "建议给 `(tenant_id, group_id, seq)` 建联合索引，查询会快很多！",
			})
		}
		mu.Unlock()
		return textCompletion("已完成回复")
	})

	ctx := httpx.WithPrincipal(context.Background(), owner)
	designer, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Designer", SpaceID: space.ID, Description: "UI 设计"})
	backend, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Backend", SpaceID: space.ID, Description: "数据库与后端架构"})
	pm, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "PM", SpaceID: space.ID, Description: "项目管理"})

	_, bindings, _ := h.zakuraSpaceRoster(ctx, owner, space.ID)
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "技术讨论群", "", []string{designer.ID, backend.ID, pm.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	ev, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "msg-user-1", "上线成功啦！另外数据库联合索引应该怎么建？", "", nil)
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var botReplies []BotGroupEvent
	var botReactions []BotGroupEvent
	for time.Now().Before(deadline) {
		events, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 50)
		botReplies = nil
		botReactions = nil
		for _, item := range events {
			if item.Type == "bot_message" {
				botReplies = append(botReplies, item)
			}
			if item.Type == "message_reaction" && item.SenderKind == "bot" {
				botReactions = append(botReactions, item)
			}
		}
		if len(botReplies) >= 1 && len(botReactions) >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if len(botReplies) != 1 {
		t.Fatalf("expected only Backend to speak autonomously (no moderator, PM silent), got %d replies: %+v", len(botReplies), botReplies)
	}
	if botReplies[0].SenderID != backend.ID || botReplies[0].SenderName != "Backend" {
		t.Fatalf("expected reply under Backend's own identity, got sender=%s (%s)", botReplies[0].SenderName, botReplies[0].SenderID)
	}
	if len(botReactions) != 1 || botReactions[0].SenderID != designer.ID {
		t.Fatalf("expected Designer to react with emoji without text spam, got reactions=%+v", botReactions)
	}
	var reactPayload map[string]any
	_ = json.Unmarshal(botReactions[0].Payload, &reactPayload)
	if gwStr(reactPayload["emoji"]) != "🎉" || gwStr(reactPayload["messageId"]) != *ev.MessageID {
		t.Fatalf("unexpected Designer reaction payload: %#v", reactPayload)
	}
}

func TestGroupMemberMidTurnLiveMessageHandling(t *testing.T) {
	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		return textCompletion(`{"decision":"silent","relevance":0.0}`)
	})
	ctx := httpx.WithPrincipal(context.Background(), owner)
	botA, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Alpha", SpaceID: space.ID, Description: "架构师"})
	botB, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Beta", SpaceID: space.ID, Description: "工程师"})
	_, bindings, _ := h.zakuraSpaceRoster(ctx, owner, space.ID)
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "实时插话测试群", "", []string{botA.ID, botB.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// Seed initial user message #1 and advance Alpha's cursor to seq=1 (simulating Alpha starting its turn at seq=1).
	ev1, err := store.appendGroupEvent(ctx, "tenant", group.ID, "user_message", "user", owner.UserID, "Alice", "u1", "", map[string]any{
		"messageId": "u1",
		"content":   "帮我查一下 Redis 端口是多少",
	})
	if err != nil {
		t.Fatal(err)
	}
	sidA, _, _, err := store.ensureGroupMemberCursor(ctx, "tenant", group, botA.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.advanceMemberSeenSeq(ctx, "tenant", group.ID, botA.ID, ev1.Seq)

	run, err := store.StartRunWith(ctx, "tenant", botA.ID, sidA, runStartSpec{MessageID: "turn-1", Content: "帮我查一下 Redis 端口是多少"})
	if err != nil {
		t.Fatal(err)
	}
	runCtx := context.WithValue(ctx, computerRunKey{}, run.ID)

	// While Alpha is mid-turn drafting its reply, Beta (or Alice) posts message #2!
	_, err = store.appendGroupEvent(ctx, "tenant", group.ID, "user_message", "user", owner.UserID, "Alice", "u2", "", map[string]any{
		"messageId": "u2",
		"content":   "等等，不用看 Redis 了，改成看 PostgreSQL 端口！",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Alpha attempts to send its stale draft via chat_reply -> must NOT broadcast stale answer,
	// instead surfacing the newly arrived message so Alpha can adjust mid-speaking!
	firstAttemptRaw, err := h.runChatReply(runCtx, "tenant", botA.ID, sidA, "call-1", raw(map[string]any{
		"text": "Redis 默认端口是 6379",
	}))
	if err != nil {
		t.Fatal(err)
	}
	var firstRes map[string]any
	_ = json.Unmarshal(firstAttemptRaw, &firstRes)
	if firstRes["sent"] != false || gwStr(firstRes["status"]) != "new_messages_arrived" {
		t.Fatalf("expected chat_reply to intercept stale reply when new message arrived mid-turn, got: %#v", firstRes)
	}
	newMsgs, _ := firstRes["newMessages"].([]any)
	if len(newMsgs) != 1 || !strings.Contains(gwStr(gwMap(newMsgs[0])["text"]), "PostgreSQL") {
		t.Fatalf("expected mid-turn newMessages to include Alice's PostgreSQL pivot, got: %#v", newMsgs)
	}

	// Verify the stale Redis message was NOT broadcast to the group room!
	roomEvents, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 20)
	for _, e := range roomEvents {
		if e.Type == "bot_message" {
			t.Fatalf("stale bot_message leaked into group room before catch-up: %+v", e)
		}
	}

	// Now Alpha incorporates Alice's live message and sends the adapted PostgreSQL reply!
	secondAttemptRaw, err := h.runChatReply(runCtx, "tenant", botA.ID, sidA, "call-2", raw(map[string]any{
		"text":              "收到！PostgreSQL 默认端口是 5432。",
		"replyToMessageId":  "u2",
		"acknowledgeLatest": true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var secondRes map[string]any
	_ = json.Unmarshal(secondAttemptRaw, &secondRes)
	if secondRes["sent"] != true {
		t.Fatalf("expected adapted chat_reply to commit, got: %#v", secondRes)
	}

	// Also verify injectGroupUpdates between tool rounds when another bot chimes in mid-turn.
	_, _ = store.appendGroupEvent(ctx, "tenant", group.ID, "bot_message", "bot", botB.ID, "Beta", "b1", "", map[string]any{
		"messageId":     "b1",
		"content":       "补充一句，测试环境改成了 5433 端口",
		"senderAgentId": botB.ID,
		"botName":       "Beta",
	})
	var workingMsgs []chatMessage
	injected, err := h.service.injectGroupUpdates(runCtx, TurnRequest{Tenant: "tenant", Agent: botA.ID, Session: sidA}, run.ID, group.ID, &workingMsgs)
	if err != nil || injected != 1 || len(workingMsgs) != 1 || !strings.Contains(workingMsgs[0].Content, "5433") {
		t.Fatalf("expected injectGroupUpdates to stream Beta's live message into working context: injected=%d msgs=%+v err=%v", injected, workingMsgs, err)
	}
	_ = store.FinishRun(ctx, "tenant", botA.ID, sidA, run.ID, "completed", nil, nil)
}

func TestCrossChatMemoryRecallAndPrivacyBetweenDMAndGroup(t *testing.T) {
	h, store, space, alice, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		return textCompletion(`[]`)
	})
	bob := httpx.Principal{TenantID: "tenant", UserID: "user-bob", Email: "bob@example.test", Role: "member"}
	ctxAlice := httpx.WithPrincipal(context.Background(), alice)

	alpha, err := store.CreateAgent(ctxAlice, "tenant", Agent{Name: "Alpha", SpaceID: space.ID, EnableMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := store.CreateAgent(ctxAlice, "tenant", Agent{Name: "Beta", SpaceID: space.ID, EnableMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	_, bindings, _ := h.zakuraSpaceRoster(ctxAlice, alice, space.ID)
	group, err := h.createDecentralizedBotGroup(ctxAlice, "tenant", space.ID, alice.UserID, "架构评审群", "", []string{alpha.ID, beta.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Alice tells Alpha a private preference in 1-on-1 DM, and later refines it (testing consolidation!).
	aliceID := alice.UserID
	dmSid, err := h.zakuraBotSession(ctxAlice, alice, alpha.ID, bindings[alpha.ID])
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.upsertConsolidatedMemory(ctxAlice, "tenant", alpha.ID, Memory{
		Content:    "用户 Alice 海鲜过敏，团队聚餐偏好清淡粤菜",
		Layer:      "preference",
		Importance: "4",
		UserID:     &aliceID,
		ScopeKind:  "dm",
		ScopeID:    &dmSid,
		Metadata:   raw(map[string]any{"channel": "dm", "senderName": "Alice"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Refining closely overlapping preference updates in-place instead of duplicating.
	consolidated, err := h.upsertConsolidatedMemory(ctxAlice, "tenant", alpha.ID, Memory{
		Content:    "用户 Alice 严重海鲜过敏，团队聚餐偏好清淡粤菜与茶点",
		Layer:      "preference",
		Importance: "5",
		UserID:     &aliceID,
		ScopeKind:  "dm",
		ScopeID:    &dmSid,
		Metadata:   raw(map[string]any{"channel": "dm", "senderName": "Alice"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	allMems, _ := store.ListMemories(ctxAlice, "tenant", alpha.ID, "", "preference", 20)
	if len(allMems) != 1 || !strings.Contains(allMems[0].Content, "茶点") {
		t.Fatalf("expected consolidated single preference memory, got: %+v", allMems)
	}

	// Add a 1-hop associative memory linked via memory_edges!
	linkedMem, err := store.CreateMemory(ctxAlice, "tenant", alpha.ID, Memory{
		Content:   "公司附近步行五分钟有一家口碑很好的粤式茶楼「云水轩」",
		Layer:     "fact",
		ScopeKind: "global",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = h.deps.Gorm.Table("memory_edges").Create(map[string]any{
		"id":             "edge-1",
		"tenant_id":      "tenant",
		"agent_id":       alpha.ID,
		"from_memory_id": consolidated.ID,
		"to_memory_id":   linkedMem.ID,
		"relation":       "venue_for",
		"weight":         "1.0",
		"created_at":     runtimeTimeString(store.now()),
	}).Error

	// Privacy boundary check: Bob's DM recall MUST NOT see Alice's private DM preference!
	bobHits, err := h.recallMemoriesHybrid(context.Background(), "tenant", alpha.ID, memoryRecallOptions{
		Query:     "Alice 海鲜过敏 聚餐粤菜",
		ScopeKind: "dm",
		UserID:    bob.UserID,
		Limit:     8,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range bobHits {
		if hit.Memory.ID == consolidated.ID {
			t.Fatalf("Alice's private DM memory leaked to Bob: %+v", hit)
		}
	}

	// Natural CJK sentence recall + 1-hop associative graph expansion for Alice:
	// Note that "今晚团队聚餐吃点啥好呢" does NOT match literal LIKE '%今晚团队聚餐吃点啥好呢%',
	// yet CJK n-gram BM25 matches "团队聚餐" -> recalls consolidated preference AND 1-hop neighbor "云水轩"!
	aliceHits, err := h.recallMemoriesHybrid(ctxAlice, "tenant", alpha.ID, memoryRecallOptions{
		Query:     "今晚团队聚餐吃点啥好呢？",
		ScopeKind: "group",
		ScopeID:   group.ID,
		UserID:    alice.UserID,
		Limit:     8,
	})
	if err != nil {
		t.Fatal(err)
	}
	foundPref, foundGraphNeighbor := false, false
	for _, hit := range aliceHits {
		if hit.Memory.ID == consolidated.ID {
			foundPref = true
		}
		if hit.Memory.ID == linkedMem.ID {
			foundGraphNeighbor = true
		}
	}
	if !foundPref || !foundGraphNeighbor {
		t.Fatalf("expected hybrid CJK BM25 + 1-hop graph recall to find both preference (%v) and linked venue (%v): %+v", foundPref, foundGraphNeighbor, aliceHits)
	}

	// 2. Group -> DM cross-chat recall (both episodic memory & live hot digest + search_sessions(source='group')).
	_, err = store.appendGroupEvent(ctxAlice, "tenant", group.ID, "user_message", "user", alice.UserID, "Alice", "gm-1", "", map[string]any{
		"messageId": "gm-1",
		"content":   "高并发写入我们定下来用 Redis Stream 异步削峰吧",
		"userId":    alice.UserID,
		"userName":  "Alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.appendGroupEvent(ctxAlice, "tenant", group.ID, "bot_message", "bot", alpha.ID, "Alpha", "gm-2", "", map[string]any{
		"messageId":     "gm-2",
		"content":       "赞同，消费者组可以挂两个 worker 保底。",
		"senderAgentId": alpha.ID,
		"botName":       "Alpha",
	})
	if err != nil {
		t.Fatal(err)
	}
	gid := group.ID
	_, err = store.CreateMemory(ctxAlice, "tenant", alpha.ID, Memory{
		Content:    "在群聊「架构评审群」中，Alice 与 Alpha 敲定使用 Redis Stream + 双 worker 消费者组做高并发写入异步削峰。",
		Layer:      "episode",
		Importance: "4",
		ScopeKind:  "group",
		ScopeID:    &gid,
		Metadata:   raw(map[string]any{"channel": "group", "groupId": group.ID, "groupName": group.Name}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// In Alice's 1-on-1 DM session, "刚才群里聊的那个方案你怎么看？" has NO topic keywords at all,
	// yet detectRecallIntent("刚才"+"群里") + recency recalls the recent group episode AND buildCrossChatDigest bridges the live group transcript!
	dmSess, err := store.GetSession(ctxAlice, "tenant", alpha.ID, dmSid)
	if err != nil {
		t.Fatal(err)
	}
	dmScopeCtx := withMemoryTurnScope(ctxAlice, memoryTurnScope{UserID: alice.UserID, UserName: "Alice", ScopeKind: "dm", ScopeID: dmSid})
	recalledPromptMems := h.promptMemories(dmScopeCtx, "tenant", alpha.ID, "刚才群里聊的那个方案你私下觉得还有风险吗？")
	foundEpisode := false
	for _, pm := range recalledPromptMems {
		if strings.Contains(pm.Content, "Redis Stream") && strings.Contains(pm.Layer, "架构评审群") {
			foundEpisode = true
		}
	}
	if !foundEpisode {
		t.Fatalf("expected DM promptMemories to recall recent group episode on '刚才群里...', got: %+v", recalledPromptMems)
	}

	crossDigest := h.buildCrossChatDigest(dmScopeCtx, "tenant", alpha.ID, dmSess, alice.UserID)
	if !strings.Contains(crossDigest, "架构评审群") || !strings.Contains(crossDigest, "Redis Stream") {
		t.Fatalf("expected buildCrossChatDigest in DM to bridge recent group conversation, got: %s", crossDigest)
	}

	// Verify search_sessions(source="group") and get_messages(source="group") work for verbatim inspection.
	searchRaw, err := h.runSearchSessions(ctxAlice, "tenant", alpha.ID, map[string]any{
		"source": "group",
		"query":  "Redis Stream",
	})
	if err != nil {
		t.Fatal(err)
	}
	var searchOut map[string]any
	_ = json.Unmarshal(searchRaw, &searchOut)
	groupHits, _ := searchOut["sessions"].([]any)
	if len(groupHits) != 1 || gwStr(gwMap(groupHits[0])["id"]) != group.ID {
		t.Fatalf("expected search_sessions(source=group) to hit group %s, got: %#v", group.ID, searchOut)
	}

	msgsRaw, err := h.runGetMessages(ctxAlice, "tenant", alpha.ID, dmSid, raw(map[string]any{
		"source":     "group",
		"session_id": group.ID,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var msgsOut map[string]any
	_ = json.Unmarshal(msgsRaw, &msgsOut)
	groupMsgs, _ := msgsOut["messages"].([]any)
	if len(groupMsgs) != 2 {
		t.Fatalf("expected 2 verbatim group messages from get_messages(source=group), got: %#v", msgsOut)
	}
}

func TestGroupBotToBotMentionRelayAndConvergence(t *testing.T) {
	var mu sync.Mutex
	turns := map[string]int{}

	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		sys := extractPromptSystem(reqBody)
		if strings.Contains(sys, "Extract durable memories") {
			return textCompletion(`[]`)
		}
		if _, hasTools := reqBody["tools"]; !hasTools && strings.Contains(sys, "独立 Bot 成员") {
			return textCompletion(`{"decision":"silent","relevance":0.1}`)
		}
		// If the last message in reqBody is a tool result, finish the turn cleanly.
		if rawMsgs, ok := reqBody["messages"].([]any); ok && len(rawMsgs) > 0 {
			if lastMsg, ok := rawMsgs[len(rawMsgs)-1].(map[string]any); ok && lastMsg["role"] == "tool" {
				return textCompletion("done")
			}
		}

		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(sys, "独立成员「Frontend」") && turns["Frontend"] == 0 {
			turns["Frontend"]++
			return toolCallCompletion("fe-1", "chat_reply", map[string]any{
				"text": "前端表单校验我已经加上了！@Backend 登录接口的错误码格式定了吗？",
			})
		}
		if strings.Contains(sys, "独立成员「Backend」") && turns["Backend"] == 0 {
			turns["Backend"]++
			return toolCallCompletion("be-1", "chat_reply", map[string]any{
				"text": "@Frontend 定好了，统一返回 `{code, message}` 结构。",
			})
		}
		if strings.Contains(sys, "独立成员「Frontend」") && turns["Frontend"] == 1 {
			turns["Frontend"]++
			return toolCallCompletion("fe-2", "chat_skip", map[string]any{
				"reason": "接口约定已明确，无需继续刷屏",
			})
		}
		return textCompletion("done")
	})

	ctx := httpx.WithPrincipal(context.Background(), owner)
	fe, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Frontend", SpaceID: space.ID, Description: "前端研发"})
	be, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Backend", SpaceID: space.ID, Description: "后端研发"})
	_, bindings, _ := h.zakuraSpaceRoster(ctx, owner, space.ID)
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "前后端联调群", "", []string{fe.ID, be.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// Human mentions @Frontend; Frontend replies and mentions @Backend; Backend replies back; Frontend calls chat_skip -> settles!
	_, _, err = h.sendGroupUserMessage(ctx, owner, group.ID, "u-relay-1", "@Frontend 登录联调进度怎么样？", "", nil)
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var replies []BotGroupEvent
	for time.Now().Before(deadline) {
		events, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 50)
		replies = nil
		for _, item := range events {
			if item.Type == "bot_message" {
				replies = append(replies, item)
			}
		}
		if len(replies) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(replies) != 2 {
		t.Fatalf("expected 2 bot-to-bot collaborative replies (Frontend -> Backend) then clean convergence, got %d: %+v", len(replies), replies)
	}
	if replies[0].SenderID != fe.ID || replies[1].SenderID != be.ID {
		t.Fatalf("expected Frontend then Backend turn order, got %s -> %s", replies[0].SenderName, replies[1].SenderName)
	}
}

func TestGroupAndPrivateChatDeepContinuity(t *testing.T) {
	var mu sync.Mutex
	var capturedDesignerDMPrompt string
	designerDMStep := 0
	backendGroupStep := 0

	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		sys := extractPromptSystem(reqBody)
		allText := extractAllMessagesText(reqBody)

		if strings.Contains(sys, "Extract durable memories") {
			return textCompletion(`[]`)
		}
		// Impulse judge: Backend speaks on Alice's group message; Designer stays SILENT (lurking!)
		if _, hasTools := reqBody["tools"]; !hasTools && strings.Contains(sys, "独立 Bot 成员") {
			_, trigPart, _ := strings.Cut(allText, "当前触发消息：")
			if strings.Contains(trigPart, "msgId=u-lurk-1") && strings.Contains(sys, "「Backend」") {
				return textCompletion(`{"decision":"speak","relevance":0.9,"intent":"确认上线排期"}`)
			}
			return textCompletion(`{"decision":"silent","relevance":0.05}`)
		}

		mu.Lock()
		defer mu.Unlock()

		// 1. Backend's initial group reply to u-lurk-1, and later Backend's @mentioned turn triggered by Designer's DM->Group chat_group_send!
		if strings.Contains(sys, "独立成员「Backend」") {
			backendGroupStep++
			if backendGroupStep == 1 {
				return toolCallCompletion("be-lurk-1", "chat_reply", map[string]any{
					"text": "收到，后端排期没问题！",
				})
			}
			if backendGroupStep == 2 {
				// Triggered by Designer's chat_group_send mentioning @Backend! Backend sends private config to Alice's DM via chat_dm AND replies in group!
				return toolCallCompletion("be-dm-1", "chat_dm", map[string]any{
					"text": "私密配置模板：THEME_PRIMARY=#FF6B4A，ENV_SECRET_KEY=please-set-in-vault",
				})
			}
			if backendGroupStep == 3 {
				return toolCallCompletion("be-grp-ack", "chat_reply", map[string]any{
					"text": "配色变量已对齐，敏感环境变量模板我已经私聊发给 Alice 啦！",
				})
			}
			return textCompletion("done")
		}

		// 2. Designer's 1-on-1 private DM turn (after lurking silently in the group chat!)
		if strings.Contains(sys, "Bot 私聊") {
			designerDMStep++
			if designerDMStep == 1 {
				capturedDesignerDMPrompt = sys + "\n" + allText
				return toolCallCompletion("des-bridge-1", "chat_group_send", map[string]any{
					"groupName": "产品设计群",
					"text":      "我和 Alice 在私聊确认好珊瑚橙 #FF6B4A 的规范了，@Backend 请把环境变量模板私聊发给 Alice",
				})
			}
			if designerDMStep == 2 {
				return toolCallCompletion("des-dm-reply", "chat_reply", map[string]any{
					"text": "群里刚才定的主色调是珊瑚橙 #FF6B4A，我已经同步发到「产品设计群」并 @Backend 了！",
				})
			}
		}
		return textCompletion("ok")
	})

	ctx := httpx.WithPrincipal(context.Background(), owner)
	designer, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Designer", SpaceID: space.ID, Description: "视觉设计", EnableMemory: true})
	backend, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Backend", SpaceID: space.ID, Description: "后端架构", EnableMemory: true})
	_, bindings, _ := h.zakuraSpaceRoster(ctx, owner, space.ID)
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "产品设计群", "", []string{designer.ID, backend.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// Step A: Alice posts in Group Chat. Backend replies; Designer stays SILENT (lurks).
	if _, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "u-lurk-1", "下周五发布 v2.0，品牌主色调我们定为珊瑚橙 #FF6B4A！", "", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		evs, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 20)
		mems, _ := store.ListMemories(ctx, "tenant", designer.ID, "", "", 50)
		hasBackendReply := false
		for _, e := range evs {
			if e.Type == "bot_message" && e.SenderID == backend.ID {
				hasBackendReply = true
			}
		}
		if hasBackendReply && len(mems) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Verify rolling group summary AND silent lurker observation memory on Designer!
	refreshedGroup, err := store.GetBotGroup(ctx, "tenant", group.ID)
	if err != nil || !strings.Contains(refreshedGroup.ContextSummary, "#FF6B4A") {
		t.Fatalf("expected rolling group context_summary to capture #FF6B4A, got %q err=%v", refreshedGroup.ContextSummary, err)
	}
	designerMems, _ := store.ListMemories(ctx, "tenant", designer.ID, "", "", 50)
	foundObserved := false
	for _, m := range designerMems {
		if m.Source == "group_observation" && strings.Contains(m.Content, "#FF6B4A") {
			foundObserved = true
			break
		}
	}
	if !foundObserved {
		t.Fatalf("expected lurking Designer to record group_observation memory of #FF6B4A, got %+v", designerMems)
	}

	// Step B: Alice opens 1-on-1 Private DM with Designer and asks about what was decided in the group + asks to post back to the group!
	designerDMSessionID, err := h.zakuraBotSession(ctx, owner, designer.ID, bindings[designer.ID])
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = h.service.Start(ctx, TurnRequest{
		Tenant:    "tenant",
		Agent:     designer.ID,
		Session:   designerDMSessionID,
		Content:   "刚才群里定的品牌主色调是什么？帮我把确认结果发回产品设计群并 @Backend",
		MessageID: "dm-continuity-1",
		UserID:    owner.UserID,
		UserName:  "Alice",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wait for: Designer's chat_group_send -> Group event (`via: dm_bridge`) -> Backend wakes up in group -> Backend calls chat_dm (into Alice's 1-on-1 DM with Backend!) + chat_reply in group!
	backendDMSessionID, err := h.zakuraBotSession(ctx, owner, backend.ID, bindings[backend.ID])
	if err != nil {
		t.Fatal(err)
	}
	var backendDMMessages []Event
	var bridgedGroupEvent *BotGroupEvent
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evs, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 50)
		bridgedGroupEvent = nil
		backendAckInGroup := false
		for i := range evs {
			if evs[i].Type == "bot_message" && evs[i].SenderID == designer.ID {
				bridgedGroupEvent = &evs[i]
			}
			if evs[i].Type == "bot_message" && evs[i].SenderID == backend.ID && evs[i].Seq > 3 {
				backendAckInGroup = true
			}
		}
		dmEvs, _ := store.ListEvents(ctx, "tenant", backend.ID, backendDMSessionID, 0, 20)
		backendDMMessages = nil
		for _, e := range dmEvs {
			if e.Type == "bot_message" {
				backendDMMessages = append(backendDMMessages, e)
			}
		}
		if bridgedGroupEvent != nil && backendAckInGroup && len(backendDMMessages) >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	dmPrompt := capturedDesignerDMPrompt
	mu.Unlock()
	if !strings.Contains(dmPrompt, "共同群聊列表") || !strings.Contains(dmPrompt, "产品设计群") || !strings.Contains(dmPrompt, "#FF6B4A") || !strings.Contains(dmPrompt, "跨会话关系印象") {
		t.Fatalf("expected Designer's 1-on-1 DM prompt to contain shared group topology, unified user relationship, and observed #FF6B4A context, got:\n%s", dmPrompt)
	}
	if bridgedGroupEvent == nil {
		t.Fatalf("expected Designer's chat_group_send from 1-on-1 DM to post into group %s", group.ID)
	}
	var bridgePayload map[string]any
	_ = json.Unmarshal(bridgedGroupEvent.Payload, &bridgePayload)
	if gwStr(bridgePayload["via"]) != "dm_bridge" {
		t.Fatalf("expected bridged group message to carry via=dm_bridge metadata, got %#v", bridgePayload)
	}
	if len(backendDMMessages) != 1 || !strings.Contains(string(backendDMMessages[0].Payload), "ENV_SECRET_KEY") {
		t.Fatalf("expected Backend's chat_dm from group turn to deliver private template into Alice's 1-on-1 DM session, got %+v", backendDMMessages)
	}
}

func TestReasoningModelImpulseAddressingAndQuoteSuppression(t *testing.T) {
	var mu sync.Mutex
	var maxTokensSeen float64
	spokeTurns := map[string]int{}

	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		sys := extractPromptSystem(reqBody)
		if _, hasTools := reqBody["tools"]; !hasTools && strings.Contains(sys, "独立 Bot 成员") {
			mu.Lock()
			if mt, ok := reqBody["max_tokens"].(float64); ok {
				maxTokensSeen = mt
			}
			mu.Unlock()
			// Simulate a reasoning model returning reasoning_content alongside JSON decision
			resp, _ := json.Marshal(map[string]any{
				"id":    "cmpl-reason",
				"model": "mock-deepseek-reasoner",
				"choices": []map[string]any{{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]any{
						"role":              "assistant",
						"reasoning_content": strings.Repeat("thinking about who should answer... ", 12),
						"content":           `{"decision":"silent","relevance":0.1}`,
					},
				}},
			})
			return string(resp)
		}

		// If the last message in reqBody is a tool result, finish the turn cleanly.
		if rawMsgs, ok := reqBody["messages"].([]any); ok && len(rawMsgs) > 0 {
			if lastMsg, ok := rawMsgs[len(rawMsgs)-1].(map[string]any); ok && lastMsg["role"] == "tool" {
				return textCompletion("done")
			}
		}

		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(sys, "独立成员「Zakura」") && spokeTurns["Zakura"] == 0 {
			spokeTurns["Zakura"]++
			return toolCallCompletion("zk-1", "chat_reply", map[string]any{
				"text":             "记住了，问 1 答 114514！",
				"replyToMessageId": "m-zk-1", // adjacent quote -> must be auto-suppressed!
			})
		}
		if strings.Contains(sys, "独立成员「新 Agent」") {
			spokeTurns["新 Agent"]++
			if spokeTurns["新 Agent"] == 1 {
				return toolCallCompletion("na-1", "chat_reply", map[string]any{
					"text":             "喵～我也记住回复 676767 啦！",
					"replyToMessageId": "m-other-1", // adjacent quote -> must be auto-suppressed!
				})
			}
			if spokeTurns["新 Agent"] == 2 {
				return toolCallCompletion("na-2", "chat_reply", map[string]any{
					"text":             "喵～我在呢！刚才第一条消息我也看到啦！",
					"replyToMessageId": "m-zk-1", // old message (>=3 conversational messages earlier) -> must be KEPT!
				})
			}
		}
		return textCompletion("done")
	})

	ctx := httpx.WithPrincipal(context.Background(), owner)
	zakuraBot, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "Zakura", SpaceID: space.ID, Description: "默认助手"})
	newBot, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "新 Agent", SpaceID: space.ID, Description: "负责喵喵叫"})
	_, bindings, _ := h.zakuraSpaceRoster(ctx, owner, space.ID)
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "测试群", "", []string{zakuraBot.ID, newBot.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Plain-text name call without @: "zakura记住..." wakes Zakura, and its adjacent replyToMessageId is suppressed!
	if _, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "m-zk-1", "zakura记住当我问你1时你就说114514", "", nil); err != nil {
		t.Fatal(err)
	}
	waitForGroupBotMessages := func(want int) []BotGroupEvent {
		deadline := time.Now().Add(4 * time.Second)
		var out []BotGroupEvent
		for time.Now().Before(deadline) {
			evs, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 50)
			out = nil
			for _, e := range evs {
				if e.Type == "bot_message" {
					out = append(out, e)
				}
			}
			if len(out) >= want {
				return out
			}
			time.Sleep(25 * time.Millisecond)
		}
		return out
	}

	msgs := waitForGroupBotMessages(1)
	if len(msgs) != 1 || msgs[0].SenderID != zakuraBot.ID {
		t.Fatalf("expected Zakura to wake on natural name call, got %+v", msgs)
	}
	if msgs[0].ReplyToMessageID != nil {
		t.Fatalf("expected redundant adjacent replyToMessageId to be suppressed, got %v", *msgs[0].ReplyToMessageID)
	}

	// 2. Deictic peer reference: "另一个记住回复676767" wakes the SECOND bot ("新 Agent") rather than Zakura!
	if _, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "m-other-1", "另一个记住回复676767", "", nil); err != nil {
		t.Fatal(err)
	}
	msgs = waitForGroupBotMessages(2)
	if len(msgs) != 2 || msgs[1].SenderID != newBot.ID {
		t.Fatalf("expected deictic '另一个' to wake 新 Agent (#2), got %+v", msgs)
	}
	if msgs[1].ReplyToMessageID != nil {
		t.Fatalf("expected adjacent quote on m-other-1 to be suppressed, got %v", *msgs[1].ReplyToMessageID)
	}

	// 3. Space/case-insensitive plain name call: "我说新agent你人呢" wakes "新 Agent", and quoting old m-zk-1 (>=3 messages back) IS preserved!
	if _, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "m-call-na", "我说新agent你人呢", "", nil); err != nil {
		t.Fatal(err)
	}
	msgs = waitForGroupBotMessages(3)
	if len(msgs) != 3 || msgs[2].SenderID != newBot.ID {
		t.Fatalf("expected compact plain-name '新agent' to wake '新 Agent', got %+v", msgs)
	}
	if msgs[2].ReplyToMessageID == nil || *msgs[2].ReplyToMessageID != "m-zk-1" {
		t.Fatalf("expected quote of older message m-zk-1 (>=3 turns ago) to be preserved for click-to-jump, got %v", msgs[2].ReplyToMessageID)
	}

	mu.Lock()
	seenTokens := maxTokensSeen
	mu.Unlock()
	if seenTokens > 0 && seenTokens < 1000 {
		t.Fatalf("expected impulse max_tokens >= 1000 for reasoning models, got %v", seenTokens)
	}
}

func TestBotToBotPrivateDiscussionAndLongTermMultiHopMessaging(t *testing.T) {
	var mu sync.Mutex
	seenSyncReply := ""

	h, store, space, owner, _ := newInMemoryGroupHarness(t, func(reqBody map[string]any) string {
		sys := extractPromptSystem(reqBody)
		if _, hasTools := reqBody["tools"]; !hasTools && strings.Contains(sys, "独立 Bot 成员") {
			return textCompletion(`{"decision":"silent","relevance":0.1}`)
		}
		rawMsgs, _ := reqBody["messages"].([]any)
		var lastRole, lastText string
		if len(rawMsgs) > 0 {
			if lastMsg, ok := rawMsgs[len(rawMsgs)-1].(map[string]any); ok {
				lastRole, _ = lastMsg["role"].(string)
				lastText, _ = lastMsg["content"].(string)
			}
		}

		// 1. Synchronous group private discussion lead (Zakura):
		// Round 1: calls bot_talk(target="新agent", wait=true)
		// Round 2: receives 新 Agent's reply directly in tool result, sends a conclude:true note, and posts final consensus via chat_reply!
		if strings.Contains(sys, "「Zakura」") && strings.Contains(sys, "去中心化群聊") {
			if lastRole == "tool" {
				if strings.Contains(lastText, `"replied":true`) && strings.Contains(lastText, "独立执行+L1沙箱") {
					mu.Lock()
					seenSyncReply = lastText
					mu.Unlock()
					return toolCallCompletion("zk-conclude-1", "bot_talk", map[string]any{
						"target":   "新 Agent",
						"message":  "收到你的 L1 沙箱与按副作用审批方案，我这就把合并结论发群里。",
						"conclude": true,
					})
				}
				if strings.Contains(lastText, `"concluded":true`) {
					return toolCallCompletion("zk-final-grp", "chat_reply", map[string]any{
						"text": "我们私下对齐完啦：默认独立执行 + L1 沙箱 + 按能力升级与不可逆副作用审批。",
					})
				}
				return textCompletion("done")
			}
			return toolCallCompletion("zk-discuss-1", "bot_talk", map[string]any{
				"target":  "新agent",
				"message": "Sun 让我们讨论 bash 工具设计，我建议结构化返回 + 超时杀进程组，你怎么看持久会话与沙箱？",
				"wait":    true,
			})
		}

		// 2. Peer thread turns for both bots (supports BOTH synchronous Round 1 AND 4-hop autonomous async chain!)
		if strings.Contains(sys, "同伴 Bot 私下协作会话") {
			if lastRole == "tool" {
				return textCompletion("peer step done")
			}
			// Match against the MOST RECENT user message in rawMsgs so later hops in the same
			// persistent peer thread dispatch on the newest incoming peer message!
			latestUser := ""
			for i := len(rawMsgs) - 1; i >= 0; i-- {
				m, _ := rawMsgs[i].(map[string]any)
				if r, _ := m["role"].(string); r == "user" {
					c, _ := m["content"].(string)
					if strings.HasPrefix(strings.TrimSpace(c), "[本轮上下文]") {
						continue
					}
					latestUser = c
					break
				}
			}
			switch {
			case strings.Contains(latestUser, "你怎么看持久会话与沙箱"):
				return toolCallCompletion("na-peer-sync-1", "chat_reply", map[string]any{
					"text": "喵～我建议独立执行+L1沙箱+按副作用审批，不搞长驻隐式 shell！",
				})
			case strings.Contains(latestUser, "HOP1_LONG_TERM_PING"):
				return toolCallCompletion("na-hop-2", "chat_reply", map[string]any{
					"text": "HOP2_ACK_FROM_NEW_AGENT",
				})
			case strings.Contains(latestUser, "HOP2_ACK_FROM_NEW_AGENT"):
				// Hop 3! Previously chat_reply was DISABLED here ("tool chat_reply is disabled for this run")!
				return toolCallCompletion("zk-hop-3", "chat_reply", map[string]any{
					"text": "HOP3_COUNTER_PROPOSAL_FROM_ZAKURA",
				})
			case strings.Contains(latestUser, "HOP3_COUNTER_PROPOSAL_FROM_ZAKURA"):
				// Hop 4! Multi-round continues cleanly, and 新 Agent posts final note to shared group!
				return toolCallCompletion("na-hop-4-grp", "chat_group_send", map[string]any{
					"text": "【长期协作同步】已完成 4 轮后台对齐 ✅",
				})
			}
			return toolCallCompletion("peer-skip", "chat_skip", map[string]any{"reason": "aligned"})
		}

		// 3. Autonomous routine / background session on Zakura (NO signed-in HTTP user principal!)
		if strings.Contains(sys, "「Zakura」") {
			if lastRole == "tool" {
				return textCompletion("routine dispatched")
			}
			for i := len(rawMsgs) - 1; i >= 0; i-- {
				m, _ := rawMsgs[i].(map[string]any)
				if c, _ := m["content"].(string); strings.Contains(c, "TRIGGER_ROUTINE_PEER_CHAIN") {
					return toolCallCompletion("zk-hop-1", "bot_talk", map[string]any{
						"target":  "新 Agent",
						"message": "HOP1_LONG_TERM_PING",
						"wait":    false,
					})
				}
			}
		}

		return textCompletion("ok")
	})

	ctx := httpx.WithPrincipal(context.Background(), owner)
	zakuraBot, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Zakura", SpaceID: space.ID, EnableMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	newBot, err := store.CreateAgent(ctx, "tenant", Agent{Name: "新 Agent", SpaceID: space.ID, Description: "负责喵喵叫", EnableMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	_, bindings, err := h.zakuraSpaceRoster(ctx, owner, space.ID)
	if err != nil {
		t.Fatal(err)
	}
	group, err := h.createDecentralizedBotGroup(ctx, "tenant", space.ID, owner.UserID, "架构讨论群", "", []string{zakuraBot.ID, newBot.ID}, bindings)
	if err != nil {
		t.Fatal(err)
	}

	// --- PART A: Group "你们俩私下讨论下..." synchronous multi-round private discussion ---
	if _, _, err := h.sendGroupUserMessage(ctx, owner, group.ID, "u-priv-1", "你们俩私下讨论下，然后把结果给我，对于agent的bash工具设计，怎么做是最好的", "", nil); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(8 * time.Second)
	var botMsgs []BotGroupEvent
	sawZakuraDiscussing := false
	sawNewAgentDiscussing := false
	for time.Now().Before(deadline) {
		evs, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 100)
		botMsgs = nil
		for _, e := range evs {
			if e.Type == "bot_message" {
				botMsgs = append(botMsgs, e)
			}
			if e.Type == "group_activity" {
				var p map[string]any
				_ = json.Unmarshal(e.Payload, &p)
				if gwStr(p["mood"]) == "discussing" && p["active"] == true {
					if e.SenderID == zakuraBot.ID {
						sawZakuraDiscussing = true
					}
					if e.SenderID == newBot.ID {
						sawNewAgentDiscussing = true
					}
				}
			}
		}
		if len(botMsgs) >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if len(botMsgs) != 1 || botMsgs[0].SenderID != zakuraBot.ID {
		t.Fatalf("expected single unified group conclusion after private discussion, got %d messages: %+v", len(botMsgs), botMsgs)
	}
	if !sawZakuraDiscussing || !sawNewAgentDiscussing {
		t.Fatalf("expected BOTH bots to broadcast live 'discussing' activity in group UI (zakura=%v, newAgent=%v)", sawZakuraDiscussing, sawNewAgentDiscussing)
	}
	mu.Lock()
	gotSync := seenSyncReply
	mu.Unlock()
	if !strings.Contains(gotSync, "独立执行+L1沙箱") {
		t.Fatalf("expected bot_talk(wait=true) to return peer reply directly without sleep, got %q", gotSync)
	}

	// Verify bilateral peer transcripts via get_messages(peer_agent=...) AND search_sessions!
	zkReadRaw, err := h.runGetMessages(ctx, "tenant", zakuraBot.ID, "", mustJSON(map[string]any{"peer_agent": "新agent"}))
	if err != nil {
		t.Fatalf("Zakura get_messages(peer_agent='新agent') failed: %v", err)
	}
	if !strings.Contains(string(zkReadRaw), "你怎么看持久会话与沙箱") || !strings.Contains(string(zkReadRaw), "独立执行+L1沙箱") || !strings.Contains(string(zkReadRaw), "收到你的 L1 沙箱") {
		t.Fatalf("Zakura bilateral peer transcript incomplete: %s", zkReadRaw)
	}

	naReadRaw, err := h.runGetMessages(ctx, "tenant", newBot.ID, "", mustJSON(map[string]any{"peer_agent": "Zakura"}))
	if err != nil {
		t.Fatalf("新 Agent get_messages(peer_agent='Zakura') failed: %v", err)
	}
	if !strings.Contains(string(naReadRaw), "你怎么看持久会话与沙箱") || !strings.Contains(string(naReadRaw), "独立执行+L1沙箱") || !strings.Contains(string(naReadRaw), "收到你的 L1 沙箱") {
		t.Fatalf("新 Agent bilateral peer transcript incomplete: %s", naReadRaw)
	}

	// Verify get_messages(source="group") without session_id inside a group member session resolves origin.GroupID!
	zkGrpSess, _, _, err := store.ensureGroupMemberCursor(ctx, "tenant", group, zakuraBot.ID)
	if err != nil {
		t.Fatal(err)
	}
	grpMsgsRaw, err := h.runGetMessages(ctx, "tenant", zakuraBot.ID, zkGrpSess, mustJSON(map[string]any{"source": "group", "limit": 10}))
	if err != nil || !strings.Contains(string(grpMsgsRaw), "我们私下对齐完啦") {
		t.Fatalf("expected get_messages(source='group') without session_id in grpsess to succeed, got %s err=%v", grpMsgsRaw, err)
	}

	// Verify search_sessions finds peer agent_message events!
	searchRaw, err := h.runSearchSessions(ctx, "tenant", newBot.ID, map[string]any{"query": "持久会话与沙箱", "kind": "message"})
	if err != nil || !strings.Contains(string(searchRaw), "peer-") {
		t.Fatalf("expected search_sessions(kind='message') to index peer agent_message, got %s err=%v", searchRaw, err)
	}

	// Verify cross-chat digest surfaces recent private peer discussions!
	zkSessObj, err := store.GetSession(ctx, "tenant", zakuraBot.ID, zkGrpSess)
	if err != nil {
		t.Fatal(err)
	}
	digest := h.buildCrossChatDigest(ctx, "tenant", zakuraBot.ID, zkSessObj, owner.UserID)
	if !strings.Contains(digest, "与同伴 Bot「新 Agent」的私聊") {
		t.Fatalf("expected cross-chat digest to include recent peer discussion, got:\n%s", digest)
	}

	// --- PART B: Long-term multi-hop autonomous messaging WITHOUT signed-in HTTP user principal (e.g. Routine/Cron) ---
	routineSess, err := store.CreateSession(context.Background(), "tenant", "", zakuraBot.ID, Session{Kind: "system", Title: "Automation: schedule"})
	if err != nil {
		t.Fatal(err)
	}
	// Notice context.Background() has NO httpx.Principal!
	if _, _, err := h.service.Start(context.Background(), TurnRequest{
		Tenant:  "tenant",
		Agent:   zakuraBot.ID,
		Session: routineSess.ID,
		Content: "TRIGGER_ROUTINE_PEER_CHAIN",
	}); err != nil {
		t.Fatalf("start autonomous routine turn: %v", err)
	}

	// Wait for 4-hop chain (Zakura hop1 -> 新 Agent hop2 -> Zakura hop3 -> 新 Agent hop4 -> chat_group_send into group!)
	deadline = time.Now().Add(8 * time.Second)
	foundFourHopGroupSync := false
	for time.Now().Before(deadline) {
		evs, _, _ := store.ListGroupEvents(ctx, "tenant", group.ID, 0, 0, 120)
		for _, e := range evs {
			if e.Type == "bot_message" && strings.Contains(string(e.Payload), "已完成 4 轮后台对齐") {
				foundFourHopGroupSync = true
				break
			}
		}
		if foundFourHopGroupSync {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !foundFourHopGroupSync {
		naAfter, _ := h.runGetMessages(ctx, "tenant", newBot.ID, "", mustJSON(map[string]any{"peer_agent": "Zakura"}))
		zkAfter, _ := h.runGetMessages(ctx, "tenant", zakuraBot.ID, "", mustJSON(map[string]any{"peer_agent": "新 Agent"}))
		t.Fatalf("expected 4-hop autonomous bot-to-bot chain without user principal to complete and post to group!\nnewBot peer msgs: %s\nzakura peer msgs: %s", naAfter, zkAfter)
	}

	// --- PART C: Simultaneous cross-talk rendezvous cycle detector (zero deadlock!) ---
	w1, rev1, cyc1 := peerCoordinator.tryRegisterWaiter("w-test-1", "tenant", zakuraBot.ID, newBot.ID)
	if w1 == nil || rev1 || cyc1 {
		t.Fatalf("expected first waiter registration to succeed: w=%v rev=%v cyc=%v", w1, rev1, cyc1)
	}
	defer peerCoordinator.unregister("w-test-1")
	w2, rev2, cyc2 := peerCoordinator.tryRegisterWaiter("w-test-2", "tenant", newBot.ID, zakuraBot.ID)
	if w2 != nil || !rev2 || !cyc2 {
		t.Fatalf("expected reverse waiter registration to detect simultaneous reverse wait without deadlocking: w=%v rev=%v cyc=%v", w2, rev2, cyc2)
	}
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}
