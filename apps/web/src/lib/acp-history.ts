import type { CloudAgentEvent } from "@zakura/shared";

type ObjectValue = Record<string, unknown>;
function object(value: unknown): ObjectValue {
  return value && typeof value === "object" && !Array.isArray(value) ? value as ObjectValue : {};
}
function text(value: unknown): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(text).join("");
  const block = object(value);
  return textValue(block.text) || textValue(object(block.resource).text) || (block.content ? text(block.content) : "");
}
function textValue(value: unknown) { return typeof value === "string" ? value : ""; }

// Expand only for presentation, after cursor deduplication. Older adapters saved
// one raw event per notification and a single concatenated answer at turn end.
export function replayACPHistory(events: CloudAgentEvent[]): CloudAgentEvent[] {
  if (!events.some(e => e.type === "session_update" && e.runId && object(e.payload).sessionUpdate)) return events;
  const out: CloudAgentEvent[] = [];
  const segments = new Map<string, { answer: string; thought: string; accumulated: string }>();
  for (const ev of events) {
    const p = object(ev.payload);
    const run = ev.runId;
    if (!run) { out.push(ev); continue; }
    const state = segments.get(run) ?? { answer: "", thought: "", accumulated: "" };
    const emit = (type: CloudAgentEvent["type"], payload: ObjectValue) => {
      out.push({ ...ev, type, id: `${ev.id}-${type}`, payload } as CloudAgentEvent);
    };
    if (ev.type === "assistant_message" && p.provider === "acp" && !p.messageId && state.accumulated && p.content === state.accumulated) {
      continue;
    }
    if (ev.type !== "session_update" || !p.sessionUpdate) { out.push(ev); continue; }
    segments.set(run, state);
    switch (p.sessionUpdate) {
      case "agent_message": case "agent_message_chunk": {
        const delta = text(p.content);
        state.answer ||= ev.id;
        state.thought = "";
        state.accumulated += delta;
        if (delta) emit("assistant_delta", { messageId: state.answer, delta });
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
        emit("acp_plan", { entries: p.sessionUpdate === "plan_removed" ? [] : p.entries });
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
  return out;
}
