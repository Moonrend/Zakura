import assert from "node:assert/strict";
import test from "node:test";
import type { AcpDeviceAttempt } from "./acp";
import { acpLoginProgress, acpVerificationLink, expiredLogin, loginFailure, loginPollDelay, watchAcpLogin } from "./acp-login.ts";

function attempt(status: AcpDeviceAttempt["status"], code?: string): AcpDeviceAttempt {
  return { attemptId: "attempt", interval: 2, status, code, expiresAt: new Date(Date.now() + 60_000).toISOString() };
}

test("only pending schedules another poll, respecting interval, next poll and expiry", () => {
  const now = Date.now();
  const pending = attempt("pending");
  assert.equal(loginPollDelay(pending, now), 2000);
  assert.equal(loginPollDelay({ ...pending, nextPollAt: new Date(now + 8000).toISOString() }, now), 8000);
  assert.equal(loginPollDelay({ ...pending, expiresAt: new Date(now + 500).toISOString() }, now), 500);
  assert.equal(loginPollDelay({ ...pending, expiresAt: "invalid" }), null);
  for (const state of ["success", "error", "unknown"] as const) assert.equal(loginPollDelay(attempt(state)), null);
});

test("all final results stop the watcher, including terminal responses to start or cancel", async () => {
  for (const status of ["success", "error", "unknown"] as const) {
    const controller = new AbortController();
    let polls = 0;
    const final = attempt(status);
    const run = (initial: AcpDeviceAttempt) => watchAcpLogin(initial, controller.signal, () => {}, async id => {
      assert.equal(id, "attempt");
      assert.ok(++polls <= 2);
      return polls === 1 ? attempt("pending") : final;
    }, async () => {});
    assert.equal(await run(final), final);
    assert.equal(polls, 0);
    assert.equal(await run(attempt("pending")), final);
    assert.equal(polls, 2);
  }
});

test("a tab waking past expiry clears its challenge without another request", async () => {
  const pending = { ...attempt("pending"), userCode: "stale" };
  const result = await watchAcpLogin(pending, new AbortController().signal, () => {},
    async () => assert.fail("queried an expired challenge"),
    async () => { pending.expiresAt = new Date(0).toISOString(); });
  assert.equal(result.status, "unknown");
  assert.equal(result.code, "auth_timeout");
  assert.equal(result.userCode, undefined);
});

test("session changes abort waits and stale poll responses cannot complete a new login", async () => {
  const first = new AbortController();
  const watching = watchAcpLogin(attempt("pending"), first.signal, () => {}, async () => assert.fail("unexpected poll"));
  first.abort();
  await assert.rejects(watching, { name: "AbortError" });
  const next = new AbortController();
  await assert.rejects(watchAcpLogin(attempt("pending"), next.signal, () => {}, async () => ({ ...attempt("success"), attemptId: "older" }), async () => {}), /记录已变更/);
  await assert.rejects(watchAcpLogin(attempt("pending"), next.signal, () => {}, async () => {
    next.abort();
    return attempt("success");
  }, async () => {}), { name: "AbortError" });
});

test("unknown attempts and interrupted writes remain retryable", async () => {
  const missing = attempt("unknown");
  assert.match(loginFailure(missing).message, /重试/);
  assert.equal(loginFailure(missing).retryable, true);
  const expired = { ...attempt("pending"), expiresAt: "", userCode: "old", verificationUri: "old" };
  const result = await watchAcpLogin(expired, new AbortController().signal, () => assert.fail(), async () => assert.fail());
  assert.deepEqual(result, expiredLogin(expired));
  assert.equal(result.status, "unknown");
  assert.equal(result.userCode, undefined);
  assert.equal(result.verificationUri, undefined);
  assert.match(loginFailure(result).message, /过期/);
  const interrupted = attempt("unknown", "auth_outcome_unknown");
  assert.match(loginFailure(interrupted).message, /重新登录/);
  assert.equal(loginFailure(interrupted).retryable, true);
  assert.equal(loginFailure({ ...attempt("error", "auth_reconcile_required"), error: "reconcile profile authentication" }).retryable, true);
  assert.equal(loginFailure(attempt("error", "auth_failed")).message, "登录没有完成，请重新登录。");
  assert.equal(loginFailure({ ...attempt("error", "auth_failed"), error: "ACP HOME 冲突，已保留原登录，请重试登录。" }).message, "ACP HOME 冲突，已保留原登录，请重试登录。");
  assert.equal(loginFailure(attempt("error", "auth_cancelled")).message, "已取消登录。");
  assert.equal(loginFailure(attempt("error", "auth_timeout")).message, "登录码已过期，请重新登录。");
});

test("manual login shows the actual HTTPS destination for any adapter", () => {
  for (const url of ["https://accounts.x.ai/oauth2/device?user_code=EXAMPLE", "https://id.vendor.test/activate?challenge=example"]) {
    assert.equal(acpVerificationLink(url)?.href, url);
  }
  for (const bad of ["not a URL", "http://grok.com", "https://localhost/", "https://127.1/", "https://example.test@grok.com/", "https://grok.com:8080/", "javascript:bad", "https://id.test/\npath"]) {
    assert.equal(acpVerificationLink(bad), undefined);
  }
});

test("pending logins without a challenge show the adapter instructions and terminal option", () => {
  const method = { name: "Provider", description: "Run the CLI to log in." };
  const pending = attempt("pending");
  assert.match(acpLoginProgress(method, pending), /Run the CLI.*终端/);
  assert.equal(acpLoginProgress(method, pending, false), method.description);
  assert.match(acpLoginProgress({ name: "Provider" }, pending), /尚未提供登录链接/);
  assert.match(acpLoginProgress(method, { ...pending, verificationUri: "https://id.vendor.test/auth" }), /浏览器完成授权/);
});
