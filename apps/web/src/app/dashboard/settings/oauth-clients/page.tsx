"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { EmptyState, PageHeader, PageShell, SettingsLoadError, SettingsSection, tableGroupClass } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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

const tableBox =
  tableGroupClass;

function ClientId({ value }: { value: string }) {
  return <code className="font-mono text-caption break-all select-all">{value}</code>;
}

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

  const outbound = [
    { title: "上游动态注册", description: "连接上游 MCP 服务时自动注册的客户端。", clients: dcr },
    { title: "自备客户端", description: "你为上游 MCP 服务填写的客户端。", clients: byo },
  ].filter(({ clients }) => clients.length);

  return (
    <PageShell>
      <PageHeader
        title="OAuth 客户端"
        description="接入 Zakura 的应用，以及 Zakura 连接上游 MCP 服务时用的客户端。"
      />
      {loading ? (
        <PageLoading />
      ) : error ? (
        <SettingsLoadError label="OAuth 客户端" error={error} onRetry={() => void load()} />
      ) : !inboundSorted.length && !outbound.length ? (
        <div className="rounded-xl border border-border bg-card">
          <EmptyState
            title="还没有 OAuth 客户端"
            description="应用通过 OAuth 接入 Zakura，或者你连接需要 OAuth 的 MCP 服务后，客户端会出现在这里。"
          />
        </div>
      ) : (
        <>
          {inboundSorted.length ? (
            <SettingsSection plain title="接入客户端" description="通过 OAuth 访问 Zakura 的应用。">
              <div className={tableBox}>
                <Table size="compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>名称</TableHead>
                      <TableHead className="w-28">注册方式</TableHead>
                      <TableHead className="w-24">范围</TableHead>
                      <TableHead>Client ID</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {inboundSorted.map((client, index) => (
                      <TableRow key={client.id} index={index}>
                        <TableCell className="font-medium text-foreground">{client.clientName || "未命名"}</TableCell>
                        <TableCell>{INBOUND_LABEL[client.registrationType]}</TableCell>
                        <TableCell>{client.tenantBound ? "本团队" : "共享"}</TableCell>
                        <TableCell><ClientId value={client.clientId} /></TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </SettingsSection>
          ) : null}
          {outbound.map(({ title, description, clients }) => (
            <SettingsSection key={title} plain title={title} description={description}>
              <div className={tableBox}>
                <Table size="compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>名称</TableHead>
                      <TableHead>MCP 地址</TableHead>
                      <TableHead>Client ID</TableHead>
                      {clients[0]?.source === "byo" ? <TableHead className="w-24">Secret</TableHead> : null}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {clients.map((client, index) => (
                      <TableRow key={client.id} index={index}>
                        <TableCell className="font-medium text-foreground">{client.clientName || client.host}</TableCell>
                        <TableCell className="break-all">{client.mcpUrl}</TableCell>
                        <TableCell><ClientId value={client.clientId} /></TableCell>
                        {clients[0]?.source === "byo" ? (
                          <TableCell>{client.hasSecret ? "已保存" : "无"}</TableCell>
                        ) : null}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </SettingsSection>
          ))}
        </>
      )}
    </PageShell>
  );
}
