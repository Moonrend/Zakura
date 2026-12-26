/**
 * Maps ACP authentication failures (protocol authenticate, terminal ticket,
 * Codex device flow) to a specific, actionable reason. The server tags known
 * cases with `code`; older servers only send the English message, so the
 * message is matched as a fallback.
 */
export type AcpAuthFailureKind = "busy" | "reconcile" | "node_offline" | "timeout" | "unknown_outcome" | "conflict" | "other";

export type AcpAuthFailure = { kind: AcpAuthFailureKind; message: string; retryable: boolean };

/** Client budget for POST /acp/authenticate. Must exceed the server's 2 min bound plus lock wait. */
export const ACP_PROTOCOL_AUTH_TIMEOUT_MS = 150_000;
/** Client budget for terminal ticket / device start. Server waits at most 30 s for the lock. */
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
    return { kind: "timeout", retryable: true, message: "认证超时：服务端未在限定时间内完成。认证已结束，可以重试。" };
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
  if (lower.includes("token exchange failed") || lower.includes("authorization failed")) return "Codex 授权失败，请重新开始设备登录。";
  return error;
}

/** Runtime errors are not all auth errors; only rewrite the auth-specific ones. */
export function describeAcpRuntimeError(error: string): string {
  const failure = classifyAcpAuthError(new Error(error));
  return failure.kind === "busy" || failure.kind === "reconcile" || failure.kind === "unknown_outcome" || failure.kind === "node_offline"
    ? failure.message
    : error;
}
