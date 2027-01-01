"use client";

import { useCallback, useEffect, useState } from "react";
import { useMe } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { Button } from "@/components/ui/button";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { runnerNeedsReinstall } from "@/lib/runner-updates";
import { fetchGlobalImageUpdates, kindLabel, statusLabel, type ImageUpdateNode, type RuntimeNode } from "@/lib/runners";

export function RunnerError({ error, retry }: { error: string; retry: () => void }) {
  return (
    <div role="alert" className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-body">
      <span className="min-w-0 text-destructive wrap-anywhere">{error}</span>
      <Button variant="secondary" size="compact" onClick={retry}>重试</Button>
    </div>
  );
}

/** May add, update and remove devices: the 管理设备 permission. */
export function useCanManageRunners() {
  const me = useMe();
  const { can } = usePermissions();
  return me.isPlatformAdmin === true || can("devices.manage");
}

export function isSharedRunner(node: RuntimeNode) {
  return node.access === "shared" || !!node.isShared;
}

export function runnerStatus(node: RuntimeNode) {
  if (runnerNeedsReinstall(node)) return "需重装";
  if (node.status === "offline" && !node.lastSeenAt) return "待连接";
  return statusLabel(node.status);
}

export function runnerSystem({ hostInfo }: RuntimeNode) {
  const host = hostInfo as { platform?: string; os?: string; arch?: string } | null;
  const platform = host?.platform || host?.os;
  const names: Record<string, string> = { darwin: "macOS", linux: "Linux", windows: "Windows", win32: "Windows" };
  return [platform && (names[platform.toLowerCase()] ?? platform), host?.arch].filter(Boolean).join(" ");
}

/** Two facts for a list row: kind (and whether it's shared), then the system. */
export function runnerDescription(node: RuntimeNode) {
  const kind = node.kind !== "runner" ? `${isSharedRunner(node) ? "共享" : ""}${kindLabel(node.kind)}` : isSharedRunner(node) ? "共享设备" : "";
  return [kind, runnerSystem(node)].filter(Boolean).join("，");
}

export function runnerAddresses({ hostInfo, endpoint }: RuntimeNode) {
  const host = hostInfo as { primaryIp?: string; tailscale?: { ip?: string; magicDnsName?: string } } | null;
  return [host?.primaryIp, host?.tailscale?.ip && `Tailscale ${host.tailscale.ip}`, endpoint === "hub" ? null : endpoint]
    .filter((value): value is string => Boolean(value));
}

/** The dashboard's cached update status. Reading it never pulls images. */
export function useCachedImageUpdates() {
  const [checks, setChecks] = useState<Map<string, ImageUpdateNode> | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const status = await fetchGlobalImageUpdates();
      setChecks(new Map(status.nodes.map((item) => [item.nodeId, item])));
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, []);
  useEffect(() => { void load(); }, [load]);
  const replace = useCallback((check: ImageUpdateNode) => {
    setChecks((old) => new Map(old ?? []).set(check.nodeId, check));
  }, []);
  return { checks, error, replace, reload: load };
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

/** A socket disconnect may have no platform event; poll while the tab is visible. */
export function useVisiblePolling(reload: () => void, enabled = true, ms = 5000) {
  useEffect(() => {
    if (!enabled) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") reload();
    }, ms);
    return () => window.clearInterval(timer);
  }, [enabled, reload, ms]);
}
