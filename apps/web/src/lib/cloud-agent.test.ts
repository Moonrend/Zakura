import assert from "node:assert/strict";
import test from "node:test";
import { replayACPHistory } from "./acp-history";
import type { CloudAgentEvent } from "@zakura/shared";
import { buildConversationTurns, buildGatewayConversationTurns, eventsToTimeline, resolveToolApproval, listCloudSessions, getCloudSession, runlessInteractiveItems } from "./cloud-agent";

function event(type: CloudAgentEvent["type"], seq: number, payload: Record<string, unknown>): CloudAgentEvent {
  return { id: `event-${seq}`, sessionId: "session", runId: "run", seq, type, payload, createdAt: "2026-10-18T00:00:00Z" } as CloudAgentEvent;
}

test("ACP history keeps raw cursors and renders text, tools, terminal and usage once", () => {
  const events = [event("user_message",1,{messageId:"m",content:"hi"}),event("run_start",2,{replyToMessageId:"m"}),
    event("session_update",3,{sessionUpdate:"agent_message_chunk",content:{text:"before"}}),
    event("session_update",4,{sessionUpdate:"tool_call",toolCallId:"t",title:"test",rawInput:{command:"test"}}),
    event("session_update",5,{sessionUpdate:"tool_call_update",toolCallId:"t",status:"completed",rawOutput:"done"}),
    event("session_update",6,{sessionUpdate:"terminal_output_chunk",output:"a"}),
    event("session_update",7,{sessionUpdate:"terminal_output_chunk",output:"b"}),
    event("session_update",8,{sessionUpdate:"usage_update",used:15,size:100}),
    event("session_update",9,{sessionUpdate:"agent_message_chunk",content:{text:"after"}}),
    event("assistant_message",10,{content:"beforeafter",provider:"acp"}),event("run_end",11,{status:"completed"})];
  const replay = replayACPHistory(events);
  assert.equal(events[3]?.type,"session_update");
  assert.equal(replay.at(-1)?.seq,11);
  const items = buildConversationTurns(replay)[0]!.items;
  assert.deepEqual(items.filter(i=>i.kind==="assistant").map(i=>i.content),["before","after"]);
  assert.equal(items.find(i=>i.kind==="tool")?.call.resultText,"done");
  assert.equal(items.find(i=>i.kind==="terminal")?.content,"ab");
  assert.equal(items.find(i=>i.kind==="usage")?.used,15);
});

test("a truncated preceding turn does not hide the first complete turn", () => {
  const events = [event("assistant_delta",201,{messageId:"old",delta:"tail"}),
    { ...event("user_message",202,{parentRunId:"run",messageId:"m",content:"hello"}),runId:"new" },
    { ...event("run_start",203,{replyToMessageId:"m"}),runId:"new" }];
  assert.equal(buildConversationTurns(events)[0]?.activeRunId,"new");
});

test("bot replies and message wrappers replay separately with the original assistant event", () => {
  const events = [
    event("user_message", 1, { messageId: "user", content: "Hello", context: { prefix: "Sender: Ada", suffix: "Reply in bot" } }),
    event("run_start", 2, { replyToMessageId: "user" }),
    event("assistant_delta", 3, { messageId: "answer", delta: "Hi" }),
    event("assistant_message", 4, { messageId: "answer", content: "Hi" }),
    event("bot_message", 5, { messageId: "sent", sourceMessageId: "answer", content: "Hi", platform: "zakurabot", botName: "Scout", senderAgentId: "agent-scout" }),
  ];
  const turn = buildConversationTurns(events)[0]!;
  assert.equal(turn.message.content, "Hello");
  const user = turn.items.find(item => item.kind === "user");
  assert.deepEqual(user?.context, { prefix: "Sender: Ada", suffix: "Reply in bot" });
  assert.equal(turn.items.filter(item => item.kind === "assistant").length, 1);
  assert.equal(turn.items.filter(item => item.kind === "bot").length, 1);
  const botItem = turn.items.find(item => item.kind === "bot");
  assert.equal(botItem?.content, "Hi");
  assert.equal(botItem?.senderAgentId, "agent-scout");
  const legacy = eventsToTimeline([event("user_message", 1, { content: "Plain text" })]);
  assert.equal(legacy[0]?.kind, "user");
  if (legacy[0]?.kind === "user") assert.equal(legacy[0].context, undefined);
});

