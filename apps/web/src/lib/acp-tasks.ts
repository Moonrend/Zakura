import type { CloudAgentAcpTaskPayload, CloudAgentEvent } from "@zakura/shared";

// History pages and live events may overlap. A terminal receipt always wins.
export function acpTasksByMessage(events: CloudAgentEvent[]) {
  const tasks = new Map<string, CloudAgentAcpTaskPayload>();
  for (const event of events) {
    if (event.type !== "acp_task") continue;
    const task = event.payload as CloudAgentAcpTaskPayload;
    if (task.sessionId !== event.sessionId || !task.executor || !task.sourceMessageId || !task.taskId) continue;
    const prior = tasks.get(task.taskId);
    if (!prior || prior.status === "running") tasks.set(task.taskId, task);
  }
  const groups = new Map<string, CloudAgentAcpTaskPayload[]>();
  for (const task of tasks.values()) {
    const list = groups.get(task.sourceMessageId) ?? [];
    list.push(task);
    groups.set(task.sourceMessageId, list);
  }
  return groups;
}

export function approvalSession(events: CloudAgentEvent[], sessionId: string, requestId: string) {
  for (const event of events) {
    if (event.type !== "tool_approval_request" || event.sessionId !== sessionId) continue;
    const p = event.payload as Record<string, unknown>;
    if (p.requestId === requestId && typeof p.acpTaskId === "string" && /^acp-task-[\w-]+$/.test(p.acpTaskId)) {
      return p.acpTaskId;
    }
  }
  return sessionId;
}
