"use client";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Loader2, RefreshCw, Square } from "lucide-react";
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
  SettingsHeader,
  SettingsSection,
  TableActions,
} from "@/components/settings-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { PageLoading } from "@/components/ui/progress-linear";

function hasCredentialDialog(providerId: TunnelProviderSettingDto["provider"]): boolean {
  return (
    providerId === "cloudflare-named" ||
    providerId === "ngrok" ||
    providerId === "frp"
  );
}

function summarizeProviderStatus(provider: TunnelProviderSettingDto): string {
  const parts: string[] = [];
  if (provider.isDefault) parts.push("默认通道");

  if (provider.provider === "cloudflare-named") {
    const tunnelLabel = String(
      provider.config.tunnelName || provider.config.tunnelId || "",
    );
    if (tunnelLabel) {
      parts.push(`隧道 ${tunnelLabel}`);
    }
    if (provider.config.tunnelTokenConfigured) {
      parts.push("Tunnel Token 已配置");
    } else if (provider.config.apiTokenConfigured) {
      parts.push("API 凭据已配置");
    } else if (!tunnelLabel) {
      parts.push("未配置凭据");
    }
  } else if (provider.provider === "ngrok") {
    parts.push(provider.hasConfig ? "Authtoken 已配置" : "未配置凭据");
  } else if (provider.provider === "frp") {
    const srv = String(provider.config.server ?? "");
    if (srv) {
      parts.push(`服务端 ${srv}`);
    } else {
      parts.push(provider.hasConfig ? "已配置凭据" : "未配置凭据");
    }
  } else {
    parts.push(
      provider.meta.requiresConfig
        ? provider.hasConfig
          ? "已配置"
          : "未配置"
        : "免凭据",
    );
  }

  if (!provider.lastError && provider.lastTestOk) {
    parts.push("最近测试通过");
  }

  return parts.join(" · ");
}

