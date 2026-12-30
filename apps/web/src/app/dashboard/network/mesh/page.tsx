"use client";

import { useEffect, useState } from "react";
import { ExternalLink, MoreHorizontal } from "lucide-react";
import { toast } from "sonner";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { MenuItem } from "@/components/ui/menu-item";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tooltip } from "@/components/ui/tooltip";
import { isSafeExternalHttpUrl } from "@/lib/safe-url";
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
import { NetworkPage, networkMessage, useNetworkAdmin, useNetworkData } from "../network-ui";

const splitTags = (value: string) => value.split(/[,，\s]+/).filter(Boolean);

function DeviceTable({ data }: { data: MeshPayload }) {
  const platform = data.meshProvider === "headscale-platform";
  const devices = (data.tailnetDevices ?? []).map((device) => ({
    key: `device-${device.id}`,
    name: device.hostname || device.name,
    address: device.addresses?.join(", ") ?? "",
    detail: platform ? device.tags?.join(", ") ?? "" : "",
    status: device.online ? "在线" : "离线",
  }));
  if (platform || !devices.length) {
    for (const runner of data.devices) {
      devices.push({
        key: `runner-${runner.id}`,
        name: runner.name,
        address: runner.tailscale?.ip || networkMessage(runner.endpoint ?? ""),
        detail: platform ? "设备" : "",
        status: runner.status === "online" ? "在线" : runner.status === "draining" ? "正在下线" : "离线",
      });
    }
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>名称</TableHead>
          <TableHead>地址</TableHead>
          <TableHead className="w-24">状态</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {devices.length ? devices.map((device, index) => (
          <TableRow key={device.key} index={index}>
            <TableCell className="max-w-64">
              <div className="truncate font-medium text-foreground">{device.name}</div>
              {device.detail ? <div className="truncate text-caption">{device.detail}</div> : null}
            </TableCell>
            <TableCell className="tabular-nums wrap-anywhere">{device.address}</TableCell>
            <TableCell>{device.status}</TableCell>
          </TableRow>
        )) : (
          <TableEmpty columns={3} title="暂无设备" description="安装设备后，点击同步设备。" rows={2} />
        )}
      </TableBody>
    </Table>
  );
}

