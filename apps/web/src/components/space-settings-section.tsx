"use client";

import { useEffect } from "react";

export { SettingsSection as SpaceSettingsSection } from "@/components/settings-shell";

/**
 * Brings a deep-linked section (`?tab=disks`) to the top of the page. Sections
 * above it load on their own and change height, so it keeps the target in
 * place until the user scrolls or a few seconds pass.
 */
export function useScrollToSection(id: string | null) {
  useEffect(() => {
    if (!id) return;
    let done = false;
    const scroll = () => {
      if (!done) document.getElementById(id)?.scrollIntoView({ block: "start" });
    };
    const stop = () => {
      done = true;
    };
    scroll();
    const interval = window.setInterval(scroll, 200);
    const timer = window.setTimeout(stop, 3000);
    const events = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
    for (const name of events) window.addEventListener(name, stop, { passive: true, once: true });
    return () => {
      done = true;
      window.clearInterval(interval);
      window.clearTimeout(timer);
      for (const name of events) window.removeEventListener(name, stop);
    };
  }, [id]);
}

/** ModelRouteSelector drawn as a bordered select, for the control side of a SettingsRow. */
export const modelSelectTriggerClass =
  "h-9 w-60 max-w-full justify-between rounded-[4px] border border-border bg-transparent px-3 text-body font-normal text-foreground hover:bg-hover";

/** Placeholder rows in the shape of a ListGroup. Shown only after 300ms. */
export function ListSkeleton({ rows = 3, label = "正在加载" }: { rows?: number; label?: string }) {
  return (
    <div role="status" className="wait-reveal flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex min-h-11 flex-col justify-center gap-1.5 px-3 py-2">
          <div className="h-3.5 w-40 max-w-full rounded-[4px] bg-hover" />
          <div className="h-3 w-64 max-w-full rounded-[4px] bg-hover" />
        </div>
      ))}
    </div>
  );
}
