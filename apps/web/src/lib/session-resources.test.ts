import assert from "node:assert/strict";
import test from "node:test";
import {
  apiErrorCode,
  apiErrorRuntime,
  computerAccessMessage,
  computerErrorMessage,
  isSessionResourceEvent,
  sessionFromSelectionUrl,
  sessionNotice,
  workbenchAccessRequest,
  type SessionResources,
} from "./session-resources";

const coded = (code: string, status = 409, extra: Record<string, unknown> = {}) =>
  Object.assign(new Error("computer runtime state changed or target does not exist"), { status, body: { error: "raw english", code, ...extra } });

test("sidebar requests keep the session scope without changing its execution computer", () => {
  const base = "/api/agents/a/cloud/computer-access";
  assert.deepEqual(workbenchAccessRequest("a", "chat", "", null), {
    url: `${base}?session=chat`, method: "GET", computerId: "",
  });
  for (const draft of ["", "ssh"]) {
    assert.deepEqual(workbenchAccessRequest("a", null, draft, "direct:mac"), {
      url: `${base}?computerId=direct%3Amac`, method: "POST", computerId: "direct:mac",
    });
    assert.deepEqual(workbenchAccessRequest("a", "chat", draft, "legacy:s"), {
      url: `${base}?session=chat&computerId=legacy%3As`, method: "POST", computerId: "legacy:s",
    });
  }
  assert.deepEqual(workbenchAccessRequest("a", null, "ssh", null), {
    url: `${base}?computerId=ssh`, method: "POST", computerId: "ssh",
  });
});

test("workbench file operations keep the exact viewed computer", async t => {
  const { fsList, fsRead, fsWrite, fsFetchBlob, fsRename, fsDelete } = await import("./agent-fs");
  const target = { agentId: "agent", spaceId: "s", sessionId: "chat", computerId: "direct:mac" };
  const paths: string[] = [];
  t.mock.method(globalThis, "fetch", async (url: string) => {
    paths.push(url);
    return Response.json({});
  });
  await fsList({ ...target, sessionId: null });
  await fsRead(target, "/note");
  await fsWrite(target, "/note", "new");
  await fsFetchBlob(target, "/note");
  await fsRename(target, "/note", "/new");
  await fsDelete(target, "/new");
  await fsList({ ...target, computerId: "server:s" });
  const base = "/api/agents/agent/cloud/sessions/chat/computers";
  assert.deepEqual(paths, [
    "/api/agents/agent/cloud/computers/direct%3Amac/fs/list?path=%2F",
    ...["read?path=%2Fnote", "write", "download?path=%2Fnote", "rename", "delete"].map(op => `${base}/direct%3Amac/fs/${op}`),
    `${base}/server%3As/fs/list?path=%2F`,
  ]);
});

test("the first turn requires confirmation of the requested computer", async t => {
  const { createCloudSession } = await import("./cloud-agent");
  const id = "direct:3:one:mac";
  let confirmed = false;
  t.mock.method(globalThis, "fetch", async (_url: unknown, init?: RequestInit) => {
    assert.equal(init?.method, "POST");
    assert.equal(JSON.parse(String(init?.body)).initialComputerId, id);
    return Response.json({ id: "chat", ...(confirmed ? { initialComputerId: id } : {}) });
  });
  await assert.rejects(createCloudSession("agent", undefined, { initialComputerId: id }), /未确认所选电脑/);
  confirmed = true;
  assert.equal((await createCloudSession("agent", undefined, { initialComputerId: id })).id, "chat");
});

test("coded computer errors become plain Chinese, never the server text", () => {
  assert.equal(computerErrorMessage(coded("computer_pending_approval"), "x"), "这台电脑需要先确认创建");
  assert.equal(computerErrorMessage(coded("computer_creation_uncertain"), "x"), "创建结果还未确认，请核实创建结果");
  assert.equal(computerErrorMessage(coded("computer_state_changed"), "x"), "状态已在别处更新，已刷新");
  assert.equal(computerErrorMessage(coded("computer_runtime_ended"), "x"), "这台电脑的运行环境已结束，可以重新创建");
  assert.equal(computerErrorMessage(coded("computer_deleting"), "x"), "这台电脑正在删除");
  assert.equal(computerErrorMessage(coded("computer_in_use"), "x"), "这台电脑正在使用，等对话结束后再试");
});

