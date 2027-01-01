import assert from "node:assert/strict";
import test from "node:test";
import { checkError, pendingSummary, updateActions, updateDevice, updateTarget, type UpdateTarget } from "./runner-updates.ts";
import { upgradeNodeImage, type ImageUpdateEntry, type ImageUpdateNode, type RuntimeNode } from "./runners.ts";

const workspace: ImageUpdateEntry = {
  image: "registry.example:5000/dev:private-tag", kind: "workspace", runningStale: true,
  updateAvailable: false, localId: null, localDigest: null, remoteDigest: null, error: null,
};
const agent: ImageUpdateEntry = { ...workspace, image: "custom:tag", kind: "runner", updateAvailable: true, runningStale: false };
const check: ImageUpdateNode = {
  nodeId: "one", nodeName: "服务器", nodeStatus: "online", nodeKind: "server", access: "owned",
  hasRunningStale: true, hasUpdates: true, entries: [agent, workspace], error: null, checkedAt: 1,
};
const target: UpdateTarget = { id: "one", name: "服务器", status: "online", kind: "server", shared: false, check };

test("direct host updates only the binary even with stale workspace entries", async (t) => {
  const direct = { ...target, kind: "computer" };
  assert.deepEqual(updateActions(direct, true, true).map(a => a.kind), ["runner"]);
  const calls: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: unknown) => {
    calls.push(url);
    return Response.json({ update: { id: "agent", phase: "completed" } });
  });
  const hooks = { progress: () => {}, checked: () => assert.fail("unexpected image probe") };
  assert.equal(await updateDevice(direct, true, { ...hooks, confirm: async () => false }), null);
  assert.deepEqual(calls, []);
  assert.deepEqual(await updateDevice(direct, true, { ...hooks, confirm: async () => true }), { text: "代理更新完成" });
  assert.deepEqual(calls, ["/api/runtime-nodes/one/update-runner"]);
});

test("single and batch device actions exclude read-only, disconnected and retired devices", () => {
  for (const manual of [false, true]) {
    assert.deepEqual(updateActions(target, false, manual), []);
    for (const change of [{ shared: true }, { status: "offline" }, { status: "draining" }, { kind: "local" }]) {
      assert.deepEqual(updateActions({ ...target, ...change }, true, manual), []);
    }
    const node = { id: "one", kind: "server", status: "online", access: "owned" } as RuntimeNode;
    assert.deepEqual(updateActions(updateTarget(node, { ...check, access: "shared" }), true, manual), []);
  }
});

test("recreation keeps each exact target, hides tags and precedes the agent restart", async (t) => {
  const second = { ...workspace, image: "other@sha256:private-digest" };
  const actions = updateActions({ ...target, check: { ...check, entries: [agent, workspace, second] } }, true);
  assert.deepEqual(actions.map((item) => item.kind), ["workspace", "workspace", "runner"]);
  assert.doesNotMatch(actions.map((item) => item.label).join(" "), /private-tag|private-digest/);
  const calls: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: unknown, init?: RequestInit) => {
    calls.push([url, JSON.parse(String(init?.body))]);
    return Response.json({ recreated: [] });
  });
  for (const action of actions) {
    if (action.entry) await upgradeNodeImage(action.target.id, action.entry);
  }
  assert.deepEqual(calls, [workspace, second].map(({ image }) => [
    "/api/runtime-nodes/one/refresh-workspace-image", { image, recreateRunning: true },
  ]));
});

test("a failed probe stays unknown and manual fallback never enters batch updates", () => {
  const failed = { ...check, entries: [{ ...workspace, runningStale: false, error: "检查失败" }] };
  assert.equal(checkError(failed), "检查失败");
  assert.deepEqual(updateActions({ ...target, check: failed }, true), []);
  assert.deepEqual(updateActions({ ...target, check: undefined }, true), []);
  const manual = updateActions({ ...target, check: undefined }, true, true);
  assert.deepEqual(manual.map(({ kind, entry }) => [kind, entry]), [["workspace", undefined], ["runner", undefined]]);
});

test("one 更新 checks with pull fallback, applies every pending item and verifies without pulling", async (t) => {
  const stale = { ...check, entries: [workspace] };
  const fresh = { ...check, hasUpdates: false, hasRunningStale: false, entries: [{ ...workspace, runningStale: false }] };
  const calls: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: unknown, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body));
    calls.push([url, body]);
    if (url === "/api/system/image-updates/check") return Response.json(body.allowPullFallback ? stale : fresh);
    return Response.json({ recreated: [] });
  });
  const progress: string[] = [];
  const confirmed: string[][] = [];
  const result = await updateDevice({ ...target, check: undefined }, true, {
    progress: (text) => progress.push(text),
    checked: () => {},
    confirm: async (actions) => { confirmed.push(actions.map((item) => item.label)); return true; },
  });
  assert.deepEqual(result, { text: "更新完成" });
  assert.deepEqual(confirmed, [["更新工作区"]]);
  assert.deepEqual(calls, [
    ["/api/system/image-updates/check", { nodeId: "one", allowPullFallback: true }],
    ["/api/runtime-nodes/one/refresh-workspace-image", { image: workspace.image, recreateRunning: true }],
    ["/api/system/image-updates/check", { nodeId: "one", allowPullFallback: false }],
  ]);
  assert.equal(progress[0], "正在检查更新…");
  assert.equal(pendingSummary(check), "有 2 项更新：工作区镜像、设备代理");
  assert.equal(pendingSummary(fresh), "");
});

test("an up-to-date device asks for no confirmation and a declined confirmation changes nothing", async (t) => {
  t.mock.method(globalThis, "fetch", async () => Response.json({ ...check, entries: [] }));
  let asked = false;
  const hooks = { progress: () => {}, checked: () => {}, confirm: async () => { asked = true; return false; } };
  assert.deepEqual(await updateDevice(target, true, hooks), { text: "已是最新" });
  assert.equal(asked, false);
  t.mock.method(globalThis, "fetch", async () => Response.json(check));
  assert.equal(await updateDevice(target, true, hooks), null);
  assert.equal(asked, true);
});
