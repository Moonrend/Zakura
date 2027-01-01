/**
 * chat-app 的纯函数助手与常量。
 *
 * 这些逻辑不依赖任何 React 状态，只做数据整形（会话分组、URL 同步、上下文窗口估算），
 * 从 chat-app.tsx 拆出以便单测与复用。行为保持不变。
 */
import {
  acpSessionOptions,
  estimateEventPayloadTokens,
  estimateTextTokens,
  estimateTokensFromChars,
  splitActiveSessions,
} from "@zakura/shared";
import type {
  AcpRuntimeState,
  AcpRuntimeStatus,
  CloudAgentEvent,
} from "@zakura/shared";
import { describeAcpRuntimeError } from "@/lib/acp-auth-errors";
import { describeAcpRuntimeFailure, type AcpStartAction } from "@/lib/acp-start-errors";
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

/** Keep the original unbound draft key for previously saved text. */
export function newDraftKey(project: string | null) {
  return project ? `__new__:${project}` : "__new__";
}

/** 默认展示的对话类型：日常对话 + ACP 对话（均为用户主动发起的会话） */
export const DEFAULT_VISIBLE_KINDS: readonly CloudAgentSessionKind[] = ["chat", "acp"];

/** 会话筛选器中的类型。Bot 工作线程通过原对话的后台任务面板访问。 */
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

/** 默认标题（含旧版「ACP · X」）统一显示为「新对话」；库里存的标题不变。 */
export function displaySessionTitle(title: string | null | undefined): string {
  const t = title?.trim() ?? "";
  if (!t || t === "New conversation" || t === "新对话" || t.startsWith("ACP · ")) return "新对话";
  return t;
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
      tooltip: runtimeLabel === "ACP" ? "ACP 对话" : `${runtimeLabel}（ACP）`,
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

/** 当前对话可以绕过类型筛选，但始终遵守侧栏的项目范围。 */
export function sessionsForSidebar<T extends Pick<CloudSession, "id" | "project" | "kind">>(
  sessions: readonly T[],
  project: string | null,
  viewingId: string | null,
  visibleKinds: readonly CloudAgentSessionKind[],
  gateway: boolean,
): T[] {
  return sessions.filter((s) => (s.project || null) === project &&
    (gateway || s.id === viewingId || matchesVisibleKinds(s, visibleKinds)));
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
    if (n != null && (n > 0 || n === 0 && (ev.payload as { message?: string }).message === "ACP 用量")) return n;
  }
  return null;
}

