import { api } from "./api";

export type BotWorkTask = {
  id: string;
  title: string;
  project?: string;
  status: "running" | "completed" | "failed" | "cancelled" | "pending";
  runId?: string;
  queued: number;
  result?: string;
  updatedAt: string;
};

export type BotWorkAction =
  | { action: "start"; content: string }
  | { action: "followup"; taskId: string; content: string }
  | { action: "cancel"; taskId: string };

/** A project has its own stable main; never PATCH the current session's project. */
export async function startBotMain(agentId: string, project?: string) {
  const { session } = await api<{ session: { sessionId: string } }>(
    `/api/zakurabot/sessions/${encodeURIComponent(agentId)}`,
    { method: "POST", timeoutMs: 30000, json: { action: "start", ...(project ? { project } : {}) } },
  );
  if (!session.sessionId) throw new Error("无法打开主会话");
  return session.sessionId;
}

function workPath(agentId: string) {
  return `/api/zakurabot/agents/${encodeURIComponent(agentId)}/work`;
}

export async function listBotWork(agentId: string, sessionId: string, signal: AbortSignal) {
  const { tasks } = await api<{ tasks: BotWorkTask[] }>(
    `${workPath(agentId)}?sessionId=${encodeURIComponent(sessionId)}`,
    { cacheTtlMs: false, signal },
  );
  return tasks ?? [];
}

export async function submitBotWork(
  agentId: string,
  sessionId: string,
  command: BotWorkAction,
  requestId: string,
) {
  const { task } = await api<{ task: BotWorkTask }>(workPath(agentId), {
    method: "POST", timeoutMs: 30000,
    json: { sessionId, ...command, requestId },
  });
  return task;
}

export function isActiveWork(task: BotWorkTask) {
  return task.status === "running" || task.status === "pending" || task.queued > 0;
}

/** New work and each follow-up have separate drafts. Keep the id on ambiguous POST failures. */
export type WorkDraft = { text: string; requestId?: string };

export function workDraftKey(viewer: string, agentId: string, sessionId: string, taskId: string) {
  return `zakura_bot_work:${JSON.stringify([viewer, agentId, sessionId, taskId])}`;
}

export function readWorkDraft(key: string): WorkDraft {
  try {
    const saved = JSON.parse(sessionStorage.getItem(key) ?? "null");
    if (typeof saved?.text === "string") return saved;
  } catch { /* storage unavailable */ }
  return { text: "" };
}

export function writeWorkDraft(key: string, draft: WorkDraft) {
  try {
    if (draft.text) sessionStorage.setItem(key, JSON.stringify(draft));
    else sessionStorage.removeItem(key);
  } catch { /* The in-memory draft is still usable. */ }
}
