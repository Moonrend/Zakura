"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { fetchAgents } from "@/lib/agents";
import {
  createCloudflareNamedTunnel,
  fetchActiveExposures,
  fetchProviders,
  patchProvider,
  stopAllExposures,
  stopExposure,
  testProvider,
  type PortExposureDto,
  type TunnelProviderSettingDto,
} from "@/lib/network";
import {
  NetworkPage, buttonClass, inputClass, networkMessage, providerNames, useNetworkAdmin, useNetworkData,
} from "../network-ui";

function providerSummary({ provider, config, hasConfig, isDefault, meta, lastError, lastTestOk }: TunnelProviderSettingDto) {
  const summary = [];
  if (isDefault) summary.push("默认");
  if (!meta.publicExposure) summary.push("仅限私网");
  if (provider === "cloudflare-named") {
    if (config.tunnelName) summary.push(String(config.tunnelName));
    if (!config.tunnelTokenConfigured && !(config.accountId && (config.apiTokenConfigured || config.tokenConfigured))) {
      summary.push("待配置凭据");
    }
  } else if (provider === "frp" && config.server) {
    summary.push(networkMessage(config.server));
  } else if (meta.requiresConfig && !hasConfig) {
    summary.push("待配置凭据");
  }
  if (!lastError && lastTestOk) summary.push("上次测试通过");
  return summary.join(" · ");
}