export function buildContextWindowInfo(
  events: CloudAgentEvent[],
  modelItem: ChatModelOption | undefined,
): ContextWindowInfo {
  const compaction = [...events].reverse().find(ev => successfulCompaction(ev) && (ev.payload as { provider?: string }).provider !== "acp");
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
  let reportedLimit = 0;
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const ev = events[i]!;
    if (ev.seq <= compactionSeq) break;
    if (ev.type !== "run_log") continue;
    const n = latestMeasuredPromptTokens([ev]);
    if (n != null) {
      const limit = (ev.payload as { data?: { contextLimit?: number } }).data?.contextLimit;
      if (typeof limit === "number" && limit > 0) reportedLimit = limit;
      measured = n; baseline = n; baselineSeq = ev.seq; break;
    }
  }
  const contentEvents = new Set(["user_message", "assistant_message", "tool_call_result", "message.created"]);
  const growth = events.filter((ev) => ev.seq > baselineSeq && contentEvents.has(ev.type)).reduce(
    (sum, ev) => sum + estimateEventPayloadTokens(ev.payload as Record<string, unknown>), 0,
  );
  const usedTokens = baseline + growth;

  const limitTokens =
    reportedLimit || modelItem?.contextLimit || 0;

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

  // An ACP Agent reports the conversation's running cost with its usage.
  let cost: ContextWindowInfo["cost"];
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const ev = events[i]!;
    if (ev.type !== "run_log") continue;
    const raw = (ev.payload as { data?: { cost?: { amount?: unknown; currency?: unknown } } }).data?.cost;
    if (raw && typeof raw.amount === "number" && Number.isFinite(raw.amount) && typeof raw.currency === "string" && raw.currency) {
      cost = { amount: raw.amount, currency: raw.currency };
      break;
    }
  }

  return {
    cost,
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

export type ChatAcpAuthMethod = {
  id: string;
  name: string;
  description?: string;
  type?: string;
};

export type ChatAcpCommand = {
  name: string;
  description?: string;
  input?: { hint?: string } | null;
};

export type ChatAcpAuthStatus = Omit<
  AcpRuntimeStatus,
  "state" | "authMethods" | "availableCommands"
> & {
  state: AcpRuntimeState | "auth_required" | "error";
  authMethods?: ChatAcpAuthMethod[];
  availableCommands?: ChatAcpCommand[];
};

export type AcpConfinedReason = "host_workspace" | "custom_command" | "runner_update_required" | "docker_update_required";
export type AcpAuthStatus = { state: "authenticated" | "unauthenticated" | "not_required" | "unknown"; accounts: Array<{ label: string; active: boolean }> };
export type AcpSpeed =
  | { type: "select"; currentId?: string; available: Array<{ id: string; name: string }>; configId: string }
  | { type: "boolean"; current: boolean; configId: string };

const CONFINED_REASONS = new Set(["host_workspace", "custom_command", "runner_update_required", "docker_update_required"]);

export function parseAcpAuthStatus(raw: unknown): AcpAuthStatus | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const v = raw as { state?: unknown; accounts?: unknown };
  const state = v.state === "authenticated" || v.state === "unauthenticated" || v.state === "not_required" ? v.state : "unknown";
  const accounts = Array.isArray(v.accounts)
    ? v.accounts.flatMap((a) => {
        const account = a as { label?: unknown; active?: unknown } | null;
        return account && typeof account.label === "string" && account.label.trim()
          ? [{ label: account.label.trim(), active: account.active === true }]
          : [];
      })
    : [];
  return { state, accounts };
}

export function parseAcpSpeed(raw: unknown): AcpSpeed | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const v = raw as { type?: unknown; configId?: unknown; current?: unknown; currentId?: unknown; available?: unknown };
  if (typeof v.configId !== "string" || !v.configId) return undefined;
  if (v.type === "boolean") return { type: "boolean", current: v.current === true, configId: v.configId };
  const available = normalizeAcpOptionList(v.available);
  if (!available.length) return undefined;
  return { type: "select", currentId: typeof v.currentId === "string" ? v.currentId : available[0]!.id, available, configId: v.configId };
}

export type ChatAcpRuntimeView = {
  options?: ReturnType<typeof acpSessionOptions>;
  initialConfig?: Record<string, string | boolean>;
  sessionCapabilities?: { list?: boolean; delete?: boolean; additionalDirectories?: boolean; options?: boolean };
  additionalDirectories?: string[];
  state?: ChatAcpAuthStatus["state"];
  authMethods?: ChatAcpAuthMethod[];
  authRequired?: boolean;
  routeWarning?: string;
  mcpReconnectRequired?: boolean;
  mcpGrantExpired?: boolean;
  error?: string;
  /** Stable code of the start failure (acp_login_required, …), when the server sent one. */
  errorCode?: string;
  /** Raw server text behind the error, for a tooltip only. */
  errorDetail?: string;
  /** Started without its MCP tools (mcpAttached false): the Chinese warning to show. */
  mcpWarning?: string;
  /** The Agent sees only its project directory (false: host-mode Space or a command-only agent). */
  confined?: boolean;
  /** Why a project conversation still sees the whole workspace. */
  confinedReason?: AcpConfinedReason;
  /** Sign-in state before the first prompt (auth/status). */
  authStatus?: AcpAuthStatus;
  /** The Agent's speed option: a select or a 快速 toggle. */
  speed?: AcpSpeed;
  modes?: { currentId?: string; available: Array<{ id: string; name: string }>; configId?: string };
  availableCommands?: ChatAcpCommand[];
  models?: {
    currentId?: string;
    available: Array<{ id: string; name: string }>;
    configId?: string;
  };
  reasoning?: {
    current?: string;
    available: Array<{ id: string; name: string }>;
    configId?: string;
  };
};

