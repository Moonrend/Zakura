import assert from "node:assert/strict";
import test from "node:test";
import { register } from "node:module";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { CloudAgentAcpTaskPayload, CloudAgentEvent } from "@zakura/shared";
import { AcpTaskRecords } from "@/components/chat/acp-task-records";
import { acpTasksByMessage, approvalSession } from "./acp-tasks";
import { buildConversationTurns } from "./cloud-agent";
import { pendingToolApprovals } from "./tool-approvals";

const task: CloudAgentAcpTaskPayload = {
  taskId: "acp-task-test", sourceMessageId: "message", sourceRunId: "source", sessionId: "main",
  runId: "child", toolCallId: "call", status: "running", attempt: 1, retryOf: null, retryable: false,
  outcomeUnknown: false, result: "", error: "",
  executor: {
    name: "Reviewer", profileId: "review", device: "Desk", nodeId: "node", project: "alpha",
    workingDir: "/workspace/alpha", sameDeviceAsCaller: "different", sameDeviceAsProject: "same",
  },
};

function event(seq: number, type: CloudAgentEvent["type"], payload: object, runId: string | null = "source"): CloudAgentEvent {
  return { id: String(seq), seq, sessionId: "main", runId, type, payload, createdAt: "2026-01-01T00:00:00Z" } as CloudAgentEvent;
}

test("ACP records stay on the initiating message across late updates, retries and unrelated turns", () => {
  const start = event(3, "acp_task", task);
  const events = [
    event(1, "user_message", { messageId: "message", content: "review" }),
    event(2, "run_start", { replyToMessageId: "message" }), start,
    event(4, "run_end", { status: "completed" }),
    event(5, "user_message", { messageId: "next", content: "new request" }, "second"),
    event(6, "run_start", { replyToMessageId: "next" }, "second"),
    event(7, "acp_task", { ...task, status: "failed", error: "offline" }),
    event(8, "acp_task", { ...task, taskId: "retry", attempt: 2, status: "completed", result: "<script>untrusted</script>" }),
    event(9, "acp_task", { ...task, taskId: "foreign", sessionId: "other" }), start,
  ];
  const tasks = acpTasksByMessage(events);
  const turns = buildConversationTurns(events);
  assert.equal(tasks.get(turns[0].message.id)?.length, 2);
  assert.equal(tasks.has(turns[1].message.id), false);
  const html = renderToStaticMarkup(createElement(AcpTaskRecords, { tasks: tasks.get("message") }));
  assert.equal(html.match(/<details/g)?.length, 2);
  assert.match(html, /Reviewer · Desk · 失败/);
  assert.match(html, /offline/);
  assert.match(html, /与发起方异机 · 与项目同机/);
  assert.match(html, /第 2 次/);
  assert.match(html, /&lt;script&gt;/);
  assert.doesNotMatch(html, /<script>|取消执行/);
});

test("ACP decisions are routed to the original worker even after parent run_end", () => {
  const events = [event(1, "run_end", { status: "completed" }),
    event(2, "tool_approval_request", { requestId: "permit", acpTaskId: task.taskId, toolName: "write" }, null)];
  assert.equal(pendingToolApprovals(events).length, 1);
  assert.equal(approvalSession(events, "main", "permit"), task.taskId);
  assert.equal(approvalSession(events, "other", "permit"), "other");
  assert.equal(approvalSession(events, "main", "normal"), "main");
  events.push(event(3, "tool_approval_resolved", { requestId: "permit" }, null));
  assert.equal(pendingToolApprovals(events).length, 0);
});

// Attachment styles are handled by Vite in the app.
register("data:text/javascript," + encodeURIComponent(`
  export function load(url, context, nextLoad) {
    return url.endsWith('.css')
      ? { shortCircuit: true, format: 'module', source: '' }
      : nextLoad(url, context);
  }
`));

test("Bot and Agent render the task under the source and hide the synthetic wake message", async () => {
  const { BotThread } = await import("@/components/chat/bot-thread");
  const { ChatMessages } = await import("@/components/chat/chat-messages");
  const noop = () => {};
  const events = [
    event(1, "user_message", { messageId: "message", content: "initial question" }),
    event(2, "run_start", { replyToMessageId: "message" }),
    event(3, "acp_task", task),
    event(4, "run_end", { status: "completed" }),
    event(5, "user_message", { messageId: "next", content: "second question" }, "second"),
    event(6, "run_start", { replyToMessageId: "next" }, "second"),
    event(7, "run_end", { status: "completed" }, "second"),
    event(8, "acp_task", { ...task, status: "failed", error: "connection lost", outcomeUnknown: true }),
    event(9, "user_message", { messageId: "wake", acpTaskId: task.taskId, continue: true, content: "internal receipt" }, "wake"),
    event(10, "run_start", { replyToMessageId: "wake" }, "wake"),
  ];
  const bot = renderToStaticMarkup(createElement(BotThread, {
    agentId: "agent", sessionKey: "main", name: "助手", mood: "idle", group: false,
    events, value: "", active: null, pending: false, attachments: [],
    change: noop, send: noop, attach: noop, removeAttachment: noop, openInbox: noop,
  }));
  const chat = renderToStaticMarkup(createElement(ChatMessages, {
    agentId: "agent", sessionId: "main", turns: buildConversationTurns(events),
    acpTasks: acpTasksByMessage(events), runActive: true, canAct: true,
    onRegenerate: noop, onEditStart: noop, onSelectVariant: noop, onSelectBranch: noop,
  }));
  for (const html of [bot, chat]) {
    assert.match(html, /initial question.*Reviewer · Desk · 失败.*connection lost.*执行结果未知.*second question/s);
    assert.doesNotMatch(html, /internal receipt|取消执行/);
  }
  assert.doesNotMatch(bot, /workspace\/alpha|与项目/);
  assert.match(chat, /workspace\/alpha/);
});
