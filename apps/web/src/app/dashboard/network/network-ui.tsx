"use client";

import { PageHeader, PageShell, SettingsLoadError } from "@/components/settings-shell";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { safeConnectionText as networkMessage } from "@/lib/connection-text";
import { useMe } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { PageLoading } from "@/components/ui/progress-linear";

/** May change mesh, exposure and port policy: the 管理网络 permission. */
export function useNetworkAdmin() {
  const me = useMe();
  const { can } = usePermissions();
  return can("network.manage") || me.isPlatformAdmin === true;
}

export function NetworkPage({ title, description, actions, children }: {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <PageShell width="narrow">
      <PageHeader title={title} description={description} actions={actions} />
      {children}
    </PageShell>
  );
}

export const providerNames = new Map([
  ["cloudflare-named", "Cloudflare Tunnel"],
  ["cloudflare-quick", "Cloudflare Quick Tunnel"],
  ["ngrok", "ngrok"],
  ["frp", "FRP"],
  ["tailscale-serve", "Tailscale Serve"],
]);

export { networkMessage };

export function useNetworkData<T>(fetchData: () => Promise<T>, label = "数据") {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const latest = useRef(0);
  const load = useCallback(async () => {
    const request = ++latest.current;
    setLoading(true);
    setError("");
    try {
      const result = await fetchData();
      if (request === latest.current) setData(result);
    } catch (err) {
      if (request === latest.current) setError(networkMessage(err) || "加载失败");
    } finally {
      if (request === latest.current) setLoading(false);
    }
  }, [fetchData]);

  useEffect(() => {
    void load();
    return () => { latest.current++; };
  }, [load]);

  const feedback = error ? (
    <SettingsLoadError label={label} error={error} onRetry={() => void load()} />
  ) : loading && !data ? <PageLoading /> : null;

  return { data, setData, load, loading, feedback };
}
