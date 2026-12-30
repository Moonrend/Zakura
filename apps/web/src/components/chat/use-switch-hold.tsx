"use client";

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

/** Waits shorter than this never show a loading state. */
export const SWITCH_REVEAL_MS = 300;
/** Once a loading state is on screen it stays at least this long, so it can't flash. */
export const SWITCH_MIN_VISIBLE_MS = 300;

/**
 * True only after `active` has lasted `delayMs`; once true, it stays true until
 * `active` ends and at least `minVisibleMs` have passed. Use it for loading
 * placeholders and "switching…" text, so a fast switch shows nothing and a slow
 * one shows a single stable state.
 */
export function useRevealAfterDelay(
  active: boolean,
  delayMs = SWITCH_REVEAL_MS,
  minVisibleMs = SWITCH_MIN_VISIBLE_MS,
): boolean {
  const [shown, setShown] = useState(false);
  const shownAt = useRef(0);
  useEffect(() => {
    if (active && !shown) {
      const timer = window.setTimeout(() => {
        shownAt.current = performance.now();
        setShown(true);
      }, delayMs);
      return () => window.clearTimeout(timer);
    }
    if (!active && shown) {
      const left = minVisibleMs - (performance.now() - shownAt.current);
      if (left <= 0) {
        setShown(false);
        return;
      }
      const timer = window.setTimeout(() => setShown(false), left);
      return () => window.clearTimeout(timer);
    }
  }, [active, shown, delayMs, minVisibleMs]);
  return shown;
}

/**
 * Returns `value` normally; while `hold` is true, returns the value from the
 * last commit made without a hold. Lets a region keep showing the previous
 * conversation until the next one is ready, then swap in a single frame.
 */
export function useHeldValue<T>(hold: boolean, value: T): T {
  const committed = useRef(value);
  useLayoutEffect(() => {
    if (!hold) committed.current = value;
  });
  return hold ? committed.current : value;
}

/** Renders `children`, or while `hold` is true the children of the last unheld commit. */
export function HeldContent({ hold, children }: { hold: boolean; children: ReactNode }) {
  return <>{useHeldValue(hold, children)}</>;
}

/**
 * Like HeldContent for a render function: while `hold` is true the last unheld
 * function is called, with the current `state`, so the held view can still
 * show a current busy flag or cover.
 */
export function HeldRender<S>({ hold, state, render }: {
  hold: boolean;
  state: S;
  render: (state: S) => ReactNode;
}) {
  return <>{useHeldValue(hold, render)(state)}</>;
}
