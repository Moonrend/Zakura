import assert from "node:assert/strict";
import test from "node:test";
import { ApiError } from "./api.ts";
import { fetchRunnerInstall, reissueRunnerInstall } from "./runners.ts";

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