function ProviderCard({
  provider,
  onChange,
}: {
  provider: TunnelProviderSettingDto;
  onChange: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [token, setToken] = useState("");
  const [server, setServer] = useState(String(provider.config.server ?? ""));
  const [frpToken, setFrpToken] = useState("");
  const [cfApiToken, setCfApiToken] = useState("");
  const [cfAccountId, setCfAccountId] = useState(String(provider.config.accountId ?? ""));
  const [tunnelName, setTunnelName] = useState("");

  useEffect(() => {
    setServer(String(provider.config.server ?? ""));
    setCfAccountId(String(provider.config.accountId ?? ""));
  }, [provider.config.server, provider.config.accountId]);

  async function toggleEnabled(enabled: boolean) {
    setBusy(true);
    try {
      await patchProvider(provider.provider, { enabled });
      toast.success(enabled ? "已启用" : "已禁用");
      await onChange();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function setDefault() {
    setBusy(true);
    try {
      await patchProvider(provider.provider, { isDefault: true });
      toast.success("已设为默认");
      await onChange();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function saveConfig(
    config: Record<string, unknown>,
    closeAfter = true,
  ) {
    setBusy(true);
    try {
      await patchProvider(provider.provider, { config, enabled: true });
      toast.success("已保存");
      setToken("");
      setFrpToken("");
      setCfApiToken("");
      await onChange();
      if (closeAfter) setDialogOpen(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function createNamedTunnel() {
    setBusy(true);
    try {
      if (cfApiToken.trim() || cfAccountId.trim()) {
        await patchProvider(provider.provider, {
          config: {
            accountId: cfAccountId.trim() || undefined,
            ...(cfApiToken.trim() ? { apiToken: cfApiToken.trim() } : {}),
          },
          enabled: true,
        });
        setCfApiToken("");
      }
      const res = await createCloudflareNamedTunnel(tunnelName.trim() || undefined);
      toast.success(`已创建隧道 ${res.tunnelName}`);
      setTunnelName("");
      await onChange();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function runTest() {
    setBusy(true);
    try {
      const res = await testProvider(provider.provider);
      if (res.ok) {
        toast.success(res.publicUrl ? `${res.message} · ${res.publicUrl}` : res.message);
      } else {
        toast.error(res.message);
      }
      await onChange();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const canConfigure = hasCredentialDialog(provider.provider);
  const statusSummary = summarizeProviderStatus(provider);

  const canSubmitPrimary =
    provider.provider === "ngrok"
      ? Boolean(token.trim())
      : provider.provider === "frp"
        ? Boolean(server.trim())
        : provider.provider === "cloudflare-named"
          ? Boolean(
              token.trim() ||
                cfApiToken.trim() ||
                cfAccountId.trim() !== String(provider.config.accountId ?? ""),
            )
          : false;

  function handlePrimarySave() {
    if (provider.provider === "ngrok") {
      void saveConfig({ authtoken: token.trim() });
    } else if (provider.provider === "frp") {
      void saveConfig({
        server: server.trim(),
        ...(frpToken.trim() ? { token: frpToken.trim() } : {}),
      });
    } else if (provider.provider === "cloudflare-named") {
      const nextConfig: Record<string, unknown> = {};
      if (
        cfAccountId.trim() !== String(provider.config.accountId ?? "") ||
        cfApiToken.trim()
      ) {
        nextConfig.accountId = cfAccountId.trim() || undefined;
        if (cfApiToken.trim()) nextConfig.apiToken = cfApiToken.trim();
      }
      if (token.trim()) {
        nextConfig.tunnelToken = token.trim();
      }
      void saveConfig(nextConfig);
    }
  }

  return (
    <SettingsSection>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-medium">{provider.meta.name}</span>
            <span className="text-xs text-muted-foreground">
              {provider.enabled ? "已启用" : "未启用"}
            </span>
          </div>
          <p className="text-xs text-muted-foreground">{provider.meta.description}</p>
          <p className="text-xs text-muted-foreground">{statusSummary}</p>
          {provider.lastError ? (
            <p className="text-xs text-destructive">{provider.lastError}</p>
          ) : null}
        </div>
        <div className="flex items-center gap-2">
          <Switch
            checked={provider.enabled}
            disabled={busy}
            aria-label={`启用 ${provider.meta.name}`}
            onCheckedChange={(v) => void toggleEnabled(Boolean(v))}
          />
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {canConfigure ? (
          <Button
            size="sm"
            variant="outline"
            disabled={busy}
            onClick={() => setDialogOpen(true)}
          >
            配置凭据
          </Button>
        ) : null}
        {!provider.isDefault ? (
          <Button
            size="sm"
            variant="outline"
            disabled={busy}
            onClick={() => void setDefault()}
          >
            设为默认
          </Button>
        ) : null}
        <Button
          size="sm"
          variant="outline"
          disabled={busy}
          onClick={() => void runTest()}
        >
          {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
          测试连接
        </Button>
      </div>

      {canConfigure ? (
        <Dialog
          open={dialogOpen}
          onOpenChange={(open) => {
            if (!busy) setDialogOpen(open);
          }}
        >
          <DialogContent
            className={
              provider.provider === "cloudflare-named"
                ? "sm:max-w-lg"
                : "sm:max-w-md"
            }
          >
            <DialogHeader>
              <DialogTitle>配置凭据 — {provider.meta.name}</DialogTitle>
              <DialogDescription className="sr-only">
                配置 {provider.meta.name} 的连接凭据
              </DialogDescription>
            </DialogHeader>

            {provider.provider === "cloudflare-named" ? (
              <div className="space-y-4">
                <div className="space-y-3">
                  <p className="text-xs text-muted-foreground">
                    使用 Cloudflare API Token（需 Tunnel Edit 权限）自动创建，或直接粘贴已有 Tunnel Token。
                  </p>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="cf-account-id">Account ID</Label>
                      <Input
                        id="cf-account-id"
                        className="font-mono text-xs"
                        placeholder="账号 ID"
                        value={cfAccountId}
                        onChange={(e) => setCfAccountId(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="cf-api-token">API Token</Label>
                      <Input
                        id="cf-api-token"
                        className="font-mono text-xs"
                        type="password"
                        placeholder={
                          provider.config.apiTokenConfigured ? "已配置（留空不改）" : ""
                        }
                        value={cfApiToken}
                        onChange={(e) => setCfApiToken(e.target.value)}
                      />
                    </div>
                  </div>
                  <div className="flex flex-wrap items-end gap-2">
                    <div className="min-w-0 flex-1 space-y-1.5">
                      <Label htmlFor="cf-tunnel-name">新建隧道名称（可选）</Label>
                      <Input
                        id="cf-tunnel-name"
                        className="font-mono text-xs"
                        placeholder="zakura-named"
                        value={tunnelName}
                        onChange={(e) => setTunnelName(e.target.value)}
                      />
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy || (!cfApiToken.trim() && !cfAccountId.trim())}
                      onClick={() =>
                        void saveConfig(
                          {
                            accountId: cfAccountId.trim() || undefined,
                            ...(cfApiToken.trim() ? { apiToken: cfApiToken.trim() } : {}),
                          },
                          false,
                        )
                      }
                    >
                      保存 API 凭证
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void createNamedTunnel()}
                    >
                      创建 Named Tunnel
                    </Button>
                  </div>
                  {Boolean(provider.config.tunnelId || provider.config.tunnelName) ? (
                    <p className="rounded-xl bg-surface-2 px-3 py-2 text-xs text-muted-foreground">
                      当前隧道：{String(provider.config.tunnelName ?? "")}{" "}
                      <span className="font-mono">
                        {String(provider.config.tunnelId ?? "")}
                      </span>
                      {provider.config.tunnelTokenConfigured ? " · Token 已保存" : ""}
                    </p>
                  ) : null}
                </div>

                <div className="space-y-1.5 border-t border-border/60 pt-3.5">
                  <Label htmlFor="cf-tunnel-token">Tunnel Token（手动粘贴）</Label>
                  <Input
                    id="cf-tunnel-token"
                    type="password"
                    className="font-mono text-xs"
                    placeholder={
                      provider.config.tunnelTokenConfigured ? "已配置（留空不改）" : "eyJ..."
                    }
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                  />
                </div>
              </div>
            ) : null}

            {provider.provider === "ngrok" ? (
              <div className="space-y-1.5">
                <Label htmlFor="ngrok-authtoken">Authtoken</Label>
                <Input
                  id="ngrok-authtoken"
                  type="password"
                  className="font-mono text-xs"
                  placeholder={provider.hasConfig ? "已配置（输入新值覆盖）" : ""}
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
              </div>
            ) : null}

            {provider.provider === "frp" ? (
              <div className="space-y-3">
                <div className="space-y-1.5">
                  <Label htmlFor="frp-server">Server</Label>
                  <Input
                    id="frp-server"
                    className="font-mono text-xs"
                    placeholder="host:7000"
                    value={server}
                    onChange={(e) => setServer(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="frp-token">Token</Label>
                  <Input
                    id="frp-token"
                    type="password"
                    className="font-mono text-xs"
                    placeholder={provider.hasConfig ? "已配置（留空不改）" : ""}
                    value={frpToken}
                    onChange={(e) => setFrpToken(e.target.value)}
                  />
                </div>
              </div>
            ) : null}

            <DialogFooter>
              <Button
                variant="outline"
                disabled={busy}
                onClick={() => setDialogOpen(false)}
              >
                取消
              </Button>
              <Button
                disabled={busy || !canSubmitPrimary}
                onClick={handlePrimarySave}
              >
                {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
                保存
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </SettingsSection>
  );
}

function ActiveExposuresSection() {
  const { confirm } = useConfirmDialog();
  const [rows, setRows] = useState<PortExposureDto[]>([]);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await fetchActiveExposures();
      setRows(res.exposures);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function onStop(id: string) {
    setBusy(true);
    try {
      await stopExposure(id);
      toast.success("已关闭");
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onStopAll() {
    if (
      !(await confirm({
        title: "关闭全部活跃暴露？",
        confirmLabel: "全部关闭",
      }))
    ) {
      return;
    }
    setBusy(true);
    try {
      const res = await stopAllExposures();
      toast.success(`已关闭 ${res.stopped} 个`);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <SettingsSection
      title="活跃隧道"
      description="当前正在对外暴露的工作区端口隧道"
      action={
        <div className="flex items-center gap-1.5">
          <Button size="sm" variant="outline" onClick={() => void load()}>
            <RefreshCw className="size-3.5" />
            刷新
          </Button>
          {rows.length > 0 ? (
            <Button
              size="sm"
              variant="destructive"
              disabled={busy}
              onClick={() => void onStopAll()}
            >
              全部关闭
            </Button>
          ) : null}
        </div>
      }
    >
      {!rows.length ? (
        <p className="text-sm text-muted-foreground">当前没有活跃隧道</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Agent</TableHead>
              <TableHead>端口</TableHead>
              <TableHead>Provider</TableHead>
              <TableHead>URL</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>过期</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((r) => (
              <TableRow key={r.id}>
                <TableCell>
                  <div className="font-medium">{r.agentName ?? r.agentId}</div>
                  {r.name ? (
                    <div className="text-xs text-muted-foreground">{r.name}</div>
                  ) : null}
                </TableCell>
                <TableCell className="font-mono text-xs">{r.port}</TableCell>
                <TableCell className="text-xs">{r.provider}</TableCell>
                <TableCell className="max-w-[220px] truncate font-mono text-xs">
                  {r.publicUrl ? (
                    <a
                      href={r.publicUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="underline-offset-2 hover:underline"
                    >
                      {r.publicUrl}
                    </a>
                  ) : (
                    "—"
                  )}
                </TableCell>
                <TableCell>
                  <Badge variant={r.status === "active" ? "default" : "secondary"}>
                    {r.status}
                  </Badge>
                </TableCell>
                <TableCell className="text-xs text-muted-foreground">
                  {r.expiresAt ? new Date(r.expiresAt).toLocaleString() : "—"}
                </TableCell>
                <TableCell>
                  <TableActions>
                    <Button
                      size="icon"
                      variant="ghost"
                      className="size-7"
                      disabled={busy}
                      title="关闭"
                      onClick={() => void onStop(r.id)}
                    >
                      <Square className="size-3.5" />
                    </Button>
                  </TableActions>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </SettingsSection>
  );
}

export default function NetworkExposureProvidersPage() {
  const [providers, setProviders] = useState<TunnelProviderSettingDto[]>([]);
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    try {
      const res = await fetchProviders();
      setProviders(res.providers);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="settings-page">
        <SettingsHeader title="公网暴露" description="配置工作区端口暴露通道与管理活跃隧道" />
        <PageLoading />
      </div>
    );
  }

  return (
    <div className="settings-page">
      <SettingsHeader title="公网暴露" description="配置工作区端口暴露通道与管理活跃隧道" />
      <div className="space-y-3">
        {providers.map((p) => (
          <ProviderCard key={p.id} provider={p} onChange={load} />
        ))}
      </div>
      <ActiveExposuresSection />
    </div>
  );
}
