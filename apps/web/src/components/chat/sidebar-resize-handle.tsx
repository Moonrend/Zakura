"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { cn } from "@/lib/utils";

const STORAGE_KEY = "zakura.chat.sidebarWidth";
export const SIDEBAR_DEFAULT_WIDTH = 264;
const MIN_WIDTH = 220;
const MAX_WIDTH = 440;
const KEY_STEP = 16;

function clampWidth(value: number) {
  return Math.round(Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, value)));
}

/** 桌面端侧栏宽度：拖拽调整并记在 localStorage。 */
export function useSidebarWidth() {
  const [width, setWidth] = useState(SIDEBAR_DEFAULT_WIDTH);
  const [resizing, setResizing] = useState(false);

  useEffect(() => {
    try {
      const saved = Number(localStorage.getItem(STORAGE_KEY));
      if (Number.isFinite(saved) && saved > 0) setWidth(clampWidth(saved));
    } catch { /* storage unavailable */ }
  }, []);

  const commit = useCallback((next: number) => {
    const value = clampWidth(next);
    setWidth(value);
    try { localStorage.setItem(STORAGE_KEY, String(value)); } catch { /* storage unavailable */ }
    return value;
  }, []);

  return { width, setWidth: (next: number) => setWidth(clampWidth(next)), commit, resizing, setResizing };
}

export function SidebarResizeHandle({
  width,
  onWidthChange,
  onCommit,
  resizing,
  onResizingChange,
}: {
  width: number;
  onWidthChange: (width: number) => void;
  onCommit: (width: number) => void;
  resizing: boolean;
  onResizingChange: (resizing: boolean) => void;
}) {
  const drag = useRef<{ startX: number; startWidth: number; last: number } | null>(null);

  useEffect(() => {
    if (!resizing) return;
    const { body } = document;
    const prevCursor = body.style.cursor;
    const prevSelect = body.style.userSelect;
    body.style.cursor = "col-resize";
    body.style.userSelect = "none";
    return () => {
      body.style.cursor = prevCursor;
      body.style.userSelect = prevSelect;
    };
  }, [resizing]);

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="调整侧边栏宽度"
      aria-valuemin={MIN_WIDTH}
      aria-valuemax={MAX_WIDTH}
      aria-valuenow={width}
      tabIndex={0}
      title="拖动调整宽度，双击恢复默认"
      data-resizing={resizing || undefined}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = { startX: e.clientX, startWidth: width, last: width };
        onResizingChange(true);
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d) return;
        d.last = clampWidth(d.startWidth + e.clientX - d.startX);
        onWidthChange(d.last);
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        if (!d) return;
        drag.current = null;
        e.currentTarget.releasePointerCapture(e.pointerId);
        onCommit(d.last);
        onResizingChange(false);
      }}
      onPointerCancel={() => {
        const d = drag.current;
        drag.current = null;
        if (d) onCommit(d.last);
        onResizingChange(false);
      }}
      onDoubleClick={() => onCommit(SIDEBAR_DEFAULT_WIDTH)}
      onKeyDown={(e) => {
        if (e.key === "ArrowLeft") {
          e.preventDefault();
          onCommit(width - KEY_STEP);
        } else if (e.key === "ArrowRight") {
          e.preventDefault();
          onCommit(width + KEY_STEP);
        } else if (e.key === "Home") {
          e.preventDefault();
          onCommit(MIN_WIDTH);
        } else if (e.key === "End") {
          e.preventDefault();
          onCommit(MAX_WIDTH);
        }
      }}
      className="group/resize absolute inset-y-0 -right-1.5 z-20 hidden w-3 cursor-col-resize touch-none outline-none md:block"
    >
      <span
        aria-hidden
        className={cn(
          "absolute inset-y-3 left-1/2 w-px -translate-x-1/2 rounded-full bg-transparent transition-colors duration-150 ease-fluid",
          "group-hover/resize:bg-foreground/20 group-focus-visible/resize:bg-ring group-data-[resizing]/resize:bg-foreground/35",
        )}
      />
    </div>
  );
}
