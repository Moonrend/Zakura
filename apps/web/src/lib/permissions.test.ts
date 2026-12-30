import assert from "node:assert/strict";
import { test } from "node:test";
import {
  FALLBACK_CATALOG,
  effectivePermission,
  errorText,
  groupCatalog,
  hasPermission,
  isStale,
  parsePermissionSet,
  permissionDeniedText,
} from "@/lib/permissions";
import { ApiError } from "@/lib/api";

test("owners and admins can do everything, whatever the payload says", () => {
  for (const role of ["owner", "admin"]) {
    assert.equal(hasPermission({ role, permissions: { "spaces.delete": false } }, "spaces.delete"), true);
    assert.equal(hasPermission(null, "audit.view", { role }), true);
  }
});

test("platform admins have every permission, as on the server", () => {
  assert.equal(hasPermission({ role: "member", permissions: { "audit.view": false } }, "audit.view", { isPlatformAdmin: true }), true);
});

test("members follow the server, and the planned defaults until it answers", () => {
  const set = { role: "member", permissions: { "agents.manage": false, "audit.view": true } };
  assert.equal(hasPermission(set, "agents.manage"), false);
  assert.equal(hasPermission(set, "audit.view"), true);
  assert.equal(hasPermission(null, "agents.manage", { role: "member" }), true);
  for (const key of ["spaces.delete", "approvals.manage", "devices.manage", "network.manage", "usage.view", "audit.view"]) {
    assert.equal(hasPermission(null, key, { role: "member" }), false, key);
  }
  assert.equal(hasPermission(null, "unknown.key", { role: "member" }), false);
});

test("a member override wins over the team default", () => {
  assert.equal(effectivePermission(false, "allow"), true);
  assert.equal(effectivePermission(true, "deny"), false);
  assert.equal(effectivePermission(true, null), true);
  assert.equal(effectivePermission(false, undefined), false);
});

test("the catalog groups in the fixed order", () => {
  const groups = groupCatalog([...FALLBACK_CATALOG].reverse()).map((g) => g.group);
  assert.deepEqual(groups, ["Agent 与插件", "空间与电脑", "团队与设备"]);
});

test("permission_denied shows the server's sentence, with a fallback naming the permission", () => {
  assert.equal(permissionDeniedText({ code: "permission_denied", permission: "agents.manage", error: "你没有管理 Agent 的权限" }), "你没有管理 Agent 的权限");
  assert.match(permissionDeniedText({ code: "permission_denied", permission: "agents.manage" }) ?? "", /「管理 Agent」/);
  assert.equal(permissionDeniedText({ code: "other", error: "x" }), null);
  const err = new ApiError("HTTP 403", 403, { code: "permission_denied", permission: "spaces.delete" });
  assert.match(errorText(err), /「删除空间」/);
  assert.equal(errorText(new Error("网络错误")), "网络错误");
});

test("a fetched set goes stale after the window and a payload is read defensively", () => {
  assert.equal(isStale(null, 1000), true);
  assert.equal(isStale(0, 1000, 5000), false);
  assert.equal(isStale(0, 5000, 5000), true);
  assert.deepEqual(parsePermissionSet({ role: "member", permissions: { a: true, b: "yes" } }), { role: "member", permissions: { a: true } });
  assert.equal(parsePermissionSet({ role: "member" }), null);
});

test("code-mapping helpers pass a permission refusal through as the server wrote it", async () => {
  const { computerErrorMessage } = await import("@/lib/session-resources");
  const { classifyAcpDraftError } = await import("@/lib/acp-start-errors");
  const body = { code: "permission_denied", permission: "computers.manage", error: "你没有管理电脑的权限，请联系团队管理员。" };
  const err = new ApiError(body.error, 403, body);
  assert.equal(computerErrorMessage(err, "移除失败"), body.error);
  assert.equal(classifyAcpDraftError(err).message, body.error);
});

test("Agent keys start from the member defaults without API key management", async () => {
  const { agentDefault } = await import("@/lib/permissions");
  assert.equal(agentDefault("agents.manage"), true);
  assert.equal(agentDefault("apikeys.manage"), false);
  assert.equal(agentDefault("audit.view"), false);
  assert.equal(agentDefault("apikeys.manage", [{ key: "apikeys.manage", label: "", description: "", group: "", defaultForMembers: true, defaultForAgents: true }]), true);
});
