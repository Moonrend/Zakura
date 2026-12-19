/**
 * chat-app 的纯函数助手与常量。
 *
 * 这些逻辑不依赖任何 React 状态，只做数据整形（会话分组、URL 同步、上下文窗口估算），
 * 从 chat-app.tsx 拆出以便单测与复用。行为保持不变。
 */
import {
  DEFAULT_CONTEXT_LIMIT_TOKENS,
  estimateEventPayloadTokens,
  estimateTextTokens,
  estimateTokensFromChars,
  splitActiveSessions,
} from "@zakura/shared";
import type { CloudAgentEvent } from "@zakura/shared";
import {
  SESSION_KIND_LABELS,
  type ChatModelOption,
  type CloudAgentSessionKind,
  type CloudSession,
  type SessionKindsFilter,
} from "@/lib/cloud-agent";
import type { ContextWindowInfo } from "./context-window";

export const AGENT_KEY = "zakura_chat_agent";
export const CHAT_MODE_KEY = "zakura_chat_mode";
export const BOT_SPACE_KEY = "zakura_chat_bot_space";
export const BOT_AGENT_KEY = "zakura_chat_bot_agent";
export const KIND_FILTER_KEY = "zakura_chat_session_kinds";
export const REASONING_KEY = "zakura_chat_reasoning";
export const DRAFT_KEY_PREFIX = "zakura_chat_draft";

/** 默认展示的对话类型：日常对话 + ACP 对话（均为用户主动发起的会话） */
export const DEFAULT_VISIBLE_KINDS: readonly CloudAgentSessionKind[] = ["chat", "acp"];

/** 全部会话类型（按用户关注度排序） */
export const ALL_SESSION_KINDS: readonly CloudAgentSessionKind[] = [
  "chat",
  "acp",
  "delegate",
  "subagent",
  "system",
];

export type SessionKindFilterItem = {
  value: CloudAgentSessionKind;
  label: string;
  description: string;
  group: "primary" | "secondary";
};

export const KIND_FILTER_ITEMS: readonly SessionKindFilterItem[] = [
  {
    value: "chat",
    label: SESSION_KIND_LABELS.chat,
    description: "日常聊天与接入渠道",
    group: "primary",
  },
  {
    value: "acp",
    label: SESSION_KIND_LABELS.acp,
    description: "Claude Code、Codex 等外部 Agent",
    group: "primary",
  },
  {
    value: "delegate",
    label: SESSION_KIND_LABELS.delegate,
    description: "跨 Agent 委派任务",
    group: "secondary",
  },
  {
    value: "subagent",
    label: SESSION_KIND_LABELS.subagent,
    description: "对话派生的子任务",
    group: "secondary",
  },
  {
    value: "system",
    label: SESSION_KIND_LABELS.system,
    description: "定时任务与 Bot 记录",
    group: "secondary",
  },
];

export function normalizeVisibleKinds(raw: unknown): CloudAgentSessionKind[] {
  if (!Array.isArray(raw)) return [...DEFAULT_VISIBLE_KINDS];
  const allowed = new Set<string>(ALL_SESSION_KINDS);
  const picked = new Set<CloudAgentSessionKind>();
  for (const item of raw) {
    if (typeof item === "string" && allowed.has(item)) {
      picked.add(item as CloudAgentSessionKind);
    }
  }
  if (picked.size === 0) return [...DEFAULT_VISIBLE_KINDS];
  return ALL_SESSION_KINDS.filter((kind) => picked.has(kind));
}

export function toggleVisibleKind(
  current: readonly CloudAgentSessionKind[],
  target: CloudAgentSessionKind,
): CloudAgentSessionKind[] {
  const next = new Set(current);
  if (next.has(target)) {
    if (next.size <= 1) return [...current];
    next.delete(target);
  } else {
    next.add(target);
  }
  return ALL_SESSION_KINDS.filter((kind) => next.has(kind));
}

export function isDefaultVisibleKinds(
  kinds: readonly CloudAgentSessionKind[],
): boolean {
  return (
    kinds.length === DEFAULT_VISIBLE_KINDS.length &&
    DEFAULT_VISIBLE_KINDS.every((kind) => kinds.includes(kind))
  );
}

export function isAllVisibleKinds(
  kinds: readonly CloudAgentSessionKind[],
): boolean {
  return ALL_SESSION_KINDS.every((kind) => kinds.includes(kind));
}

export function matchesVisibleKinds(
  session: Pick<CloudSession, "kind">,
  visibleKinds: readonly CloudAgentSessionKind[],
): boolean {
  if (!session.kind) return visibleKinds.includes("chat");
  return visibleKinds.includes(session.kind);
}

export type SessionKindBadge = {
  variant: "acp" | "delegate" | "subagent" | "bot" | "automation" | "system" | "gateway";
  label: string;
  tooltip: string;
};

