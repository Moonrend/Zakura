import assert from "node:assert/strict";
import test from "node:test";
import {
  BOT_COLORS,
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";

test("resolveBotColor deterministically assigns palette colors per bot name and honors explicit colors", () => {
  const scoutColor = resolveBotColor("Scout");
  assert.ok((BOT_COLORS as readonly string[]).includes(scoutColor));
  assert.equal(resolveBotColor("Scout"), scoutColor);
  assert.equal(resolveBotColor("Scout", ""), scoutColor);
  assert.equal(resolveBotColor("Scout", "  "), scoutColor);
  assert.equal(resolveBotColor("Scout", "#1084fe"), "#1084fe");
  assert.equal(resolveBotColor("Scout", "orange"), "#ff7016");
  assert.equal(resolveBotColor("Scout", "Violet"), "#b09adb");
  assert.ok(BOT_COLOR_PRESETS.length >= 10);
});

test("normalizeBotShape normalizes known shapes, aliases, and falls back to blob", () => {
  assert.equal(normalizeBotShape(null), "blob");
  assert.equal(normalizeBotShape(""), "blob");
  assert.equal(normalizeBotShape("hexagon"), "hex");
  assert.equal(normalizeBotShape("SQUIRCLE"), "squircle");
  assert.equal(normalizeBotShape("cloud"), "cloud");
  assert.equal(normalizeBotShape("unknown-shape"), "blob");
  for (const preset of BOT_SHAPE_PRESETS) {
    assert.equal(normalizeBotShape(preset.id), preset.id);
  }
});

test("resolveBotEyeColor uses dark eyes on palette colors and light eyes on dark backgrounds", () => {
  for (const color of BOT_COLORS) {
    assert.equal(resolveBotEyeColor(color), "#171717");
  }
  assert.equal(resolveBotEyeColor("#111111"), "#f5f5f5");
  assert.equal(resolveBotEyeColor("#262626"), "#f5f5f5");
  assert.equal(resolveBotEyeColor("#000"), "#f5f5f5");
});
