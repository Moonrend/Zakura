"use client";

import { useEffect, useState } from "react";
import {
  computeViewportMetrics,
  isEditableElement,
  ORIENTATION_WIDTH_DELTA,
} from "@/lib/visual-viewport";

export interface VisualViewportState {
  /** 移动端虚拟键盘当前是否弹出 */
  keyboardOpen: boolean;
  /** 估算的虚拟键盘高度（px） */
  keyboardHeight: number;
  /** 当前可用视觉视口高度（px），未覆盖时为 null */
  viewportHeight: number | null;
}

const INITIAL_STATE: VisualViewportState = {
  keyboardOpen: false,
  keyboardHeight: 0,
  viewportHeight: null,
};

function isMobileLikeViewport(): boolean {
  if (typeof window === "undefined") return false;
  return (
    window.innerWidth < 768 ||
    (typeof window.matchMedia === "function" &&
      window.matchMedia("(pointer: coarse)").matches)
  );
}

/**
 * 同步移动端虚拟键盘与 VisualViewport 到全局 CSS 变量：
 * - `--vv-height`：视觉视口可用高度（px；未受键盘影响时移除，回退 `100dvh`）
 * - `--vv-offset-top`：视觉视口顶部偏移（解决 iOS Safari 弹键盘上推页面）
 * - `--vv-bottom-inset`：视觉视口底边到布局视口底边的距离（供底部 Sheet 等避开键盘）
 * - `--vv-safe-bottom`：键盘弹出时清零（键盘已覆盖 Home Indicator，避免多余空隙）
 *
 * 同时在 `<html>` 上同步 `data-keyboard-open`，供样式与 Portal 浮层共享。
 */
export function useVisualViewport(enabled = true): VisualViewportState {
  const [state, setState] = useState<VisualViewportState>(INITIAL_STATE);

  useEffect(() => {
    if (!enabled || typeof window === "undefined") return;

    const root = document.documentElement;
    const vv = window.visualViewport;
    let baselineHeight = Math.max(window.innerHeight, vv?.height ?? 0);
    let lastWidth = vv?.width ?? window.innerWidth;
    let prevKeyboardOpen = false;
    let rafId = 0;
    const timers = new Set<number>();

    const clearCssVars = () => {
      root.style.removeProperty("--vv-height");
      root.style.removeProperty("--vv-offset-top");
      root.style.removeProperty("--vv-bottom-inset");
      root.style.removeProperty("--vv-safe-bottom");
      root.removeAttribute("data-keyboard-open");
    };

    const sync = () => {
      const layoutWidth = window.innerWidth;
      const layoutHeight = window.innerHeight;
      const visualWidth = vv?.width ?? layoutWidth;
      const visualHeight = vv?.height ?? layoutHeight;
      const offsetTop = vv?.offsetTop ?? 0;
      const scale = vv?.scale ?? 1;

      // 旋屏或分屏宽度发生明显变化时重置基线，避免把横屏误判成弹键盘
      if (Math.abs(visualWidth - lastWidth) > ORIENTATION_WIDTH_DELTA) {
        lastWidth = visualWidth;
        baselineHeight = Math.max(layoutHeight, visualHeight);
        prevKeyboardOpen = false;
      }

      const editableFocused = isEditableElement(document.activeElement);
      const mobileLike = isMobileLikeViewport();

      const metrics = computeViewportMetrics({
        layoutWidth,
        layoutHeight,
        visualWidth,
        visualHeight,
        offsetTop,
        scale,
        baselineHeight,
        editableFocused,
        mobileLike,
        prevKeyboardOpen,
      });

      baselineHeight = metrics.nextBaselineHeight;
      const justClosed = prevKeyboardOpen && !metrics.keyboardOpen;
      prevKeyboardOpen = metrics.keyboardOpen;

      if (metrics.height !== null) {
        root.style.setProperty("--vv-height", `${metrics.height}px`);
      } else {
        root.style.removeProperty("--vv-height");
      }

      if (metrics.offsetTop > 0) {
        root.style.setProperty("--vv-offset-top", `${metrics.offsetTop}px`);
      } else {
        root.style.removeProperty("--vv-offset-top");
      }

      if (metrics.bottomInset > 0) {
        root.style.setProperty("--vv-bottom-inset", `${metrics.bottomInset}px`);
      } else {
        root.style.removeProperty("--vv-bottom-inset");
      }

      if (metrics.keyboardOpen) {
        root.style.setProperty("--vv-safe-bottom", "0px");
        root.setAttribute("data-keyboard-open", "true");
      } else {
        root.style.removeProperty("--vv-safe-bottom");
        root.removeAttribute("data-keyboard-open");
      }

      // iOS Safari 键盘收起后偶尔残留 document scrollY，归零避免底部出现空白条
      if (justClosed && mobileLike && window.scrollY !== 0) {
        window.scrollTo(0, 0);
      }

      setState((prev) =>
        prev.keyboardOpen === metrics.keyboardOpen &&
        prev.keyboardHeight === metrics.keyboardHeight &&
        prev.viewportHeight === metrics.height
          ? prev
          : {
              keyboardOpen: metrics.keyboardOpen,
              keyboardHeight: metrics.keyboardHeight,
              viewportHeight: metrics.height,
            },
      );
    };

    const scheduleSync = () => {
      if (rafId) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = 0;
        sync();
      });
    };

    const scheduleDelayedSyncs = () => {
      scheduleSync();
      for (const delay of [120, 320]) {
        const id = window.setTimeout(() => {
          timers.delete(id);
          sync();
        }, delay);
        timers.add(id);
      }
    };

    sync();

    vv?.addEventListener("resize", scheduleSync);
    vv?.addEventListener("scroll", scheduleSync);
    window.addEventListener("resize", scheduleSync);
    window.addEventListener("orientationchange", scheduleDelayedSyncs);
    document.addEventListener("focusin", scheduleDelayedSyncs);
    document.addEventListener("focusout", scheduleDelayedSyncs);

    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      for (const id of timers) window.clearTimeout(id);
      timers.clear();
      vv?.removeEventListener("resize", scheduleSync);
      vv?.removeEventListener("scroll", scheduleSync);
      window.removeEventListener("resize", scheduleSync);
      window.removeEventListener("orientationchange", scheduleDelayedSyncs);
      document.removeEventListener("focusin", scheduleDelayedSyncs);
      document.removeEventListener("focusout", scheduleDelayedSyncs);
      clearCssVars();
    };
  }, [enabled]);

  return enabled ? state : INITIAL_STATE;
}
