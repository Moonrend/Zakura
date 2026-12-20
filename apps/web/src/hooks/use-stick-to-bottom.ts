"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { isEditableElement } from "@/lib/visual-viewport";

/**
 * 粘底滚动。
 *
 * 只有当用户本来就在底部附近时才跟随新内容；一旦用户往上翻阅就停止跟随，
 * 避免流式输出把人「拽」回底部。内容自身长高（流式 token、工具行插入、图片
 * 加载完成）由 ResizeObserver 捕捉，调用方不必在每次更新时手动同步。
 *
 * 用回调 ref 而非对象 ref：滚动容器往往在鉴权完成后才挂载，对象 ref 配 `[]`
 * 依赖会让监听器永远绑不上。
 */
export function useStickToBottom<
  TScroll extends HTMLElement,
  TContent extends HTMLElement,
>(threshold = 140, paused = false) {
  const [scrollEl, setScrollEl] = useState<TScroll | null>(null);
  const [contentEl, setContentEl] = useState<TContent | null>(null);
  const stickRef = useRef(true);
  const suppressedRef = useRef(false);
  const suppressRafRef = useRef<number | null>(null);
  const [atBottom, setAtBottom] = useState(true);

  useEffect(() => {
    return () => {
      if (suppressRafRef.current !== null) {
        window.cancelAnimationFrame(suppressRafRef.current);
      }
    };
  }, []);

  const suppressStickForFrame = useCallback(() => {
    suppressedRef.current = true;
    if (scrollEl) {
      const distance =
        scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight;
      const near = distance <= threshold;
      stickRef.current = near;
      setAtBottom((prev) => (prev === near ? prev : near));
    }
    if (suppressRafRef.current !== null) {
      window.cancelAnimationFrame(suppressRafRef.current);
    }
    suppressRafRef.current = window.requestAnimationFrame(() => {
      suppressedRef.current = false;
      suppressRafRef.current = null;
    });
  }, [scrollEl, threshold]);

  const scrollRef = useCallback((node: TScroll | null) => {
    setScrollEl(node);
  }, []);
  const contentRef = useCallback((node: TContent | null) => {
    setContentEl(node);
  }, []);

  const scrollToBottom = useCallback(
    (behavior: ScrollBehavior = "smooth") => {
      if (!scrollEl) return;
      stickRef.current = true;
      setAtBottom(true);
      scrollEl.scrollTo({ top: scrollEl.scrollHeight, behavior });
    },
    [scrollEl],
  );

  /** 显式跟随（仍受粘底状态约束：用户翻上去时不打扰） */
  const sync = useCallback(
    (behavior: ScrollBehavior = "smooth") => {
      if (!stickRef.current || !scrollEl) return;
      scrollEl.scrollTo({ top: scrollEl.scrollHeight, behavior });
    },
    [scrollEl],
  );

  useEffect(() => {
    if (!scrollEl || paused) return;
    const onScroll = () => {
      const distance = scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight;
      const near = distance <= threshold;
      stickRef.current = near;
      setAtBottom((prev) => (prev === near ? prev : near));
    };
    onScroll();
    scrollEl.addEventListener("scroll", onScroll, { passive: true });
    return () => scrollEl.removeEventListener("scroll", onScroll);
  }, [scrollEl, threshold, paused]);

  useEffect(() => {
    if (paused || !scrollEl || !contentEl || typeof ResizeObserver === "undefined") return;
    let lastClientHeight = scrollEl.clientHeight;
    const observer = new ResizeObserver(() => {
      const nextClientHeight = scrollEl.clientHeight;
      const shrank = nextClientHeight < lastClientHeight;
      lastClientHeight = nextClientHeight;

      if (suppressedRef.current) {
        const distance =
          scrollEl.scrollHeight - scrollEl.scrollTop - nextClientHeight;
        const near = distance <= threshold;
        stickRef.current = near;
        setAtBottom((prev) => (prev === near ? prev : near));
        return;
      }

      if (shrank) {
        // 键盘弹出缩小滚动视口时，优先保持消息区内部已聚焦表单项可见，
        // 否则若原本粘底则同步滚到底部，避免最新消息被输入框/键盘遮挡。
        const active = document.activeElement;
        if (
          active instanceof HTMLElement &&
          scrollEl.contains(active) &&
          isEditableElement(active)
        ) {
          active.scrollIntoView({ block: "nearest" });
          return;
        }
        if (stickRef.current) {
          scrollEl.scrollTop = scrollEl.scrollHeight;
        }
        return;
      }

      if (stickRef.current) {
        scrollEl.scrollTop = scrollEl.scrollHeight;
        return;
      }

      const distance = scrollEl.scrollHeight - scrollEl.scrollTop - nextClientHeight;
      if (distance <= threshold) {
        stickRef.current = true;
        setAtBottom(true);
      }
    });
    observer.observe(contentEl);
    observer.observe(scrollEl);
    return () => observer.disconnect();
  }, [scrollEl, contentEl, paused, threshold]);

  return {
    scrollRef,
    contentRef,
    scrollEl,
    atBottom,
    scrollToBottom,
    sync,
    suppressStickForFrame,
  };
}
