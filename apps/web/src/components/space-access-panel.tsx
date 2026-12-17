"use client";

import { useCallback, useEffect, useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { Check, ChevronRight, Copy, Loader2, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import {
  fetchSpaceProviders,
  saveSpaceProviders,
  type SpaceItem,
  type SpaceKey,
} from "@/lib/spaces";
import {
  buildConnectSnippets,
  CONNECT_KEY_ACCESS,
  connectKeyAccessLabel,
  connectKeyScopes,
  keySupportsProtocol,
  type ConnectKeyAccess,
} from "@/lib/space-connect";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { SpaceGatewaySettings } from "@/components/space-gateway-settings";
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
import { Disclosure } from "@/components/ui/disclosure";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { cn } from "@/lib/utils";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

type AccessKey = Omit<SpaceKey, "rawKey">;
type ConnectMeta = {
  publicBaseUrl: string;
  authorizationServer?: {
    authorization_endpoint: string;
    token_endpoint: string;
  };
  spaces?: Array<{ id: string; mcpUrl: string }>;
};
type McpFormat = "mcpServers" | "servers" | "opencode" | "request";

const MCP_FORMATS = [
  { value: "mcpServers", label: "mcpServers" },
  { value: "servers", label: "servers" },
  { value: "opencode", label: "OpenCode" },
  { value: "request", label: "cURL" },
];
const EXPIRIES = [
  { value: "never", label: "永不过期" },
  { value: "7", label: "7 天" },
  { value: "30", label: "30 天" },
  { value: "90", label: "90 天" },
  { value: "365", label: "1 年" },
];

function CopyButton({
  value,
  label = "复制",
}: {
  value: string;
  label?: string;
}) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1600);
    return () => window.clearTimeout(timer);
  }, [copied]);

  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      className="shrink-0"
      disabled={!value}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value);
          setCopied(true);
        } catch {
          toast.error("复制失败，请手动选择内容");
        }
      }}
    >
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      {copied ? "已复制" : label}
    </Button>
  );
}