test("uncoded failures use the caller's sentence", () => {
  assert.equal(computerErrorMessage(new Error("computer lifecycle operation failed"), "确认创建失败"), "确认创建失败");
  assert.equal(computerErrorMessage(coded("something_new", 500), "确认创建失败"), "确认创建失败");
  assert.equal(computerErrorMessage(Object.assign(new Error("denied"), { status: 403, body: {} }), "x"), "没有管理电脑的权限");
  assert.equal(computerErrorMessage(Object.assign(new Error("computer not found"), { status: 404, body: {} }), "x"), "这台电脑已删除");
  assert.equal(computerErrorMessage(null, "x"), "x");
});

test("the runtime attached to a coded error is readable", () => {
  const err = coded("computer_runtime_ended", 409, { runtime: { runtimeId: "rt", state: "expired" } });
  assert.equal(apiErrorCode(err), "computer_runtime_ended");
  assert.deepEqual(apiErrorRuntime(err), { runtimeId: "rt", state: "expired" });
  assert.equal(apiErrorRuntime(coded("computer_deleted")), null);
  assert.equal(apiErrorCode(new Error("plain")), "");
});

const workspace = { computerId: "server:space", computerName: "工作区" };

test("a deleted computer the server already left offers to confirm the workspace", () => {
  const resources: SessionResources = {
    computer: { code: "computer_deleted", computerId: "pc", computerName: "我的电脑", selected: false, eventSeq: 7, fallback: workspace },
    model: null,
  };
  const notice = sessionNotice("s1", resources);
  assert.equal(notice?.message, "这个对话选择的电脑「我的电脑」已删除");
  assert.deepEqual(notice?.primary, { label: "改用工作区", action: { kind: "acknowledge-computer" } });
  assert.deepEqual(notice?.secondary, { label: "选择电脑", action: { kind: "choose-computer" } });
});

test("disabling direct access describes the fallback without reporting a deletion", () => {
  const notice = sessionNotice("s1", {
    computer: { code: "computer_unavailable", reason: "disabled", computerId: "pc", computerName: "Mac", selected: false, fallback: workspace },
    model: null,
  });
  assert.equal(notice?.message, "此空间已停用直连电脑「Mac」，对话已改回服务器电脑");
  assert.deepEqual(notice?.primary, { label: "知道了", action: { kind: "acknowledge-computer" } });
});

test("a computer still selected but being deleted switches the conversation", () => {
  const notice = sessionNotice("s1", {
    computer: { code: "computer_deleting", computerId: "pc", computerName: "我的电脑", selected: true, fallback: workspace },
    model: null,
  });
  assert.equal(notice?.message, "这个对话选择的电脑「我的电脑」正在删除");
  assert.deepEqual(notice?.primary.action, { kind: "use-workspace" });
  const unavailable = sessionNotice("s1", {
    computer: { code: "computer_unavailable", computerId: "pc", selected: true, fallback: workspace },
    model: null,
  });
  assert.equal(unavailable?.message, "这个对话选择的电脑已不可用");
});

test("an unavailable model offers what the server would use instead", () => {
  const routed = sessionNotice("s1", {
    computer: null,
    model: { code: "model_route_unavailable", reason: "route_deleted", source: "session", model: "gpt-x", modelRouteId: "r1", label: "gpt-x", fallback: { model: "", modelRouteId: "good", label: "Claude" } },
  });
  assert.equal(routed?.message, "模型「gpt-x」已不可用");
  assert.equal(routed?.primary.label, "改用「Claude」");
  assert.equal(routed?.primary.action.kind, "reset-model");
  assert.deepEqual(routed?.secondary, { label: "选择模型", action: { kind: "choose-model" } });

  const automatic = sessionNotice("s1", {
    computer: null,
    model: { code: "model_unavailable", reason: "model_removed", source: "session", model: "old", label: "old", fallback: { model: "", modelRouteId: "", label: "", automatic: true } },
  });
  assert.equal(automatic?.primary.label, "改用自动选择");
});

