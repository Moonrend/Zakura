// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

type acpCallerHarness struct {
	h     *handler
	rt    *acpLiveRuntime
	ctx   context.Context
	p     httpx.Principal
	space string
}

func newACPCallerHarness(t *testing.T) acpCallerHarness {
	t.Helper()
	h, rt, _ := acpMCPFixture(t)
	acpMCPDescriptor(t, rt)
	grant := h.acp.mcpGrants[rt.mcpGrantHash]
	p, err := rt.currentMCPActor(context.Background(), grant.actor, grant.persistedActor)
	if err != nil {
		t.Fatal(err)
	}
	ctx := withACPMCPCaller(httpx.WithPrincipal(context.Background(), p), rt.mcpCaller(grant))
	return acpCallerHarness{h: h, rt: rt, ctx: ctx, p: p, space: rt.spaceID}
}

func (x acpCallerHarness) call(t *testing.T, name string, args any) (json.RawMessage, error) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil).WithContext(x.ctx)
	raw, _ := json.Marshal(args)
	return x.h.callMCPBuiltin(r, x.p, x.space, name, raw)
}

func toolsByName(t *testing.T, tools []agentTool, err error) map[string]agentTool {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]agentTool{}
	for _, tool := range tools {
		out[tool.Name] = tool
	}
	return out
}

