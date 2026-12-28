"use client";

import { useEffect, type ReactNode } from "react";
import { useMe } from "@/components/me-context";
import { Button } from "@/components/ui/button";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { statusLabel, type RuntimeNode } from "@/lib/runners";

export const runnerDialog = "grid-cols-[minmax(0,1fr)] overflow-y-auto rounded-[6px] shadow-none [overflow-wrap:anywhere] sm:max-w-md [&_button]:rounded-[6px] [&_input]:rounded-[6px]";

export function RunnerPage({ title, actions, children }: {
  title: string;
  actions?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="mx-auto max-w-3xl space-y-6 pb-8 text-sm [overflow-wrap:anywhere] [&_button]:rounded-[6px] [&_input]:rounded-[6px]">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <h1 className="text-[28px] leading-9 font-normal tracking-tight md:text-[34px] md:leading-10">{title}</h1>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </header>
      {children}
    </div>
  );
}

export function RunnerError({ error, retry }: { error: string; retry: () => void }) {
  return (
    <div role="alert" className="flex flex-wrap items-center gap-3 text-sm [overflow-wrap:anywhere]">
      {error}
      <Button variant="outline" onClick={retry}>重试</Button>
    </div>
  );
}

export function useCanManageRunners() {
  const me = useMe();
  return me.isPlatformAdmin || me.role === "owner" || me.role === "admin";
}

export function runnerStatus(node: RuntimeNode) {
  if (node.needsReinstall || node.kind === "runner") return "需重装";
  if (node.status === "offline" && !node.lastSeenAt) return "待连接";
  return statusLabel(node.status);
}

export function runnerSystem({ hostInfo }: RuntimeNode) {
  const host = hostInfo as { platform?: string; os?: string; arch?: string } | null;
  const platform = host?.platform || host?.os;
  const names: Record<string, string> = { darwin: "macOS", linux: "Linux", windows: "Windows", win32: "Windows" };
  return [platform && (names[platform.toLowerCase()] ?? platform), host?.arch].filter(Boolean).join(" · ");
}

// Coalesce heartbeat bursts, but keep the final change (especially a first connection).
export function useRunnerEvents(reload: () => void) {
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let last = 0;
    const refresh = () => {
      if (timer) return;
      timer = setTimeout(() => {
        timer = undefined;
        last = Date.now();
        reload();
      }, Math.max(0, last + 4000 - Date.now()));
    };
    const unsubscribe = subscribePlatformEvents((event) => {
      if (event.type === "runner_node") refresh();
    }, refresh);
    const onVisible = () => { if (document.visibilityState === "visible") refresh(); };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearTimeout(timer);
      unsubscribe();
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [reload]);
}
