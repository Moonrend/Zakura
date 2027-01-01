import { permissionDeniedText } from "./permissions";

/**
 * Maps ACP authentication failures (protocol authenticate, terminal ticket,
 * Codex device flow) to a specific, actionable reason. The server tags known
 * cases with `code`; older servers only send the English message, so the
 * message is matched as a fallback.
 */
export type AcpAuthFailureKind = "busy" | "node_offline" | "timeout" | "failed" | "conflict" | "server_region"
  | "manage_required" | "personal_login_missing" | "space_login_exists" | "turn_running" | "interrupted" | "device_login_required"
  | "unavailable" | "cancelled" | "other";

/**
 * The one thing the UI offers next to the message: nothing to do, wait,
 * retry, reconnect, start the device login, open the devices page, or the permission helper.
 */
export type AcpAuthAction = "none" | "wait" | "retry" | "reconnect" | "device_login" | "devices" | "permission";

export type AcpAuthFailure = {
  kind: AcpAuthFailureKind;
  message: string;
  retryable: boolean;
  action?: AcpAuthAction;
  code?: string;
  /** Text for a tooltip only: the adapter's own message or an unmapped server text. */
  detail?: string;
};

/** A fresh account check can take one 60 s handshake. */
export const ACP_ACCOUNT_TIMEOUT_MS = 70_000;
/** Client budget for terminal tickets and cancellation, including the 30 s lock wait. */
export const ACP_AUTH_REQUEST_TIMEOUT_MS = 45_000;

export const ACP_AUTH_GENERIC_MESSAGE = "登录失败，请重试";

function errorParts(error: unknown): { status?: number; code?: string; message: string; name?: string; detail?: string; body?: Record<string, unknown> } {
  if (error && typeof error === "object") {
    const e = error as { status?: unknown; body?: unknown; message?: unknown; name?: unknown };
    const body = e.body && typeof e.body === "object" ? e.body as Record<string, unknown> : {};
    const bodyError = typeof body.error === "string" ? body.error : undefined;
    return {
      status: typeof e.status === "number" ? e.status : undefined,
      code: typeof body.code === "string" ? body.code : typeof body.errorCode === "string" ? body.errorCode : undefined,
      message: bodyError ?? (typeof e.message === "string" ? e.message : String(error)),
      name: typeof e.name === "string" ? e.name : undefined,
      detail: typeof body.detail === "string" && body.detail.trim() ? body.detail.trim() : undefined,
      body,
    };
  }
  return { message: String(error) };
}

const cjk = /[\u3400-\u9fff]/;
const legacyInterruption = /认证隔离|隔离保护|检查认证恢复|正在清理上一次的 Agent 进程|cleanup is unconfirmed|outcome (?:is )?unknown|reconcile profile authentication/i;
const retryLoginText = "上一次登录已中断，请重新登录。";

/** The server's fixed Chinese text when it sent one; otherwise ours. Never raw English. */
function serverText(message: string, fallback: string): string {
  const text = message.trim();
  return text && cjk.test(text) ? text : fallback;
}