function ProviderRow({ provider, refresh, canManage }: {
  provider: TunnelProviderSettingDto;
  refresh: () => Promise<void>;
  canManage: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const [token, setToken] = useState("");
  const [server, setServer] = useState("");
  const [apiToken, setApiToken] = useState("");
  const [accountId, setAccountId] = useState("");
  const [tunnelName, setTunnelName] = useState("");
  const { provider: id, config, meta, enabled, isDefault } = provider;
  const cloudflare = id === "cloudflare-named";
  const canConfigure = cloudflare || id === "ngrok" || id === "frp";
  const hasApiToken = Boolean(config.apiTokenConfigured || config.tokenConfigured);
  const summary = providerSummary(provider);

  function changeDialog(next: boolean) {
    if (busy) return;
    if (next) {
      setAccountId(String(config.accountId ?? ""));
      setServer(String(config.server ?? ""));
    } else {
      setToken("");
      setApiToken("");
      setTunnelName("");
    }
    setOpen(next);
  }

  async function run(action: () => Promise<void>) {
    if (busy || !canManage) return;
    setBusy(true);
    try {
      await action();
    } catch (err) {
      toast.error(networkMessage(err, [token, apiToken]));
    } finally {
      setBusy(false);
    }
  }

  async function update(patch: { enabled?: boolean; isDefault?: boolean }) {
    await patchProvider(id, patch);
    await refresh();
  }

  async function test() {
    const result = await testProvider(id);
    const message = networkMessage(result.message);
    if (result.ok) toast.success(result.publicUrl ? `${message} · ${networkMessage(result.publicUrl)}` : message);
    else toast.error(message);
    await refresh();
  }

  const apiChanged = Boolean(apiToken.trim() || accountId.trim() !== String(config.accountId ?? ""));
  const canCreate = Boolean(accountId.trim() && (apiToken.trim() || hasApiToken));
  const creating = cloudflare && Boolean(tunnelName.trim());
  const canSave = id === "frp" ? Boolean(server.trim())
    : creating ? canCreate && !token.trim()
    : Boolean(token.trim() || (cloudflare && apiChanged && canCreate));

  async function save() {
    if (!canSave) return;
    const next: Record<string, unknown> = {};
    if (cloudflare) {
      if (accountId.trim()) next.accountId = accountId.trim();
      if (apiToken.trim()) next.apiToken = apiToken.trim();
      if (token.trim()) next.tunnelToken = token.trim();
    } else if (id === "frp") {
      next.server = server.trim();
      if (token.trim()) next.token = token.trim();
    } else {
      next.authtoken = token.trim();
    }
    await patchProvider(id, { config: next, enabled: true });
    try {
      if (creating) {
        const result = await createCloudflareNamedTunnel(tunnelName.trim());
        toast.success(`已创建隧道 ${result.tunnelName}`);
      } else {
        toast.success("凭据已保存");
      }
      changeDialog(false);
    } finally {
      // Credentials are already saved even if Cloudflare rejects the tunnel name.
      await refresh();
    }
  }

  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 py-4 md:grid-cols-[minmax(0,1fr)_auto_auto]">
      <div className="space-y-1">
        <h3 className="text-base font-medium">{meta.name}</h3>
        {summary && <p className="text-muted-foreground">{summary}</p>}
        {provider.lastError && <p role="alert">测试失败，{networkMessage(provider.lastError)}</p>}
      </div>
      {!canManage ? (
        <span className="text-muted-foreground md:col-start-3">{enabled ? "已启用" : "未启用"}</span>
      ) : (
        <>
          <Switch
            className="col-start-2 row-start-1 md:col-start-3"
            aria-label={`启用 ${meta.name}`}
            checked={enabled}
            disabled={busy}
            onCheckedChange={(value) => void run(() => update({ enabled: value }))}
          />
          <div className="col-span-2 flex flex-wrap gap-1 md:col-span-1 md:col-start-2 md:row-start-1">
            {canConfigure && (
              <Button className={buttonClass} variant="outline" aria-label={`配置凭据 ${meta.name}`} disabled={busy} onClick={() => changeDialog(true)}>
                配置凭据
              </Button>
            )}
            <Button className={buttonClass} variant="ghost" aria-label={`测试连接 ${meta.name}`} disabled={busy || !enabled} onClick={() => void run(test)}>
              测试连接
            </Button>
            {!isDefault && (
              <Button className={buttonClass} variant="ghost" aria-label={`设为默认 ${meta.name}`} disabled={busy} onClick={() => void run(() => update({ isDefault: true }))}>
                设为默认
              </Button>
            )}
          </div>
          {canConfigure && (
            <Dialog open={open} onOpenChange={changeDialog}>
              <DialogContent className="grid-cols-1 overflow-y-auto rounded-[6px] shadow-none sm:max-w-md" showCloseButton={false}>
                <DialogHeader>
                  <DialogTitle className="text-xl font-normal leading-tight [overflow-wrap:anywhere]">{meta.name} 凭据</DialogTitle>
                </DialogHeader>
                {cloudflare && (
                  <>
                    <div className="space-y-2">
                      <label htmlFor="cf-tunnel-token">已有隧道的 Tunnel Token</label>
                      <Input
                        id="cf-tunnel-token"
                        className={inputClass}
                        type="password"
                        autoComplete="off"
                        disabled={busy || creating}
                        placeholder={config.tunnelTokenConfigured ? "留空保留原凭据" : undefined}
                        value={token}
                        onChange={(e) => setToken(e.target.value)}
                      />
                    </div>
                    <div className="space-y-4 border-t pt-4">
                      <div className="space-y-2">
                        <label htmlFor="cf-account-id">Account ID</label>
                        <Input id="cf-account-id" className={inputClass} autoComplete="off" disabled={busy} value={accountId} onChange={(e) => setAccountId(e.target.value)} />
                      </div>
                      <div className="space-y-2">
                        <label htmlFor="cf-api-token">API Token（需 Tunnel Edit 权限）</label>
                        <Input
                          id="cf-api-token"
                          className={inputClass}
                          type="password"
                          autoComplete="off"
                          disabled={busy}
                          placeholder={hasApiToken ? "留空保留原凭据" : undefined}
                          value={apiToken}
                          onChange={(e) => setApiToken(e.target.value)}
                        />
                      </div>
                      <div className="space-y-2">
                        <label htmlFor="cf-tunnel-name">新隧道名称</label>
                        <Input
                          id="cf-tunnel-name"
                          className={inputClass}
                          placeholder="留空仅保存凭据"
                          disabled={busy || Boolean(token.trim())}
                          value={tunnelName}
                          onChange={(e) => setTunnelName(e.target.value)}
                        />
                      </div>
                    </div>
                  </>
                )}
                {id === "frp" && (
                  <div className="space-y-2">
                    <label htmlFor="frp-server">服务器地址</label>
                    <Input id="frp-server" className={inputClass} placeholder="host:7000" disabled={busy} value={server} onChange={(e) => setServer(e.target.value)} />
                  </div>
                )}
                {!cloudflare && (
                  <div className="space-y-2">
                    <label htmlFor={`${id}-token`}>{id === "frp" ? "Token" : "Authtoken"}</label>
                    <Input
                      id={`${id}-token`}
                      type="password"
                      autoComplete="off"
                      className={inputClass}
                      disabled={busy}
                      placeholder={id === "frp" ? config.tokenConfigured ? "留空保留原凭据" : undefined : provider.hasConfig ? "输入新凭据可替换原凭据" : undefined}
                      value={token}
                      onChange={(e) => setToken(e.target.value)}
                    />
                  </div>
                )}
                <DialogFooter>
                  <Button className={buttonClass} variant="outline" disabled={busy} onClick={() => changeDialog(false)}>取消</Button>
                  <Button className={buttonClass} disabled={busy || !canSave} onClick={() => void run(save)}>
                    {creating ? "保存并创建隧道" : enabled ? "保存" : "保存并启用"}
                  </Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          )}
        </>
      )}
    </li>
  );
}

async function loadTunnels() {
  return (await fetchActiveExposures()).exposures;
}