export function resolveSessionKindBadge(
  session: Pick<CloudSession, "kind" | "origin" | "title">,
  acpRuntimes: ReadonlyArray<{ id: string; label: string }> = [],
): SessionKindBadge | null {
  if (session.origin?.channel === "openai-gateway") {
    return {
      variant: "gateway",
      label: "Gateway",
      tooltip: "AI Gateway 外部客户端对话",
    };
  }
  if (session.kind === "acp") {
    const profileId = session.origin?.acpProfileId?.trim();
    const runtimeLabel = profileId
      ? acpRuntimes.find((r) => r.id === profileId)?.label || profileId
      : "ACP";
    return {
      variant: "acp",
      label: runtimeLabel,
      tooltip: runtimeLabel === "ACP" ? "ACP 对话" : `ACP · ${runtimeLabel}`,
    };
  }
  if (session.kind === "delegate") {
    return {
      variant: "delegate",
      label: SESSION_KIND_LABELS.delegate,
      tooltip: "跨 Agent 委派对话",
    };
  }
  if (session.kind === "subagent") {
    return {
      variant: "subagent",
      label: SESSION_KIND_LABELS.subagent,
      tooltip: "对话派生的子代理记录",
    };
  }
  if (session.kind === "system") {
    if (session.origin?.platform === "zakurabot") {
      return {
        variant: "bot",
        label: "Bot",
        tooltip: "Zakura Bot 对话记录",
      };
    }
    if (session.title?.startsWith("Automation:")) {
      return {
        variant: "automation",
        label: "定时",
        tooltip: "自动化定时任务记录",
      };
    }
    return {
      variant: "system",
      label: SESSION_KIND_LABELS.system,
      tooltip: "系统对话记录",
    };
  }
  return null;
}

export function resolveInitialBotMode(input: {
  urlMode: string | null;
  urlAgent: string | null;
  urlGroup?: string | null;
  urlSession: string | null;
  hasPendingPrompt: boolean;
  defaultMode?: string | null;
  savedMode: string | null;
  isBotGroup?: boolean;
}): boolean {
  if (input.hasPendingPrompt) return false;
  if (input.urlGroup) return true;
  if (input.urlMode === "bot") return true;
  if (input.urlMode === "agent") return false;
  if (input.isBotGroup) return true;
  if (input.urlAgent || input.urlSession) return false;
  if (input.defaultMode === "bot") return true;
  if (input.defaultMode === "agent") return false;
  return input.savedMode === "bot";
}

/** 根据多选类型构建后端查询参数：全选传 "all"，否则只拉所选类型，避免大量系统会话挤掉日常与 ACP 对话。 */
export function kindsForSidebar(
  visibleKinds: readonly CloudAgentSessionKind[],
): SessionKindsFilter {
  const normalized = normalizeVisibleKinds(visibleKinds);
  if (isAllVisibleKinds(normalized)) return "all";
  return normalized;
}

/** 把当前 agent/session/group/mode/space 写回地址栏，群聊使用 ?group= 而绝不伪装成 ?agent= */
export function syncChatUrl(
  agentId: string | null,
  sessionId: string | null,
  options?: { botMode?: boolean; spaceId?: string | null; groupId?: string | null },
) {
  if (typeof window === "undefined") return;
  const url = new URL(window.location.href);
  if (options?.groupId) {
    url.searchParams.delete("agent");
    url.searchParams.delete("session");
    url.searchParams.set("group", options.groupId);
  } else {
    url.searchParams.delete("group");
    if (agentId) url.searchParams.set("agent", agentId);
    else url.searchParams.delete("agent");
    if (sessionId) url.searchParams.set("session", sessionId);
    else url.searchParams.delete("session");
  }
  if (options?.botMode) {
    url.searchParams.set("mode", "bot");
    if (options.spaceId) url.searchParams.set("space", options.spaceId);
    else url.searchParams.delete("space");
  } else {
    url.searchParams.delete("mode");
    url.searchParams.delete("space");
  }
  const next = url.searchParams.toString()
    ? `${url.pathname}?${url.searchParams.toString()}`
    : url.pathname;
  const current = `${window.location.pathname}${window.location.search}`;
  if (next !== current) window.history.replaceState({}, "", next);
}

/** 正在看的会话即使被移出当前文件夹也钉在列表里，避免行卸载打断重命名。 */
export function pinViewingSession<T extends { id: string }>(
  listed: T[],
  viewing: T | null | undefined,
): T[] {
  if (!viewing) return listed;
  if (listed.some((s) => s.id === viewing.id)) return listed;
  return [viewing, ...listed];
}

