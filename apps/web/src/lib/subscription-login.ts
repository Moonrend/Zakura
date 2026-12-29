/** Pending replies only carry an updated poll interval. Never copy a challenge across attempts. */
export function mergeLoginPoll<T extends { loginId: string; status: string }>(previous: T, next: T): T {
  if (previous.loginId !== next.loginId) return previous;
  return next.status === "pending" ? { ...previous, ...next } : next;
}
