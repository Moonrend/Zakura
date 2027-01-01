import assert from "node:assert/strict";
import test from "node:test";
import { ApiError } from "./api.ts";
import { devRunnerReissueRevision, fetchRunnerInstall, reissueRunnerInstall } from "./runners.ts";

test("only an offline local agent with a current revision can offer explicit reissue", () => {
  const revision = "1a".repeat(32);
  const body = { code: "runner_install_dev_reconnect", revision };
  assert.equal(devRunnerReissueRevision(new ApiError("", 409, body)), revision);
  assert.equal(devRunnerReissueRevision(new ApiError("", 403, body)), null);
  assert.equal(devRunnerReissueRevision(new ApiError("", 409, { ...body, code: "runner_install_changed" })), null);
  assert.equal(devRunnerReissueRevision(new ApiError("", 409, { ...body, revision: "" })), null);
});

test("installation reads do not rotate or cache grants; a lost response is recovered by reading", async (t) => {
  const requests: string[] = [];
  let issued = false;
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    requests.push(`${init.method ?? "GET"} ${path}`);
    assert.equal(init.cache, "no-store");
    assert.ok(init.signal);
    if (init.method === "POST") {
      assert.deepEqual(JSON.parse(String(init.body)), { revision: "current", confirm: true });
      issued = true;
      throw new TypeError("connection lost");
    }
    assert.equal(init.body, undefined);
    return issued ? Response.json({ node: { id: "original" }, install: { installToken: "ins_test" } }) :
      Response.json({ code: "runner_install_expired", revision: "current" }, { status: 409 });
  });
  for (let i = 0; i < 2; i++) {
    await assert.rejects(fetchRunnerInstall("original"), (err) =>
      err instanceof ApiError && err.status === 409 && err.body.revision === "current");
  }
  await assert.rejects(reissueRunnerInstall("original", "current"), /connection lost/);
  assert.equal((await fetchRunnerInstall("original")).install.installToken, "ins_test");
  assert.equal((await fetchRunnerInstall("original")).node.id, "original");
  const read = "GET /api/runtime-nodes/original/install";
  assert.deepEqual(requests, [read, read, "POST /api/runtime-nodes/original/install/reissue", read, read]);
});