export function groupSessions(
  sessions: CloudSession[],
  activeIds?: Iterable<string>,
): Array<{
  label: string;
  items: CloudSession[];
}> {
  const { active, rest } = activeIds
    ? splitActiveSessions(sessions, activeIds)
    : { active: [] as CloudSession[], rest: sessions };
  const now = new Date();
  const startOfDay = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const groups = [
    { label: "正在查看", items: active },
    { label: "今天", items: [] as CloudSession[] },
    { label: "昨天", items: [] as CloudSession[] },
    { label: "近 7 天", items: [] as CloudSession[] },
    { label: "更早", items: [] as CloudSession[] },
  ];
  for (const s of rest) {
    const t = +new Date(s.updatedAt);
    if (t >= startOfDay) groups[1]!.items.push(s);
    else if (t >= startOfDay - 86_400_000) groups[2]!.items.push(s);
    else if (t >= startOfDay - 6 * 86_400_000) groups[3]!.items.push(s);
    else groups[4]!.items.push(s);
  }
  return groups.filter((g) => g.items.length > 0);
}

function successfulCompaction(ev: CloudAgentEvent) {
  const payload = ev.payload as Record<string, unknown>;
  return ev.type === "context_compacted" && payload.failed !== true && payload.compacted !== false;
}

export function latestCompaction(events: CloudAgentEvent[]) {
  return [...events].reverse().find(successfulCompaction) ?? null;
}

/** 最近一次模型调用的 measured prompt_tokens（run_log） */
export function latestMeasuredPromptTokens(events: CloudAgentEvent[]): number | null {
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const ev = events[i]!;
    if (ev.type !== "run_log") continue;
    const data = (ev.payload as { data?: Record<string, unknown> }).data;
    if (!data) continue;
    const n =
      typeof data.promptTokens === "number"
        ? data.promptTokens
        : typeof data.calibratedPromptTokens === "number"
          ? data.calibratedPromptTokens
          : null;
    if (n != null && n > 0) return n;
  }
  return null;
}

export function buildContextWindowInfo(
  events: CloudAgentEvent[],
  modelItem: ChatModelOption | undefined,
): ContextWindowInfo {
  const compaction = latestCompaction(events);
  const compactionSeq = compaction?.seq ?? 0;
  const compactionPayload = (compaction?.payload ?? {}) as Record<string, unknown>;
  const summary =
    typeof compactionPayload.summary === "string" ? compactionPayload.summary : "";

  // Use the latest successful checkpoint or measured request as the baseline.
  // Failed compactions and pre-checkpoint usage never reset the working context.
  let baselineSeq = compactionSeq;
  let baseline = typeof compactionPayload.afterTokens === "number"
    ? compactionPayload.afterTokens
    : summary ? estimateTextTokens(summary) + 20 : 0;
  let measured: number | null = null;
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const ev = events[i]!;
    if (ev.seq <= compactionSeq) break;
    if (ev.type !== "run_log") continue;
    const n = latestMeasuredPromptTokens([ev]);
    if (n != null) { measured = n; baseline = n; baselineSeq = ev.seq; break; }
  }
  const contentEvents = new Set(["user_message", "assistant_message", "tool_call_result", "message.created"]);
  const growth = events.filter((ev) => ev.seq > baselineSeq && contentEvents.has(ev.type)).reduce(
    (sum, ev) => sum + estimateEventPayloadTokens(ev.payload as Record<string, unknown>), 0,
  );
  const usedTokens = baseline + growth;

  const limitTokens =
    modelItem?.contextLimit && modelItem.contextLimit > 0
      ? modelItem.contextLimit
      : DEFAULT_CONTEXT_LIMIT_TOKENS;

  const beforeTokens =
    typeof compactionPayload.beforeTokens === "number"
      ? compactionPayload.beforeTokens
      : typeof compactionPayload.beforeChars === "number"
        ? estimateTokensFromChars(compactionPayload.beforeChars)
        : 0;
  const afterTokens =
    typeof compactionPayload.afterTokens === "number"
      ? compactionPayload.afterTokens
      : typeof compactionPayload.afterChars === "number"
        ? estimateTokensFromChars(compactionPayload.afterChars)
        : 0;

  return {
    usedTokens: Math.max(0, Math.round(usedTokens)),
    limitTokens,
    ratio: limitTokens > 0 ? usedTokens / limitTokens : 0,
    messageCount: events.filter(
      (ev) => ev.type === "user_message" || ev.type === "assistant_message",
    ).length,
    toolResultCount: events.filter((ev) => ev.type === "tool_call_result").length,
    summaryCount: events.filter(successfulCompaction).length,
    lastSummary: summary || undefined,
    lastCompactedAt: compaction?.createdAt,
    lastSavedTokens:
      beforeTokens > afterTokens ? Math.round(beforeTokens - afterTokens) : undefined,
    systemSessionId:
      typeof compactionPayload.systemSessionId === "string"
        ? compactionPayload.systemSessionId
        : undefined,
    source: measured != null ? "measured" : modelItem?.contextLimit ? "model" : "estimated",
  };
}