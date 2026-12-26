// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func peerFixture(t *testing.T, model func(map[string]any) string) (*handler, context.Context, Agent, Agent, Session) {
	t.Helper()
	h, store, space, owner, _ := newInMemoryGroupHarness(t, model)
	ctx := httpx.WithPrincipal(context.Background(), owner)
	a, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Lead", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Reviewer", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, bindings, err := h.zakuraSpaceRoster(ctx, owner, space.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := runtimeTimeString(store.now())
	if err := h.deps.Gorm.Exec(`INSERT INTO space_projects(id,tenant_id,space_id,slug,name,created_at,updated_at) VALUES('p1','tenant',?,'one','One',?,?)`, space.ID, now, now).Error; err != nil {
		t.Fatal(err)
	}
	sess, err := h.openBotMain(ctx, owner, a.ID, bindings[a.ID], "one")
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.StartRun(ctx, "tenant", a.ID, sess.ID, "start", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return h, context.WithValue(ctx, computerRunKey{}, run.ID), a, b, sess
}

func TestPeerScopedDiscussionAndFollowUp(t *testing.T) {
	var calls atomic.Int32
	h, ctx, a, b, sess := peerFixture(t, func(req map[string]any) string {
		if !strings.Contains(extractPromptSystem(req), "同伴 Bot 私下协作会话") {
			return textCompletion("unexpected turn")
		}
		messages, _ := req["messages"].([]any)
		if len(messages) != 0 && messages[len(messages)-1].(map[string]any)["role"] == "tool" {
			return textCompletion("internal note after reply")
		}
		if calls.Add(1) == 1 {
			return toolCallCompletion("review-reply", "chat_reply", map[string]any{"text": "first answer"})
		}
		return textCompletion("second answer")
	})
	call := func(id, text, replyTo string) map[string]any {
		t.Helper()
		out, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, id, mustJSON(map[string]any{"target": b.ID, "message": text, "replyToMessageId": replyTo, "timeoutSeconds": 3}))
		if err != nil {
			t.Fatal(err)
		}
		var r map[string]any
		if json.Unmarshal(out, &r) != nil || r["sent"] != true {
			t.Fatalf("invalid receipt: %s", out)
		}
		return r
	}
	first := call("ask", "review my plan", "")
	if first["replied"] != true || first["reply"] != "first answer" || first["threadId"] != first["messageId"] {
		t.Fatalf("wrong reply: %v", first)
	}
	replay := call("ask", "review my plan", "")
	if replay["duplicate"] != true || replay["messageId"] != first["messageId"] {
		t.Fatalf("duplicate not recognized: %v", replay)
	}
	second := call("follow-up", "explain", first["replyId"].(string))
	if second["reply"] != "second answer" || second["threadId"] != first["threadId"] || second["replyToMessageId"] != first["replyId"] || second["peerSessionId"] != first["peerSessionId"] {
		t.Fatalf("missed correlation: %v", second)
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected wakes: %d", calls.Load())
	}
	if _, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "bogus", mustJSON(map[string]any{"target": b.ID, "message": "hidden", "replyToMessageId": "different-thread"})); err == nil {
		t.Fatal("unknown replyToMessageId accepted")
	}
	if _, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "ask", mustJSON(map[string]any{"target": b.ID, "message": "changed"})); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused ID must reject changed content: %v", err)
	}
	history, err := h.runGetMessages(ctx, "tenant", a.ID, sess.ID, mustJSON(map[string]any{"peer_agent": b.ID}))
	var transcript struct {
		Messages []struct{ MessageID, ThreadID, ReplyToMessageID, SenderAgentID, RecipientAgentID string }
	}
	if err != nil || json.Unmarshal(history, &transcript) != nil || len(transcript.Messages) != 4 {
		t.Fatalf("history: %s %v", history, err)
	}
	for i, msg := range transcript.Messages {
		if msg.ThreadID != first["messageId"] || msg.SenderAgentID != []string{a.ID, b.ID}[i%2] || msg.RecipientAgentID != []string{b.ID, a.ID}[i%2] || (i > 0 && msg.ReplyToMessageID != transcript.Messages[i-1].MessageID) {
			t.Fatalf("missing peer provenance: %s", history)
		}
	}
}

