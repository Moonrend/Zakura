import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import type { CloudAgentEvent } from "@zakura/shared";
import { replayACPHistory } from "./acp-history";
import { buildConversationTurns, eventsToTimeline, placeRunlessItems, runlessInteractiveItems } from "./cloud-agent";
import { elicitationFields, initialElicitationValues, validateElicitation, elicitationUrlView } from "./mcp-elicitation";
import { pendingToolApprovals } from "./tool-approvals";
import { buildContextWindowInfo, mergeAcpRuntime } from "../components/chat/chat-helpers";

const frames = readFileSync(new URL("../../../server/internal/runtime/testdata/acp-v1-compatibility.jsonl", import.meta.url), "utf8")
  .trim().split("\n").map(line => JSON.parse(line));
function event(seq: number, type: CloudAgentEvent["type"], payload: unknown, runId: string | null = "run"): CloudAgentEvent {
  return { id: `e${seq}`, sessionId: "session", seq, type, payload, runId, createdAt: "2027-01-01T00:00:00Z" } as CloudAgentEvent;
}

test("ACP v1 shared history retains per-session plans and directed message chunks after the parent ends", () => {
  assert.equal(frames.length, 17);
  const events = [event(1, "user_message", { messageId: "start", content: "hi" }), event(2, "run_start", { replyToMessageId: "start" }),
    ...frames.slice(0, 9).map((f, i) => event(i + 3, "session_update", f.params, i < 6 ? "run" : null))];
  const replay = replayACPHistory(events);
  const items = buildConversationTurns(replay)[0]!.items;
  const child = items.find(i => i.kind === "subagent");
  assert.equal(child?.status, "idle");
  assert.equal(child?.stopReason, "end_turn");
  assert.equal(child?.lines[0]?.text, "hello world");
  assert.equal(child?.plans?.[0]?.content, "# Child plan");
  assert.equal(items.find(i => i.kind === "plan")?.content, "# Review");
  assert.match(items.find(i => i.kind === "tool")?.call.resultText ?? "", /worker/);
  assert.deepEqual(runlessInteractiveItems(replay).map(i => i.kind), ["notice", "assistant"]);
  assert.equal(events[8]?.runId, null);
});

test("ACP v1 snapshots remove stale settings and clear the previous login identity", () => {
  const [first, empty] = frames.slice(9, 11).map(f => f.params.update);
  const prev = mergeAcpRuntime(null, { ...first, models: { currentId: "a", available: [{ id: "a", name: "A" }], configId: "model" }, authStatus: { state: "authenticated", accounts: [{ label: "old" }] } });
  const next = mergeAcpRuntime(prev, { ...empty, authStatus: frames[16].params });
  assert.equal(prev.options?.[0]?.currentValue, "a");
  assert.deepEqual(next.options, []);
  const custom = mergeAcpRuntime(prev, { configOptions: [{ type: "boolean", id: "preview", name: "Preview", currentValue: false }] });
  assert.equal(mergeAcpRuntime(custom, { state: "active" }).options?.[0]?.currentValue, false);
  assert.equal(mergeAcpRuntime(custom, { state: "closed" }, { authoritative: true }).options, undefined);
  assert.equal(next.models, undefined);
  assert.equal(next.authStatus?.state, "unauthenticated");
  assert.doesNotMatch(JSON.stringify(next.authStatus), /old/);
  const mode = { currentId: "ask", available: [{ id: "ask", name: "Ask" }] };
  assert.equal(mergeAcpRuntime({ modes: { ...mode, configId: "policy" } }, empty).modes, undefined);
  assert.deepEqual(mergeAcpRuntime({ modes: mode }, empty).modes, mode);
});

test("ACP replay applies compaction patches in receive order at the original position", () => {
  const block = (text: string) => ({ type: "text", text });
  const events = [
    { content: block("partial") },
    { status: "_checking", error: "retry" },
    { status: "completed", summary: [block("new")] },
    { content: block(" text") },
    { status: "completed", error: null },
    { status: "cancelled", summary: null },
  ].map((update, i) => event(i + 1, "session_update", { sessionId: "s", update: { ...update,
    sessionUpdate: "content" in update ? "compaction_summary_chunk" : "compaction_update", compactionId: "id" } }, null));
  const summary = (n: number) => {
    const items = runlessInteractiveItems(replayACPHistory(events.slice(0, n)));
    assert.equal(items.length, 1);
    const item = items[0]!;
    assert.equal(item.kind, "compaction");
    return [item.seq, item.status, item.summary, item.error];
  };
  assert.deepEqual(summary(2), [1, "_checking", "partial", "retry"]);
  assert.deepEqual(summary(4), [1, "completed", "new text", "retry"]);
  assert.deepEqual(summary(5), [1, "completed", "new text", undefined]);
  assert.deepEqual(summary(6), [1, "cancelled", "", undefined]);
});

