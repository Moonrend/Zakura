"use client";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Check, Copy, KeyRound, RefreshCw } from "lucide-react";
import {
  connectMeshOauth,
  disconnectMesh,
  ensureMeshAclTags,
  fetchMesh,
  generateMeshAuthKey,
  saveMeshAuthKey,
  startMeshOauth,
  syncMesh,
  updateMeshOauthTags,
  type MeshPayload,
} from "@/lib/network";
import { TailscaleOauthConnectForm } from "@/components/tailscale-mesh-panel";
import {
  SettingsHeader,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

export default function NetworkMeshPage() {
  const [data, setData] = useState<MeshPayload | null>(null);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [tags, setTags] = useState("");
  const [authKey, setAuthKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const [generatedKey, setGeneratedKey] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setData(await fetchMesh());
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (data?.oauth?.tags?.length && !tags.trim()) {
      setTags(data.oauth.tags.join(", "));
    }
  }, [data?.oauth?.tags, tags]);

  async function onOpenCreateClient() {
    try {
      const res = await startMeshOauth();
      window.open(res.createClientUrl, "_blank", "noopener,noreferrer");
      toast.message("已打开 Tailscale OAuth 控制台", {
        description: res.note,
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  function parseTags(): string[] {
    return tags
      .split(/[,\s]+/)
      .map((t) => t.trim())
      .filter(Boolean);
  }

  async function onConnectOauth() {
    const tagList = parseTags();
    if (!tagList.length) {
      toast.error("请填写与 OAuth Client 一致的 Tags");
      return;
    }
    setBusy(true);
    try {
      setData(
        await connectMeshOauth({
          clientId,
          clientSecret,
          tags: tagList,
        }),
      );
      setClientSecret("");
      toast.success("Tailscale OAuth 已连接");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onSync() {
    setBusy(true);
    try {
      setData(await syncMesh());
      toast.success("已同步设备列表");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onUpdateTags() {
    const tagList = parseTags();
    if (!tagList.length) {
      toast.error("请填写至少一个 Tags");
      return;
    }
    setBusy(true);
    try {
      setData(await updateMeshOauthTags(tagList));
      toast.success("Tags 已更新");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onEnsureAclTags() {
    const tagList = parseTags();
    if (!tagList.length) {
      toast.error("请先填写 Tags（例如 tag:zakura-runner）");
      return;
    }
    setBusy(true);
    try {
      const res = await ensureMeshAclTags(tagList);
      setData(res);
      const added = res.aclEnsure?.added ?? [];
      const present = res.aclEnsure?.alreadyPresent ?? [];
      if (added.length) {
        toast.success(`已写入 ACL：${added.join(", ")}`, {
          description:
            "请到 Tailscale 编辑 OAuth Client，勾选同一 tag 后，再生成 Auth Key。",
        });
      } else {
        toast.message(`ACL 已存在：${present.join(", ") || "—"}`, {
          description: "若仍无法生成 Key，请确认 OAuth Client 已勾选这些 tag。",
        });
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onGenerateKey() {
    const tagList = parseTags();
    setBusy(true);
    try {
      const res = await generateMeshAuthKey(
        tagList.length ? { tags: tagList } : undefined,
      );
      setData(res);
      if (res.generatedKey) {
        setGeneratedKey(res.generatedKey);
        toast.success("已生成并保存 Runner Auth Key");
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onSaveKey() {
    setBusy(true);
    try {
      setData(await saveMeshAuthKey(authKey));
      setAuthKey("");
      toast.success("Auth Key 已保存");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function onDisconnect() {
    setBusy(true);
    try {
      setData(await disconnectMesh());
      setGeneratedKey(null);
      toast.success("已断开组网凭证");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function copyText(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error("复制失败");
    }
  }

  if (!data) {
    return (
      <div className="settings-page">
        <SettingsHeader title="Runner 组网" />
        <PageLoading />
      </div>
    );
  }

  const platformMode = data.meshProvider === "headscale-platform";
  const oauthConnected = data.oauth?.status === "connected";
  const tailnet = data.tailnetDevices ?? [];

  if (platformMode) {
    return (
      <div className="settings-page">
        <SettingsHeader
          title="Runner 组网"
          description={
            data.headscaleUser
              ? `平台组网已启用，Runner 自动加入 · ${data.headscaleUser}`
              : "平台组网已启用，Runner 自动加入"
          }
          actions={
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void onSync()}
            >
              <RefreshCw className="size-3.5" />
              同步
            </Button>
          }
        />

        {data.platform?.lastError ? (
          <pre className="max-h-32 overflow-auto whitespace-pre-wrap rounded-lg border border-border bg-surface-2 px-3 py-2 text-xs text-destructive">
            {data.platform.lastError}
          </pre>
        ) : null}

        <SettingsSection title="当前团队设备">
          {tailnet.length === 0 && data.devices.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              暂无设备。创建 Runner 并执行安装脚本后将显示在此处。
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>地址</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>标签 / 用户</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tailnet.map((d) => (
                  <TableRow key={d.id}>
                    <TableCell className="font-medium">
                      {d.hostname || d.name}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {d.addresses?.join(", ") || "—"}
                    </TableCell>
                    <TableCell className="text-xs">
                      {d.online ? "在线" : "离线"}
                    </TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">
                      {d.tags?.length ? d.tags.join(", ") : d.user || "—"}
                    </TableCell>
                  </TableRow>
                ))}
                {data.devices.map((d) => (
                  <TableRow key={`rn-${d.id}`}>
                    <TableCell className="font-medium">{d.name}</TableCell>
                    <TableCell className="font-mono text-xs">
                      {d.tailscale?.ip || d.endpoint || "—"}
                    </TableCell>
                    <TableCell className="text-xs">
                      {d.status === "online" ? "在线" : d.status}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      Runner · {d.slug}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </SettingsSection>
      </div>
    );
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="Runner 组网"
        description="通过 Tailscale 组建 Runner 私网连接"
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setSheetOpen(true)}
            >
              配置连接凭据
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void onSync()}
            >
              <RefreshCw className="size-3.5" />
              同步设备列表
            </Button>
          </>
        }
      />

      {data.hostJoinsTailscale === false ? (
        <p className="rounded-xl bg-surface-2 px-3.5 py-2.5 text-xs text-muted-foreground">
          控制面不入网，安装包使用外部 URL。
        </p>
      ) : null}

      <SettingsSection
        title="组网状态"
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() => setSheetOpen(true)}
          >
            配置连接凭据
          </Button>
        }
      >
        <div className="divide-y divide-border/60">
          <SettingsRow label="Tailscale OAuth">
            <span className="text-xs text-muted-foreground">
              {oauthConnected ? "已连接" : "未连接"}
              {data.oauth?.displayName ? ` · ${data.oauth.displayName}` : ""}
            </span>
          </SettingsRow>
          <SettingsRow label="设备标签（Tags）">
            <span className="font-mono text-xs text-muted-foreground">
              {data.oauth?.tags?.length ? data.oauth.tags.join(", ") : "—"}
            </span>
          </SettingsRow>
          <SettingsRow label="Runner 预授权密钥">
            <span className="text-xs text-muted-foreground">
              {data.hasAuthKey ? "已配置" : "未配置"}
            </span>
          </SettingsRow>
        </div>

        {data.oauth?.lastError ? (
          <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded-lg border border-border bg-surface-2 px-3 py-2 text-xs text-destructive">
            {data.oauth.lastError}
          </pre>
        ) : null}

        {oauthConnected ? (
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <Button size="sm" disabled={busy} onClick={() => void onGenerateKey()}>
              <KeyRound className="size-3.5" />
              生成 Runner Auth Key
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void onDisconnect()}
            >
              断开连接
            </Button>
          </div>
        ) : null}

        {generatedKey ? (
          <div className="space-y-1.5 pt-1">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>新生成的 Auth Key</span>
              <Button
                size="sm"
                variant="ghost"
                className="h-6 px-2"
                onClick={() => void copyText(generatedKey)}
              >
                {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
                {copied ? "已复制" : "复制"}
              </Button>
            </div>
            <pre className="overflow-auto rounded-xl bg-surface-2 p-3 font-mono text-xs break-all">
              {generatedKey}
            </pre>
          </div>
        ) : null}
      </SettingsSection>

      <SettingsSection title="组网设备">
        {tailnet.length === 0 && data.devices.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            暂无组网设备。配置连接凭据并接入 Runner 后将显示在此处。
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>地址</TableHead>
                <TableHead>状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tailnet.map((d) => (
                <TableRow key={d.id}>
                  <TableCell className="font-medium">{d.hostname || d.name}</TableCell>
                  <TableCell className="font-mono text-xs">
                    {d.addresses?.join(", ") || "—"}
                  </TableCell>
                  <TableCell className="text-xs">
                    {d.online ? "在线" : "离线"}
                  </TableCell>
                </TableRow>
              ))}
              {tailnet.length === 0 &&
                data.devices.map((d) => (
                  <TableRow key={`rn-${d.id}`}>
                    <TableCell className="font-medium">{d.name}</TableCell>
                    <TableCell className="font-mono text-xs">
                      {d.tailscale?.ip || d.endpoint || "—"}
                    </TableCell>
                    <TableCell className="text-xs">
                      {d.status === "online" ? "在线" : d.status}
                    </TableCell>
                  </TableRow>
                ))}
            </TableBody>
          </Table>
        )}
      </SettingsSection>

      <Sheet
        open={sheetOpen}
        onOpenChange={(open) => {
          if (!busy) setSheetOpen(open);
        }}
      >
        <SheetContent className="w-full overflow-y-auto p-5 sm:max-w-lg">
          <SheetHeader className="p-0 pr-8">
            <SheetTitle>配置连接凭据</SheetTitle>
            <SheetDescription className="sr-only">
              配置 Tailscale OAuth 客户端与 Runner 预授权密钥
            </SheetDescription>
          </SheetHeader>

          <div className="space-y-5">
            <div className="space-y-3">
              <div className="space-y-0.5">
                <h3 className="text-sm font-medium">Tailscale OAuth（自有账号）</h3>
                <p className="text-xs text-muted-foreground">
                  {oauthConnected
                    ? `当前已连接${data.oauth?.displayName ? `（${data.oauth.displayName}）` : ""}，可重新提交以更新凭据。`
                    : "填写 OAuth Client ID、Secret 与一致的 Tags。"}
                </p>
              </div>
              <TailscaleOauthConnectForm
                compact
                clientId={clientId}
                clientSecret={clientSecret}
                tags={tags}
                busy={busy}
                onClientIdChange={setClientId}
                onClientSecretChange={setClientSecret}
                onTagsChange={setTags}
                onOpenCreateClient={() => void onOpenCreateClient()}
                onConnect={() => void onConnectOauth()}
              />

              {oauthConnected ? (
                <div className="space-y-2.5 border-t border-border/60 pt-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="mesh-oauth-tags">管理已连接 Tags</Label>
                    <Input
                      id="mesh-oauth-tags"
                      className="font-mono text-xs"
                      placeholder="tag:zakura-runner"
                      value={tags}
                      onChange={(e) => setTags(e.target.value)}
                    />
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void onUpdateTags()}
                    >
                      更新 Tags
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void onEnsureAclTags()}
                    >
                      写入 ACL Tags
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void onGenerateKey()}
                    >
                      <KeyRound className="size-3.5" />
                      生成 Auth Key
                    </Button>
                  </div>
                </div>
              ) : null}
            </div>

            <div className="space-y-2.5 border-t border-border/60 pt-4">
              <div className="space-y-0.5">
                <h3 className="text-sm font-medium">预授权密钥（高级 / 手动）</h3>
                <p className="text-xs text-muted-foreground">
                  不使用 OAuth 时，可直接粘贴在 Tailscale 后台生成的 Auth Key。
                </p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="mesh-manual-authkey">Auth Key</Label>
                <Input
                  id="mesh-manual-authkey"
                  type="password"
                  className="font-mono text-xs"
                  placeholder={data.hasAuthKey ? "已配置（输入新值覆盖）" : "tskey-auth-..."}
                  value={authKey}
                  onChange={(e) => setAuthKey(e.target.value)}
                />
              </div>
              <Button
                size="sm"
                disabled={busy || !authKey.trim()}
                onClick={() => void onSaveKey()}
              >
                保存并应用
              </Button>
            </div>
          </div>

          <SheetFooter className="p-0 pt-2 sm:flex-row sm:justify-end">
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => setSheetOpen(false)}
            >
              取消
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
    </div>
  );
}
