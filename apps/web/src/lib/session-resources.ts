import { permissionDeniedText } from "@/lib/permissions";

// What a conversation's computer and model problems mean to the user, kept
// apart from React so the mapping can be tested. The server sends stable codes
// (see apps/server/internal/computers/errors.go and
// runtime/computer_session_resources.go); raw server text is never shown.

export type ComputerErrorCode =
  | "computer_deleted"
  | "computer_deleting"
  | "computer_unavailable"
  | "computer_pending_approval"
  | "computer_creating"
  | "computer_creation_uncertain"
  | "computer_runtime_ended"
  | "computer_state_changed"
  | "computer_replace_unavailable"
  | "computer_in_use"
  | "computer_server_managed"
  | "computer_no_display"
  | "computer_no_terminal"
  | "computer_session_required"
  | "workspace_node_missing"
  | "workspace_not_configured"
  | "permission_denied"
  | "acp_computer_fixed";

const computerMessages: Record<ComputerErrorCode, string> = {
  computer_deleted: "这台电脑已删除",
  computer_deleting: "这台电脑正在删除",
  computer_unavailable: "这台电脑暂时无法使用",
  computer_pending_approval: "这台电脑需要先确认创建",
  computer_creating: "这台电脑正在创建，请稍候",
  computer_creation_uncertain: "创建结果还未确认，请核实创建结果",
  computer_runtime_ended: "这台电脑的运行环境已结束，可以重新创建",
  computer_state_changed: "状态已在别处更新，已刷新",
  computer_replace_unavailable: "无法确认旧的运行环境已删除，请在电脑设置中处理",
  computer_in_use: "这台电脑正在使用，等对话结束后再试",
  computer_server_managed: "工作区电脑随空间一起管理，不能在这里修改",
  computer_no_display: "这台电脑没有桌面",
  computer_no_terminal: "这台电脑不支持终端",
  computer_session_required: "先发送一条消息，再打开这台电脑的终端",
  workspace_node_missing: "空间的运行设备已删除，请在空间设置里重新选择运行设备",
  workspace_not_configured: "空间还没有运行设备，请在空间设置里选择运行设备",
  permission_denied: "没有管理电脑的权限",
  acp_computer_fixed: "ACP 对话固定在主电脑上运行，不能切换电脑。",
};

/** Plain Chinese for an access reason code ("" means available). */
export function computerAccessMessage(reason: string | undefined): string {
  if (!reason) return "";
  return computerMessages[reason as ComputerErrorCode] ?? computerMessages.computer_unavailable;
}

/**
 * What a member may do with the computer being viewed. A reason is a code
 * for computerAccessMessage; empty when the action is allowed.
 */
export type ComputerAccess = {
  serverComputerId: string;
  computerId: string;
  computerName: string;
  provider: string;
  server: boolean;
  canManage: boolean;
  canStart: boolean;
  canOpenDesktop: boolean;
  canOpenTerminal: boolean;
  startReason?: string;
  desktopReason?: string;
  terminalReason?: string;
  workspace?: { enableComputer: boolean; status: string; lastError: string | null };
};

// Session scopes temporary runtimes. An explicit sidebar choice (including
// the server's real ID) takes precedence over the draft or session default.
export function workbenchAccessRequest(agentId: string, sessionId: string | null, draftComputerId: string, viewedComputerId: string | null) {
  const computerId = viewedComputerId ?? (sessionId ? "" : draftComputerId);
  const query = new URLSearchParams();
  if (sessionId) query.set("session", sessionId);
  if (computerId) query.set("computerId", computerId);
  return {
    url: `/api/agents/${encodeURIComponent(agentId)}/cloud/computer-access${query.size ? `?${query}` : ""}`,
    method: computerId ? "POST" : "GET",
    computerId,
  };
}

type ErrorWithBody = { status?: unknown; body?: unknown };

/** The stable code of a failed API call, or "" when it carries none. */
export function apiErrorCode(error: unknown): string {
  const body = (error as ErrorWithBody | null)?.body;
  if (!body || typeof body !== "object") return "";
  const code = (body as { code?: unknown }).code;
  return typeof code === "string" ? code : "";
}

/** The runtime a coded lifecycle error is about, when the server sent one. */
export function apiErrorRuntime<T>(error: unknown): T | null {
  const body = (error as ErrorWithBody | null)?.body;
  if (!body || typeof body !== "object") return null;
  const runtime = (body as { runtime?: unknown }).runtime;
  return runtime && typeof runtime === "object" ? (runtime as T) : null;
}

/**
 * Plain Chinese for a failed computer request. Unknown failures get the
 * caller's fallback sentence, never the server's English text.
 */
export function computerErrorMessage(error: unknown, fallback: string): string {
  // Permission refusals carry a sentence written for the user; show it.
  const denied = permissionDeniedText((error as ErrorWithBody | null)?.body as Record<string, unknown> | undefined);
  if (denied) return denied;
  const code = apiErrorCode(error);
  if (code in computerMessages) return computerMessages[code as ComputerErrorCode];
  const status = (error as ErrorWithBody | null)?.status;
  if (status === 403) return "没有管理电脑的权限";
  if (status === 404) return computerMessages.computer_deleted;
  return fallback;
}

export type SessionComputerRef = { computerId: string; computerName: string };

