"use client";

import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { motion, useReducedMotion } from "motion/react";
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";

type Rect = { top: number; left: number; width: number; height: number };

/**
 * One selection background per list. It sits under the row marked
 * `data-selected-row` and glides to the next one when the selection changes;
 * layout changes (rows added, the list reflowing, another list swapped in)
 * move it without animation. The container must be `relative`.
 */
export function SelectionGlide({
  container,
  selectedKey,
  className,
  children,
}: {
  container: HTMLElement | null;
  /** Identity of the selected row; a change of it is what glides. */
  selectedKey: string | null;
  className?: string;
  /** Drawn inside the background (a selection bar). */
  children?: ReactNode;
}) {
  const reduced = useReducedMotion();
  const [state, setState] = useState<{ rect: Rect | null; glide: boolean }>({ rect: null, glide: false });
  const lastKey = useRef(selectedKey);

  useLayoutEffect(() => {
    if (!container) return;
    const measure = (glide: boolean) => {
      const row = container.querySelector<HTMLElement>("[data-selected-row]");
      if (!row) {
        setState((prev) => (prev.rect ? { rect: null, glide: false } : prev));
        return;
      }
      const box = container.getBoundingClientRect();
      const r = row.getBoundingClientRect();
      const rect = { top: r.top - box.top, left: r.left - box.left, width: r.width, height: r.height };
      setState((prev) =>
        prev.rect &&
        prev.rect.top === rect.top &&
        prev.rect.left === rect.left &&
        prev.rect.width === rect.width &&
        prev.rect.height === rect.height
          ? prev
          : { rect, glide: glide && Boolean(prev.rect) },
      );
    };
    const changed = lastKey.current !== selectedKey;
    lastKey.current = selectedKey;
    measure(changed);
    const resize = new ResizeObserver(() => measure(false));
    resize.observe(container);
    const mutations = new MutationObserver(() => measure(false));
    mutations.observe(container, { childList: true, subtree: true, attributes: true, attributeFilter: ["data-selected-row"] });
    return () => {
      resize.disconnect();
      mutations.disconnect();
    };
  }, [container, selectedKey]);

  if (!state.rect) return null;
  return (
    <motion.div
      aria-hidden
      className={cn("pointer-events-none absolute", className)}
      initial={false}
      animate={state.rect}
      transition={state.glide && !reduced ? spring.moderate : { duration: 0 }}
    >
      {children}
    </motion.div>
  );
}
