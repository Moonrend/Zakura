import type { CloudAgentEvent } from "@zakura/shared";

type ObjectValue = Record<string, unknown>;
function object(value: unknown): ObjectValue {
  return value && typeof value === "object" && !Array.isArray(value) ? value as ObjectValue : {};
}
function text(value: unknown): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(text).join("");
  const block = object(value);
  if (block.type === "session" && typeof block.sessionId === "string") return `子会话 ${block.sessionId}`;
  return textValue(block.text) || textValue(object(block.resource).text) || (block.content ? text(block.content) : "");
}
function textValue(value: unknown) { return typeof value === "string" ? value : ""; }

// Expand only for presentation, after cursor deduplication. Older adapters saved
// one raw event per notification and a single concatenated answer at turn end.
export function replayACPHistory(events: CloudAgentEvent[]): CloudAgentEvent[] {
  if (!events.some(e => e.type === "session_update" && (object(e.payload).sessionUpdate || object(e.payload).update))) return groupAcpEntities(events);
  const out: CloudAgentEvent[] = [];
  const children = new Set<string>();
  const segments = new Map<string, { answer: string; thought: string; accumulated: string }>();
  for (const ev of events) {
    const envelope = object(ev.payload);
    const p = ev.type === "session_update" && envelope.update ? object(envelope.update) : envelope;
    const view = textValue(envelope.sessionId);
    const run = ev.runId ?? "";
    const state = segments.get(run) ?? { answer: "", thought: "", accumulated: "" };
    const emit = (type: CloudAgentEvent["type"], payload: ObjectValue) => {
      out.push({ ...ev, type, id: `${ev.id}-${type}`, payload: run ? payload : { ...payload, acpBackground: true } } as CloudAgentEvent);
    };
    if (ev.type === "assistant_message" && p.provider === "acp" && !p.messageId && state.accumulated && p.content === state.accumulated) {
      continue;
    }
    if (ev.type !== "session_update" || !p.sessionUpdate) { out.push(ev); continue; }
    segments.set(run, state);
    if (p.sessionUpdate === "subagent_update") {
      const childSessionId = textValue(p.sessionId);
      children.add(childSessionId);
      const state = object(p.state);
      emit("acp_subagent", { ...p, childSessionId, ...(Object.hasOwn(p, "state") ? { state: { ...state, status: state.state ?? state.status ?? "unknown" } } : {}) });
      continue;
    }
    if (p.sessionUpdate === "session_message" || p.sessionUpdate === "session_message_chunk") {
      emit("acp_session_message", { ...p, viewSessionId: view, ...("content" in p ? { text: text(p.content) } : {}) });
      continue;
    }
    if (children.has(view)) {
      emit("acp_subagent_update", { ...p, childSessionId: view, text: text(p.content) });
      continue;
    }
    switch (p.sessionUpdate) {
      case "agent_message": case "agent_message_chunk": {
        const delta = text(p.content);
        state.answer ||= ev.id;
        state.thought = "";
        state.accumulated += delta;
        if (delta) emit("assistant_delta", { messageId: textValue(p.messageId) || state.answer, delta });
        break;
      }
      case "agent_thought": case "agent_thought_chunk":
        state.thought ||= ev.id;
        state.answer = "";
        if (text(p.content)) emit("reasoning_delta", { messageId: state.thought, delta: text(p.content) });
        break;
      case "tool_call": case "tool_call_update": case "tool_call_content_chunk": {
        const toolCallId = textValue(p.toolCallId) || ev.id;
        const name = textValue(p.name) || textValue(p.title) || textValue(p.kind) || "tool";
        if (p.sessionUpdate === "tool_call") {
          state.answer = state.thought = "";
          emit("tool_call_start", { toolCallId, name, title: p.title });
        }
        if (p.rawInput != null) emit("tool_call_args", { toolCallId, arguments: typeof p.rawInput === "string" ? p.rawInput : JSON.stringify(p.rawInput) });
        const blocks = p.contentBlocks ?? p.content;
        const result = p.rawOutput == null ? text(blocks) : typeof p.rawOutput === "string" ? p.rawOutput : JSON.stringify(p.rawOutput);
        if (p.status === "completed" || p.status === "failed") {
          const diffs = Array.isArray(blocks) ? blocks.filter(b => object(b).type === "diff") : [];
          emit("tool_call_result", { toolCallId, name, isError: p.status === "failed", resultText: result, diffs });
        } else if (result || p.title) {
          emit("tool_call_progress", { toolCallId, message: p.title, [p.rawOutput == null ? "delta" : "stdout"]: result });
        }
        break;
      }
      case "plan": case "plan_update": case "plan_removed":
        emit("acp_plan", p.sessionUpdate === "plan_update" && p.plan ? object(p.plan) : p);
        break;
      case "compaction_update": case "compaction_summary_chunk": {
        const done = ["completed", "failed", "cancelled"].includes(textValue(p.status));
        emit(done ? "context_compacted" : "context_compacting", {
          provider: "acp", compactionId: p.compactionId, failed: done && p.status !== "completed",
          ...("status" in p ? { status: p.status } : {}),
          ...("error" in p ? { error: p.error } : {}),
          ...("summary" in p ? { summary: text(p.summary) } : {}),
          ...(p.sessionUpdate === "compaction_summary_chunk" ? { delta: text(p.content) } : {}),
        });
        break;
      }
      case "notice":
        emit("run_log", { message: p.title, data: { source: "acp-notice", severity: p.severity } });
        break;
      case "usage_update":
        emit("run_log", { level: "info", message: "ACP 用量", data: { promptTokens: p.used, contextLimit: p.size, cost: p.cost } });
        break;
      case "terminal_update": case "terminal_output_chunk":
        emit("run_log", { level: "info", message: text(p.content) || text(p.output), data: { terminalId: p.terminalId, source: "acp-terminal" } });
        break;
      case "session_info_update": {
        const meta = object(p._meta);
        if ("opencode/retry" in meta) emit("run_status", { status: meta["opencode/retry"] ? "retrying" : "thinking" });
        const status = object(meta["opencode/compaction"]).status;
        if (status) emit(status === "started" ? "context_compacting" : "context_compacted", { failed: status === "failed" });
        break;
      }
      default: out.push(ev);
    }
  }
  return groupAcpEntities(out);
}