test("a broken default has only the model picker; no routes at all points to configuration", () => {
  const broken = sessionNotice("s1", {
    computer: null,
    model: { code: "model_route_unavailable", reason: "route_disabled", source: "default", modelRouteId: "r", label: "Paused", fallback: null },
  });
  assert.equal(broken?.message, "默认模型「Paused」已不可用");
  assert.deepEqual(broken?.primary, { label: "选择模型", action: { kind: "choose-model" } });
  assert.equal(broken?.secondary, null);
  const none = sessionNotice("s1", { computer: null, model: { code: "model_no_route", reason: "no_route", source: "default", label: "" } });
  assert.equal(none?.message, "没有可用的模型");
  assert.deepEqual(none?.primary.action, { kind: "configure-models" });
});

test("one notice at a time: the model first, the computer after it is dismissed", () => {
  const resources: SessionResources = {
    computer: { code: "computer_deleted", computerId: "pc", computerName: "PC", selected: false, eventSeq: 3, fallback: workspace },
    model: { code: "model_unavailable", reason: "model_removed", source: "session", model: "old", label: "old", fallback: null },
  };
  const first = sessionNotice("s1", resources);
  assert.equal(first?.resource, "model");
  const second = sessionNotice("s1", resources, new Set([first!.key]));
  assert.equal(second?.resource, "computer");
  assert.equal(sessionNotice("s1", resources, new Set([first!.key, second!.key])), null);
  // A later deletion is a new notice even after the earlier one was dismissed.
  const later = sessionNotice("s1", { ...resources, model: null, computer: { ...resources.computer!, eventSeq: 9 } }, new Set([second!.key]));
  assert.equal(later?.resource, "computer");
  assert.equal(sessionNotice("s1", null), null);
  assert.equal(sessionNotice("s1", { computer: null, model: null }), null);
});

test("selection routes and session events are recognised", () => {
  assert.deepEqual(sessionFromSelectionUrl("/api/agents/a%201/cloud/sessions/s%2F2/computer"), { agentId: "a 1", sessionId: "s/2" });
  assert.equal(sessionFromSelectionUrl("/api/agents/a/cloud/sessions/s/computers"), null);
  assert.ok(isSessionResourceEvent("computer.selection_released"));
  assert.ok(isSessionResourceEvent("computer.notice_acknowledged"));
  assert.ok(!isSessionResourceEvent("tools_loaded"));
});

test("node and display codes say what to do", () => {
  assert.equal(computerErrorMessage(coded("workspace_node_missing"), "操作失败"), "空间的运行设备已删除，请在空间设置里重新选择运行设备");
  assert.equal(computerErrorMessage(coded("computer_no_display"), "x"), "这台电脑没有桌面");
  assert.equal(computerAccessMessage(""), "");
  assert.equal(computerAccessMessage(undefined), "");
  assert.equal(computerAccessMessage("permission_denied"), "没有管理电脑的权限");
  assert.equal(computerAccessMessage("computer_session_required"), "先发送一条消息，再打开这台电脑的终端");
  assert.equal(computerAccessMessage("something_new"), "这台电脑暂时无法使用");
});

test("a computer whose device was removed says so", () => {
  const notice = sessionNotice("s1", {
    computer: { code: "computer_unavailable", reason: "node_missing", computerId: "pc", computerName: "我的电脑", selected: true, fallback: workspace },
    model: null,
  });
  assert.equal(notice?.message, "这个对话选择的电脑「我的电脑」所在的设备已删除");
  assert.deepEqual(notice?.primary.action, { kind: "use-workspace" });
});

test("an ACP conversation's fixed computer is explained, not the server text", () => {
  assert.equal(computerErrorMessage(coded("acp_computer_fixed"), "x"), "ACP 对话固定在主电脑上运行，不能切换电脑。");
});
