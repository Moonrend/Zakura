"use client";

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import { AnimatePresence, motion, useReducedMotion } from "framer-motion";
import { ChevronDown, ChevronsDownUp } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  BOT_COLLAPSED_VISIBLE_LINES,
  BOT_LONG_MESSAGE_MIN_LINES,
  computeScrollTopAfterCollapse,
  estimateIsLongBotMessage,
  parseBotInlineMarkdown,
  pickActiveExpandedBotMessageId,
  type BotInlineNode,
  type VisibleExpandedCandidate,
} from "@/lib/bot-message-format";

function renderBotInlineNodes(
  nodes: readonly BotInlineNode[],
  keyPrefix = "n",
): ReactNode[] {
  return nodes.map((node, idx) => {
    const key = `${keyPrefix}-${idx}`;
    if (node.type === "text") {
      return node.value;
    }
    if (node.type === "bold") {
      return (
        <strong key={key} className="font-semibold">
          {renderBotInlineNodes(node.children, key)}
        </strong>
      );
    }
    return (
      <a
        key={key}
        href={node.href}
        target="_blank"
        rel="noopener noreferrer"
        onPointerDown={(e) => e.stopPropagation()}
        onClick={(e) => e.stopPropagation()}
        className="underline decoration-current/35 decoration-1 underline-offset-[3px] transition-colors hover:decoration-current"
      >
        {renderBotInlineNodes(node.children, key)}
      </a>
    );
  });
}

/**
 * Renders Bot message text allowing ONLY bold (`**...**`) and links,
 * preserving all line breaks and leaving all other Markdown unrendered as plain text.
 */
export function BotRichText({ text }: { text: string }) {
  const nodes = useMemo(() => parseBotInlineMarkdown(text), [text]);
  const rendered = useMemo(() => renderBotInlineNodes(nodes), [nodes]);
  return <>{rendered}</>;
}

export function BotCollapsibleText({
  messageId,
  text,
  expanded,
  defaultLineHeightPx = 20,
  onExpand,
  onCollapsibleChange,
  className,
}: {
  messageId: string;
  text: string;
  expanded: boolean;
  defaultLineHeightPx?: number;
  onExpand: (messageId: string) => void;
  onCollapsibleChange?: (messageId: string, collapsible: boolean) => void;
  className?: string;
}) {
  const innerRef = useRef<HTMLDivElement>(null);
  const [lineHeightPx, setLineHeightPx] = useState(defaultLineHeightPx);
  const [isCollapsible, setIsCollapsible] = useState(() =>
    estimateIsLongBotMessage(text),
  );

  const onCollapsibleChangeRef = useRef(onCollapsibleChange);
  onCollapsibleChangeRef.current = onCollapsibleChange;

  const measure = useCallback(() => {
    const el = innerRef.current;
    if (!el) return;
    const computedLh = Number.parseFloat(window.getComputedStyle(el).lineHeight);
    const lh =
      Number.isFinite(computedLh) && computedLh > 0
        ? computedLh
        : defaultLineHeightPx;
    setLineHeightPx((prev) => (Math.abs(prev - lh) > 0.25 ? lh : prev));

    const fullHeight = el.offsetHeight;
    // Ensure a message only collapses when its uncollapsed height meaningfully exceeds
    // the 3 crisp visible lines + blurred peek + expand hint row.
    const thresholdLines = Math.max(BOT_LONG_MESSAGE_MIN_LINES, 4.75);
    const nextCollapsible = fullHeight > lh * thresholdLines;
    setIsCollapsible((prev) =>
      prev === nextCollapsible ? prev : nextCollapsible,
    );
    onCollapsibleChangeRef.current?.(messageId, nextCollapsible);
  }, [defaultLineHeightPx, messageId]);

  useLayoutEffect(() => {
    measure();
    const el = innerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      measure();
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [measure, text]);

  useEffect(() => {
    return () => {
      onCollapsibleChangeRef.current?.(messageId, false);
    };
  }, [messageId]);

  const collapsed = isCollapsible && !expanded;
  // Keep the first 3 lines completely crisp, then show ~1.15 lines of progressive fade + blur underneath.
  const crispHeightPx = lineHeightPx * BOT_COLLAPSED_VISIBLE_LINES;
  const clipMaxHeightPx = lineHeightPx * (BOT_COLLAPSED_VISIBLE_LINES + 1.15);
  const fadeMask = `linear-gradient(to bottom, #000 0px, #000 ${Math.round(crispHeightPx - 2)}px, rgba(0,0,0,0.46) ${Math.round(crispHeightPx + lineHeightPx * 0.42)}px, rgba(0,0,0,0.08) ${Math.round(crispHeightPx + lineHeightPx * 0.9)}px, transparent 100%)`;

  return (
    <div
      onClick={
        collapsed
          ? () => {
              onExpand(messageId);
            }
          : undefined
      }
      className={cn(
        "relative min-w-0 max-w-full",
        collapsed && "cursor-pointer",
        className,
      )}
    >
      <div
        className={cn("relative", collapsed && "overflow-hidden")}
        style={collapsed ? { maxHeight: `${clipMaxHeightPx}px` } : undefined}
      >
        <div
          ref={innerRef}
          className="whitespace-pre-wrap break-normal [overflow-wrap:break-word] [line-break:auto]"
          style={
            collapsed
              ? {
                  WebkitMaskImage: fadeMask,
                  maskImage: fadeMask,
                }
              : undefined
          }
        >
          <BotRichText text={text} />
        </div>
        {collapsed ? (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 bottom-0 backdrop-blur-[2.4px]"
            style={{
              height: `${Math.round(lineHeightPx * 1.3)}px`,
              WebkitMaskImage:
                "linear-gradient(to bottom, transparent 0%, rgba(0,0,0,0.65) 45%, #000 100%)",
              maskImage:
                "linear-gradient(to bottom, transparent 0%, rgba(0,0,0,0.65) 45%, #000 100%)",
            }}
          />
        ) : null}
      </div>

      {collapsed ? (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            onExpand(messageId);
          }}
          className="-mt-1.5 relative z-10 flex w-full cursor-pointer items-center gap-1 pt-1 text-left text-xs font-normal leading-4 text-neutral-500 transition-colors hover:text-neutral-700 dark:text-neutral-400 dark:hover:text-neutral-200"
        >
          <span>已折叠 · 点击查看全部</span>
          <ChevronDown className="size-3.5 shrink-0 opacity-80" />
        </button>
      ) : null}
    </div>
  );
}

