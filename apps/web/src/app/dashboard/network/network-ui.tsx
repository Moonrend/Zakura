"use client";

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { safeConnectionText as networkMessage } from "@/lib/connection-text";
import { useMe } from "@/components/me-context";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

export function useNetworkAdmin() {
  const me = useMe();
  return me.role === "owner" || me.role === "admin" || me.isPlatformAdmin === true;
}

export function NetworkPage({ title, actions, children }: {
  title: string;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="settings-page min-w-0 text-sm [overflow-wrap:anywhere]">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">{title}</h1>
        {actions}
      </header>
      {children}
    </div>
  );
}

export const buttonClass = "h-9 rounded-[6px] px-3 font-normal md:h-8";
export const inputClass = "h-9 rounded-[6px] px-3";

export const providerNames = new Map([
  ["cloudflare-named", "Cloudflare Tunnel"],
  ["cloudflare-quick", "Cloudflare Quick Tunnel"],
  ["ngrok", "ngrok"],
  ["frp", "FRP"],
  ["tailscale-serve", "Tailscale Serve"],
]);

export { networkMessage };

export function useNetworkData<T>(fetchData: () => Promise<T>) {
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
    <div role="alert" className="flex flex-wrap items-center gap-3 py-3">
      <p className="min-w-0 flex-1">{error}</p>
      <Button className={buttonClass} variant="outline" onClick={() => void load()}>重试</Button>
    </div>
  ) : loading && !data ? <PageLoading /> : null;

  return { data, setData, load, loading, feedback };
}
