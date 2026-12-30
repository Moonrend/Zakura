import assert from "node:assert/strict";
import test from "node:test";
import {
  ACP_ACCOUNT_TIMEOUT_MS,
  describeAcpRouteWarning,
  classifyAcpAuthError,
  describeAcpDeviceAttemptError,
  describeAcpRuntimeError,
} from "./acp-auth-errors.ts";

test("device login never selects a directory and only forces authorization on request", async (t) => {
  const { startAcpDeviceLogin } = await import("./acp.ts");
  const requests: string[] = [];
  t.mock.method(globalThis, "fetch", async (url: unknown, init?: RequestInit) => {
    assert.equal(init?.method, "POST");
    assert.ok(init?.body == null);
    requests.push(String(url));
    return Response.json({ device: { status: "success" } });
  });
  const target = { spaceId: "fixture" };
  assert.equal((await startAcpDeviceLogin(target, "codex")).status, "success");
  await startAcpDeviceLogin(target, "codex", undefined, true);
  const start = "/api/spaces/fixture/acp/agents/codex/oauth/device/start";
  assert.deepEqual(requests, [start, `${start}?reauthorize=1`]);
});

function apiError(message: string, status: number, body: Record<string, unknown> = {}) {
  return Object.assign(new Error(message), { name: "ApiError", status, body });
}

test("server codes map to specific reasons", () => {
  assert.equal(classifyAcpAuthError(apiError("another profile authentication is active", 409, { code: "auth_busy" })).kind, "busy");
  assert.equal(classifyAcpAuthError(apiError("runtime node agent is offline", 503, { code: "node_offline" })).kind, "node_offline");
  assert.equal(classifyAcpAuthError(apiError("authentication timed out", 504, { code: "auth_timeout" })).kind, "timeout");
  const unknown = classifyAcpAuthError(apiError("ACP authentication outcome unknown; reconcile profile authentication: x", 409, { code: "auth_outcome_unknown" }));
  assert.equal(unknown.kind, "unknown_outcome");
  assert.equal(unknown.retryable, false);
});

test("expired-but-unconfirmed lock asks for reconciliation instead of waiting", () => {
  const failure = classifyAcpAuthError(apiError(
    "another profile authentication is active: an expired authentication has an unconfirmed outcome; reconcile profile authentication",
    409, { code: "auth_busy" }));
  assert.equal(failure.kind, "reconcile");
  assert.equal(failure.retryable, false);
});

test("legacy messages without codes and browser timeouts are classified", () => {
  assert.equal(classifyAcpAuthError(new Error("another profile authentication is active")).kind, "busy");
  assert.equal(classifyAcpAuthError(new DOMException("signal timed out", "TimeoutError")).kind, "timeout");
  assert.equal(classifyAcpAuthError(apiError("ACP authentication attempt is busy or changed; retry", 409)).kind, "conflict");
  assert.equal(classifyAcpAuthError(new Error("something else")).message, "something else");
});

test("account checks allow a full initialization and auth_failed always offers retry", () => {
  assert.ok(ACP_ACCOUNT_TIMEOUT_MS > 60_000);
  const failed = classifyAcpAuthError(apiError("authenticate: timed out at provider", 409, { code: "auth_failed" }));
  assert.equal(failed.kind, "failed");
  assert.ok(failed.retryable);
  assert.match(failed.message, /重试登录/);
  assert.match(classifyAcpAuthError(apiError("session/new: denied", 409, { code: "auth_failed" })).message, /打开 Agent 会话/);
  assert.doesNotMatch(classifyAcpAuthError(new DOMException("", "TimeoutError")).message, /已结束/);
});

test("route warnings explain account bypass and preserve both model choices", () => {
  assert.match(describeAcpRouteWarning("Zakura route did not take effect: the agent still requires its own sign-in")!, /绕过 Zakura/);
  assert.match(describeAcpRouteWarning('Zakura gateway model "abc" is not offered by this agent; it is using its own model "xyz"')!, /不支持.*abc.*xyz/);
  const warning = describeAcpRouteWarning('could not select Zakura gateway model "abc"; the agent is using "xyz": detail')!;
  assert.match(warning, /无法切换.*abc.*xyz/);
  assert.doesNotMatch(warning, /detail/);
  assert.equal(describeAcpRouteWarning("new warning"), "new warning");
  assert.equal(describeAcpRouteWarning("  "), undefined);
});