test("successful and failed delivery tool calls remain in traditional history", () => {
  const items = eventsToTimeline([
    event("tool_call_start", 1, { toolCallId: "sent", name: "chat_reply" }),
    event("bot_message", 2, { messageId: "bot", toolCallId: "sent", content: "Hello", platform: "zakurabot" }),
    event("tool_call_result", 3, { toolCallId: "sent", result: { sent: true } }),
    event("tool_call_start", 4, { toolCallId: "failed", name: "chat_reply" }),
    event("tool_call_result", 5, { toolCallId: "failed", isError: true, result: "Connection unavailable" }),
  ]);
  assert.equal(items.filter(item => item.kind === "bot").length, 1);
  assert.equal(items.filter(item => item.kind === "tool").length, 2);
  assert.equal(items.find(item => item.kind === "tool")?.id, "sent");
});

test("standard and ACP unified approvals replay through the same card", () => {
  for (const toolName of ["re_shell_exec", "acp:edit"]) {
    const items = eventsToTimeline([
      event("tool_approval_request", 1, { requestId: "request", toolCallId: "tool", toolName, argumentsJson: '{"command":"git status"}', reason: "policy_ask" }),
      event("tool_approval_resolved", 2, { requestId: "request", decision: "approved", decidedBy: "user" }),
    ]);
    assert.equal(items.length, 1);
    assert.equal(items[0]?.kind, "tool_approval");
    if (items[0]?.kind !== "tool_approval") return;
    assert.equal(items[0].argumentsJson, '{"command":"git status"}');
    assert.equal(items[0].resolved?.decision, "approved");
  }
});

test("legacy permission events remain readable but do not duplicate unified cards", () => {
  for (const reverse of [false, true]) {
    const legacy = event("permission_request", reverse ? 2 : 1, { requestId: "request", title: "Edit", options: [] });
    const unified = event("tool_approval_request", reverse ? 1 : 2, { requestId: "request", toolName: "edit", argumentsJson: "{}" });
    const items = eventsToTimeline(reverse ? [unified, legacy] : [legacy, unified]);
    assert.equal(items.length, 1);
    assert.equal(items[0]?.kind, "tool_approval");
  }
  const history = eventsToTimeline([event("permission_request", 1, { requestId: "old", options: [{ optionId: "once", kind: "allow_once", name: "允许" }] }), event("permission_resolved", 2, { requestId: "old", outcome: "selected", optionId: "once" })]);
  assert.equal(history[0]?.kind, "permission");
});

test("replayed approval requests do not reopen resolved cards", () => {
  const items = eventsToTimeline([
    event("tool_approval_request", 1, { requestId: "request", toolName: "edit" }),
    event("tool_approval_resolved", 2, { requestId: "request", decision: "denied" }),
    event("tool_approval_request", 3, { requestId: "request", toolName: "edit" }),
  ]);
  assert.equal(items.length, 1);
  assert.equal(items[0]?.kind, "tool_approval");
  if (items[0]?.kind === "tool_approval") assert.equal(items[0].resolved?.decision, "denied");
});

test("generated UI state replays by message, revision, block and selected run", () => {
  const snapshot = (quantity: number, revision: number, blockIndex = 0) => ({ messageId: "ui-a", blockIndex, catalogVersion: 1, contentHash: "hash", revision, state: { quantity } });
  const events = [
    event("user_message", 1, { messageId: "user", content: "calculator", parentRunId: null }),
    event("run_start", 2, { replyToMessageId: "user" }),
    event("assistant_message", 3, { messageId: "ui-a", content: "calculator A" }),
    { ...event("run_start", 4, { replyToMessageId: "user" }), runId: "variant" },
    { ...event("assistant_message", 5, { messageId: "ui-b", content: "calculator B" }), runId: "variant" },
    event("ui_state_updated", 6, snapshot(5, 2)),
    event("ui_state_updated", 7, snapshot(2, 1)),
    event("ui_state_updated", 8, snapshot(9, 1, 1)),
  ];
  const latest = buildConversationTurns(events)[0]!;
  assert.equal(latest.activeRunId, "variant");
  assert.equal(latest.items.find(item => item.kind === "assistant")?.uiStates, undefined);
  const selected = buildConversationTurns(events, { variantByMessage: { user: "run" } })[0]!;
  const ui = selected.items.find(item => item.kind === "assistant");
  assert.equal(ui?.kind, "assistant");
  if (ui?.kind !== "assistant") return;
  assert.equal(ui.uiStates?.[0]?.state.quantity, 5);
  assert.equal(ui.uiStates?.[1]?.state.quantity, 9);
  assert.equal(buildConversationTurns(events).length, 1);
  assert.equal(eventsToTimeline([...events, event("assistant_rollback", 9, { messageId: "ui-a" })]).filter(item => item.kind === "assistant" && item.id === "ui-a").length, 0);
});

