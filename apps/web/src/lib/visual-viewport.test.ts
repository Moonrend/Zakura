import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  computeComposerMaxHeight,
  computeViewportMetrics,
} from "./visual-viewport";

describe("computeViewportMetrics", () => {
  it("does not override CSS viewport on desktop when keyboard is closed", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 1440,
      layoutHeight: 900,
      visualWidth: 1440,
      visualHeight: 900,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 900,
      editableFocused: true,
      mobileLike: false,
    });
    assert.equal(metrics.keyboardOpen, false);
    assert.equal(metrics.keyboardHeight, 0);
    assert.equal(metrics.height, null);
    assert.equal(metrics.offsetTop, 0);
    assert.equal(metrics.bottomInset, 0);
  });

  it("handles iOS Safari overlay keyboard without visual viewport scroll", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 844,
      visualWidth: 390,
      visualHeight: 508,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 844,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, true);
    assert.equal(metrics.keyboardHeight, 336);
    assert.equal(metrics.height, 508);
    assert.equal(metrics.offsetTop, 0);
    assert.equal(metrics.bottomInset, 336);
    assert.equal(metrics.nextBaselineHeight, 844);
  });

  it("handles iOS Safari overlay keyboard with visual viewport scrolled up", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 844,
      visualWidth: 390,
      visualHeight: 508,
      offsetTop: 336,
      scale: 1,
      baselineHeight: 844,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, true);
    assert.equal(metrics.keyboardHeight, 336);
    assert.equal(metrics.height, 508);
    assert.equal(metrics.offsetTop, 336);
    assert.equal(metrics.bottomInset, 0);
  });

  it("handles partial iOS visual viewport scroll accurately", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 844,
      visualWidth: 390,
      visualHeight: 508,
      offsetTop: 120,
      scale: 1,
      baselineHeight: 844,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, true);
    assert.equal(metrics.height, 508);
    assert.equal(metrics.offsetTop, 120);
    assert.equal(metrics.bottomInset, 216);
  });

  it("keeps iOS overlay keyboard active even if focus briefly moves to toolbar button", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 844,
      visualWidth: 390,
      visualHeight: 508,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 844,
      editableFocused: false,
      mobileLike: true,
      prevKeyboardOpen: true,
    });
    assert.equal(metrics.keyboardOpen, true);
    assert.equal(metrics.height, 508);
    assert.equal(metrics.bottomInset, 336);
  });

  it("detects Android Chrome resizes-content keyboard via baseline shrinkage", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 393,
      layoutHeight: 490,
      visualWidth: 393,
      visualHeight: 490,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 800,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, true);
    assert.equal(metrics.keyboardHeight, 310);
    assert.equal(metrics.height, 490);
    assert.equal(metrics.offsetTop, 0);
    assert.equal(metrics.bottomInset, 0);
    assert.equal(metrics.nextBaselineHeight, 800);
  });

  it("does not misclassify small browser address bar resize as keyboard", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 780,
      visualWidth: 390,
      visualHeight: 780,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 844,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, false);
    assert.equal(metrics.keyboardHeight, 0);
    assert.equal(metrics.height, null);
  });

  it("still aligns height for small iPad accessory bar overlays without triggering compact keyboard mode", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 820,
      layoutHeight: 1180,
      visualWidth: 820,
      visualHeight: 1125,
      offsetTop: 0,
      scale: 1,
      baselineHeight: 1180,
      editableFocused: true,
      mobileLike: true,
    });
    assert.equal(metrics.keyboardOpen, false);
    assert.equal(metrics.height, 1125);
    assert.equal(metrics.bottomInset, 55);
  });

  it("ignores visual viewport overrides while pinch-zoomed", () => {
    const metrics = computeViewportMetrics({
      layoutWidth: 390,
      layoutHeight: 844,
      visualWidth: 260,
      visualHeight: 560,
      offsetTop: 100,
      scale: 1.5,
      baselineHeight: 844,
      editableFocused: false,
      mobileLike: true,
    });
    assert.equal(metrics.pinchZoomed, true);
    assert.equal(metrics.keyboardOpen, false);
    assert.equal(metrics.height, null);
    assert.equal(metrics.offsetTop, 0);
    assert.equal(metrics.bottomInset, 0);
  });
});

describe("computeComposerMaxHeight", () => {
  it("returns default max height when keyboard is closed", () => {
    assert.equal(computeComposerMaxHeight(400, false, 208), 208);
    assert.equal(computeComposerMaxHeight(null, true, 208), 208);
  });

  it("caps composer height proportionally when mobile keyboard is open", () => {
    assert.equal(computeComposerMaxHeight(460, true, 208), 128);
    assert.equal(computeComposerMaxHeight(240, true, 208), 76);
    assert.equal(computeComposerMaxHeight(900, true, 208), 208);
  });
});
