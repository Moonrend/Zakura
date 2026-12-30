import assert from "node:assert/strict";
import test from "node:test";
import { parseAcpDraftOptions } from "@/components/chat/use-acp-draft-options";

test("draft options parse models, reasoning, speed and modes; empty answers are null", () => {
  const options = parseAcpDraftOptions({
    source: "snapshot",
    configOptions: [],
    models: { currentId: "m1", available: [{ id: "m1", name: "M1" }], configId: "model" },
    reasoning: { current: "high", available: [{ id: "high", name: "高" }], configId: "effort" },
    speed: { type: "boolean", current: false, configId: "fast" },
    modes: { currentId: "code", available: [{ id: "code", name: "代码" }] },
  });
  assert.equal(options?.models?.currentId, "m1");
  assert.equal(options?.reasoning?.current, "high");
  assert.deepEqual(options?.speed, { type: "boolean", current: false, configId: "fast" });
  assert.equal(options?.modes?.currentId, "code");
  assert.equal(parseAcpDraftOptions({ source: "none", configOptions: [] }), null);
});
