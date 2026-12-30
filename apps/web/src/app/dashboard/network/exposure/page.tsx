"use client";

import { useEffect, useState } from "react";
import { MoreHorizontal } from "lucide-react";
import { toast } from "sonner";
import { EmptyState, ListGroup, ListRow, SettingsRow, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldDescription, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { MenuItem } from "@/components/ui/menu-item";
import { Switch } from "@/components/ui/switch";
import { Tooltip } from "@/components/ui/tooltip";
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
import { NetworkPage, networkMessage, providerNames, useNetworkAdmin, useNetworkData } from "../network-ui";

// At most two facts: what's missing or which endpoint, then default / private-only.
function providerSummary({ provider, config, hasConfig, isDefault, meta }: TunnelProviderSettingDto) {
  const summary = [];
  if (provider === "cloudflare-named") {
    if (!config.tunnelTokenConfigured && !(config.accountId && (config.apiTokenConfigured || config.tokenConfigured))) {
      summary.push("待配置凭据");
    } else if (config.tunnelName) summary.push(String(config.tunnelName));
  } else if (provider === "frp" && config.server) {
    summary.push(networkMessage(config.server));
  } else if (meta.requiresConfig && !hasConfig) {
    summary.push("待配置凭据");
  }
  if (isDefault) summary.push("默认通道");
  else if (!meta.publicExposure) summary.push("仅限私网");
  return summary.slice(0, 2).join("，");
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
    if (result.ok) toast.success(result.publicUrl ? `${message}，${networkMessage(result.publicUrl)}` : message);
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
      }
      changeDialog(false);
    } finally {
      // Credentials are already saved even if Cloudflare rejects the tunnel name.
      await refresh();
    }
  }

  const menu: { label: string; run: () => void; disabled?: boolean }[] = [
    ...(canConfigure ? [{ label: "配置凭据", run: () => changeDialog(true) }] : []),
    { label: "测试连接", run: () => void run(test), disabled: !enabled },
    ...(!isDefault ? [{ label: "设为默认", run: () => void run(() => update({ isDefault: true })) }] : []),
  ];

  return (
    <>
      <SettingsRow label={meta.name} description={provider.lastError
        ? <span role="alert" className="text-destructive">测试失败，{networkMessage(provider.lastError)}</span>
        : summary || meta.description}>
        {!canManage ? (
          <span className="text-body text-muted-foreground">{enabled ? "已启用" : "未启用"}</span>
        ) : (
          <>
            <DropdownMenu size="compact">
              <Tooltip content="更多操作">
                <DropdownTrigger disabled={busy} render={
                  <Button variant="ghost" size="icon-compact" aria-label={`更多操作，${meta.name}`}><MoreHorizontal /></Button>
                } />
              </Tooltip>
              <DropdownContent align="end">
                {menu.map((item, index) => (
                  <MenuItem key={item.label} index={index} label={item.label} disabled={item.disabled} onSelect={item.run} />
                ))}
              </DropdownContent>
            </DropdownMenu>
            <Switch label={`启用 ${meta.name}`} className={switchLabelHidden} checked={enabled} disabled={busy}
              onToggle={() => void run(() => update({ enabled: !enabled }))} />
          </>
        )}
      </SettingsRow>
      {canManage && canConfigure && (
        <Dialog open={open} onOpenChange={changeDialog}>
          <DialogContent>
            <form onSubmit={(event) => { event.preventDefault(); if (canSave) void run(save); }}>
              <DialogHeader>
                <DialogTitle className="pr-7 wrap-anywhere">{meta.name} 凭据</DialogTitle>
                <DialogDescription>凭据只保存在服务器上，留空的字段保留原值。</DialogDescription>
              </DialogHeader>
              <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
                {cloudflare && (
                  <>
                    <Field>
                      <FieldLabel htmlFor="cf-tunnel-token">已有隧道的 Tunnel Token</FieldLabel>
                      <Input id="cf-tunnel-token" type="password" autoComplete="off" autoFocus disabled={creating}
                        placeholder={config.tunnelTokenConfigured ? "留空保留原凭据" : undefined}
                        value={token} onChange={(e) => setToken(e.target.value)} />
                    </Field>
                    <FieldSet className="gap-4">
                      <FieldLegend variant="label">或者用 API Token 创建新隧道</FieldLegend>
                      <Field>
                        <FieldLabel htmlFor="cf-account-id">Account ID</FieldLabel>
                        <Input id="cf-account-id" autoComplete="off" value={accountId} onChange={(e) => setAccountId(e.target.value)} />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="cf-api-token">API Token</FieldLabel>
                        <Input id="cf-api-token" type="password" autoComplete="off"
                          placeholder={hasApiToken ? "留空保留原凭据" : undefined}
                          value={apiToken} onChange={(e) => setApiToken(e.target.value)} />
                        <FieldDescription>需要 Tunnel Edit 权限。</FieldDescription>
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="cf-tunnel-name">新隧道名称</FieldLabel>
                        <Input id="cf-tunnel-name" placeholder="留空仅保存凭据" disabled={Boolean(token.trim())}
                          value={tunnelName} onChange={(e) => setTunnelName(e.target.value)} />
                      </Field>
                    </FieldSet>
                  </>
                )}
                {id === "frp" && (
                  <Field>
                    <FieldLabel htmlFor="frp-server">服务器地址</FieldLabel>
                    <Input id="frp-server" placeholder="host:7000" autoFocus value={server} onChange={(e) => setServer(e.target.value)} />
                  </Field>
                )}
                {!cloudflare && (
                  <Field>
                    <FieldLabel htmlFor={`${id}-token`}>{id === "frp" ? "Token" : "Authtoken"}</FieldLabel>
                    <Input id={`${id}-token`} type="password" autoComplete="off" autoFocus={id !== "frp"}
                      placeholder={id === "frp" ? config.tokenConfigured ? "留空保留原凭据" : undefined : provider.hasConfig ? "输入新凭据可替换原凭据" : undefined}
                      value={token} onChange={(e) => setToken(e.target.value)} />
                  </Field>
                )}
              </fieldset>
              <DialogFooter>
                <Button type="button" variant="secondary" disabled={busy} onClick={() => changeDialog(false)}>取消</Button>
                <Button type="submit" loading={busy} disabled={!canSave}>
                  {creating ? "保存并创建隧道" : enabled ? "保存" : "保存并启用"}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

async function loadTunnels() {
  return (await fetchActiveExposures()).exposures;
}

function TunnelAddress({ row }: { row: PortExposureDto }) {
  const url = row.publicUrl;
  if (!url) return row.relayHost ? <>{networkMessage(row.relayHost)}{row.relayPort && `:${row.relayPort}`}</> : null;
  const address = networkMessage(url);
  if (!/^https?:\/\//i.test(url)) return <>{address}</>;
  // Keep signed links usable without writing their credentials into the DOM.
  if (url !== address) {
    return (
      <button
        type="button"
        className="max-w-full truncate text-left underline underline-offset-4 hover:text-foreground"
        onClick={() => window.open(url, "_blank", "noopener,noreferrer")}
      >
        {address}
      </button>
    );
  }
  return <a href={address} target="_blank" rel="noreferrer" className="underline underline-offset-4 hover:text-foreground">{address}</a>;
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
      } else {
        await stopAllExposures();
      }
      await load();
    } catch (err) {
      toast.error(networkMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <SettingsSection id="active-tunnels" title="活跃隧道" plain action={!feedback && (
      <>
        <Button variant="secondary" size="compact" disabled={busy || loading} onClick={() => void load()}>刷新</Button>
        {canManage && rows && rows.length > 0 && (
          <Button variant="ghost" size="compact" disabled={busy || loading} onClick={() => void stop()}>全部关闭</Button>
        )}
      </>
    )}>
      {feedback ?? (rows && (
        <ListGroup aria-label="活跃隧道">
          {!rows.length ? <EmptyState title="暂无活跃隧道" description="Agent 或成员开放端口后会显示在这里。" /> : rows.map((row) => {
            const port = `${row.protocol?.toUpperCase() || "端口"} ${row.port}`;
            const agent = row.agentName || names.get(row.agentId);
            const target = row.name ? `${row.name}（${port}）` : port;
            const name = agent ? `${agent}：${target}` : target;
            const provider = providers.find((p) => p.provider === row.provider)?.meta.name || providerNames.get(row.provider) || row.provider;
            const state = row.status === "active" ? "" : row.status === "error" || row.status === "failed" ? "连接失败" : "连接中";
            return (
              <ListRow key={row.id} title={name}
                description={row.lastError
                  ? <span role="alert" className="text-destructive">{networkMessage(row.lastError)}</span>
                  : <TunnelAddress row={row} />}
                meta={<>
                  <span>{provider}</span>
                  {state ? <span>{state}</span> : row.expiresAt ? (
                    <span className="tabular-nums">{new Date(row.expiresAt).toLocaleString()} 到期</span>
                  ) : null}
                </>}
                actions={
                  <Button variant="ghost" size="compact" aria-label={`关闭隧道 ${name}`} disabled={busy || loading}
                    onClick={() => void stop(row)}>关闭</Button>
                } />
            );
          })}
        </ListGroup>
      ))}
    </SettingsSection>
  );
}

export default function NetworkExposureProvidersPage() {
  const canManage = useNetworkAdmin();
  const { data, feedback, load } = useNetworkData(fetchProviders, "转发通道");
  return (
    <NetworkPage title="公网暴露" description="把工作区里的端口通过隧道开放出去。">
      <ActiveTunnels providers={data?.providers ?? []} canManage={canManage} />
      <SettingsSection title="转发通道" id="exposure-providers" plain={!data?.providers.length}>
        {feedback ?? (data && (data.providers.length
          ? data.providers.map((provider) => (
            <ProviderRow key={provider.provider} provider={provider} refresh={load} canManage={canManage} />
          ))
          : <ListGroup><EmptyState title="暂无可用通道" /></ListGroup>))}
      </SettingsSection>
    </NetworkPage>
  );
}
