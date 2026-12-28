import assert from "node:assert/strict";
import test from "node:test";
import { checkError, updateActions, updateTarget, type UpdateTarget } from "./runner-updates.ts";
import { upgradeNodeImage, type ImageUpdateEntry, type ImageUpdateNode, type RuntimeNode } from "./runners.ts";

const workspace: ImageUpdateEntry = {
  image: "registry.example:5000/dev:private-tag", kind: "workspace", runningStale: true,
  updateAvailable: false, localId: null, localDigest: null, remoteDigest: null, error: null,
};
const agent: ImageUpdateEntry = { ...workspace, image: "custom:tag", kind: "runner", updateAvailable: true, runningStale: false };
const check: ImageUpdateNode = {
  nodeId: "one", nodeName: "电脑", nodeStatus: "online", nodeKind: "computer", access: "owned",
  hasRunningStale: true, hasUpdates: true, entries: [agent, workspace], error: null, checkedAt: 1,
};
const target: UpdateTarget = { id: "one", name: "电脑", status: "online", kind: "computer", shared: false, check };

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