test("runtime errors are rewritten only when they are about authentication", () => {
  assert.match(describeAcpRuntimeError("another profile authentication is active"), /认证被占用/);
  assert.equal(describeAcpRuntimeError("pull ACP adapter: i/o timed out"), "pull ACP adapter: i/o timed out");
});

test("device attempt errors name the cause", () => {
  assert.match(describeAcpDeviceAttemptError("Space infrastructure is not available for authentication"), /节点离线/);
  assert.match(describeAcpDeviceAttemptError("Device authentication expired"), /过期/);
  assert.match(describeAcpDeviceAttemptError("Invalid Codex identity token"), /重新开始设备登录/);
  assert.match(describeAcpDeviceAttemptError("Runtime node requires secure credential write support"), /升级节点/);
  assert.equal(describeAcpDeviceAttemptError(undefined), "设备登录失败");
});

test("HOME guidance survives a 409 and device completion without entering the poll loop", () => {
  const message = "ACP HOME conflict (codex) .codex/config.toml — 已保留原登录，请重试登录。";
  for (const code of ["auth_home_conflict", "auth_failed"]) {
    const failure = classifyAcpAuthError(apiError(message, 409, { code }));
    assert.equal(failure.kind, "failed");
    assert.equal(failure.message, message);
    assert.equal(describeAcpDeviceAttemptError(message), message);
  }
});

test("Space login codes map to the Space-login reasons", () => {
  const manage = classifyAcpAuthError(apiError("forbidden", 403, { code: "acp_login_manage_required" }));
  assert.equal(manage.kind, "manage_required");
  assert.equal(manage.message, "需要「管理 Agent」权限才能登录或退出这个 Agent。");
  assert.equal(classifyAcpAuthError(apiError("missing", 404, { code: "acp_personal_login_missing" })).kind, "personal_login_missing");
  assert.equal(classifyAcpAuthError(apiError("missing", 404, { code: "acp_personal_login_missing" })).message, "没有可以迁移的个人登录。");
  assert.equal(classifyAcpAuthError(apiError("exists", 409, { code: "acp_space_login_exists" })).message, "这个空间已经有登录。确认替换后再迁移你的个人登录。");
  const busy = classifyAcpAuthError(apiError("busy", 409, { code: "acp_busy" }));
  assert.equal(busy.kind, "busy");
  assert.equal(busy.message, "Agent 正在运行或登录中，请稍后再试。");
  assert.equal(classifyAcpAuthError(apiError("exists", 409, { code: "acp_space_login_exists" })).kind, "space_login_exists");
});

test("Space account calls use the profile's account endpoints", async (t) => {
  const { adoptMyAcpLogin, fetchAcpAccountStatus, logoutAcpAccount } = await import("./acp.ts");
  const calls: Array<{ url: string; method?: string; body?: string }> = [];
  t.mock.method(globalThis, "fetch", async (url: unknown, init?: RequestInit) => {
    calls.push({ url: String(url), method: init?.method, body: typeof init?.body === "string" ? init.body : undefined });
    return Response.json(String(url).endsWith("/account")
      ? { state: "authenticated", accountLabel: " me@example.com ", canManage: true, personalLoginAvailable: "yes" }
      : { ok: true });
  });
  const status = await fetchAcpAccountStatus("sp", "codex.p-0123456789abcdef");
  assert.deepEqual(status, { state: "authenticated", accountLabel: "me@example.com", canManage: true, personalLoginAvailable: false });
  await adoptMyAcpLogin("sp", "codex");
  await adoptMyAcpLogin("sp", "codex", true);
  await logoutAcpAccount("sp", "codex");
  const base = "/api/spaces/sp/acp/agents";
  assert.deepEqual(calls.map((c) => [c.method ?? "GET", c.url, c.body ?? null]), [
    ["GET", `${base}/codex.p-0123456789abcdef/account`, null],
    ["POST", `${base}/codex/account/adopt-mine`, "{}"],
    ["POST", `${base}/codex/account/adopt-mine`, '{"replace":true}'],
    ["POST", `${base}/codex/account/logout`, null],
  ]);
});