export function normalizeAcpOptionList(
  raw: unknown,
): Array<{ id: string; name: string }> {
  if (!Array.isArray(raw)) return [];
  const out: Array<{ id: string; name: string }> = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const obj = item as Record<string, unknown>;
    const id = String(obj.id ?? obj.value ?? obj.modelId ?? "").trim();
    if (!id) continue;
    const name = String(obj.name ?? obj.title ?? id).trim() || id;
    out.push({ id, name });
  }
  return out;
}

export function normalizeAcpCommands(raw: unknown): ChatAcpCommand[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: ChatAcpCommand[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const obj = item as Record<string, unknown>;
    const name = String(obj.name ?? "").trim();
    if (!name) continue;
    const description =
      typeof obj.description === "string" && obj.description.trim()
        ? obj.description.trim()
        : undefined;
    const rawInput = obj.input;
    let input: { hint?: string } | null | undefined;
    if (rawInput === null) {
      input = null;
    } else if (rawInput && typeof rawInput === "object") {
      const hint =
        typeof (rawInput as Record<string, unknown>).hint === "string"
          ? String((rawInput as Record<string, unknown>).hint).trim()
          : "";
      input = hint ? { hint } : null;
    }
    out.push({ name, description, ...(input !== undefined ? { input } : {}) });
  }
  return out;
}

