/**
 * 移动端虚拟键盘与 VisualViewport 几何计算（纯函数，便于单测）。
 *
 * 兼容两类移动端浏览器行为：
 * 1. iOS Safari / WKWebView / Android `resizes-visual`：
 *    布局视口（window.innerHeight / 100dvh）在弹出键盘时不缩小，仅 visualViewport.height 缩小
 *    且 visualViewport.offsetTop 可能非零（Safari 上推页面保持输入框可见）。
 * 2. Android Chrome 等支持 `interactive-widget=resizes-content` 的浏览器：
 *    布局视口与 visualViewport 同步缩小（layoutHeight === visualHeight），
 *    需对比同方向基线高度（baselineHeight）与当前焦点状态判断键盘是否展开。
 */

/** 认定为虚拟键盘弹出的最小高度收缩阈值（避开浏览器地址栏 40–80px 的显隐变化） */
export const KEYBOARD_MIN_HEIGHT = 120;

/** 视为双指缩放（pinch-zoom）的比例阈值 */
const PINCH_ZOOM_THRESHOLD = 1.02;

/** 视口宽度变化超过该值视为旋屏或分屏尺寸切换，重置基线高度 */
export const ORIENTATION_WIDTH_DELTA = 50;

export interface VisualViewportSnapshot {
  layoutWidth: number;
  layoutHeight: number;
  visualWidth: number;
  visualHeight: number;
  offsetTop: number;
  scale: number;
  baselineHeight: number;
  editableFocused: boolean;
  mobileLike: boolean;
  prevKeyboardOpen?: boolean;
}

export interface ViewportMetrics {
  /** 需要覆盖到 CSS `--vv-height` 的像素值；为 null 时交给 CSS 100dvh */
  height: number | null;
  /** 视觉视口相对布局视口顶部的偏移（px），用于 fixed 容器对齐 */
  offsetTop: number;
  /** 视觉视口底边到布局视口底边的距离（px），用于底部浮层避开键盘 */
  bottomInset: number;
  /** 虚拟键盘当前是否处于弹出状态 */
  keyboardOpen: boolean;
  /** 估算的虚拟键盘高度（px），未弹出时为 0 */
  keyboardHeight: number;
  /** 用户当前是否处于双指放大状态 */
  pinchZoomed: boolean;
  /** 供下次计算延续使用的基线高度 */
  nextBaselineHeight: number;
}

export function computeViewportMetrics(
  snap: VisualViewportSnapshot,
): ViewportMetrics {
  const layoutHeight = Math.max(0, snap.layoutHeight);
  const visualHeight = Math.max(0, snap.visualHeight);
  const offsetTop = Math.max(0, snap.offsetTop);
  const scale = Number.isFinite(snap.scale) && snap.scale > 0 ? snap.scale : 1;
  const baseline = Math.max(snap.baselineHeight || 0, layoutHeight, visualHeight);

  if (scale > PINCH_ZOOM_THRESHOLD) {
    return {
      height: null,
      offsetTop: 0,
      bottomInset: 0,
      keyboardOpen: false,
      keyboardHeight: 0,
      pinchZoomed: true,
      nextBaselineHeight: snap.baselineHeight || Math.max(layoutHeight, visualHeight),
    };
  }

  // 1) 叠加式键盘（iOS Safari / resizes-visual）：visualViewport 明显小于 layoutViewport
  const overlayShrink = Math.max(0, layoutHeight - visualHeight);
  // 2) 压缩式键盘（Android Chrome resizes-content）：两者同缩，对比同方向基线高度
  const baselineShrink = Math.max(0, baseline - visualHeight);

  const overlayKeyboard = overlayShrink >= KEYBOARD_MIN_HEIGHT;
  const resizedContentKeyboard =
    snap.mobileLike &&
    baselineShrink >= KEYBOARD_MIN_HEIGHT &&
    (snap.editableFocused || Boolean(snap.prevKeyboardOpen));

  const keyboardOpen = overlayKeyboard || resizedContentKeyboard;
  const keyboardHeight = keyboardOpen
    ? Math.round(Math.max(overlayShrink, resizedContentKeyboard ? baselineShrink : 0))
    : 0;

  // 即使未达 120px（如 iPad 外接键盘底栏 ~55px），只要出现视觉视口偏移/叠加收缩就同步对齐
  const hasVisualOverlayDiff = overlayShrink > 1 || offsetTop > 0.5;
  const roundedHeight = Math.round(visualHeight);
  const roundedOffsetTop = Math.round(offsetTop);
  const bottomInset = Math.max(
    0,
    Math.round(layoutHeight - (offsetTop + visualHeight)),
  );

  const shouldOverrideHeight =
    roundedHeight > 0 && (hasVisualOverlayDiff || keyboardOpen);

  // 未弹出键盘且无焦点时，平滑跟随基线（防止异常初始值锁死）
  const nextBaselineHeight = keyboardOpen
    ? baseline
    : Math.max(layoutHeight, visualHeight);

  return {
    height: shouldOverrideHeight ? roundedHeight : null,
    offsetTop: hasVisualOverlayDiff ? roundedOffsetTop : 0,
    bottomInset: hasVisualOverlayDiff ? bottomInset : 0,
    keyboardOpen,
    keyboardHeight,
    pinchZoomed: false,
    nextBaselineHeight,
  };
}

/**
 * 根据当前视觉视口高度计算输入框最大高度，
 * 避免手机弹起键盘后多行草稿把消息列表挤到不可见。
 */
export function computeComposerMaxHeight(
  viewportHeight: number | null,
  keyboardOpen: boolean,
  defaultMax = 208,
): number {
  if (!keyboardOpen || viewportHeight === null || viewportHeight <= 0) {
    return defaultMax;
  }
  return Math.min(defaultMax, Math.max(76, Math.floor(viewportHeight * 0.28)));
}

const NON_TEXT_INPUT_TYPES = new Set([
  "button",
  "checkbox",
  "color",
  "file",
  "hidden",
  "image",
  "radio",
  "range",
  "reset",
  "submit",
]);

/** 判断 DOM 元素是否为会触发移动端软键盘的可编辑控件 */
export function isEditableElement(el: Element | null): boolean {
  if (!el || typeof HTMLElement === "undefined" || !(el instanceof HTMLElement)) {
    return false;
  }
  if (el.isContentEditable) return true;
  if (el.tagName === "TEXTAREA") {
    const ta = el as HTMLTextAreaElement;
    return !ta.disabled && !ta.readOnly;
  }
  if (el.tagName === "INPUT") {
    const input = el as HTMLInputElement;
    if (input.disabled || input.readOnly) return false;
    return !NON_TEXT_INPUT_TYPES.has((input.type || "text").toLowerCase());
  }
  return false;
}
