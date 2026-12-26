import assert from "node:assert/strict";
import test from "node:test";
import {
  ACP_PROTOCOL_AUTH_TIMEOUT_MS,
  classifyAcpAuthError,
  describeAcpDeviceAttemptError,
  describeAcpRuntimeError,
} from "./acp-auth-errors.ts";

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

test("client waits longer than the server's protocol auth bound", () => {
  assert.ok(ACP_PROTOCOL_AUTH_TIMEOUT_MS > 120_000);
});

test("runtime errors are rewritten only when they are about authentication", () => {
  assert.match(describeAcpRuntimeError("another profile authentication is active"), /认证被占用/);
  assert.equal(describeAcpRuntimeError("pull ACP adapter: i/o timed out"), "pull ACP adapter: i/o timed out");
});

test("device attempt errors name the cause", () => {
  assert.match(describeAcpDeviceAttemptError("Space infrastructure is not available for authentication"), /节点离线/);
  assert.match(describeAcpDeviceAttemptError("Device authentication expired"), /过期/);
  assert.equal(describeAcpDeviceAttemptError(undefined), "设备登录失败");
});
