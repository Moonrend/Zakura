"use client";

import { useCallback, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { toast } from "sonner";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { safeConnectionText } from "@/lib/connection-text";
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
  type ConnectKeyAccess,
} from "@/lib/space-connect";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  EmptyState,
  ListGroup,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { SpaceGatewaySettings } from "@/components/space-gateway-settings";
import { Button } from "@/components/ui/button";
import { CodeBlock } from "@/components/ui/code-block";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";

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

const MCP_FORMATS: Array<{ value: McpFormat; label: string }> = [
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

export function SpaceAccessPanel({ space }: { space: SpaceItem }) {
  const { confirm } = useConfirmDialog();
  const [meta, setMeta] = useState<ConnectMeta | null>(null);
  const [keys, setKeys] = useState<AccessKey[]>([]);
  const [exposeFs, setExposeFs] = useState(true);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [retry, setRetry] = useState(0);
  const [format, setFormat] = useState<McpFormat>("mcpServers");
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [access, setAccess] = useState<ConnectKeyAccess>("both");
  const [expiry, setExpiry] = useState("never");
  const [created, setCreated] = useState<SpaceKey | null>(null);
  const [busy, setBusy] = useState(false);
  const [createError, setCreateError] = useState("");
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
          setError(safeConnectionText(err));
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

  const snippets = buildConnectSnippets({ mcpUrl, gatewayBaseUrl, spaceSlug: space.slug });

  function openCreate() {
    setCreated(null);
    setName("");
    setAccess("both");
    setExpiry("never");
    setCreateError("");
    setOpen(true);
  }

  async function createKey(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    setCreateError("");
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
    } catch (err) {
      setCreateError(safeConnectionText(err));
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
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setRevoking(null);
    }
  }

  if (loading) return <PageLoading rows={4} />;
  if (error) {
    return (
      <SettingsLoadError
        label="接入信息"
        error={`接入信息加载失败：${error}`}
        onRetry={() => setRetry((value) => value + 1)}
      />
    );
  }

  const createAction = (
    <Button size="compact" variant="secondary" leadingIcon={Plus} onClick={openCreate}>
      创建密钥
    </Button>
  );

  return (
    <>
      <SettingsSection
        id="access"
        title="访问密钥"
        description="MCP 客户端和 AI SDK 用密钥访问当前空间。"
        action={keys.length > 0 ? createAction : null}
        plain={keys.length === 0}
      >
        {keys.length === 0 ? (
          <ListGroup>
            <EmptyState title="暂无密钥" description="创建一个密钥，填进客户端的 Bearer Token。" action={createAction} />
          </ListGroup>
        ) : (
          keys.map((key) => (
            <SettingsRow
              key={key.id}
              label={key.name}
              description={`${connectKeyAccessLabel(key.scopes)}，${key.expiresAt ? `${new Date(key.expiresAt).toLocaleDateString()} 到期` : "永不过期"}${key.lastUsedAt ? `，最近使用于 ${new Date(key.lastUsedAt).toLocaleString()}` : ""}`}
            >
              <Button
                variant="ghost"
                size="compact"
                aria-label={`撤销 ${key.name}`}
                loading={revoking === key.id}
                disabled={revoking !== null && revoking !== key.id}
                onClick={() => void revokeKey(key)}
              >
                撤销
              </Button>
            </SettingsRow>
          ))
        )}
      </SettingsSection>

      <SettingsSection
        id="mcp"
        title="MCP 接入"
        description="选择 Streamable HTTP，使用访问密钥作为 Bearer Token。"
        action={<SettingsSaveIndicator status={exposeSaveStatus} error={exposeSaveError} />}
      >
        <SettingsRow label="MCP URL" stacked>
          <InputCopy value={mcpUrl} disabled={!mcpUrl} className="w-full font-mono" />
        </SettingsRow>
        <SettingsRow label="允许外部客户端访问工作区文件" description="关闭后，外部客户端只能使用工具，不能读写工作区。">
          <Switch
            label="允许外部客户端访问工作区文件"
            className={switchLabelHidden}
            checked={exposeFs}
            onToggle={() => {
              const next = !exposeFs;
              setExposeFs(next);
              saveExposeFsNow({ exposeWorkspaceFs: next });
            }}
          />
        </SettingsRow>
        <AdvancedFields>
          <Field>
            <FieldLabel htmlFor="connect-mcp-format">客户端配置</FieldLabel>
            <Select value={format} onValueChange={(value) => setFormat(value as McpFormat)}>
              <SelectTrigger id="connect-mcp-format" aria-label="配置格式" className="w-48" />
              <SelectContent>
                {MCP_FORMATS.map((item, index) => (
                  <SelectItem key={item.value} index={index} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <CodeBlock code={snippets[format]} language={format === "request" ? "bash" : "json"} wrap maxHeight={256} />
          {meta?.authorizationServer ? (
            <div className="flex flex-col gap-3">
              <InputCopy label="OAuth Authorization" value={meta.authorizationServer.authorization_endpoint} className="font-mono" />
              <InputCopy label="OAuth Token" value={meta.authorizationServer.token_endpoint} className="font-mono" />
              <InputCopy label="Protected Resource" value={`${publicBaseUrl}/.well-known/oauth-protected-resource/mcp`} className="font-mono" />
            </div>
          ) : null}
        </AdvancedFields>
      </SettingsSection>

      <SettingsSection
        id="gateway"
        title="AI Gateway 接入"
        description="支持 OpenAI Chat Completions、Responses 和 Anthropic Messages。"
      >
        <SettingsRow label="Base URL" stacked>
          <InputCopy value={gatewayBaseUrl} disabled={!gatewayBaseUrl} className="w-full font-mono" />
        </SettingsRow>
        <AdvancedFields>
          <CodeBlock code={snippets.gateway} title="OpenAI / 兼容 SDK 环境变量" wrap />
        </AdvancedFields>
      </SettingsSection>

      <SpaceGatewaySettings spaceId={space.id} />

      <Dialog
        open={open}
        onOpenChange={(value) => {
          if (busy) return;
          if (!value) setCreated(null);
          setOpen(value);
        }}
      >
        <DialogContent className="wrap-anywhere">
          <DialogHeader>
            <DialogTitle>{created ? "密钥已创建" : "创建密钥"}</DialogTitle>
            <DialogDescription>
              {created
                ? "请立即复制密钥，关闭后无法再次获取。"
                : "仅访问当前空间，可选择接入权限。"}
            </DialogDescription>
          </DialogHeader>
          {created ? (
            <>
              <InputCopy value={created.rawKey} variant="button" className="font-mono" />
              <DialogFooter>
                <Button onClick={() => { setOpen(false); setCreated(null); }}>完成</Button>
              </DialogFooter>
            </>
          ) : (
            <form
              className="flex flex-col gap-4"
              onSubmit={(event) => void createKey(event)}
            >
              <Field>
                <FieldLabel htmlFor="connect-key-name">名称</FieldLabel>
                <Input
                  id="connect-key-name"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  placeholder="例如：桌面客户端"
                  autoFocus
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="connect-key-access">权限</FieldLabel>
                <Select value={access} onValueChange={(value) => setAccess(value as ConnectKeyAccess)}>
                  <SelectTrigger id="connect-key-access" className="w-full" />
                  <SelectContent>
                    {CONNECT_KEY_ACCESS.map((item, index) => (
                      <SelectItem key={item.value} index={index} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="connect-key-expiry">有效期</FieldLabel>
                <Select value={expiry} onValueChange={(value) => setExpiry(value)}>
                  <SelectTrigger id="connect-key-expiry" className="w-full" />
                  <SelectContent>
                    {EXPIRIES.map((item, index) => (
                      <SelectItem key={item.value} index={index} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              {createError ? <p role="alert" className="text-caption text-destructive">{createError}</p> : null}
              <DialogFooter className="mt-2">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setOpen(false)}
                >
                  取消
                </Button>
                <Button type="submit" loading={busy}>
                  创建密钥
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