export function mergeAcpRuntime(
  prev: ChatAcpRuntimeView | null,
  next: Partial<ChatAcpAuthStatus> & {
    configOptions?: unknown;
    initialConfig?: Record<string, string | boolean>;
    sessionCapabilities?: ChatAcpRuntimeView["sessionCapabilities"];
    additionalDirectories?: string[];
    code?: unknown;
    errorDetail?: unknown;
    mcpWarning?: unknown;
    mcpAttached?: unknown;
    confined?: unknown;
    confinedReason?: unknown;
    authStatus?: unknown;
    speed?: unknown;
    projectSwitch?: unknown;
  },
  opts?: { authoritative?: boolean },
): ChatAcpRuntimeView {
  const complete = Array.isArray(next.configOptions);
  const nextModesAvail = normalizeAcpOptionList(next.modes?.available);
  const modes = next.modes
    ? {
        currentId: next.modes.currentId ?? (complete ? undefined : prev?.modes?.currentId),
        configId: next.modes.configId ?? (complete ? undefined : prev?.modes?.configId),
        available:
          complete || nextModesAvail.length > 0 ? nextModesAvail : (prev?.modes?.available ?? []),
      }
    : complete && prev?.modes?.configId ? undefined : prev?.modes;

  const nextModelsAvail = normalizeAcpOptionList(next.models?.available);
  const models = next.models
    ? {
        currentId: next.models.currentId ?? (complete ? undefined : prev?.models?.currentId),
        available:
          complete || nextModelsAvail.length > 0
            ? nextModelsAvail
            : (prev?.models?.available ?? []),
        configId: next.models.configId ?? (complete ? undefined : prev?.models?.configId),
      }
    : complete && prev?.models?.configId ? undefined : prev?.models;

  const nextReasoningAvail = normalizeAcpOptionList(next.reasoning?.available);
  const hasExplicitEmptyReasoning =
    !next.reasoning && complete;
  const reasoning = next.reasoning
    ? {
        current: next.reasoning.current ?? (complete ? undefined : prev?.reasoning?.current),
        available:
          complete || nextReasoningAvail.length > 0
            ? nextReasoningAvail
            : (prev?.reasoning?.available ?? []),
        configId: next.reasoning.configId ?? (complete ? undefined : prev?.reasoning?.configId),
      }
    : hasExplicitEmptyReasoning
      ? undefined
      : prev?.reasoning;

  const parsedCommands = normalizeAcpCommands(next.availableCommands);
  const availableCommands = parsedCommands ?? prev?.availableCommands;

  // A close for a project switch is planned: not an error, not a disconnect.
  const nextIsHealthy = next.state === "idle" || next.state === "active" || Boolean(next.projectSwitch);
  const error = nextIsHealthy
    ? undefined
    : next.error !== undefined
      ? next.error || undefined
      : opts?.authoritative &&
          next.state !== undefined &&
          next.state !== "error" &&
          next.state !== "closed"
        ? undefined
        : prev?.error;

  // The code and detail belong to the error they came with.
  const fresh = next.error !== undefined;
  const errorCode = !error
    ? undefined
    : fresh
      ? (typeof next.code === "string" && next.code ? next.code : undefined)
      : prev?.errorCode;
  const errorDetail = !error
    ? undefined
    : fresh
      ? (typeof next.errorDetail === "string" && next.errorDetail.trim() ? next.errorDetail.trim() : undefined)
      : prev?.errorDetail;
  // A degraded start stays visible while MCP isn't attached; an authoritative
  // snapshot without the warning (or attached again) clears it.
  const mcpWarning = next.mcpAttached === true
    ? undefined
    : typeof next.mcpWarning === "string" && next.mcpWarning.trim()
      ? next.mcpWarning.trim()
      : opts?.authoritative && next.mcpAttached !== false
        ? undefined
        : prev?.mcpWarning;

  return {
    ...prev,
    options: complete ? acpSessionOptions(next.configOptions) : opts?.authoritative ? undefined : prev?.options,
    initialConfig: next.initialConfig ?? (opts?.authoritative ? undefined : prev?.initialConfig),
    sessionCapabilities: next.sessionCapabilities ?? (opts?.authoritative ? undefined : prev?.sessionCapabilities),
    additionalDirectories: next.additionalDirectories ?? (opts?.authoritative ? undefined : prev?.additionalDirectories),
    ...(next.state !== undefined ? { state: next.state } : {}),
    error,
    errorCode,
    errorDetail,
    mcpWarning,
    confined: typeof next.confined === "boolean" ? next.confined : prev?.confined,
    // The reason only applies while unconfined; a confined snapshot clears it.
    confinedReason: typeof next.confined === "boolean"
      ? (!next.confined && typeof next.confinedReason === "string" && CONFINED_REASONS.has(next.confinedReason)
          ? (next.confinedReason as AcpConfinedReason)
          : undefined)
      : prev?.confinedReason,
    authStatus: next.authStatus !== undefined ? parseAcpAuthStatus(next.authStatus) : opts?.authoritative ? undefined : prev?.authStatus,
    // A snapshot without speed (authoritative) means the Agent has none.
    speed: next.speed !== undefined ? parseAcpSpeed(next.speed) : complete || (opts?.authoritative && next.state !== undefined) ? undefined : prev?.speed,
    authMethods: next.authMethods ?? (opts?.authoritative && next.state !== undefined ? undefined : prev?.authMethods),
    authRequired: next.authRequired ?? (opts?.authoritative && next.state !== undefined ? undefined : prev?.authRequired),
    routeWarning: next.routeWarning !== undefined || opts?.authoritative
      ? next.routeWarning?.trim() || undefined
      : prev?.routeWarning,
    ...(next.mcpReconnectRequired !== undefined
      ? {
          mcpReconnectRequired: next.mcpReconnectRequired,
          mcpGrantExpired: next.mcpReconnectRequired && next.mcpGrantExpired === true,
        }
      : {}),
    modes,
    models,
    reasoning,
    ...(availableCommands ? { availableCommands } : {}),
  };
}

export type AcpComposerBar = {
  text: string;
  needsLogin: boolean;
  failed: boolean;
  /** Server text behind a failure, shown only in the expanded details. */
  detail?: string;
  /** The one action a coded failure offers besides 重试 (acp-start-errors). */
  action?: AcpStartAction | null;
};