export function classifyAcpAuthError(error: unknown): AcpAuthFailure {
  const { status, code, message, name, detail, body } = errorParts(error);
  const lower = message.toLowerCase();
  const known = (kind: AcpAuthFailureKind, action: AcpAuthAction, fallback: string, extra: Partial<AcpAuthFailure> = {}): AcpAuthFailure => ({
    kind, action, code, retryable: action === "retry" || action === "wait" || action === "reconnect" || action === "device_login",
    message: serverText(message, fallback), ...extra,
  });
  switch (code) {
    case "permission_denied":
      return known("manage_required", "permission", "", {
        retryable: false,
        message: permissionDeniedText({ ...body, code }) ?? "你没有执行这个操作的权限，请联系团队管理员。",
      });
    case "acp_login_manage_required":
      return known("manage_required", "none", "需要「管理 Agent」权限才能登录或退出这个 Agent。");
    case "acp_turn_running":
      return known("turn_running", "wait", "Agent 正在运行，请等它结束后再试。");
    case "acp_busy":
      return known("busy", "wait", "Agent 正在运行或登录中，请稍后再试。");
    case "auth_busy":
      return known("busy", "retry", "这个 Agent 正在登录或启动，请稍后重试。");
    case "acp_cleanup_pending":
    case "auth_reconcile_required":
    case "auth_outcome_unknown":
      // Older servers may still send instructions for the retired recovery UI.
      return { kind: "interrupted", action: "retry", retryable: true, code, message: retryLoginText };
    case "auth_interrupted":
      return known("interrupted", "retry", retryLoginText);
    case "auth_home_conflict":
      return known("failed", "retry", "登录目录有冲突，原登录已保留，请重试登录。");
    case "auth_failed":
      return known("failed", "retry", lower.includes("session/new") || lower.includes("session could not reopen")
        ? "登录后未能打开 Agent 会话，请先重新检查登录。"
        : "Agent 拒绝了本次登录，请重试登录，或选择其他登录方式。", { detail });
    case "acp_device_login_required":
      return known("device_login_required", "device_login", "需要先用设备码登录。");
    case "node_offline":
      return known("node_offline", "devices", "运行节点离线，无法完成登录。请确认节点在线后重试。");
    case "auth_timeout":
      return known("timeout", "retry", "登录请求超时，请重试。");
    case "auth_unavailable":
      return known("unavailable", "retry", "暂时无法使用这个登录方式，请稍后重试。");
    case "auth_cancelled":
      return known("cancelled", "retry", "已取消登录。");
    case "codex_server_region_unsupported":
      return known("server_region", "none", "OpenAI 不支持服务器所在地区的设备登录，请在运行节点上登录。");
    case "acp_personal_login_missing":
      return known("personal_login_missing", "none", "没有可以迁移的个人登录。");
    case "acp_space_login_exists":
      return known("space_login_exists", "none", "这个空间已经有登录。确认替换后再迁移你的个人登录。");
  }
  // Servers before fixed codes sent English text only; keep the old matching as a fallback.
  if (!code) {
    if (legacyInterruption.test(message)) {
      return { kind: "interrupted", action: "retry", retryable: true, message: retryLoginText };
    }
    if (lower.includes("another profile authentication is active") || lower.includes("profile authentication is busy")
      || lower.includes("authentication or prompt is active") || lower.includes("lock expired or was replaced")) {
      return known("busy", "retry", "这个 Agent 正在登录或启动，请稍后重试。");
    }
    if (status === 503 || lower.includes("node agent is offline") || lower.includes("infrastructure is not available")) {
      return known("node_offline", "devices", "运行节点离线，无法完成登录。请确认节点在线后重试。");
    }
    if (status === 504 || name === "TimeoutError" || lower.includes("timed out")) {
      return known("timeout", "retry", "登录请求超时，请重试。");
    }
    if (lower.includes("attempt is busy or changed")) {
      return known("conflict", "retry", "登录状态正在后台更新，请稍后再查询。");
    }
  }
  // Unknown codes and untagged errors: a Chinese server text is shown as is;
  // anything else becomes the generic sentence with the original as a tooltip.
  const text = message.trim();
  if (text && cjk.test(text)) return { kind: "other", action: "retry", retryable: true, code, message: text, detail };
  return { kind: "other", action: "retry", retryable: true, code, message: ACP_AUTH_GENERIC_MESSAGE, detail: text || detail };
}

export function describeAcpAuthError(error: unknown): string {
  return classifyAcpAuthError(error).message;
}

/**
 * A finished device attempt's stored code and text. auth_failed keeps a stored
 * Chinese conflict text; English adapter text never becomes the message.
 */
export function describeAcpDeviceAttemptError(error: string | undefined, code?: string): string {
  if (code === "auth_cancelled") return "已取消登录。";
  if (code === "auth_timeout") return "登录码已过期，请重新登录。";
  if (code === "auth_outcome_unknown" || code === "auth_reconcile_required" || code === "acp_cleanup_pending" || (!code && legacyInterruption.test(error ?? ""))) return retryLoginText;
  if (code === "auth_failed" && /(?:failed to|could not|cannot|unable to) open (?:the )?browser|xdg-open/i.test(error ?? "")) {
    return "Agent 无法打开浏览器，请改用终端登录。";
  }
  if (error && cjk.test(error)) return error;
  if (code === "auth_failed" || !code) return "登录没有完成，请重新登录。";
  return classifyAcpAuthError({ message: error ?? "", body: { code } }).message;
}

export function describeAcpRouteWarning(warning?: string): string | undefined {
  const text = warning?.trim();
  if (!text) return undefined;
  if (text.startsWith("Zakura route did not take effect")) {
    return "Zakura 网关设置未生效，Agent 仍要求登录。使用 Agent 自己的账号登录会绕过 Zakura 网关。";
  }
  const unavailable = /^Zakura gateway model "([^"]+)" is not offered by this agent; it is using its own model "([^"]*)"/.exec(text);
  const failed = /^could not select Zakura gateway model "([^"]+)"; the agent is using "([^"]*)"/.exec(text);
  const models = unavailable ?? failed;
  if (models) {
    const reason = unavailable ? "Agent 不支持" : "无法切换到";
    return `${reason} Zakura 网关模型 ${models[1]}，正在使用 ${models[2] || "Agent 默认模型"}。`;
  }
  return text;
}

/** Runtime errors are not all auth errors; only rewrite the auth-specific ones. */
export function describeAcpRuntimeError(error: string): string {
  const failure = classifyAcpAuthError(new Error(error));
  return failure.kind === "busy" || failure.kind === "interrupted" || failure.kind === "node_offline"
    ? failure.message
    : error;
}