test("forked UI state remains attached to its assistant without a run", () => {
  const events = [
    { ...event("user_message", 1, { messageId: "user", content: "calculator" }), runId: null },
    { ...event("assistant_message", 2, { messageId: "ui", content: "calculator" }), runId: null },
    { ...event("ui_state_updated", 3, { messageId: "ui", blockIndex: 0, catalogVersion: 1, contentHash: "hash", revision: 1, state: { quantity: 7 } }), runId: null },
  ];
  const turns = buildConversationTurns(events);
  assert.equal(turns.length, 1);
  const ui = turns[0]!.items.find(item => item.kind === "assistant");
  if (ui?.kind !== "assistant") throw new Error("UI missing");
  assert.equal(ui.uiStates?.[0]?.state.quantity, 7);
});

test("Gateway loops preserve every response, tool result and context across requests", () => {
  const turns = buildGatewayConversationTurns([
    event("context_sources", 1, { items: [{ kind: "other", title: "Instructions", content: "rules" }] }),
    event("user_message", 2, { messageId: "u1", content: "fix" }),
    event("run_start", 3, { replyToMessageId: "u1" }),
    event("assistant_delta", 4, { messageId: "a1", delta: "Checking" }),
    event("assistant_message", 5, { messageId: "a1", content: "Checking" }),
    event("tool_call_start", 6, { toolCallId: "call", name: "Read", arguments: "{}" }),
    event("run_end", 7, { status: "completed" }),
    { ...event("tool_call_result", 8, { toolCallId: "call", resultText: "found" }), runId: "next" },
    { ...event("assistant_message", 9, { messageId: "a2", content: "Fixed" }), runId: "next" },
    event("context_compacted", 10, { summary: "Tests fixed" }),
    event("user_message", 11, { messageId: "u2", content: "continue" }),
  ]);
  assert.equal(turns.length, 2);
  assert.deepEqual(turns[0]!.items.filter(item => item.kind === "assistant").map(item => item.content), ["Checking", "Fixed"]);
  const tool = turns[0]!.items.find(item => item.kind === "tool");
  assert.equal(tool?.call.resultText, "found");
  assert.equal(tool?.call.status, "done");
  assert.ok(turns[0]!.items.some(item => item.kind === "sources"));
  assert.ok(turns[0]!.items.some(item => item.kind === "compaction"));
});

test("Gateway final snapshots replace text flushed by a tool start", () => {
  const turns = buildGatewayConversationTurns([
    event("user_message", 1, { messageId: "u", content: "inspect" }),
    event("run_start", 2, { replyToMessageId: "u" }),
    event("assistant_delta", 3, { messageId: "a", delta: "Checking" }),
    event("tool_call_start", 4, { toolCallId: "call", name: "Read", arguments: '{"path":"file"}' }),
    event("assistant_message", 5, { messageId: "a", content: "Checking" }),
    event("run_end", 6, { status: "completed" }),
  ]);
  assert.equal(turns[0]?.items.filter(item => item.kind === "assistant").length, 1);
  assert.deepEqual(turns[0]?.items.map(item => item.kind), ["user", "assistant", "tool"]);
  assert.equal(turns[0]?.items.find(item => item.kind === "tool")?.call.arguments, '{"path":"file"}');
});

test("Gateway live responses retain their active run", () => {
  const events = [
    event("user_message", 1, { messageId: "user", content: "hello" }),
    event("run_start", 2, { replyToMessageId: "user" }),
    event("assistant_delta", 3, { messageId: "response", delta: "Live" }),
  ];
  assert.equal(buildGatewayConversationTurns(events)[0]?.activeRunId, "run");
  assert.equal(buildGatewayConversationTurns([...events, event("run_end", 4, { status: "completed" })])[0]?.activeRunId, null);
});

test("Gateway tail pages keep responses without a user anchor", () => {
  const response = event("assistant_message", 501, { messageId: "answer", content: "tail response" });
  const tail = buildGatewayConversationTurns([response]);
  assert.equal(tail.length, 1);
  assert.equal(tail[0]?.message.continue, true);
  assert.equal(tail[0]?.items[0]?.kind, "assistant");
  const withNext = buildGatewayConversationTurns([response, event("user_message", 502, { messageId: "next", content: "next turn" })]);
  assert.equal(withNext.length, 2);
  assert.equal(withNext[1]?.items.length, 1);
  const continuation = buildGatewayConversationTurns([event("user_message", 1, { messageId: "anchor", content: "客户端继续会话", continue: true }), response]);
  assert.equal(continuation[0]?.message.continue, true);
});