export default function NetworkMeshPage() {
  const { data, setData, feedback } = useNetworkData(fetchMesh, "组网状态");
  const { confirm } = useConfirmDialog();
  const canManage = useNetworkAdmin();
  const [open, setOpen] = useState(false);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [tags, setTags] = useState("");
  const [tagDraft, setTagDraft] = useState("");
  const [authKey, setAuthKey] = useState("");
  const [generatedKey, setGeneratedKey] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const savedTagText = (data?.oauth?.tags ?? []).join(", ");
  useEffect(() => { setTagDraft(savedTagText); }, [savedTagText]);

  if (!data) return <NetworkPage title="组网">{feedback}</NetworkPage>;

  const platform = data.meshProvider === "headscale-platform";
  const connected = data.oauth?.status === "connected";
  const lastError = platform ? data.platform?.lastError : data.oauth?.lastError;
  const savedTags = data.oauth?.tags ?? [];
  const tagList = splitTags(tags);
  const draftTags = splitTags(tagDraft);

  function changeDialog(next: boolean) {
    if (busy) return;
    if (next) setTags(savedTags.join(", "));
    else {
      setClientId("");
      setClientSecret("");
      setAuthKey("");
    }
    setOpen(next);
  }

  async function run(name: string, action: () => Promise<void>) {
    if (busy) return;
    setBusy(name);
    try {
      await action();
    } catch (err) {
      const message = networkMessage(err, [authKey, clientSecret, generatedKey]);
      toast.error(message.includes("complete OAuth in the network provider")
        ? "请在 Tailscale 客户端完成授权，或使用预授权密钥。" : message);
    } finally {
      setBusy(null);
    }
  }

  async function sync() {
    const result = await syncMesh();
    setData(result);
    if (!result.platform?.lastError && !result.oauth?.lastError) toast.success("设备已同步");
  }

  async function openConsole() {
    const url = data?.oauth?.createClientUrl || (await startMeshOauth()).createClientUrl;
    if (!isSafeExternalHttpUrl(url)) throw new Error("无法打开控制台，请前往 Tailscale 创建客户端。");
    window.open(url, "_blank", "noopener,noreferrer");
  }

  async function connect() {
    const result = await connectMeshOauth({ clientId, clientSecret, tags: tagList });
    setData(result);
    setGeneratedKey("");
    changeDialog(false);
  }

  async function updateTags(acl: boolean) {
    const result = acl ? await ensureMeshAclTags(draftTags) : await updateMeshOauthTags(draftTags);
    setData(Array.isArray(result.devices) ? result : await fetchMesh());
    if (acl) toast.success("已写入访问规则，请在 OAuth 客户端勾选相同标签。");
  }

  async function generateKey() {
    const { generatedKey: key, ...mesh } = await generateMeshAuthKey(savedTags.length ? { tags: savedTags } : undefined);
    setData(mesh);
    setGeneratedKey(key ?? "");
  }

  async function saveKey() {
    setData(await saveMeshAuthKey(authKey));
    setGeneratedKey("");
    changeDialog(false);
  }

  async function disconnect() {
    if (!await confirm({
      title: "断开 Tailscale 连接？",
      description: "断开后，团队需要重新授权才能使用此连接。",
      confirmLabel: "断开连接",
    })) return;
    await run("disconnect", async () => {
      const response = await disconnectMesh();
      const result = Array.isArray(response.devices) ? response : await fetchMesh();
      setData(result);
      if (result.oauth?.status === "connected") {
        toast.error("连接仍然有效，请在 Tailscale 控制台检查授权。");
        return;
      }
      setGeneratedKey("");
    });
  }

  async function copyKey() {
    try {
      await navigator.clipboard.writeText(generatedKey);
      toast.success("已复制预授权密钥");
    } catch {
      toast.error("复制失败，请允许浏览器访问剪贴板。");
    }
  }

  const errorText = lastError ? <span role="alert" className="text-destructive">{networkMessage(lastError)}</span> : null;

  return (
    <NetworkPage title="组网" description="设备通过 Tailscale 互相访问，无需公网地址。">
      <SettingsSection title="连接">
        {platform ? (
          <SettingsRow label="平台组网" description={errorText ?? "由平台托管，设备安装后自动加入。"}>
            <span className="text-body text-muted-foreground">
              {data.platform?.status === "connected" || data.connected ? "已启用" : "未连接"}
            </span>
          </SettingsRow>
        ) : (
          <>
            <SettingsRow label="Tailscale" description={errorText ?? (connected
              ? `已连接${data.oauth?.displayName ? `：${data.oauth.displayName}` : ""}`
              : "用 OAuth Client 连接你的 Tailscale 网络。")}>
              {canManage && (connected ? (
                <>
                  <Button variant="secondary" size="compact" disabled={!!busy} onClick={() => changeDialog(true)}>更新授权</Button>
                  <Button variant="ghost" size="compact" loading={busy === "disconnect"} disabled={!!busy}
                    onClick={() => void disconnect()}>断开连接</Button>
                </>
              ) : (
                <Button size="compact" disabled={!!busy} onClick={() => changeDialog(true)}>连接 Tailscale</Button>
              ))}
            </SettingsRow>
            {connected && (
              <SettingsRow label="设备标签" description="新设备加入时带上的标签，需与 OAuth Client 一致。" htmlFor="mesh-tags">
                {canManage ? (
                  <form className="flex min-w-0 items-center gap-2"
                    onSubmit={(event) => { event.preventDefault(); void run("tags", () => updateTags(false)); }}>
                    <Input id="mesh-tags" size="compact" className="w-56 max-w-full font-mono" placeholder="tag:zakura-runner"
                      value={tagDraft} disabled={!!busy} onChange={(event) => setTagDraft(event.target.value)} />
                    <Button type="submit" variant="secondary" size="compact" loading={busy === "tags"}
                      disabled={!!busy || !draftTags.length || tagDraft === savedTagText}>保存</Button>
                    <DropdownMenu size="compact">
                      <Tooltip content="更多操作">
                        <DropdownTrigger disabled={!!busy || !draftTags.length} render={
                          <Button type="button" variant="ghost" size="icon-compact" aria-label="更多标签操作"><MoreHorizontal /></Button>
                        } />
                      </Tooltip>
                      <DropdownContent align="end">
                        <MenuItem index={0} label="写入访问规则" onSelect={() => void run("acl", () => updateTags(true))} />
                      </DropdownContent>
                    </DropdownMenu>
                  </form>
                ) : (
                  <span className="text-body text-muted-foreground">{savedTagText || "未设置"}</span>
                )}
              </SettingsRow>
            )}
            <SettingsRow label="预授权密钥" description={generatedKey
              ? "新密钥只显示这一次，请现在复制。"
              : data.hasAuthKey ? "已配置，设备安装时用它加入网络。" : "未配置。"}>
              {connected && canManage && (
                <>
                  {generatedKey && <Button variant="secondary" size="compact" onClick={() => void copyKey()}>复制新密钥</Button>}
                  <Button variant="secondary" size="compact" loading={busy === "key"} disabled={!!busy}
                    onClick={() => void run("key", generateKey)}>
                    {data.hasAuthKey ? "重新生成" : "生成密钥"}
                  </Button>
                </>
              )}
            </SettingsRow>
          </>
        )}
      </SettingsSection>

      <SettingsSection title="设备" plain action={
        <Button variant="secondary" size="compact" loading={busy === "sync"} disabled={!!busy}
          onClick={() => void run("sync", sync)}>同步设备</Button>
      }>
        <DeviceTable data={data} />
      </SettingsSection>

      {!platform && canManage && (
        <Dialog open={open} onOpenChange={changeDialog}>
          <DialogContent size="lg">
            <form onSubmit={(event) => {
              event.preventDefault();
              if (clientId.trim() && clientSecret.trim() && tagList.length) void run("connect", connect);
            }}>
              <DialogHeader>
                <DialogTitle className="pr-7">{connected ? "更新 Tailscale 授权" : "连接 Tailscale"}</DialogTitle>
                <DialogDescription>在 Tailscale 后台创建 OAuth Client，然后填写下面的信息。</DialogDescription>
              </DialogHeader>
              <fieldset disabled={!!busy} className="flex min-w-0 flex-col gap-4">
                <div>
                  <Button type="button" variant="tertiary" size="compact" trailingIcon={ExternalLink}
                    onClick={() => void run("console", openConsole)}>打开 Tailscale 后台</Button>
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="mesh-client-id">Client ID</FieldLabel>
                    <Input id="mesh-client-id" autoComplete="off" autoFocus value={clientId} onChange={(e) => setClientId(e.target.value)} />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="mesh-client-secret">Client Secret</FieldLabel>
                    <Input id="mesh-client-secret" type="password" autoComplete="off" value={clientSecret}
                      onChange={(e) => setClientSecret(e.target.value)} />
                  </Field>
                </div>
                <Field>
                  <FieldLabel htmlFor="mesh-oauth-tags">设备标签</FieldLabel>
                  <Input id="mesh-oauth-tags" className="font-mono" placeholder="tag:zakura-runner" value={tags}
                    onChange={(e) => setTags(e.target.value)} />
                  <FieldDescription>与 OAuth Client 的标签一致，多个用逗号分隔。</FieldDescription>
                </Field>
                <AdvancedFields>
                  <Field>
                    <FieldLabel htmlFor="mesh-manual-authkey">改用预授权密钥</FieldLabel>
                    <div className="flex min-w-0 gap-2">
                      <Input id="mesh-manual-authkey" type="password" autoComplete="off" className="min-w-0 flex-1"
                        placeholder={data.hasAuthKey ? "输入新密钥可替换原密钥" : undefined}
                        value={authKey} onChange={(e) => setAuthKey(e.target.value)} />
                      <Button type="button" variant="secondary" loading={busy === "save-key"} disabled={!authKey.trim()}
                        onClick={() => void run("save-key", saveKey)}>保存密钥</Button>
                    </div>
                  </Field>
                </AdvancedFields>
              </fieldset>
              <DialogFooter>
                <Button type="button" variant="secondary" disabled={!!busy} onClick={() => changeDialog(false)}>取消</Button>
                <Button type="submit" loading={busy === "connect"}
                  disabled={!!busy || !clientId.trim() || !clientSecret.trim() || !tagList.length}>
                  {connected ? "更新授权" : "连接"}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
      )}
    </NetworkPage>
  );
}
