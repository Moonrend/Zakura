import assert from "node:assert/strict";
import test from "node:test";
import { ApiError } from "./api";
import {
  acpAgentSettingsHref,
  acpDeviceHref,
  classifyAcpDraftError,
  describeAcpRuntimeFailure,
  describeAcpStartCode,
  newAcpDraftRequestId,
} from "./acp-start-errors";

test("coded draft failures are known, in Chinese, with their one action", () => {
  const login = classifyAcpDraftError(new ApiError("ACP login required", 409, { error: "ACP login required", code: "acp_login_required" }));
  assert.equal(login.kind, "known");
  assert.equal(login.message, "需要先登录这个 Agent");
  assert.equal(login.action, "login");
  assert.equal(login.detail, "ACP login required");
  assert.equal(classifyAcpDraftError(new ApiError("x", 409, { code: "acp_image_not_ready" })).action, "prepare_image");
  assert.equal(classifyAcpDraftError(new ApiError("x", 409, { code: "acp_disabled" })).action, "settings");
  assert.equal(classifyAcpDraftError(new ApiError("x", 404, { code: "acp_profile_not_found" })).action, null);
});

test("offline drafts and live starts link device managers to the bound runner", () => {
  const failure = classifyAcpDraftError(new ApiError("offline", 503, { code: "node_offline" }));
  assert.equal(failure.kind, "known");
  assert.equal(failure.action, "devices");
  assert.equal(failure.message, "运行设备离线");
  assert.equal(describeAcpRuntimeFailure({ code: "node_offline" }).action, "devices");
  assert.equal(acpDeviceHref(true, "node/1"), "/dashboard/runners/node%2F1");
  assert.equal(acpDeviceHref(true), "/dashboard/runners");
  assert.equal(acpDeviceHref(false, "node"), null);
});

test("the draft endpoint's own codes and the raw errorDetail", () => {
  const invalid = classifyAcpDraftError(new ApiError("此 Agent 的配置不完整", 400, { error: "此 Agent 的配置不完整，请在空间设置中检查登录方式和必填项。", code: "acp_profile_invalid", errorDetail: "missing env OPENAI_API_KEY" }));
  assert.equal(invalid.action, "settings");
  assert.equal(invalid.detail, "missing env OPENAI_API_KEY");
  assert.equal(classifyAcpDraftError(new ApiError("x", 409, { code: "acp_busy" })).action, "retry");
  assert.equal(classifyAcpDraftError(new ApiError("x", 409, { code: "acp_cleanup_pending" })).action, "login");
  assert.equal(classifyAcpDraftError(new ApiError("x", 400, { code: "acp_bad_request" })).action, "retry");
  const mount = classifyAcpDraftError(new ApiError("x", 409, { code: "acp_project_unavailable" }));
  assert.equal(mount.message, "这个项目的目录不可用，请检查目录后重试");
  assert.equal(mount.action, "retry");
  const manage = classifyAcpDraftError(new ApiError("x", 403, { code: "acp_login_manage_required" }));
  assert.equal(manage.message, "需要「管理 Agent」权限才能登录或退出这个 Agent");
  assert.equal(manage.action, null);
  assert.equal(describeAcpRuntimeFailure({ code: "acp_login_required", error: "需要登录", errorDetail: "401 from adapter" }).detail, "401 from adapter");
});

test("draft request ids fit the server's format", () => {
  const id = newAcpDraftRequestId();
  assert.match(id, /^[A-Za-z0-9._:-]{1,64}$/);
  assert.notEqual(id, newAcpDraftRequestId());
});

test("uncoded server errors never show the raw text as the message", () => {
  const failure = classifyAcpDraftError(new ApiError("spawn ENOENT", 500, { error: "spawn ENOENT" }));
  assert.equal(failure.kind, "known");
  assert.equal(failure.message, "Agent 准备失败");
  assert.equal(failure.detail, "spawn ENOENT");
  assert.equal(classifyAcpDraftError(new ApiError("forbidden", 403, {})).message, "没有使用这个 Agent 的权限");
});

test("timeouts, network errors and proxy gateway errors are unknown outcomes", () => {
  const timeout = classifyAcpDraftError(Object.assign(new Error("signal timed out"), { name: "TimeoutError" }));
  assert.equal(timeout.kind, "unknown_outcome");
  assert.equal(timeout.unreachable, false);
  const network = classifyAcpDraftError(new TypeError("Failed to fetch"));
  assert.equal(network.kind, "unknown_outcome");
  assert.equal(network.unreachable, true);
  const restarting = classifyAcpDraftError(new ApiError("HTTP 502", 502, {}));
  assert.equal(restarting.kind, "unknown_outcome");
  assert.equal(restarting.unreachable, true);
  // A coded 503 is the server's own answer, not a restart.
  assert.equal(classifyAcpDraftError(new ApiError("x", 503, { code: "acp_mcp_unavailable" })).kind, "known");
});

test("background start failures map codes and hide unknown text in the detail", () => {
  assert.equal(describeAcpRuntimeFailure({ code: "acp_start_failed", error: "exit 1" }).message, "Agent 启动失败");
  const unknown = describeAcpRuntimeFailure({ error: "ACP error -32603: boom" });
  assert.equal(unknown.message, "Agent 启动失败");
  assert.equal(unknown.detail, "ACP error -32603: boom");
  assert.equal(describeAcpStartCode("something_new").message, "Agent 启动失败");
});

test("the login action opens the ACP Agent's detail page", () => {
  assert.equal(acpAgentSettingsHref("sp 1", "codex"), "/dashboard/spaces/sp%201/settings/agents?agent=codex");
});

test("standby reasons map to one outcome each", async () => {
  const { describeStandbyReason } = await import("./acp-start-errors");
  assert.deepEqual(describeStandbyReason("login_required"), { kind: "login" });
  assert.deepEqual(describeStandbyReason("profile_unavailable"), { kind: "fallback" });
  assert.deepEqual(describeStandbyReason("capacity"), { kind: "none" });
  const offline = describeStandbyReason("node_offline");
  assert.ok(offline.kind === "failure" && offline.failure.message === "运行设备离线" && offline.failure.action === "devices");
  const image = describeStandbyReason("image_not_ready");
  assert.ok(image.kind === "failure" && image.failure.action === "prepare_image");
  const failed = describeStandbyReason("start_failed");
  assert.ok(failed.kind === "failure" && failed.failure.action === "retry");
});