export type SessionComputerProblem = {
  code: "computer_deleted" | "computer_deleting" | "computer_unavailable";
  /** For computer_unavailable: node_missing (its device was removed) or adapter_unavailable. */
  reason?: string;
  computerId: string;
  computerName?: string;
  provider?: string;
  /** True while the conversation still points at the computer. */
  selected: boolean;
  eventSeq?: number;
  fallback: SessionComputerRef;
};

export type SessionModelRef = {
  model: string;
  modelRouteId: string;
  label: string;
  automatic?: boolean;
};

export type SessionModelProblem = {
  code: "model_unavailable" | "model_route_unavailable" | "model_no_route";
  reason: string;
  source: "session" | "default";
  model?: string;
  modelRouteId?: string;
  label: string;
  fallback?: SessionModelRef | null;
};

export type SessionResources = {
  computer: SessionComputerProblem | null;
  model: SessionModelProblem | null;
};

export type SessionNoticeAction =
  | { kind: "use-workspace" }
  | { kind: "acknowledge-computer" }
  | { kind: "reset-model"; fallback: SessionModelRef }
  | { kind: "choose-computer" }
  | { kind: "choose-model" }
  | { kind: "configure-models" };

export type SessionNotice = {
  /** Identity of the problem; dismissing hides only this exact one. */
  key: string;
  resource: "computer" | "model";
  message: string;
  primary: { label: string; action: SessionNoticeAction };
  secondary: { label: string; action: SessionNoticeAction } | null;
};

const quoted = (name: string | undefined) => (name ? `「${name}」` : "");

export function computerNotice(sessionId: string, p: SessionComputerProblem): SessionNotice {
  const name = quoted(p.computerName);
  const message = p.reason === "disabled"
    ? `此空间已停用直连电脑${name}，对话已改回服务器电脑`
    : p.code === "computer_deleted"
    ? `这个对话选择的电脑${name}已删除`
    : p.code === "computer_deleting"
      ? `这个对话选择的电脑${name}正在删除`
      : p.reason === "node_missing"
        ? `这个对话选择的电脑${name}所在的设备已删除`
        : `这个对话选择的电脑${name}已不可用`;
  return {
    key: `${sessionId}:computer:${p.code}:${p.computerId}:${p.eventSeq ?? 0}`,
    resource: "computer",
    message,
    // After a deletion the server already runs on the workspace; the primary
    // action then only confirms it for every client of the conversation.
    primary: { label: p.reason === "disabled" ? "知道了" : "改用工作区", action: p.selected ? { kind: "use-workspace" } : { kind: "acknowledge-computer" } },
    secondary: { label: "选择电脑", action: { kind: "choose-computer" } },
  };
}

export function modelNotice(sessionId: string, p: SessionModelProblem): SessionNotice {
  const key = `${sessionId}:model:${p.code}:${p.model ?? ""}:${p.modelRouteId ?? ""}`;
  if (p.code === "model_no_route") {
    return {
      key,
      resource: "model",
      message: "没有可用的模型",
      primary: { label: "配置模型", action: { kind: "configure-models" } },
      secondary: null,
    };
  }
  const subject = p.source === "default" ? "默认模型" : "模型";
  const message = p.label ? `${subject}「${p.label}」已不可用` : `这个对话的${subject}已不可用`;
  const choose = { label: "选择模型", action: { kind: "choose-model" } as SessionNoticeAction };
  if (!p.fallback) return { key, resource: "model", message, primary: choose, secondary: null };
  const target = p.fallback.automatic || !p.fallback.label ? "自动选择" : `「${p.fallback.label}」`;
  return {
    key,
    resource: "model",
    message,
    primary: { label: `改用${target}`, action: { kind: "reset-model", fallback: p.fallback } },
    secondary: choose,
  };
}

/**
 * The one notice to show above the composer. A broken model blocks every turn,
 * so it comes before the computer. Dismissed notices stay hidden.
 */
export function sessionNotice(
  sessionId: string,
  resources: SessionResources | null,
  dismissed: ReadonlySet<string> = new Set(),
): SessionNotice | null {
  if (!resources) return null;
  const candidates: SessionNotice[] = [];
  if (resources.model) candidates.push(modelNotice(sessionId, resources.model));
  if (resources.computer) candidates.push(computerNotice(sessionId, resources.computer));
  return candidates.find(n => !dismissed.has(n.key)) ?? null;
}

/** Session event types that change what the notice shows. */
export function isSessionResourceEvent(type: string): boolean {
  return type === "computer.selection_released" || type === "computer.notice_acknowledged";
}

// The computer selector and the notice both change a conversation's computer.
// They tell each other through one window event instead of sharing state.
export const COMPUTER_SELECTION_EVENT = "zakura:computer-selection";
export type ComputerSelectionDetail = { agentId: string; sessionId: string; computerId: string | null };

export function announceComputerSelection(detail: ComputerSelectionDetail) {
  if (typeof window === "undefined" || typeof window.dispatchEvent !== "function") return;
  window.dispatchEvent(new CustomEvent<ComputerSelectionDetail>(COMPUTER_SELECTION_EVENT, { detail }));
}

/** Reads agent and session ids back out of a session computer route. */
export function sessionFromSelectionUrl(url: string): { agentId: string; sessionId: string } | null {
  const match = /\/agents\/([^/]+)\/cloud\/sessions\/([^/]+)\/computer$/.exec(url);
  if (!match) return null;
  return { agentId: decodeURIComponent(match[1]), sessionId: decodeURIComponent(match[2]) };
}