function TunnelAddress({ row }: { row: PortExposureDto }) {
  const url = row.publicUrl;
  if (!url) return row.relayHost ? <p>{networkMessage(row.relayHost)}{row.relayPort && `:${row.relayPort}`}</p> : null;
  const address = networkMessage(url);
  if (!/^https?:\/\//i.test(url)) return <p>{address}</p>;
  // Keep signed links usable without writing their credentials into the DOM.
  if (url !== address) {
    return (
      <button
        type="button"
        className="block max-w-full text-left underline underline-offset-4"
        onClick={() => window.open(url, "_blank", "noopener,noreferrer")}
      >
        {address}
      </button>
    );
  }
  return <a href={address} target="_blank" rel="noreferrer" className="block underline underline-offset-4">{address}</a>;
}

function ActiveTunnels({ providers, canManage }: { providers: TunnelProviderSettingDto[]; canManage: boolean }) {
  const { confirm } = useConfirmDialog();
  const { data: rows, feedback, load, loading } = useNetworkData(loadTunnels);
  const [busy, setBusy] = useState(false);
  const [names, setNames] = useState(new Map<string, string>());

  // Some servers only include agentId. Keep the stop action available during name lookup.
  useEffect(() => {
    if (!rows?.some((row) => !row.agentName && row.agentId)) return;
    let active = true;
    void fetchAgents().then((agents) => {
      if (active) setNames(new Map(agents.map((agent) => [agent.id, agent.name])));
    }).catch(() => {});
    return () => { active = false; };
  }, [rows]);

  async function stop(row?: PortExposureDto) {
    if (!row && !await confirm({
      title: "关闭全部隧道？",
      description: "团队所有正在转发的端口将停止对外提供访问。",
      confirmLabel: "全部关闭",
    })) return;
    setBusy(true);
    try {
      if (row) {
        await stopExposure(row.id);
        toast.success(`已关闭端口 ${row.port} 的隧道`);
      } else {
        const { stopped } = await stopAllExposures();
        toast.success(`已关闭 ${stopped} 条隧道`);
      }
      await load();
    } catch (err) {
      toast.error(networkMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section aria-labelledby="active-tunnels">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
        <h2 id="active-tunnels" className="text-xl font-normal">活跃隧道</h2>
        <div className="flex flex-wrap gap-2">
          {!feedback && (
            <Button variant="outline" className={buttonClass} disabled={busy || loading} onClick={() => void load()}>刷新</Button>
          )}
          {canManage && rows && rows.length > 0 && (
            <Button variant="ghost" className={buttonClass} disabled={busy || loading} onClick={() => void stop()}>全部关闭</Button>
          )}
        </div>
      </div>
      {feedback}
      {rows?.length === 0 && <p className="py-4 text-muted-foreground">暂无活跃隧道</p>}
      {rows && rows.length > 0 && (
        <ul className="divide-y">
          {rows.map((row) => {
            const port = `${row.protocol?.toUpperCase() || "端口"} ${row.port}`;
            const name = [row.agentName || names.get(row.agentId), row.name, port].filter(Boolean).join(" · ");
            const provider = providers.find((p) => p.provider === row.provider)?.meta.name || providerNames.get(row.provider) || row.provider;
            return (
              <li key={row.id} className="flex items-start justify-between gap-3 py-4">
                <div className="min-w-0 space-y-1">
                  <h3 className="text-base font-medium">{name}</h3>
                  <TunnelAddress row={row} />
                  <p className="text-muted-foreground">
                    {provider}
                    {row.status !== "active" && (row.status === "error" || row.status === "failed" ? " · 连接失败" : " · 连接中")}
                    {row.expiresAt && ` · ${new Date(row.expiresAt).toLocaleString()} 到期`}
                  </p>
                  {row.lastError && <p role="alert">{networkMessage(row.lastError)}</p>}
                </div>
                <Button variant="ghost" className={buttonClass} aria-label={`关闭隧道 ${name}`} disabled={busy || loading} onClick={() => void stop(row)}>关闭</Button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

export default function NetworkExposureProvidersPage() {
  const canManage = useNetworkAdmin();
  const { data, feedback, load } = useNetworkData(fetchProviders);
  return (
    <NetworkPage title="公网暴露">
      <ActiveTunnels providers={data?.providers ?? []} canManage={canManage} />
      <section aria-labelledby="exposure-providers">
        <h2 id="exposure-providers" className="border-b pb-3 text-xl font-normal">转发通道</h2>
        {feedback}
        {data?.providers.length === 0 && <p className="py-4 text-muted-foreground">暂无可用通道</p>}
        {data && (
          <ul className="divide-y">
            {data.providers.map((provider) => (
              <ProviderRow key={provider.provider} provider={provider} refresh={load} canManage={canManage} />
            ))}
          </ul>
        )}
      </section>
    </NetworkPage>
  );
}