func toolCode(err error) string {
	var coded toolCodedError
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

func TestMCPCallerExposurePerCallerType(t *testing.T) {
	x := newACPCallerHarness(t)
	acpList, acpErr := x.h.mcpBuiltinTools(x.ctx, x.p, x.space)
	acp := toolsByName(t, acpList, acpErr)
	plainPrincipal := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: x.space, APIKeyScopes: `["mcp"]`}
	plainList, plainErr := x.h.mcpBuiltinTools(httpx.WithPrincipal(context.Background(), plainPrincipal), plainPrincipal, x.space)
	plain := toolsByName(t, plainList, plainErr)
	for _, name := range []string{"space_bots", "delegate_agent", "acp_task", "acp_agents"} {
		if _, ok := acp[name]; !ok {
			t.Fatalf("ACP caller misses %s", name)
		}
		if _, ok := plain[name]; ok {
			t.Fatalf("plain Space MCP connection got %s", name)
		}
	}
	// acp_task needs a running ACP turn and refuses outside one.
	if _, err := x.call(t, "acp_task", map[string]any{"action": "list"}); !errors.Is(err, errACPTaskNoTurn) {
		t.Fatalf("acp_task outside a turn: %v", err)
	}
	if _, ok := acp["list_computers"]; ok {
		t.Fatal("ACP caller sees list_computers")
	}
	if _, ok := plain["list_computers"]; !ok {
		t.Fatal("plain connection lost list_computers")
	}
	if _, ok := acp["shell_exec"].InputSchema["properties"].(map[string]any)["computerId"]; ok {
		t.Fatal("ACP shell_exec still offers computerId")
	}
	if _, ok := plain["shell_exec"].InputSchema["properties"].(map[string]any)["computerId"]; !ok {
		t.Fatal("plain shell_exec lost computerId")
	}
	if _, ok := acp["delegate_agent"].InputSchema["properties"].(map[string]any)["childSessionId"]; !ok {
		t.Fatal("ACP delegate_agent has no wait/status form")
	}
	if _, ok := plain["acp_agents"]; ok {
		t.Fatal("acp_agents on a plain connection")
	}
	// The plain connection cannot reach the ACP-only tools by name either.
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil).WithContext(httpx.WithPrincipal(context.Background(), plainPrincipal))
	if _, err := x.h.callMCPBuiltin(r, plainPrincipal, x.space, "space_bots", json.RawMessage(`{"action":"list"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain space_bots: %v", err)
	}
}

func TestMCPCallerComputerIDRejected(t *testing.T) {
	x := newACPCallerHarness(t)
	_, err := x.call(t, "shell_exec", map[string]any{"command": "pwd", "computerId": "anything"})
	if toolCode(err) != codeACPComputerFixed {
		t.Fatalf("computerId accepted for ACP caller: %v", err)
	}
	if !strings.Contains(err.Error(), "主电脑") {
		t.Fatalf("message: %v", err)
	}
	if _, err := x.call(t, "list_computers", map[string]any{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list_computers callable: %v", err)
	}
}

func setSpaceApprovals(t *testing.T, h *handler, space string, approvals map[string]any) {
	t.Helper()
	if _, err := h.store.mutateSpaceConfig(context.Background(), "tenant", space, func(cfg map[string]any) error {
		cfg["approvals"] = approvals
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMCPCallerApprovalGoesThroughConversation(t *testing.T) {
	x := newACPCallerHarness(t)
	setSpaceApprovals(t, x.h, x.space, map[string]any{"policy": "always_ask"})
	settle := func(decision string) error {
		t.Helper()
		type result struct{ err error }
		done := make(chan result, 1)
		go func() {
			_, err := x.call(t, "acp_agents", map[string]any{"action": "list"})
			done <- result{err}
		}()
		var id string
		for deadline := time.Now().Add(5 * time.Second); id == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			var ids []string
			x.h.deps.Gorm.Table("agent_tool_approvals").Where("session_id=? AND status='pending' AND tool_name='acp_agents'", x.rt.sid).Pluck("id", &ids)
			if len(ids) == 1 {
				id = ids[0]
			}
		}
		if id == "" {
			t.Fatal("no approval card for the ACP conversation")
		}
		if err := x.h.store.settleApproval(context.Background(), "tenant", x.rt.agentID, x.rt.sid, id, decision, "test", false); err != nil {
			t.Fatal(err)
		}
		return (<-done).err
	}
	if err := settle("denied"); toolCode(err) != codeACPToolApprovalDenied {
		t.Fatalf("denied call: %v", err)
	}
	if err := settle("approved"); err != nil {
		t.Fatalf("approved call: %v", err)
	}
	setSpaceApprovals(t, x.h, x.space, map[string]any{"policy": "allow_all", "rules": []map[string]any{{"id": "r", "matcher": "acp_agents", "action": "deny"}}})
	var before int64
	x.h.deps.Gorm.Table("agent_tool_approvals").Count(&before)
	if _, err := x.call(t, "acp_agents", map[string]any{"action": "list"}); toolCode(err) != codeACPToolApprovalDenied || !strings.Contains(err.Error(), "审批策略") {
		t.Fatalf("deny rule did not refuse: %v", err)
	}
	var after int64
	x.h.deps.Gorm.Table("agent_tool_approvals").Count(&after)
	if after != before {
		t.Fatal("deny rule asked the user")
	}
}

func TestMCPCallerSpaceBots(t *testing.T) {
	x := newACPCallerHarness(t)
	raw, err := x.call(t, "space_bots", map[string]any{"action": "list"})
	if err != nil {
		t.Fatal(err)
	}
	var roster []map[string]any
	if json.Unmarshal(raw, &roster) != nil || len(roster) == 0 {
		t.Fatalf("roster %s", raw)
	}
	self := false
	for _, entry := range roster {
		self = self || entry["id"] == x.rt.agentID && entry["isSelf"] == true
	}
	if !self {
		t.Fatalf("calling Agent not marked as self: %s", raw)
	}
	// Bot management follows the caller's agents.manage permission.
	if _, err := x.h.deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{"agents.manage":"deny"}' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	if _, err := x.call(t, "space_bots", map[string]any{"action": "create", "name": "Helper"}); err == nil || !strings.Contains(err.Error(), "管理 Agent") {
		t.Fatalf("member without agents.manage created a bot: %v", err)
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{}' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	raw, err = x.call(t, "space_bots", map[string]any{"action": "create", "name": "Helper"})
	if err != nil || !strings.Contains(string(raw), "Helper") {
		t.Fatalf("member with the default agents.manage create: %s %v", raw, err)
	}
}

func TestMCPCallerPeerWaitBounded(t *testing.T) {
	old := mcpCallerWait
	mcpCallerWait = 45 * time.Second
	defer func() { mcpCallerWait = old }()
	for _, tc := range []struct{ in, want string }{
		{`{"action":"send","wait":true}`, `45`},
		{`{"action":"send","wait":true,"timeoutSeconds":240}`, `45`},
		{`{"action":"send","wait":true,"timeoutSeconds":10}`, `10`},
	} {
		out, err := boundMCPPeerWait(json.RawMessage(tc.in))
		if err != nil || !strings.Contains(string(out), `"timeoutSeconds":`+tc.want) {
			t.Fatalf("%s -> %s %v", tc.in, out, err)
		}
	}
	if out, _ := boundMCPPeerWait(json.RawMessage(`{"action":"list"}`)); string(out) != `{"action":"list"}` {
		t.Fatalf("list changed: %s", out)
	}
}

// startTestRun makes a running run with a live in-process record, like
// Service.Start does, without executing a model turn.
func startTestRun(t *testing.T, h *handler, agent, session string) (Run, *liveRun) {
	t.Helper()
	run, err := h.store.StartRunWith(context.Background(), "tenant", agent, session, runStartSpec{Content: "task"})
	if err != nil {
		t.Fatal(err)
	}
	return run, h.service.registerRun(run.ID, session, func() {})
}

func countStatements(h *handler) *atomic.Int64 {
	var n atomic.Int64
	count := func(*gorm.DB) { n.Add(1) }
	cb := h.deps.Gorm.Callback()
	name := "count:" + h.store.id()
	_ = cb.Query().After("gorm:query").Register(name+":query", count)
	_ = cb.Row().After("gorm:row").Register(name+":row", count)
	return &n
}

func TestDelegateWaitIsEventDrivenBoundedAndReleases(t *testing.T) {
	x := newACPCallerHarness(t)
	h := x.h
	child, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "Child", SpaceID: x.space})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.store.CreateSession(context.Background(), "tenant", "", child.ID, Session{Kind: "delegate"})
	if err != nil {
		t.Fatal(err)
	}
	baseline := runtime.NumGoroutine()

	// Finishes while waiting: returns at once, with a handful of reads.
	run, live := startTestRun(t, h, child.ID, sess.ID)
	statements := countStatements(h)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = h.store.FinishRun(context.Background(), "tenant", child.ID, sess.ID, run.ID, "completed", nil, map[string]any{})
		h.service.unregisterRun(live)
	}()
	started := time.Now()
	got, err := h.awaitRun(context.Background(), "tenant", child.ID, sess.ID, run.ID, 10*time.Second)
	if err != nil || got.Status != "completed" || time.Since(started) > 3*time.Second {
		t.Fatalf("wait: %+v %v after %v", got, err, time.Since(started))
	}
	if n := statements.Load(); n > 12 {
		t.Fatalf("waiting polled the database: %d statements", n)
	}

	// Still running at the bound: reports running.
	old := mcpCallerWait
	mcpCallerWait = 200 * time.Millisecond
	defer func() { mcpCallerWait = old }()
	run, live = startTestRun(t, h, child.ID, sess.ID)
	raw, err := h.delegatedResult(context.Background(), "tenant", delegatedChild{agent: child.ID, session: sess.ID, run: run.ID}, mcpCallerWait)
	if err != nil || !strings.Contains(string(raw), `"status":"running"`) {
		t.Fatalf("bounded wait: %s %v", raw, err)
	}

	// The caller goes away: the wait ends promptly and leaves nothing behind.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	started = time.Now()
	if _, err := h.awaitRun(ctx, "tenant", child.ID, sess.ID, run.ID, time.Minute); !errors.Is(err, context.Canceled) || time.Since(started) > 2*time.Second {
		t.Fatalf("disconnect: %v after %v", err, time.Since(started))
	}
	h.service.unregisterRun(live)
	time.Sleep(50 * time.Millisecond)
	if n := runtime.NumGoroutine(); n > baseline+2 {
		t.Fatalf("goroutines %d -> %d", baseline, n)
	}
}

func TestDelegateDepthAndOwnership(t *testing.T) {
	x := newACPCallerHarness(t)
	h := x.h
	child, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "Child", SpaceID: x.space})
	if err != nil {
		t.Fatal(err)
	}
	// A delegated session cannot delegate again.
	delegated, err := h.store.CreateSession(context.Background(), "tenant", "", child.ID, Session{Kind: "delegate"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runDelegateAgent(context.Background(), "tenant", child.ID, delegated.ID, "", json.RawMessage(`{"agent":"Agent","prompt":"go"}`)); err == nil || !strings.Contains(err.Error(), "delegated sessions") {
		t.Fatalf("second-level delegation allowed: %v", err)
	}
	// Only an ACP conversation may start one over MCP.
	chat, err := h.store.CreateSession(context.Background(), "tenant", "acp-user", x.rt.agentID, Session{Kind: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	caller, _ := acpMCPCallerFrom(x.ctx)
	caller.SessionID = chat.ID
	if _, err := h.runACPCallerDelegate(withACPMCPCaller(x.ctx, caller), caller, x.p, json.RawMessage(`{"agent":"Child","prompt":"go"}`)); toolCode(err) != codeACPDelegateDepth {
		t.Fatalf("non-ACP session delegated over MCP: %v", err)
	}
	// wait/status only reach children of this conversation.
	origin, _ := json.Marshal(botOrigin{Platform: "acp-delegate", ParentAgent: x.rt.agentID, ParentSession: "another-session", UserID: "acp-user"})
	foreign, err := h.store.CreateSession(context.Background(), "tenant", "", child.ID, Session{Kind: "delegate", Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	startTestRun(t, h, child.ID, foreign.ID)
	if _, err := x.call(t, "delegate_agent", map[string]any{"action": "status", "childSessionId": foreign.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign child readable: %v", err)
	}
	origin, _ = json.Marshal(botOrigin{Platform: "acp-delegate", ParentAgent: x.rt.agentID, ParentSession: x.rt.sid, UserID: "acp-user"})
	own, err := h.store.CreateSession(context.Background(), "tenant", "", child.ID, Session{Kind: "delegate", Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	_, live := startTestRun(t, h, child.ID, own.ID)
	defer h.service.unregisterRun(live)
	raw, err := x.call(t, "delegate_agent", map[string]any{"action": "status", "childSessionId": own.ID})
	if err != nil || !strings.Contains(string(raw), `"status":"running"`) {
		t.Fatalf("own child status: %s %v", raw, err)
	}
}
