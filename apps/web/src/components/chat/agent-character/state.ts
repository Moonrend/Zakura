import type { CloudAgentEvent } from "@zakura/shared";

export const labels = { idle: "空闲", thinking: "思考中", discussing: "私下讨论中", searching: "搜索中", writing: "写入中", working: "执行中", receiving: "读取中", sending: "发送中", uploading: "上传中", listening: "等待确认", sleeping: "已断开" };
export type Mood = keyof typeof labels;
function toolMood(tool: string): Mood {
  const name = tool.toLowerCase().replace(/^re_/, "");
  if (name === "bot_talk") return "discussing";
  if (/search|lookup|find/.test(name)) return "searching";
  if (/write|patch|edit|remember/.test(name)) return "writing";
  if (/read|fetch|list|^get_|browser_open/.test(name)) return "receiving";
  if (/reply|send/.test(name)) return "sending";
  if (/upload/.test(name)) return "uploading";
  if (name === "ask_user") return "listening";
  return "working";
}
export function characterMood(events: CloudAgentEvent[], run: string | null): Mood {
  if (!run) return "idle";
  const tools = new Map<string, Mood>();
  const requests = new Set<string>();
  let phase: Mood = "thinking";
  for (const event of events) {
    if (event.runId !== run) continue;
    const p = event.payload as Record<string, unknown>;
    const id = String(p.toolCallId ?? "");
    if (event.type === "tool_call_start") tools.set(id, toolMood(String(p.name ?? "")));
    if (event.type === "tool_call_result") tools.delete(id);
    if (event.type.endsWith("_request")) requests.add(String(p.requestId));
    if (event.type.endsWith("_resolved")) requests.delete(String(p.requestId));
    if (event.type === "assistant_delta") phase = "writing";
    if (event.type === "reasoning_delta") phase = "thinking";
    if (event.type === "run_error" || event.type === "run_end") return "idle";
  }
  return requests.size ? "listening" : Array.from(tools.values()).at(-1) ?? phase;
}
