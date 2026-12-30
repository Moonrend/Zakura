/**
 * Maps ACP authentication failures (protocol authenticate, terminal ticket,
 * Codex device flow) to a specific, actionable reason. The server tags known
 * cases with `code`; older servers only send the English message, so the
 * message is matched as a fallback.
 */
export type AcpAuthFailureKind = "busy" | "reconcile" | "node_offline" | "timeout" | "unknown_outcome" | "failed" | "conflict" | "server_region"
  | "manage_required" | "personal_login_missing" | "space_login_exists" | "other";

export type AcpAuthFailure = { kind: AcpAuthFailureKind; message: string; retryable: boolean };

/** A fresh account check can take one 60 s handshake. */
export const ACP_ACCOUNT_TIMEOUT_MS = 70_000;
/** Client budget for terminal tickets and cancellation, including the 30 s lock wait. */
export const ACP_AUTH_REQUEST_TIMEOUT_MS = 45_000;

function errorParts(error: unknown): { status?: number; code?: string; message: string; name?: string } {
  if (error && typeof error === "object") {
    const e = error as { status?: unknown; body?: unknown; message?: unknown; name?: unknown };
    const body = e.body && typeof e.body === "object" ? e.body as Record<string, unknown> : {};
    return {
      status: typeof e.status === "number" ? e.status : undefined,
      code: typeof body.code === "string" ? body.code : undefined,
      message: typeof e.message === "string" ? e.message : String(error),
      name: typeof e.name === "string" ? e.name : undefined,
    };
  }
  return { message: String(error) };
}

export function classifyAcpAuthError(error: unknown): AcpAuthFailure {
  const { status, code, message, name } = errorParts(error);
  const lower = message.toLowerCase();
  // Subscription logins belong to the Space; only its managers change them.
  if (code === "permission_denied") {
    return { kind: "manage_required", retryable: false, message };
  }
  if (code === "acp_login_manage_required") {
    return { kind: "manage_required", retryable: false, message: "需要「管理 Agent」权限才能登录或退出这个 Agent。" };
  }
  if (code === "acp_busy") {
    return { kind: "busy", retryable: true, message: "Agent 正在运行或登录中，请稍后再试。" };
  }
  if (code === "acp_personal_login_missing") {
    return { kind: "personal_login_missing", retryable: false, message: "没有可以迁移的个人登录。" };
  }
  if (code === "acp_space_login_exists") {
    return { kind: "space_login_exists", retryable: false, message: "这个空间已经有登录。确认替换后再迁移你的个人登录。" };
  }
  if (code === "codex_server_region_unsupported") {
    return { kind: "server_region", retryable: false, message: "OpenAI 不支持服务器所在地区的设备登录，请在运行节点上登录。" };
  }
  if (code === "auth_home_conflict" || (code === "auth_failed" && message.startsWith("ACP HOME "))) {
    return { kind: "failed", retryable: true, message };
  }
  if (code === "auth_failed") {
    const reason = lower.includes("session/new") || lower.includes("session could not reopen")
      ? "登录后未能打开 Agent 会话，请先重新检查登录。"
      : lower.includes("requires a native grok account")
        ? "Grok 设备登录需要原生账号模式。请检查 Agent 的认证方式并重新连接。"
        : lower.includes("unsupported acp authentication method")
          ? "Agent 不支持这个登录方式，请重新检查登录或选择其他方式。"
          : "Agent 拒绝了本次认证。请重试登录，或选择其他登录方式。";
    return { kind: "failed", retryable: true, message: reason };
  }
  if (code === "auth_cancelled") return { kind: "other", retryable: true, message: "已取消登录，可以重新开始。" };
  if (code === "auth_unavailable") return { kind: "other", retryable: true, message: "暂时无法使用此认证方式，请检查 Agent 配置后重试。" };
  if (code === "auth_outcome_unknown" || lower.includes("outcome unknown") || lower.includes("outcome is unknown")) {
    return { kind: "unknown_outcome", retryable: false, message: "认证结果未知，此配置已被隔离保护。请管理员确认后在 Agent 设置中解除认证隔离，再重新登录。" };
  }
  if (lower.includes("reconcile profile authentication")) {
    return { kind: "reconcile", retryable: false, message: "上一次认证结果未确认，认证锁需要管理员在 Agent 设置中解除隔离后才能重新登录；等待不会自动恢复。" };
  }
  if (code === "auth_busy" || lower.includes("another profile authentication is active")
    || lower.includes("profile authentication is busy") || lower.includes("authentication or prompt is active")
    || lower.includes("lock expired or was replaced")) {
    return { kind: "busy", retryable: true, message: "认证被占用：同一配置的另一个登录或 Agent 启动正在进行。请先完成或取消那个登录，稍后再试。" };
  }
  if (code === "node_offline" || status === 503 || lower.includes("node agent is offline") || lower.includes("infrastructure is not available")) {
    return { kind: "node_offline", retryable: true, message: "运行节点离线，无法完成认证。请确认节点在线后重试。" };
  }
  if (code === "auth_timeout" || status === 504 || name === "TimeoutError" || lower.includes("timed out") || lower.includes("signal timed out")) {
    return { kind: "timeout", retryable: true, message: "认证请求超时，请重新检查登录状态后再试。" };
  }
  if (lower.includes("attempt is busy or changed")) {
    return { kind: "conflict", retryable: true, message: "认证状态正在后台更新，请稍后再查询。" };
  }
  return { kind: "other", retryable: true, message: message || "认证失败" };
}

export function describeAcpAuthError(error: unknown): string {
  return classifyAcpAuthError(error).message;
}

/** Server-side device attempt `error` strings are English; give the user the cause. */
export function describeAcpDeviceAttemptError(error: string | undefined): string {
  if (!error) return "设备登录失败";
  const lower = error.toLowerCase();
  if (lower.includes("infrastructure is not available") || lower.includes("target is no longer available")) {
    return "运行节点离线或不可用，设备登录已结束。请确认节点在线后重新开始。";
  }
  if (lower.includes("target or profile changed") || lower.includes("target changed")) return "Agent 配置或运行节点已变更，设备登录已结束，请重新开始。";
  if (lower.includes("interrupted")) return "设备登录被中断，请重新开始。";
  if (lower.includes("expired")) return "设备码已过期，请重新开始。";
  if (lower.includes("token exchange failed") || lower.includes("authorization failed") || lower.includes("invalid codex identity")) return "Codex 授权失败，请重新开始设备登录。";
  if (lower.includes("secure credential write")) return "运行节点不支持安全写入凭据，请升级节点后重试。";
  if (lower.includes("device authentication")) return "未能完成设备登录，请重新开始。";
  return error;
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
  return failure.kind === "busy" || failure.kind === "reconcile" || failure.kind === "unknown_outcome" || failure.kind === "node_offline"
    ? failure.message
    : error;
}
