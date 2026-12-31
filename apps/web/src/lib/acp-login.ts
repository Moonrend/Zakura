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
  if (attempt.status === "unknown" && attempt.code !== "auth_outcome_unknown") {
    const expired = attempt.code === "auth_timeout";
    return {
      kind: expired ? "timeout" : "other", retryable: true, action: "retry", code: attempt.code,
      message: expired ? "登录码已过期，请重新登录。" : "找不到本次登录记录，可以重新检查登录或重试。",
    };
  }
  if (attempt.code === "auth_cancelled" || attempt.code === "auth_failed" || attempt.code === "auth_timeout") {
    return {
      kind: attempt.code === "auth_cancelled" ? "cancelled" : attempt.code === "auth_timeout" ? "timeout" : "failed",
      retryable: true, action: "retry", code: attempt.code,
      message: describeAcpDeviceAttemptError(attempt.error, attempt.code),
    };
  }
  return classifyAcpAuthError({ message: attempt.error ?? "", body: { code: attempt.code } });
}

export function grokVerificationLink(value?: string): string | undefined {
  if (!value) return;
  try {
    const url = new URL(value);
    if (url.protocol === "https:" && !url.username && !url.password && !url.port &&
      ["grok.com", "accounts.grok.com", "accounts.x.ai", "auth.x.ai", "x.ai"].includes(url.hostname)) return url.href;
  } catch { /* Don't render a malformed adapter URL. */ }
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
