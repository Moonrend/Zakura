import { permissionDeniedText } from "./permissions";
// What a failed ACP Agent start means to the user: preparing a conversation
// with an ACP runtime (POST /api/agents/{id}/acp/draft) and background starts
// (acp.runtime.updated in state "error"). The server sends a stable `code`
// when it knows what went wrong; raw server text is never the message, only
// an optional detail behind a disclosure.

export type AcpStartAction =
  /** Prepare the conversation again. */
  | "retry"
  /** Sign in to the ACP Agent on its detail page. */
  | "login"
  /** Prepare the runtime image (workspace image upgrade dialog). */
  | "prepare_image"
  /** Open the ACP Agent's settings (re-enable, check its configuration). */
  | "settings"
  /** Open the devices page (a runtime device is offline). */
  | "devices";

export type AcpStartFailure = {
  /** known: the server answered; unknown_outcome: we don't know whether a draft was created. */
  kind: "known" | "unknown_outcome";
  code: string;
  message: string;
  action: AcpStartAction | null;
  /** Server text for a details/tooltip view, when it adds something. */
  detail?: string;
  /** The server couldn't be reached at all (worth one automatic retry). */
  unreachable?: boolean;
};

/** Codes worth one automatic retry after a short wait (the Agent is busy right now). */
export const ACP_RETRY_LATER_CODES = new Set(["acp_busy"]);
export const ACP_RETRY_LATER_MS = 2000;

const KNOWN: Record<string, { message: string; action: AcpStartAction | null }> = {
  node_offline: { message: "运行设备离线", action: "devices" },
  acp_bad_request: { message: "创建对话的请求无效", action: "retry" },
  acp_profile_not_found: { message: "这个 Agent 已不在空间里，请选择其他执行方", action: null },
  acp_profile_invalid: { message: "此 Agent 的配置不完整，请在空间设置中检查登录方式和必填项", action: "settings" },
  acp_busy: { message: "Agent 正在登录或运行中，请稍后再试", action: "retry" },
  acp_cleanup_pending: { message: "上一次连接已中断，请重新登录", action: "login" },
  acp_project_unavailable: { message: "这个项目的目录不可用，请检查目录后重试", action: "retry" },
  acp_login_manage_required: { message: "需要「管理 Agent」权限才能登录或退出这个 Agent", action: null },
  acp_disabled: { message: "这个 Agent 已在空间里停用", action: "settings" },
  acp_image_not_ready: { message: "Agent 的运行镜像还没准备好", action: "prepare_image" },
  acp_login_required: { message: "需要先登录这个 Agent", action: "login" },
  acp_workspace_trust_required: { message: "Cursor 需要信任当前目录。请在 Agent 设置中确认工作区信任后重连。", action: "settings" },
  acp_mcp_unavailable: { message: "Agent 需要的 MCP 服务暂时不可用", action: "retry" },
  acp_start_failed: { message: "Agent 启动失败", action: "retry" },
};

/** Labels for the one action a failure offers. */
export const ACP_START_ACTION_LABELS: Record<AcpStartAction, string> = {
  retry: "重试",
  login: "去登录",
  prepare_image: "准备镜像…",
  settings: "Agent 设置",
  devices: "查看设备",
};

/**
 * What a standby that couldn't start the Space default means for a new
 * conversation: a failure line, the login notice, a quiet fall back to Zakura,
 * or nothing (capacity: draft preparation cold-starts the Agent).
 */
export function describeStandbyReason(reason: string | undefined):
  | { kind: "failure"; failure: AcpStartFailure }
  | { kind: "login" }
  | { kind: "fallback" }
  | { kind: "none" } {
  switch (reason) {
    case "login_required":
      return { kind: "login" };
    case "profile_unavailable":
      return { kind: "fallback" };
    case "capacity":
      return { kind: "none" };
    case "node_offline":
      return { kind: "failure", failure: { kind: "known", ...describeAcpStartCode(reason) } };
    case "image_not_ready":
      return { kind: "failure", failure: { kind: "known", code: "acp_image_not_ready", message: "Agent 的运行镜像还没准备好", action: "prepare_image" } };
    default:
      return { kind: "failure", failure: { kind: "known", code: reason ?? "start_failed", message: "Agent 启动失败", action: "retry" } };
  }
}