function findCollapsibleMessageElement(
  viewport: HTMLElement,
  messageId: string,
): HTMLElement | null {
  const escaped =
    typeof CSS !== "undefined" && typeof CSS.escape === "function"
      ? CSS.escape(messageId)
      : messageId.replace(/["\\]/g, "\\$&");
  return viewport.querySelector<HTMLElement>(
    `[data-bot-collapsible-id="${escaped}"]`,
  );
}

function getReadingBounds(
  viewport: HTMLElement,
  headerEl?: HTMLElement | null,
  bottomDockEl?: HTMLElement | null,
): { visibleTop: number; visibleBottom: number } {
  const vpRect = viewport.getBoundingClientRect();
  let visibleTop = vpRect.top;
  if (headerEl) {
    const pos = window.getComputedStyle(headerEl).position;
    if (pos === "absolute" || pos === "fixed") {
      const hRect = headerEl.getBoundingClientRect();
      if (hRect.bottom > vpRect.top && hRect.top < vpRect.bottom) {
        visibleTop = Math.max(visibleTop, hRect.bottom);
      }
    }
  }

  let visibleBottom = vpRect.bottom;
  if (bottomDockEl) {
    const pos = window.getComputedStyle(bottomDockEl).position;
    if (pos === "absolute" || pos === "fixed") {
      const dRect = bottomDockEl.getBoundingClientRect();
      if (dRect.top < vpRect.bottom && dRect.bottom > vpRect.top) {
        visibleBottom = Math.min(visibleBottom, dRect.top);
      }
    }
  }

  return { visibleTop, visibleBottom };
}

export function useBotLongMessageCollapse({
  sessionKey,
  viewportRef,
  viewportEl,
  headerRef,
  bottomDockRef,
  onScrollAnchored,
}: {
  sessionKey: string;
  viewportRef?: RefObject<HTMLElement | null>;
  viewportEl?: HTMLElement | null;
  headerRef?: RefObject<HTMLElement | null>;
  bottomDockRef?: RefObject<HTMLElement | null>;
  onScrollAnchored?: (viewport: HTMLElement) => void;
}) {
  const resolveViewport = useCallback(
    () => viewportEl ?? viewportRef?.current ?? null,
    [viewportEl, viewportRef],
  );
  const [expandedMap, setExpandedMap] = useState<ReadonlyMap<string, number>>(
    () => new Map(),
  );
  const [activeExpandedMessageId, setActiveExpandedMessageId] = useState<
    string | null
  >(null);

  const expandOrderRef = useRef(0);
  const collapsibleIdsRef = useRef<Set<string>>(new Set());
  const skipAutoFollowRef = useRef(false);
  const skipResetRafRef = useRef<number | null>(null);
  const pendingAnchorRef = useRef<{
    type: "expand" | "collapse";
    messageId: string;
    beforeRowTop: number;
  } | null>(null);

  const onScrollAnchoredRef = useRef(onScrollAnchored);
  onScrollAnchoredRef.current = onScrollAnchored;

  useEffect(() => {
    setExpandedMap(new Map());
    setActiveExpandedMessageId(null);
    pendingAnchorRef.current = null;
    skipAutoFollowRef.current = false;
    collapsibleIdsRef.current.clear();
  }, [sessionKey]);

  useEffect(() => {
    return () => {
      if (skipResetRafRef.current !== null) {
        window.cancelAnimationFrame(skipResetRafRef.current);
      }
    };
  }, []);

  const holdSkipAutoFollowForFrame = useCallback(() => {
    skipAutoFollowRef.current = true;
    if (skipResetRafRef.current !== null) {
      window.cancelAnimationFrame(skipResetRafRef.current);
    }
    skipResetRafRef.current = window.requestAnimationFrame(() => {
      skipAutoFollowRef.current = false;
      skipResetRafRef.current = null;
    });
  }, []);

  const recomputeActiveExpandedMessage = useCallback(() => {
    const viewport = resolveViewport();
    if (!viewport || expandedMap.size === 0) {
      setActiveExpandedMessageId((prev) => (prev === null ? prev : null));
      return;
    }
    const { visibleTop, visibleBottom } = getReadingBounds(
      viewport,
      headerRef?.current,
      bottomDockRef?.current,
    );
    const candidates: VisibleExpandedCandidate[] = [];
    for (const [messageId, expandedOrder] of expandedMap.entries()) {
      if (!collapsibleIdsRef.current.has(messageId)) continue;
      const el = findCollapsibleMessageElement(viewport, messageId);
      if (!el) continue;
      const rect = el.getBoundingClientRect();
      candidates.push({
        messageId,
        top: rect.top,
        bottom: rect.bottom,
        expandedOrder,
      });
    }
    const nextActive = pickActiveExpandedBotMessageId(
      candidates,
      visibleTop,
      visibleBottom,
      20,
    );
    setActiveExpandedMessageId((prev) =>
      prev === nextActive ? prev : nextActive,
    );
  }, [bottomDockRef, expandedMap, headerRef, resolveViewport]);

  const registerCollapsible = useCallback(
    (messageId: string, collapsible: boolean) => {
      const set = collapsibleIdsRef.current;
      const had = set.has(messageId);
      if (collapsible && !had) {
        set.add(messageId);
        if (expandedMap.has(messageId)) {
          recomputeActiveExpandedMessage();
        }
      } else if (!collapsible && had) {
        set.delete(messageId);
        if (expandedMap.has(messageId)) {
          recomputeActiveExpandedMessage();
        }
      }
    },
    [expandedMap, recomputeActiveExpandedMessage],
  );

  const expandMessage = useCallback(
    (messageId: string) => {
      const viewport = resolveViewport();
      if (viewport) {
        const rowEl = findCollapsibleMessageElement(viewport, messageId);
        if (rowEl) {
          pendingAnchorRef.current = {
            type: "expand",
            messageId,
            beforeRowTop: rowEl.getBoundingClientRect().top,
          };
          holdSkipAutoFollowForFrame();
        }
      }
      setExpandedMap((prev) => {
        if (prev.has(messageId)) return prev;
        const next = new Map(prev);
        expandOrderRef.current += 1;
        next.set(messageId, expandOrderRef.current);
        return next;
      });
    },
    [holdSkipAutoFollowForFrame, resolveViewport],
  );

  const collapseMessage = useCallback(
    (messageId: string) => {
      const viewport = resolveViewport();
      if (viewport) {
        const rowEl = findCollapsibleMessageElement(viewport, messageId);
        if (rowEl) {
          pendingAnchorRef.current = {
            type: "collapse",
            messageId,
            beforeRowTop: rowEl.getBoundingClientRect().top,
          };
          holdSkipAutoFollowForFrame();
        }
      }
      setExpandedMap((prev) => {
        if (!prev.has(messageId)) return prev;
        const next = new Map(prev);
        next.delete(messageId);
        return next;
      });
    },
    [holdSkipAutoFollowForFrame, resolveViewport],
  );

  const collapseActiveMessage = useCallback(() => {
    if (!activeExpandedMessageId) return;
    collapseMessage(activeExpandedMessageId);
  }, [activeExpandedMessageId, collapseMessage]);

  // Synchronously restore exact scroll anchoring right after expand/collapse DOM commit, before browser paint.
  useLayoutEffect(() => {
    const anchor = pendingAnchorRef.current;
    pendingAnchorRef.current = null;
    const viewport = resolveViewport();

    if (anchor && viewport) {
      const rowEl = findCollapsibleMessageElement(viewport, anchor.messageId);
      if (rowEl) {
        const afterRowRect = rowEl.getBoundingClientRect();
        const { visibleTop } = getReadingBounds(
          viewport,
          headerRef?.current,
          bottomDockRef?.current,
        );

        if (anchor.type === "collapse") {
          const nextScrollTop = computeScrollTopAfterCollapse({
            scrollTop: viewport.scrollTop,
            scrollHeight: viewport.scrollHeight,
            clientHeight: viewport.clientHeight,
            beforeRowTop: anchor.beforeRowTop,
            afterRowTop: afterRowRect.top,
            visibleReadingTop: visibleTop + 10,
          });
          viewport.scrollTop = nextScrollTop;
        } else {
          const delta = afterRowRect.top - anchor.beforeRowTop;
          if (Math.abs(delta) > 0.5) {
            const maxScrollTop = Math.max(
              0,
              viewport.scrollHeight - viewport.clientHeight,
            );
            viewport.scrollTop = Math.max(
              0,
              Math.min(maxScrollTop, viewport.scrollTop + delta),
            );
          }
        }
        onScrollAnchoredRef.current?.(viewport);
      }
    }

    recomputeActiveExpandedMessage();
  }, [bottomDockRef, expandedMap, headerRef, recomputeActiveExpandedMessage, resolveViewport]);

  // Track active visible expanded message during user scrolling and viewport resizing.
  useEffect(() => {
    if (expandedMap.size === 0) return;
    const viewport = resolveViewport();
    if (!viewport) return;

    let rafId: number | null = null;
    const scheduleCheck = () => {
      if (rafId !== null) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = null;
        recomputeActiveExpandedMessage();
      });
    };

    viewport.addEventListener("scroll", scheduleCheck, { passive: true });
    window.addEventListener("resize", scheduleCheck, { passive: true });
    return () => {
      viewport.removeEventListener("scroll", scheduleCheck);
      window.removeEventListener("resize", scheduleCheck);
      if (rafId !== null) {
        window.cancelAnimationFrame(rafId);
      }
    };
  }, [expandedMap.size, recomputeActiveExpandedMessage, resolveViewport]);

  const isExpanded = useCallback(
    (messageId: string) => expandedMap.has(messageId),
    [expandedMap],
  );

  return {
    isExpanded,
    activeExpandedMessageId,
    skipAutoFollowRef,
    registerCollapsible,
    expandMessage,
    collapseMessage,
    collapseActiveMessage,
    recomputeActiveExpandedMessage,
  };
}

export function BotFloatingCollapseButton({
  visible,
  onClick,
  className,
}: {
  visible: boolean;
  onClick: () => void;
  className?: string;
}) {
  const prefersReducedMotion = useReducedMotion();

  return (
    <AnimatePresence>
      {visible ? (
        <motion.div
          key="bot-floating-collapse"
          initial={
            prefersReducedMotion
              ? { opacity: 0 }
              : { opacity: 0, y: 8, scale: 0.92 }
          }
          animate={
            prefersReducedMotion
              ? { opacity: 1 }
              : { opacity: 1, y: 0, scale: 1 }
          }
          exit={
            prefersReducedMotion
              ? { opacity: 0 }
              : { opacity: 0, y: 6, scale: 0.92 }
          }
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          className={cn("pointer-events-auto", className)}
        >
          <button
            type="button"
            onClick={onClick}
            className="press inline-flex items-center gap-1.5 rounded-full border border-border/70 bg-popover/95 px-3.5 py-1.5 text-xs font-medium text-muted-foreground shadow-surface-4 backdrop-blur-md transition-colors hover:bg-accent hover:text-foreground"
          >
            <ChevronsDownUp className="size-3.5 shrink-0" />
            <span>折叠消息</span>
          </button>
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