test("Gateway sessions use Space endpoints", async (t) => {
  const paths: string[] = [];
  t.mock.method(globalThis, "fetch", async (input: unknown) => { paths.push(String(input)); return Response.json({ sessions: [], events: [] }); });
  await listCloudSessions("gateway:space", { limit: 200 });
  await getCloudSession("gateway:space", "session");
  assert.deepEqual(paths, ["/api/spaces/space/gateway/sessions?limit=200", "/api/spaces/space/gateway/sessions/session?afterSeq=0"]);
});

test("one-time decisions use the standard durable approval endpoint", async (t) => {
  t.mock.method(globalThis, "fetch", async (input: unknown, init?: RequestInit) => {
    assert.equal(String(input), "/api/agents/agent/sessions/session/approvals");
    assert.equal(init?.method, "POST");
    assert.deepEqual(JSON.parse(String(init?.body)), { requestId: "request", decision: "approved", alwaysAllow: false });
    return Response.json({ ok: true });
  });
  await resolveToolApproval("agent", "session", { requestId: "request", decision: "approved", alwaysAllow: false });
});

test("ACP refusals, notices and compaction outcomes reach the timeline", () => {
  const refusedReply = eventsToTimeline([
    event("assistant_message", 1, { content: "不行", provider: "acp", stopReason: "refusal" }),
    event("run_end", 2, { status: "completed", result: { stopReason: "refusal" } }),
  ]);
  assert.equal(refusedReply.find((i) => i.kind === "assistant")?.kind === "assistant" && (refusedReply.find((i) => i.kind === "assistant") as { refused?: boolean }).refused, true);
  assert.equal(refusedReply.some((i) => i.kind === "refusal"), false);

  const silentRefusal = eventsToTimeline([event("run_end", 1, { status: "completed", result: { stopReason: "refusal" } })]);
  assert.equal(silentRefusal.filter((i) => i.kind === "refusal").length, 1);

  const notice = eventsToTimeline([event("run_log", 1, { level: "warn", message: "额度快用完了", data: { source: "acp-notice", severity: "warning" } })]);
  assert.deepEqual(notice.map((i) => i.kind === "notice" ? [i.message, i.severity] : null), [["额度快用完了", "warning"]]);

  const compaction = eventsToTimeline([
    event("context_compacting", 1, { phase: "summarizing", source: "auto", provider: "acp", compactionId: "c" }),
    event("context_compacted", 2, { source: "auto", provider: "acp", compactionId: "c", status: "cancelled", failed: true, summary: "", error: "用户取消" }),
  ]).filter((i) => i.kind === "compaction");
  assert.equal(compaction.length, 1);
  const done = compaction[0]!;
  assert.ok(done.kind === "compaction" && !done.active && done.provider === "acp" && done.status === "cancelled" && done.error === "用户取消");
});

test("an ACP project switch shows once after the turn it follows", () => {
  const events = [
    event("user_message", 1, { messageId: "m1", content: "hi" }),
    event("run_start", 2, { replyToMessageId: "m1" }),
    event("assistant_message", 3, { content: "ok", provider: "acp" }),
    event("run_end", 4, { status: "completed" }),
    { ...event("acp.runtime.updated", 5, { state: "idle", projectSwitch: { from: "a", to: "b" }, notice: "已切换到项目 b，下一条消息在新目录开始" }), runId: null },
    { ...event("acp.runtime.updated", 6, { state: "idle" }), runId: null },
  ] as CloudAgentEvent[];
  const items = buildConversationTurns(events)[0]!.items.filter((i) => i.kind === "project_switch");
  assert.equal(items.length, 1);
  assert.ok(items[0]!.kind === "project_switch" && items[0]!.to === "b" && items[0]!.notice.startsWith("已切换"));
});