test("background messages keep their position, participant-free views stay separate and historical options expire", () => {
  const events = [event(1, "user_message", { messageId: "one", content: "first" }),
    event(2, "run_start", { replyToMessageId: "one" }), event(3, "run_end", { status: "completed" }),
    event(4, "acp_subagent", { childSessionId: "child", acpBackground: true, state: { status: "running" }, canCancel: true }, null),
    event(5, "acp_subagent_update", { childSessionId: "child", sessionUpdate: "config_option_update", configOptions: [{ name: "A", currentValue: true }] }, null),
    event(6, "run_log", { acpBackground: true, message: "backfill", data: { source: "acp-history", role: "assistant_message" } }, null),
    event(7, "user_message", { messageId: "two", content: "next" }, "new"), event(8, "run_start", { replyToMessageId: "two" }, "new"),
    event(9, "acp_subagent", { childSessionId: "child", disconnected: true, canCancel: false }, "new"),
    ...["a", "b", "a"].map((viewSessionId, i) => event(10 + i, "acp_session_message", {
      acpBackground: true, sessionUpdate: "session_message_chunk", messageId: "same", viewSessionId, text: String(i) }, null))];
  const replay = replayACPHistory(events);
  const groups = placeRunlessItems(buildConversationTurns(replay), runlessInteractiveItems(replay));
  assert.deepEqual(groups.map(g => g.map(i => i.kind)), [[], ["subagent", "assistant"], ["session_message", "session_message"]]);
  const child = groups[1]![0]!;
  assert.equal(child.kind, "subagent");
  assert.equal(child.canCancel, false);
  assert.equal(child.status, "unknown");
  assert.equal(child.config, undefined);
  assert.deepEqual(groups[2]!.map(i => i.kind === "session_message" && i.text), ["02", "1"]);
});

test("ACP usage includes children and zero is a valid measured context", () => {
  const cost = { amount: 1.2, currency: "USD" };
  const view = buildContextWindowInfo([event(1, "run_log", { message: "ACP 用量", data: { promptTokens: 420, contextLimit: 1000, cost } }),
    event(2, "acp_subagent_update", { sessionUpdate: "usage_update", used: 15, size: 800, cost }),
    event(3, "run_log", { message: "ACP 用量", data: { promptTokens: 0, contextLimit: 2000 } }),
    event(4, "context_compacted", { provider: "acp", summary: "context" })], undefined);
  assert.equal(view.usedTokens, 0);
  assert.equal(view.limitTokens, 2000);
  assert.deepEqual(view.cost, cost);
});

test("ACP v1 forms keep typed defaults, validate bounds, and isolate cancellation", () => {
  const [number, array, cancel, url, completed] = frames.slice(11, 16);
  const count = elicitationFields(number.params.requestedSchema);
  assert.deepEqual(validateElicitation(count, initialElicitationValues(count)).content, { count: 3 });
  for (const value of ["0", "2.1", "11"]) assert.ok(validateElicitation(count, { count: value }).errors.count);
  const choices = elicitationFields(array.params.requestedSchema);
  assert.ok(validateElicitation(choices, { sections: [] }).errors.sections);
  assert.ok(validateElicitation(choices, { sections: ["unknown"] }).errors.sections);
  assert.deepEqual(validateElicitation(choices, { sections: ["details"] }).content, { sections: ["details"] });
  const ids = new Map([[number.id, "n"], [array.id, "s"]]);
  const cards = eventsToTimeline([number, array].map((f, i) => event(i, "elicitation_request", { ...f.params, source: "acp", requestId: ids.get(f.id) }))
    .concat(event(3, "elicitation_resolved", { requestId: ids.get(cancel.params.requestId), cancelled: true }))).filter(i => i.kind === "elicitation");
  assert.equal(cards[0]?.resolved?.cancelled, true);
  assert.equal(cards[1]?.resolved, undefined);
  const link = elicitationUrlView(url.params.url);
  assert.equal(link.before + link.host + link.after, url.params.url);
  assert.equal(link.host, "id.example.test");
  const international = "https://例子.test:8443/ok?q=%23";
  const address = elicitationUrlView(international);
  assert.equal(address.before + address.host + address.after, international);
  assert.equal(address.punycode, true);
  assert.equal(elicitationUrlView("https://name@id.example.test/").valid, false);
  assert.equal(url.params.elicitationId, completed.params.elicitationId);
});

test("ACP permission choices and compaction entities stay distinct", () => {
  const options = ["1", "2"].map(optionId => ({ optionId, name: optionId, kind: "allow_once" }));
  const requests = pendingToolApprovals([event(1, "tool_approval_request", { acpPermission: true, options, requestId: "r", childSessionId: "worker" }, null), event(2, "run_end", {})]);
  assert.deepEqual(requests[0]?.acpOptions, options);
  const compact = eventsToTimeline([event(1, "context_compacting", { compactionId: "a" }), event(2, "context_compacting", { compactionId: "b" }),
    event(3, "context_compacted", { provider: "acp", compactionId: "b", summary: "B" }), event(4, "context_compacted", { provider: "acp", compactionId: "a", summary: "A" })]);
  assert.deepEqual(compact.map(i => i.kind === "compaction" && [i.seq, i.summary]), [[1, "A"], [2, "B"]]);
});
