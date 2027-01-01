import assert from "node:assert/strict";
import test from "node:test";
import { acpSessionOptions, parseAcpConfigOptions } from "../src/acp.js";

test("ACP custom selectors preserve groups and order without becoming model shortcuts", () => {
  const select = {
    type: "select", id: "layout", name: "Layout", currentValue: "wide",
    options: [{ group: "view", name: "View", options: [{ value: "wide", name: "Wide" }, { value: "compact", name: "Compact" }] }],
  };
  const custom = [select, { ...select, id: "minor-model", category: "_custom" },
    { id: "enabled", type: "boolean", currentValue: false }, { ...select, id: "speed", category: "speed" }];
  assert.deepEqual(parseAcpConfigOptions(custom), {});
  const options = acpSessionOptions([...custom, null, select, { type: "_future", id: "other" }]);
  assert.deepEqual(options.map(o => o.id), ["layout", "minor-model", "enabled", "speed"]);
  assert.equal(options[2]?.currentValue, false);
  assert.equal(options[0]!.type, "select");
  assert.deepEqual(options[0]!.groups, [{ name: "View", options: [{ id: "wide", name: "Wide" }, { id: "compact", name: "Compact" }] }]);
  const parsed = parseAcpConfigOptions(["model", "thought_level"].flatMap(category => ["first", "second"].map(order => ({ ...select, category, id: `${order}-${category}` }))));
  assert.equal(parsed.models?.configId, "first-model");
  assert.equal(parsed.reasoning?.configId, "first-thought_level");
});