/** The ACP Agent's detail page, where login and its settings live. */
export function acpAgentSettingsHref(spaceId: string, profileId: string): string {
  return `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/agents?agent=${encodeURIComponent(profileId)}`;
}

export function acpDeviceHref(canManageDevices: boolean, nodeId?: string | null): string | null {
  if (!canManageDevices) return null;
  return nodeId ? `/dashboard/runners/${encodeURIComponent(nodeId)}` : "/dashboard/runners";
}

function text(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

/** Message and action for a server code; unknown codes say "Agent 启动失败" and keep the text as detail. */
export function describeAcpStartCode(code: string | undefined, serverText?: string): Omit<AcpStartFailure, "kind"> {
  const detail = text(serverText) || undefined;
  // Older persisted runtime snapshots have only the transport error or a generic code.
  if ((!code || code === "acp_start_failed") && /^(?:runtime node agent is offline|(?:ACP )?runner disconnected)$/.test(detail ?? "")) code = "node_offline";
  const known = code ? KNOWN[code] : undefined;
  if (known) return { code: code!, ...known, ...(detail ? { detail } : {}) };
  return { code: code ?? "", message: "Agent 启动失败", action: "retry", ...(detail ? { detail } : {}) };
}

type ErrorLike = { name?: unknown; status?: unknown; body?: unknown; message?: unknown };

/**
 * Classifies a failed draft request. A response with an error status and
 * body is a known failure; a timeout, a network error, a reset connection or
 * a gateway error from the dev proxy (server restarting) is an unknown outcome:
 * the draft may or may not exist, so the caller reconciles.
 */
export function classifyAcpDraftError(error: unknown): AcpStartFailure {
  const e = (error ?? {}) as ErrorLike;
  const status = typeof e.status === "number" ? e.status : 0;
  const body = e.body && typeof e.body === "object" ? (e.body as Record<string, unknown>) : {};
  const code = text(body.code);
  // errorDetail is the raw server text; error is already Chinese for coded failures.
  const serverText = text(body.errorDetail) || text(body.error) || (status ? text(e.message) : "");
  const timeout = e.name === "TimeoutError" || e.name === "AbortError";
  const network = !status && !timeout; // TypeError: Failed to fetch, broken body, …
  const gateway = (status === 502 || status === 503 || status === 504) && !code;
  if (timeout || network || gateway) {
    return {
      kind: "unknown_outcome",
      code: timeout ? "timeout" : "unreachable",
      message: "没有确认 Agent 是否准备好",
      action: "retry",
      unreachable: network || gateway,
    };
  }
  const denied = permissionDeniedText(body);
  if (denied) return { kind: "known", code, message: denied, action: null };
  if (code) return { kind: "known", ...describeAcpStartCode(code, serverText) };
  return {
    kind: "known",
    code: "",
    message: status === 403 ? "没有使用这个 Agent 的权限" : "Agent 准备失败",
    action: status === 403 ? null : "retry",
    ...(serverText ? { detail: serverText } : {}),
  };
}

/**
 * A background start failure (acp.runtime.updated state "error"): the mapped
 * sentence for its code, or "Agent 启动失败" with the server text as detail.
 */
export function describeAcpRuntimeFailure(update: { code?: unknown; error?: unknown; errorDetail?: unknown }): Omit<AcpStartFailure, "kind"> {
  return describeAcpStartCode(text(update.code) || undefined, text(update.errorDetail) || text(update.error));
}

/** One id per runtime selection attempt; resent on every retry of it (the draft endpoint replays). */
export function newAcpDraftRequestId(): string {
  const random = typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
    ? crypto.randomUUID()
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
  return `draft:${random}`.slice(0, 64);
}

/** A failure already classified (thrown on from the reconcile path). */
export function isAcpStartFailure(value: unknown): value is AcpStartFailure {
  return Boolean(value && typeof value === "object" && "kind" in value && "message" in value && "action" in value
    && ((value as AcpStartFailure).kind === "known" || (value as AcpStartFailure).kind === "unknown_outcome"));
}
