"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { SettingsHeader, SettingsSection } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { api } from "@/lib/api";

type InboundClient = {
  id: string;
  clientId: string;
  clientName: string;
  registrationType: "manual" | "dynamic" | "cimd";
  tenantBound: boolean;
  createdAt: string;
};

type OutboundClient = {
  id: string;
  mcpUrl: string;
  host: string;
  clientId: string;
  clientName: string;
  source: "dcr" | "byo";
  hasSecret: boolean;
  createdAt: string;
  updatedAt: string;
};

const INBOUND_LABEL: Record<InboundClient["registrationType"], string> = {
  dynamic: "DCR",
  cimd: "CIMD",
  manual: "手动",
};

/** 用户 OAuth 客户端：接入 CIMD/DCR + 上游 DCR + 用户自配 BYO */
export default function OauthClientsPage() {
  const [inbound, setInbound] = useState<InboundClient[]>([]);
  const [dcr, setDcr] = useState<OutboundClient[]>([]);
  const [byo, setByo] = useState<OutboundClient[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api<{
        inbound: InboundClient[];
        dcr: OutboundClient[];
        byo: OutboundClient[];
      }>("/api/oauth/clients");
      setInbound(res.inbound ?? []);
      setDcr(res.dcr ?? []);
      setByo(res.byo ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const inboundSorted = useMemo(() => {
    const rank = (t: InboundClient["registrationType"]) =>
      t === "cimd" ? 0 : t === "dynamic" ? 1 : 2;
    return [...inbound].sort(
      (a, b) =>
        rank(a.registrationType) - rank(b.registrationType) ||
        (a.clientName || "").localeCompare(b.clientName || ""),
    );
  }, [inbound]);

  const groups = [
    { title: "接入客户端", clients: inboundSorted },
    { title: "上游动态注册", clients: dcr },
    { title: "自备客户端", clients: byo },
  ].filter(({ clients }) => clients.length);

  return (
    <div className="settings-page">
      <SettingsHeader title="OAuth 客户端" />
      {loading ? <PageLoading /> : error ? (
        <div role="alert" className="space-y-3 text-sm">
          <p>{error}</p>
          <Button variant="outline" onClick={() => void load()}>重试</Button>
        </div>
      ) : !groups.length ? (
        <p className="text-sm text-muted-foreground">暂无 OAuth 客户端</p>
      ) : groups.map(({ title, clients }) => (
        <SettingsSection key={title} title={title}>
          <ul className="space-y-1">
            {clients.map((client) => (
              <li key={client.id} className="grid items-center gap-2 py-3 text-sm first:pt-0 last:pb-0 sm:grid-cols-2 sm:gap-6">
                <div className="min-w-0">
                  {"registrationType" in client ? (
                    <>
                      <p>{client.clientName || "未命名"}</p>
                      <p className="text-[13px] text-muted-foreground">{INBOUND_LABEL[client.registrationType]}{!client.tenantBound && " · 共享"}</p>
                    </>
                  ) : (
                    <>
                      <p>{client.clientName || client.host}</p>
                      <p className="text-[13px] text-muted-foreground">{client.mcpUrl}</p>
                      {client.source === "byo" && <p className="text-[13px]">{client.hasSecret ? "已保存 Secret" : "无 Secret"}</p>}
                    </>
                  )}
                </div>
                <div className="text-[13px] text-muted-foreground">Client ID <code className="select-all text-foreground">{client.clientId}</code></div>
              </li>
            ))}
          </ul>
        </SettingsSection>
      ))}
    </div>
  );
}