// Patches keep the first appearance's position, even when they arrive
// between turns. Keep the stored events and the subscription cursor intact.
function groupAcpEntities(events: CloudAgentEvent[]): CloudAgentEvent[] {
  const owners = new Map<string, string | null>();
  const messages = new Map<string, string>();
  let projected: CloudAgentEvent[] | undefined;
  events.forEach((ev, index) => {
    const p = object(ev.payload);
    let key: string | undefined;
    if (ev.type === "acp_subagent" || ev.type === "acp_subagent_update") key = `child/${p.childSessionId}`;
    if (ev.type === "acp_session_message") {
      const view = JSON.stringify([p.viewSessionId, p.messageId]);
      key = messages.get(view) ?? [p.viewSessionId, p.senderSessionId, p.recipientSessionId].map(id => `child/${id}`).find(id => owners.has(id));
      key ??= `message/${view}`;
      messages.set(view, key);
    }
    if (ev.type === "acp_plan" && p.planId) key = `plan/${p.planId}`;
    if ((ev.type === "context_compacting" || ev.type === "context_compacted") && p.compactionId) key = `compact/${p.compactionId}`;
    if (!key) return;
    if (!owners.has(key)) owners.set(key, ev.runId ?? null);
    const runId = owners.get(key) ?? null;
    if (runId !== ev.runId) {
      projected ??= events.slice();
      projected[index] = { ...ev, runId, payload: runId ? ev.payload : { ...p, acpBackground: true } } as CloudAgentEvent;
    }
    if (ev.type === "acp_plan" && (p.removed || p.sessionUpdate === "plan_removed")) owners.delete(key);
  });
  return projected ?? events;
}