test("MCP tools: progress line, announced child session, app ref and run-less elicitations", () => {
  const items = eventsToTimeline([
    event("tool_call_start", 1, { toolCallId: "t", name: "mcp__fs__scan" }),
    event("tool_call_progress", 2, { toolCallId: "t", message: "已扫描 3/10" }),
    event("tool_call_progress", 3, { toolCallId: "t", message: "已扫描 7/10" }),
  ]);
  const tool = items.find((i) => i.kind === "tool");
  assert.ok(tool?.kind === "tool" && tool.call.progress === "已扫描 7/10" && tool.call.title === undefined);

  const delegated = eventsToTimeline([
    event("tool_call_start", 1, { toolCallId: "d", name: "delegate_agent" }),
    event("tool_call_result", 2, { toolCallId: "d", childSessionId: "child", childAgentId: "a2" }),
  ]).find((i) => i.kind === "tool");
  assert.ok(delegated?.kind === "tool" && delegated.call.status === "running" && delegated.call.childSessionId === "child");

  const app = eventsToTimeline([
    event("tool_call_start", 1, { toolCallId: "u", name: "mcp__ui__chart" }),
    event("tool_call_result", 2, { toolCallId: "u", resultText: "{}", mcpApp: { instanceId: "i", tool: "chart", resourceUri: "ui://chart" } }),
  ]).find((i) => i.kind === "tool");
  assert.ok(app?.kind === "tool" && app.call.mcpApp?.resourceUri === "ui://chart" && app.call.runId === "run");

  const runless = runlessInteractiveItems([
    { ...event("elicitation_request", 1, { source: "mcp", requestId: "mcpel_1", mode: "url", url: "https://a.example/x", urlHost: "a.example", server: "Docs" }), runId: null },
    { ...event("elicitation_resolved", 2, { source: "mcp", requestId: "mcpel_1", action: "accept", completed: true }), runId: null },
    event("elicitation_request", 3, { source: "mcp", requestId: "mcpel_2", mode: "form" }),
  ] as CloudAgentEvent[]);
  assert.equal(runless.length, 1);
  assert.ok(runless[0]!.kind === "elicitation" && runless[0]!.source === "mcp" && runless[0]!.resolved?.completed === true);
});

test("ACP plans fold by planId: updates replace in place, removals take them out", () => {
  const items = eventsToTimeline([
    event("acp_plan", 1, { planId: "a", entries: [{ content: "读代码", status: "in_progress" }] }),
    event("acp_plan", 2, { planId: "b", entries: [{ content: "写测试" }] }),
    event("acp_plan", 3, { planId: "a", entries: [{ content: "读代码", status: "completed" }, { content: "改实现" }] }),
    event("acp_plan", 4, { planId: "b", removed: true, entries: [] }),
    event("acp_plan", 5, { entries: [{ content: "默认计划" }] }),
    event("acp_plan", 6, { entries: [{ content: "默认计划 v2" }] }),
  ]).filter((i) => i.kind === "plan");
  assert.deepEqual(items.map((i) => i.kind === "plan" ? [i.planId ?? "", i.entries.map((e) => e.content).join("|")] : null), [
    ["a", "读代码|改实现"],
    ["", "默认计划 v2"],
  ]);
});

test("ACP subagent events fold into one row with a latest line", () => {
  const items = eventsToTimeline([
    event("acp_subagent", 1, { childSessionId: "c1", parentSessionId: null, title: "检查依赖", state: { status: "running" } }),
    event("acp_subagent_update", 2, { childSessionId: "c1", sessionUpdate: "agent_message_chunk", text: "正在读取 ", messageId: "m" }),
    event("acp_subagent_update", 3, { childSessionId: "c1", sessionUpdate: "agent_message_chunk", text: "package.json", messageId: "m" }),
    event("acp_subagent_update", 4, { childSessionId: "c1", sessionUpdate: "tool_call", toolCallId: "t", title: "读取文件", status: "in_progress" }),
    event("acp_subagent_update", 5, { childSessionId: "c1", sessionUpdate: "tool_call_update", toolCallId: "t", status: "completed" }),
    event("acp_subagent", 6, { childSessionId: "c1", state: { status: "completed" } }),
  ]).filter((i) => i.kind === "subagent");
  assert.equal(items.length, 1);
  const child = items[0]!;
  assert.ok(child.kind === "subagent");
  assert.equal(child.title, "检查依赖");
  assert.equal(child.status, "completed");
  assert.deepEqual(child.lines, [{ role: "agent", text: "正在读取 package.json", messageId: "m" }]);
  assert.deepEqual(child.tools, [{ toolCallId: "t", title: "读取文件", status: "completed" }]);
  assert.equal(child.latest, "读取文件");
});

test("Zakura tool approvals carry their provider and summary", () => {
  const item = eventsToTimeline([event("tool_approval_request", 1, { requestId: "r", toolName: "fs_write", provider: "zakura", summary: "写入 /workspace/a.md" })])
    .find((i) => i.kind === "tool_approval");
  assert.ok(item?.kind === "tool_approval" && item.provider === "zakura" && item.summary === "写入 /workspace/a.md");
});