/**
 * Only prompt when the user needs to sign in or recover from a failure.
 * Starting, closed and reconnecting Agents stay silent,
 * because sending a message starts or takes over the Agent by itself.
 */
export function acpComposerBar(
  runtime: ChatAcpRuntimeView | null,
  opts: { label: string; detail?: string | null; signingIn?: boolean; reconnectError?: string | null },
): AcpComposerBar | null {
  const mapped = runtime?.state === "error"
    ? describeAcpRuntimeFailure({ code: runtime.errorCode, error: runtime.error, errorDetail: runtime.errorDetail })
    : null;
  // An old login status cannot be acted on until the runtime device returns.
  if (mapped?.action === "devices" && !opts.reconnectError) {
    return { text: mapped.message, needsLogin: false, failed: true, action: mapped.action, detail: mapped.detail };
  }
  const needsLogin = Boolean(runtime?.authRequired || runtime?.state === "auth_required" || runtime?.authStatus?.state === "unauthenticated");
  const startFailed = runtime?.state === "error" && !needsLogin;
  // A coded failure gets its mapped sentence. Without a code, only errors we
  // recognize are spelled out. Other server text stays in the details.
  let failure: string | null = null;
  let detail: string | undefined;
  let action: AcpStartAction | null | undefined;
  if (opts.reconnectError) {
    failure = `Agent 启动失败：${opts.reconnectError}`;
  } else if (startFailed) {
    const raw = runtime?.error?.trim() ?? "";
    if (mapped && runtime?.errorCode) {
      failure = mapped.message;
      detail = mapped.detail;
      action = mapped.action;
    } else {
      const recognized = raw ? describeAcpRuntimeError(raw) : "";
      failure = recognized && recognized !== raw ? `Agent 启动失败：${recognized}` : "Agent 启动失败";
      detail = runtime?.errorDetail ?? (raw && recognized === raw ? raw : undefined);
    }
  }
  const text = opts.detail
    || (opts.signingIn || needsLogin ? `${opts.label} 需要登录` : null)
    || failure;
  return text
    ? { text, needsLogin, failed: failure !== null, ...(detail ? { detail } : {}), ...(action !== undefined ? { action } : {}) }
    : null;
}

export function shouldReportAcpStartupError(
  status: Pick<ChatAcpRuntimeView, "state" | "error"> | null | undefined,
): status is { state: "error"; error: string } {
  return Boolean(
    status &&
      status.state === "error" &&
      typeof status.error === "string" &&
      status.error.trim().length > 0,
  );
}

/**
 * 仅在启动错误确实指向工作区/节点镜像过旧或缺失 CLI 二进制时弹出镜像升级框；
 * 已经跑起 ACP JSON-RPC 进程后的上游模型错误（如 `ACP error -32603: No available channel...`）、
 * 认证错误或进程清理状态不应误弹镜像升级对话框。
 */
export function isLikelyAcpImageUpgradeError(
  error: string | null | undefined,
): boolean {
  const text = (error ?? "").trim();
  if (!text) return false;
  if (/^(?:ACP open session:\s*)?ACP error\s+-?\d+:/i.test(text)) {
    return false;
  }
  return /(?:executable file not found|command not found|no such file or directory|enoent|not installed|not found in \$?path|pull acp adapter|runtime node requires an update|unsupported protocol)/i.test(
    text,
  );
}

/**
 * The executor a new conversation starts with: the Space default when it's
 * Zakura or an enabled ACP profile; otherwise Zakura, with fallback=true so
 * the composer can say the default isn't available.
 */
export function newConversationRuntime(
  defaultRuntime: string | null | undefined,
  enabledProfiles: readonly string[],
  zakuraId: string,
): { runtimeId: string; fallback: boolean } {
  const def = defaultRuntime?.trim() || zakuraId;
  if (def === zakuraId) return { runtimeId: zakuraId, fallback: false };
  if (enabledProfiles.includes(def)) return { runtimeId: def, fallback: false };
  return { runtimeId: zakuraId, fallback: true };
}