export function SpaceAccessPanel({ space }: { space: SpaceItem }) {
  const { confirm } = useConfirmDialog();
  const [meta, setMeta] = useState<ConnectMeta | null>(null);
  const [keys, setKeys] = useState<AccessKey[]>([]);
  const [exposeFs, setExposeFs] = useState(true);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [retry, setRetry] = useState(0);
  const [format, setFormat] = useState<McpFormat>("mcpServers");
  const [mcpDetailsOpen, setMcpDetailsOpen] = useState(false);
  const [gatewayEnvOpen, setGatewayEnvOpen] = useState(false);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [access, setAccess] = useState<ConnectKeyAccess>("both");
  const [expiry, setExpiry] = useState("never");
  const [created, setCreated] = useState<SpaceKey | null>(null);
  const [busy, setBusy] = useState(false);
  const [revoking, setRevoking] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    void Promise.all([
      api<ConnectMeta>("/api/connect"),
      api<AccessKey[]>("/api/api-keys"),
      fetchSpaceProviders(space.id),
    ])
      .then(([connection, rows, providers]) => {
        if (cancelled) return;
        setMeta(connection);
        setKeys(rows.filter((key) => key.spaceId === space.id));
        setExposeFs(providers.mcp.exposeWorkspaceFs !== false);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [space.id, retry]);

  const persistExposeFs = useCallback(
    async (patch: { exposeWorkspaceFs?: boolean }) => {
      if (patch.exposeWorkspaceFs === undefined) return;
      const res = await saveSpaceProviders(space.id, {
        mcp: { exposeWorkspaceFs: patch.exposeWorkspaceFs },
      });
      setExposeFs(res.mcp.exposeWorkspaceFs !== false);
    },
    [space.id],
  );

  const {
    status: exposeSaveStatus,
    error: exposeSaveError,
    saveNow: saveExposeFsNow,
  } = useAutoSave(persistExposeFs);

  const mcpUrl =
    space.mcpUrl ||
    meta?.spaces?.find((item) => item.id === space.id)?.mcpUrl ||
    "";
  const publicBaseUrl = meta?.publicBaseUrl.replace(/\/+$/, "") ?? "";
  const gatewayBaseUrl = publicBaseUrl ? `${publicBaseUrl}/v1` : "";

  const mcpSnippets = buildConnectSnippets({
    mcpUrl,
    gatewayBaseUrl,
    spaceSlug: space.slug,
    key:
      created && keySupportsProtocol(created.scopes, "mcp")
        ? created.rawKey
        : undefined,
  });
  const gatewaySnippets = buildConnectSnippets({
    mcpUrl,
    gatewayBaseUrl,
    spaceSlug: space.slug,
    key:
      created && keySupportsProtocol(created.scopes, "gateway")
        ? created.rawKey
        : undefined,
  });

  function openCreate() {
    setCreated(null);
    setName("");
    setAccess("both");
    setExpiry("never");
    setOpen(true);
  }

  async function createKey(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    try {
      const result = await api<SpaceKey>(`/api/spaces/${space.id}/keys`, {
        method: "POST",
        json: {
          name: name.trim() || "connect",
          scopes: connectKeyScopes(access),
          expiresAt:
            expiry === "never"
              ? null
              : new Date(
                  Date.now() + Number(expiry) * 86_400_000,
                ).toISOString(),
        },
      });
      const { rawKey: _rawKey, ...key } = result;
      setKeys((current) => [key, ...current]);
      setCreated(result);
      toast.success("Key 已创建");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function revokeKey(key: AccessKey) {
    if (
      !(await confirm({
        title: `撤销「${key.name}」？`,
        description: "使用该密钥的客户端将立即无法访问。",
        confirmLabel: "撤销",
        destructive: true,
      }))
    ) {
      return;
    }
    setRevoking(key.id);
    try {
      await api(`/api/api-keys/${key.id}`, { method: "DELETE" });
      setKeys((current) => current.filter((item) => item.id !== key.id));
      if (created?.id === key.id) setCreated(null);
      toast.success("Key 已撤销");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setRevoking(null);
    }
  }

  if (loading) return <PageLoading />;
  if (error) {
    return (
      <div role="alert" className="space-y-2">
        <p className="text-sm text-muted-foreground">
          接入信息加载失败：{error}
        </p>
        <Button
          size="sm"
          variant="outline"
          onClick={() => setRetry((value) => value + 1)}
        >
          重试
        </Button>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <SettingsSection
        title="MCP 接入"
        description="在远程 MCP 客户端中填写此地址（Streamable HTTP），使用下方访问密钥作为 Bearer Token。"
        action={
          <SettingsSaveIndicator
            status={exposeSaveStatus}
            error={exposeSaveError}
          />
        }
      >
        <div className="space-y-1.5">
          <Label
            htmlFor="connect-mcp-url"
            className="text-xs text-muted-foreground"
          >
            MCP URL
          </Label>
          <div className="flex min-w-0 items-center gap-2">
            <Input
              id="connect-mcp-url"
              readOnly
              value={mcpUrl}
              className="font-mono text-xs"
            />
            <CopyButton value={mcpUrl} />
          </div>
        </div>

        <div className="border-t border-border/60 pt-2.5">
          <SettingsRow
            label="暴露工作区文件"
            htmlFor="mcp-expose-fs"
            description="允许外部客户端通过 MCP Resources 访问本空间工作区文件。"
          >
            <Switch
              id="mcp-expose-fs"
              checked={exposeFs}
              onCheckedChange={(v) => {
                const next = Boolean(v);
                setExposeFs(next);
                saveExposeFsNow({ exposeWorkspaceFs: next });
              }}
            />
          </SettingsRow>
        </div>

        <div className="border-t border-border/60 pt-2">
          <button
            type="button"
            aria-expanded={mcpDetailsOpen}
            onClick={() => setMcpDetailsOpen((prev) => !prev)}
            className="flex w-full items-center justify-between gap-2 rounded-lg py-1 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
          >
            <span>客户端配置示例与 OAuth 端点</span>
            <ChevronRight
              className={cn(
                "size-3.5 shrink-0 transition-transform duration-200 ease-fluid",
                mcpDetailsOpen && "rotate-90",
              )}
            />
          </button>

          <Disclosure open={mcpDetailsOpen}>
            <div className="space-y-3 pt-2.5">
              <div className="flex items-center justify-between gap-2">
                <Select
                  value={format}
                  onValueChange={(value) =>
                    value && setFormat(value as McpFormat)
                  }
                  items={MCP_FORMATS}
                >
                  <SelectTrigger className="h-8 w-40" aria-label="配置格式">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {MCP_FORMATS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <CopyButton value={mcpSnippets[format]} label="复制配置" />
              </div>

              <pre className="max-h-64 overflow-auto rounded-xl bg-surface-2 p-3 font-mono text-xs leading-relaxed">
                <code>{mcpSnippets[format]}</code>
              </pre>

              {meta?.authorizationServer ? (
                <div className="space-y-2 pt-1">
                  <p className="text-xs font-medium text-foreground">
                    OAuth 端点
                  </p>
                  <dl className="grid gap-2 break-all rounded-xl bg-surface-2 p-3 text-xs">
                    <div>
                      <dt className="text-muted-foreground">Authorization</dt>
                      <dd className="mt-0.5 font-mono text-[11px]">
                        {meta.authorizationServer.authorization_endpoint}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">Token</dt>
                      <dd className="mt-0.5 font-mono text-[11px]">
                        {meta.authorizationServer.token_endpoint}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">
                        Protected Resource
                      </dt>
                      <dd className="mt-0.5 font-mono text-[11px]">
                        {publicBaseUrl}/.well-known/oauth-protected-resource/mcp
                      </dd>
                    </div>
                  </dl>
                </div>
              ) : null}
            </div>
          </Disclosure>
        </div>
      </SettingsSection>

      <SettingsSection
        title="AI Gateway 接入"
        description="兼容 OpenAI（Chat Completions / Responses）与 Anthropic Messages 接口，使用下方访问密钥认证。"
      >
        <div className="space-y-1.5">
          <Label
            htmlFor="connect-gateway-url"
            className="text-xs text-muted-foreground"
          >
            Base URL
          </Label>
          <div className="flex min-w-0 items-center gap-2">
            <Input
              id="connect-gateway-url"
              readOnly
              value={gatewayBaseUrl}
              className="font-mono text-xs"
            />
            <CopyButton value={gatewayBaseUrl} />
          </div>
        </div>

        <div className="border-t border-border/60 pt-2">
          <button
            type="button"
            aria-expanded={gatewayEnvOpen}
            onClick={() => setGatewayEnvOpen((prev) => !prev)}
            className="flex w-full items-center justify-between gap-2 rounded-lg py-1 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
          >
            <span>环境变量配置示例</span>
            <ChevronRight
              className={cn(
                "size-3.5 shrink-0 transition-transform duration-200 ease-fluid",
                gatewayEnvOpen && "rotate-90",
              )}
            />
          </button>

          <Disclosure open={gatewayEnvOpen}>
            <div className="space-y-2.5 pt-2.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs text-muted-foreground">
                  OpenAI / 兼容 SDK 环境变量
                </span>
                <CopyButton value={gatewaySnippets.gateway} label="复制配置" />
              </div>
              <pre className="overflow-auto rounded-xl bg-surface-2 p-3 font-mono text-xs leading-relaxed">
                <code>{gatewaySnippets.gateway}</code>
              </pre>
            </div>
          </Disclosure>
        </div>
      </SettingsSection>

      <SettingsSection
        title="访问密钥"
        description="MCP 和 AI Gateway 可共用同一密钥，权限仅限于当前空间。"
        action={
          <Button size="sm" onClick={openCreate}>
            <Plus className="size-3.5" />
            创建 Key
          </Button>
        }
      >
        {keys.length > 0 ? (
          <div className="overflow-hidden rounded-xl bg-surface-2/60 ring-1 ring-border/65">
            <div className="hidden grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_2.25rem] items-center gap-3 border-b border-border/60 px-3.5 py-2 text-xs font-medium text-muted-foreground sm:grid">
              <span>名称</span>
              <span>权限</span>
              <span>最近使用</span>
              <span>有效期</span>
              <span className="sr-only">操作</span>
            </div>
            <div className="divide-y divide-border/60">
              <AnimatePresence initial={false}>
                {keys.map((key) => (
                  <motion.div
                    key={key.id}
                    initial={{ height: 0, opacity: 0 }}
                    animate={{ height: "auto", opacity: 1 }}
                    exit={{ height: 0, opacity: 0 }}
                    transition={{ duration: 0.18, ease: FLUID_EASE }}
                    className="overflow-hidden"
                  >
                    <div
                      className="flex flex-wrap items-center justify-between gap-3 px-3.5 py-2.5 text-xs sm:grid sm:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_2.25rem]"
                      title={`创建于 ${new Date(key.createdAt).toLocaleString()}`}
                    >
                      <div className="min-w-0">
                        <p className="truncate text-sm font-medium text-foreground">
                          {key.name}
                        </p>
                        <code className="text-[11px] text-muted-foreground">
                          {key.keyPrefix}…
                        </code>
                      </div>
                      <span className="text-muted-foreground">
                        {connectKeyAccessLabel(key.scopes)}
                      </span>
                      <span className="hidden text-muted-foreground sm:inline">
                        {key.lastUsedAt
                          ? new Date(key.lastUsedAt).toLocaleString()
                          : "从未"}
                      </span>
                      <span className="hidden text-muted-foreground sm:inline">
                        {key.expiresAt
                          ? new Date(key.expiresAt).toLocaleString()
                          : "永不过期"}
                      </span>
                      <div className="flex justify-end">
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          aria-label={`撤销 ${key.name}`}
                          title="撤销 Key"
                          disabled={revoking !== null}
                          className="text-muted-foreground hover:text-destructive"
                          onClick={() => void revokeKey(key)}
                        >
                          {revoking === key.id ? (
                            <Loader2 className="size-3.5 animate-spin" />
                          ) : (
                            <Trash2 className="size-3.5" />
                          )}
                        </Button>
                      </div>
                    </div>
                  </motion.div>
                ))}
              </AnimatePresence>
            </div>
          </div>
        ) : (
          <p className="text-sm text-muted-foreground">
            暂无密钥，创建后即可在客户端使用。
          </p>
        )}
      </SettingsSection>

      <SpaceGatewaySettings spaceId={space.id} />

      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (!busy) setOpen(value);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{created ? "Key 已创建" : "创建 Key"}</DialogTitle>
            <DialogDescription>
              {created
                ? "仅显示一次，请立即复制保存。"
                : "仅访问当前空间，可选择接入权限。"}
            </DialogDescription>
          </DialogHeader>
          {created ? (
            <div className="space-y-4">
              <code className="block select-all break-all rounded-xl bg-surface-2 p-3 font-mono text-xs leading-5">
                {created.rawKey}
              </code>
              <DialogFooter>
                <CopyButton value={created.rawKey} label="复制 Key" />
                <Button onClick={() => setOpen(false)}>完成</Button>
              </DialogFooter>
            </div>
          ) : (
            <form
              className="space-y-4"
              onSubmit={(event) => void createKey(event)}
            >
              <div className="space-y-1.5">
                <Label htmlFor="connect-key-name">名称</Label>
                <Input
                  id="connect-key-name"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  placeholder="例如：桌面客户端"
                  autoFocus
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="connect-key-access">权限</Label>
                <Select
                  value={access}
                  onValueChange={(value) =>
                    value && setAccess(value as ConnectKeyAccess)
                  }
                  items={CONNECT_KEY_ACCESS}
                >
                  <SelectTrigger id="connect-key-access" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {CONNECT_KEY_ACCESS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="connect-key-expiry">有效期</Label>
                <Select
                  value={expiry}
                  onValueChange={(value) => value && setExpiry(value)}
                  items={EXPIRIES}
                >
                  <SelectTrigger id="connect-key-expiry" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {EXPIRIES.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy}
                  onClick={() => setOpen(false)}
                >
                  取消
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy ? <Loader2 className="size-4 animate-spin" /> : null}
                  创建
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
