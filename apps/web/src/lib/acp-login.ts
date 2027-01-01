import type { AcpDeviceAttempt } from "./acp";
import { classifyAcpAuthError, describeAcpDeviceAttemptError, type AcpAuthFailure } from "./acp-auth-errors";

/** Only a pending attempt has another poll. Never use a server watchdog as a UI timer. */
export function loginPollDelay(attempt: AcpDeviceAttempt, now = Date.now()): number | null {
  if (attempt.status !== "pending") return null;
  const remaining = Date.parse(attempt.expiresAt) - now;
  if (!Number.isFinite(remaining) || remaining <= 0) return null;
  const next = Date.parse(attempt.nextPollAt ?? "");
  const interval = attempt.interval > 0 ? attempt.interval * 1000 : 2000;
  return Math.min(remaining, 60_000, Math.max(1000, Number.isFinite(next) ? next - now : interval));
}

export function expiredLogin(attempt: AcpDeviceAttempt): AcpDeviceAttempt {
  return { attemptId: attempt.attemptId, status: "unknown", code: "auth_timeout", expiresAt: attempt.expiresAt, interval: 0 };
}

export function loginFailure(attempt: AcpDeviceAttempt): AcpAuthFailure {
  if (attempt.status === "unknown" && (!attempt.code || attempt.code === "auth_timeout")) {
    const expired = attempt.code === "auth_timeout";
    return {
      kind: expired ? "timeout" : "other", retryable: true, action: "retry", code: attempt.code,
      message: expired ? "本次授权已过期，请重新登录。" : "找不到本次登录记录，请重试登录。",
    };
  }
  if (attempt.code === "auth_cancelled" || attempt.code === "auth_failed" || attempt.code === "auth_timeout") {
    return {
      kind: attempt.code === "auth_cancelled" ? "cancelled" : attempt.code === "auth_timeout" ? "timeout" : "failed",
      retryable: true, action: "retry", code: attempt.code,
      message: describeAcpDeviceAttemptError(attempt.error, attempt.code),
      detail: attempt.code === "auth_failed" ? attempt.error : undefined,
    };
  }
  return classifyAcpAuthError({ message: attempt.error ?? "", body: { code: attempt.code } });
}

/** A manual link always shows the destination. It never opens automatically. */
export function acpVerificationLink(value?: string): URL | undefined {
  if (!value || value.length > 4096 || /[\\\s\x00-\x1f\x7f]/.test(value)) return;
  try {
    const url = new URL(value);
    const host = url.hostname.replace(/\.$/, "");
    if (url.protocol === "https:" && !url.username && !url.password && !url.port && host.includes(".") &&
      !host.endsWith(".localhost") && !/^[0-9.]+$/.test(host) && !host.includes(":")) return url;
  } catch { /* Don't render a malformed adapter URL. */ }
}

export function acpLoginProgress(method: { name: string; description?: string }, attempt: AcpDeviceAttempt, terminalAvailable = true) {
  if (acpVerificationLink(attempt.verificationUri) || attempt.userCode) {
    return `请在浏览器完成授权，有效至 ${new Date(attempt.expiresAt).toLocaleTimeString()}。`;
  }
  const instruction = method.description?.trim() || `${method.name} 尚未提供登录链接。`;
  return terminalAvailable ? `${instruction} 如需改用终端，请先取消本次登录。` : instruction;
}

function waitForPoll(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, ms);
    function abort() {
      clearTimeout(timer);
      reject(signal.reason);
    }
    signal.addEventListener("abort", abort, { once: true });
  });
}

/** The caller starts or cancels once. This loop can only read the same attempt. */
export async function watchAcpLogin(
  initial: AcpDeviceAttempt,
  signal: AbortSignal,
  pending: (view: AcpDeviceAttempt) => void,
  poll: (id: string) => Promise<AcpDeviceAttempt>,
  wait = waitForPoll,
): Promise<AcpDeviceAttempt> {
  let view = initial;
  const deadline = Math.min(Date.parse(initial.expiresAt), Date.now() + 30 * 60_000);
  while (view.status === "pending") {
    signal.throwIfAborted();
    const delay = loginPollDelay(view);
    if (delay === null || Date.now() >= deadline) return expiredLogin(view);
    pending(view);
    signal.throwIfAborted();
    await wait(Math.min(delay, deadline - Date.now()), signal);
    signal.throwIfAborted();
    // A throttled background tab can wake long after the challenge expired.
    if (Date.now() >= deadline || loginPollDelay(view) === null) return expiredLogin(view);
    view = await poll(initial.attemptId);
    signal.throwIfAborted();
    if (view.attemptId !== initial.attemptId) throw new Error("登录记录已变更，请重新检查登录。");
  }
  return view;
}