func TestPeerScopeIsolationAndDurablePassiveReceipt(t *testing.T) {
	h, ctx, a, b, sess := peerFixture(t, func(req map[string]any) string { return textCompletion("should not wake") })
	owner, _ := httpx.PrincipalFrom(ctx)
	input := mustJSON(map[string]any{"target": b.ID, "message": "project one private", "wait": true, "expectsReply": false})
	out, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "final", input)
	var receipt struct {
		MessageID, PeerSessionID string
		Concluded                bool
	}
	if err != nil || json.Unmarshal(out, &receipt) != nil || !receipt.Concluded {
		t.Fatalf("passive delivery: %s %v", out, err)
	}
	// New handler/service: idempotency must not depend on an in-memory waiter.
	restarted := &handler{deps: h.deps, store: h.store, service: NewService(h.store)}
	again, err := restarted.runBotTalk(ctx, "tenant", a.ID, sess.ID, "final", input)
	if err != nil || !strings.Contains(string(again), `"duplicate":true`) {
		t.Fatalf("durable receipt: %s %v", again, err)
	}
	project := "one"
	scope := peerScope{userID: owner.UserID, projectID: "p1", project: &project}
	inbox := scope.inboxID("tenant", a.SpaceID, a.ID, b.ID)
	for _, item := range []struct{ agent, id, kind string }{{a.ID, receipt.PeerSessionID, "bot_message"}, {b.ID, inbox, "agent_message"}} {
		peer, err := h.store.GetSession(ctx, "tenant", item.agent, item.id)
		o := sessionBotOrigin(peer)
		if err != nil || !o.BotMode || o.UserID != owner.UserID || o.ProjectID != "p1" || peer.Project == nil || *peer.Project != "one" || peer.ActiveRunID != nil {
			t.Fatalf("peer scope: %+v %v", peer, err)
		}
		events, err := h.store.ListEvents(ctx, "tenant", item.agent, item.id, 0, 10)
		if err != nil || len(events) != 1 || events[0].Type != item.kind || events[0].RunID != nil {
			t.Fatalf("expected one passive event, got %+v %v", events, err)
		}
	}
	if _, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: b.ID, Session: inbox, Content: "impersonate sender"}); err == nil {
		t.Fatal("client injected a peer turn")
	}
	_, bindings, err := h.zakuraSpaceRoster(ctx, owner, a.SpaceID)
	if err != nil {
		t.Fatal(err)
	}
	defaultMain, err := h.openBotMain(ctx, owner, a.ID, bindings[a.ID], "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runGetMessages(ctx, "tenant", a.ID, defaultMain.ID, mustJSON(map[string]any{"session_id": receipt.PeerSessionID})); err == nil {
		t.Fatal("explicit cross-project session accepted")
	}
	history, err := h.runGetMessages(ctx, "tenant", a.ID, defaultMain.ID, mustJSON(map[string]any{"peer_agent": b.ID}))
	if err != nil || strings.Contains(string(history), "project one private") || strings.Contains(string(history), receipt.PeerSessionID) {
		t.Fatalf("scope leak: %s %v", history, err)
	}
	now := runtimeTimeString(h.store.now())
	if err := h.deps.Gorm.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('bob-membership','tenant','user-bob','member','active',?,?)`, now, now).Error; err != nil {
		t.Fatal(err)
	}
	bob := httpx.Principal{TenantID: "tenant", UserID: "user-bob"}
	bobCtx := httpx.WithPrincipal(ctx, bob)
	bobMain, err := h.openBotMain(bobCtx, bob, a.ID, bindings[a.ID], "one")
	if err != nil {
		t.Fatal(err)
	}
	history, err = h.runGetMessages(bobCtx, "tenant", a.ID, bobMain.ID, mustJSON(map[string]any{"peer_agent": b.ID}))
	if err != nil || strings.Contains(string(history), "project one private") || strings.Contains(string(history), receipt.PeerSessionID) {
		t.Fatalf("user leak: %s %v", history, err)
	}
	for _, bad := range []context.Context{bobCtx, context.WithValue(ctx, computerRunKey{}, "wrong-run"), httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: owner.UserID, APIKey: true}), context.WithValue(context.Background(), computerRunKey{}, ctx.Value(computerRunKey{}))} {
		if _, err := h.runBotTalk(bad, "tenant", a.ID, sess.ID, "unauthorized", input); err == nil {
			t.Fatal("unauthorized sender accepted")
		}
	}
	if _, err := h.runSpaceBots(ctx, "tenant", a.ID, sess.ID, mustJSON(map[string]any{"action": "create", "name": "forbidden"})); err == nil {
		t.Fatal("scoped space_bots allowed management")
	}
	if err := h.deps.Gorm.Exec("DELETE FROM space_projects WHERE id='p1'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "deleted-project", input); err == nil {
		t.Fatal("sent from stale project")
	}
}

func TestPeerWaiterCorrelationAndCycles(t *testing.T) {
	c := peerWaitCoordinator{byID: map[string]*peerReplyWaiter{}}
	first, _, _ := c.tryRegisterWaiter("w1", "one", "a", "b")
	second, _, _ := c.tryRegisterWaiter("w2", "one", "a", "b")
	meta := peerTurnMeta{SenderAgentID: "a", RecipientAgentID: "b", SyncWaiterID: "w2"}
	if first == nil || second == nil || c.lookup("one", meta) != second || c.lookup("two", meta) != nil {
		t.Fatal("waiter correlation crossed a request or scope")
	}
	meta.SyncWaiterID = "expired"
	if c.lookup("one", meta) != nil {
		t.Fatal("late reply matched another request for the pair")
	}
	c.unregister("w1")
	if _, reverse, cycle := c.tryRegisterWaiter("w3", "one", "b", "a"); !reverse || !cycle {
		t.Fatal("removed live edge with first waiter")
	}
	if _, _, cycle := c.tryRegisterWaiter("w4", "two", "b", "a"); cycle {
		t.Fatal("unrelated project blocked by cycle")
	}
	c.tryRegisterWaiter("w5", "one", "b", "c")
	if _, reverse, cycle := c.tryRegisterWaiter("w6", "one", "c", "a"); reverse || !cycle {
		t.Fatal("missed transitive cycle")
	}
}

func TestPeerQueueVerifiesSenderAndInheritedPolicy(t *testing.T) {
	h, ctx, a, b, sess := peerFixture(t, func(req map[string]any) string { return textCompletion("unexpected wake") })
	ctx = context.WithValue(ctx, disabledToolsKey{}, map[string]bool{"memory_search": true})
	origin := sessionBotOrigin(sess)
	scope, err := h.store.peerScopeFor(ctx, "tenant", sess, origin)
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := h.store.ensurePeerInbox(ctx, "tenant", a, b.ID, scope)
	if err != nil {
		t.Fatal(err)
	}
	// Hold the recipient busy, so we can inspect and independently re-check
	// the durable pending message before starting its run.
	if _, err := h.store.StartRun(ctx, "tenant", b.ID, inbox, "busy", nil, nil); err != nil {
		t.Fatal(err)
	}
	input := mustJSON(map[string]any{"target": b.ID, "message": "check this", "wait": false, "idempotencyKey": "review-1"})
	first, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "request", input)
	if err != nil || !strings.Contains(string(first), `"queued":true`) {
		t.Fatalf("expected queued receipt: %s %v", first, err)
	}
	if err := h.store.FinishRun(ctx, "tenant", a.ID, sess.ID, ctx.Value(computerRunKey{}).(string), "completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	second, err := h.store.StartRun(ctx, "tenant", a.ID, sess.ID, "retry", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx = context.WithValue(ctx, computerRunKey{}, second.ID)
	replayed, err := h.runBotTalk(ctx, "tenant", a.ID, sess.ID, "retry", input)
	if err != nil || !strings.Contains(string(replayed), `"duplicate":true`) {
		t.Fatalf("expected same receipt across runs: %s %v", replayed, err)
	}
	items, err := h.store.PendingQueue(ctx, "tenant", b.ID, inbox)
	if err != nil || len(items) != 1 || !disabledToolSet(items[0].Options)["memory_search"] {
		t.Fatalf("bad queued message: %+v %v", items, err)
	}
	m := items[0]
	peer, err := h.store.GetSession(ctx, "tenant", b.ID, inbox)
	if err != nil {
		t.Fatal(err)
	}
	req := TurnRequest{Tenant: "tenant", Agent: b.ID, Session: inbox, MessageID: m.ID, Content: m.Content, UserID: m.UserID, Options: m.Options, fromBotQueue: true, internalBot: true}
	validate := func(req TurnRequest) error {
		return h.store.validatePeerAdmission(ctx, req, peer, sessionBotOrigin(peer))
	}
	if err := validate(req); err != nil {
		t.Fatalf("valid pending message denied: %v", err)
	}
	meta, _ := extractPeerMetaFromOptions(req.Options)
	forged := req
	forged.Options = marshalPeerOptions(context.Background(), meta)
	if validate(forged) == nil {
		t.Fatal("loss of disabled tools accepted")
	}
	forged = req
	forged.Content = "changed"
	if validate(forged) == nil {
		t.Fatal("forged message accepted")
	}
	if err := h.deps.Gorm.Exec("DELETE FROM agents WHERE id=?", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if validate(req) == nil {
		t.Fatal("deleted sender still authorized")
	}
}

func TestPeerAsyncPlainAnswerIsPassiveAndCorrelated(t *testing.T) {
	var calls atomic.Int32
	h, ctx, a, b, main := peerFixture(t, func(map[string]any) string { calls.Add(1); return textCompletion("review complete") })
	out, err := h.runBotTalk(ctx, "tenant", a.ID, main.ID, "async", raw(peerSendInput{Target: b.ID, Message: "check", Wait: new(bool)}))
	var sent struct{ MessageID string }
	if err != nil || json.Unmarshal(out, &sent) != nil || sent.MessageID == "" {
		t.Fatalf("send: %s %v", out, err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		history, err := h.runGetMessages(ctx, "tenant", a.ID, main.ID, raw(map[string]string{"peer_agent": b.ID}))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(history), "review complete") {
			if calls.Load() != 1 || !strings.Contains(string(history), `"replyToMessageId":"`+sent.MessageID+`"`) {
				t.Fatalf("extra wake or lost correlation: %s", history)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("missing asynchronous plain-text reply")
}

func TestPeerAsyncHopBudget(t *testing.T) {
	var calls atomic.Int32
	h, ctx, a, b, sess := peerFixture(t, func(req map[string]any) string {
		messages, _ := req["messages"].([]any)
		if len(messages) != 0 && messages[len(messages)-1].(map[string]any)["role"] == "tool" {
			return textCompletion("done")
		}
		calls.Add(1)
		return toolCallCompletion("reply", "chat_reply", map[string]any{"text": "continue"})
	})
	out, err := h.runBuiltinToolForSession(ctx, "tenant", a.ID, sess.ID, "start-chain", "space_bots", mustJSON(map[string]any{"action": "send", "target": b.ID, "message": "begin", "wait": false}))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		var active int64
		if err := h.deps.Gorm.Table("cloud_agent_sessions").Where("id LIKE 'peer-%' AND active_run_id IS NOT NULL").Count(&active).Error; err != nil {
			t.Fatal(err)
		}
		if active == 0 && calls.Load() >= maxPeerAutonomousHops {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if calls.Load() != maxPeerAutonomousHops {
		t.Fatalf("automatic runs = %d, initial receipt=%s", calls.Load(), out)
	}
	var count int64
	if err := h.deps.Gorm.Table("cloud_agent_events").Where("session_id LIKE 'peer-%' AND type='agent_message' AND run_id IS NULL").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("expected one final passive message, got %d %v", count, err)
	}
}
