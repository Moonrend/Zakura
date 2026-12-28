"use client";

import { useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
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
import {
  NetworkPage, buttonClass, inputClass, networkMessage, useNetworkAdmin, useNetworkData,
} from "../network-ui";

function DeviceList({ data }: { data: MeshPayload }) {
  const platform = data.meshProvider === "headscale-platform";
  const devices = (data.tailnetDevices ?? []).map((device) => ({
    key: `device-${device.id}`,
    name: device.hostname || device.name,
    address: device.addresses?.join(", "),
    detail: platform ? device.tags?.join(", ") : "",
    status: device.online ? "在线" : "离线",
  }));
  if (platform || !devices.length) {
    for (const runner of data.devices) {
      devices.push({
        key: `runner-${runner.id}`,
        name: runner.name,
        address: runner.tailscale?.ip || networkMessage(runner.endpoint ?? ""),
        detail: platform ? "Runner" : "",
        status: runner.status === "online" ? "在线" : runner.status === "draining" ? "正在下线" : "离线",
      });
    }
  }

  if (!devices.length) {
    return <p className="py-4 text-muted-foreground">暂无设备。安装 Runner 后可同步设备。</p>;
  }
  return (
    <ul className="divide-y">
      {devices.map((device) => (
        <li key={device.key} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 py-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
          <div>
            <p className="font-medium">{device.name}</p>
            {device.detail && <p className="mt-1 text-muted-foreground">{device.detail}</p>}
          </div>
          {device.address && (
            <span className="col-span-2 text-muted-foreground tabular-nums sm:col-span-1">{device.address}</span>
          )}
          <span className="col-start-2 row-start-1 sm:col-start-3">{device.status}</span>
        </li>
      ))}
    </ul>
  );
}

export default function NetworkMeshPage() {
  const { data, setData, feedback } = useNetworkData(fetchMesh);
  const { confirm } = useConfirmDialog();
  const canManage = useNetworkAdmin();
  const [open, setOpen] = useState(false);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [tags, setTags] = useState("");
  const [authKey, setAuthKey] = useState("");
  const [generatedKey, setGeneratedKey] = useState("");
  const [busy, setBusy] = useState(false);

  if (!data) return <NetworkPage title="Runner 组网">{feedback}</NetworkPage>;

  const platform = data.meshProvider === "headscale-platform";
  const connected = data.oauth?.status === "connected";
  const lastError = platform ? data.platform?.lastError : data.oauth?.lastError;
  const savedTags = data.oauth?.tags ?? [];
  const tagList = tags.split(/[,，\s]+/).filter(Boolean);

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

  async function run(action: () => Promise<void>) {
    setBusy(true);
    try {
      await action();
    } catch (err) {
      const message = networkMessage(err, [authKey, clientSecret, generatedKey]);
      toast.error(message.includes("complete OAuth in the network provider")
        ? "请在 Tailscale 客户端完成授权，或使用预授权密钥。" : message);
    } finally {
      setBusy(false);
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
    toast.success("已连接 Tailscale");
  }

  async function updateTags(acl: boolean) {
    const result = acl ? await ensureMeshAclTags(tagList) : await updateMeshOauthTags(tagList);
    setData(Array.isArray(result.devices) ? result : await fetchMesh());
    toast.success(acl ? "已写入访问规则，请在 OAuth 客户端勾选相同标签。" : "已更新设备标签");
  }

  async function generateKey() {
    const { generatedKey: key, ...mesh } = await generateMeshAuthKey(savedTags.length ? { tags: savedTags } : undefined);
    setData(mesh);
    setGeneratedKey(key ?? "");
    toast.success("预授权密钥已保存");
  }

  async function saveKey() {
    setData(await saveMeshAuthKey(authKey));
    setGeneratedKey("");
    changeDialog(false);
    toast.success("预授权密钥已保存");
  }

  async function disconnect() {
    if (!await confirm({
      title: "断开 Tailscale 连接？",
      description: "断开后，团队需要重新授权才能使用此连接。",
      confirmLabel: "断开连接",
    })) return;
    await run(async () => {
      const response = await disconnectMesh();
      const result = Array.isArray(response.devices) ? response : await fetchMesh();
      setData(result);
      if (result.oauth?.status === "connected") {
        toast.error("连接仍然有效，请在 Tailscale 控制台检查授权。");
        return;
      }
      setGeneratedKey("");
      toast.success("已断开连接");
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

  return (
    <NetworkPage
      title="Runner 组网"
      actions={!platform && canManage && (
        <Button className={buttonClass} disabled={busy} onClick={() => changeDialog(true)}>
          {connected || data.hasAuthKey ? "配置连接" : "连接 Tailscale"}
        </Button>
      )}
    >
      <section aria-label="连接状态" className="border-t">
        {platform ? (
          <p className="pt-4">{data.platform?.status === "connected" || data.connected
            ? "平台组网已启用，Runner 自动加入。" : "平台组网未连接"}</p>
        ) : (
          <div className="divide-y">
            <div className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 space-y-1">
                <p>Tailscale OAuth {connected ? "已连接" : "未连接"}</p>
                {connected && data.oauth?.displayName && <p className="text-muted-foreground">{data.oauth.displayName}</p>}
              </div>
              {connected && canManage && (
                <Button variant="ghost" className={buttonClass} disabled={busy} onClick={() => void disconnect()}>断开连接</Button>
              )}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 py-3">
              <span>预授权密钥{data.hasAuthKey ? "已配置" : "未配置"}</span>
              {connected && canManage && (
                <div className="flex flex-wrap gap-2">
                  {generatedKey && <Button variant="outline" className={buttonClass} disabled={busy} onClick={() => void copyKey()}>复制新密钥</Button>}
                  <Button variant="outline" className={buttonClass} disabled={busy} onClick={() => void run(generateKey)}>
                    {data.hasAuthKey ? "重新生成" : "生成密钥"}
                  </Button>
                </div>
              )}
            </div>
          </div>
        )}
        {lastError && <p role="alert" className="pt-2">{networkMessage(lastError)}</p>}
      </section>

      <section aria-labelledby="mesh-devices">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
          <h2 id="mesh-devices" className="text-xl font-normal">设备</h2>
          <Button variant="outline" className={buttonClass} disabled={busy} onClick={() => void run(sync)}>同步设备</Button>
        </div>
        <DeviceList data={data} />
      </section>

      {!platform && canManage && (
        <Dialog open={open} onOpenChange={changeDialog}>
          <DialogContent className="grid-cols-1 gap-6 overflow-y-auto rounded-[6px] shadow-none sm:max-w-lg">
            <DialogHeader className="pr-8">
              <DialogTitle className="text-xl font-normal leading-tight">连接 Tailscale</DialogTitle>
            </DialogHeader>
            <div className="space-y-2">
              <label htmlFor="mesh-manual-authkey">预授权密钥（Auth Key）</label>
              <div className="flex flex-col gap-2 sm:flex-row">
                <Input
                  id="mesh-manual-authkey"
                  type="password"
                  autoComplete="off"
                  className={inputClass}
                  placeholder={data.hasAuthKey ? "输入新密钥可替换原密钥" : undefined}
                  disabled={busy}
                  value={authKey}
                  onChange={(e) => setAuthKey(e.target.value)}
                />
                <Button className={buttonClass} disabled={busy || !authKey.trim()} onClick={() => void run(saveKey)}>保存密钥</Button>
              </div>
            </div>
            <div className="space-y-4 border-t pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-base font-medium">OAuth 客户端</h3>
                <Button variant="link" className={buttonClass} disabled={busy} onClick={() => void run(openConsole)}>创建客户端</Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                <div className="space-y-2">
                  <label htmlFor="mesh-client-id">Client ID</label>
                  <Input id="mesh-client-id" className={inputClass} autoComplete="off" disabled={busy} value={clientId} onChange={(e) => setClientId(e.target.value)} />
                </div>
                <div className="space-y-2">
                  <label htmlFor="mesh-client-secret">Client Secret</label>
                  <Input id="mesh-client-secret" type="password" className={inputClass} autoComplete="off" disabled={busy} value={clientSecret} onChange={(e) => setClientSecret(e.target.value)} />
                </div>
              </div>
              <div className="space-y-2">
                <label htmlFor="mesh-oauth-tags">设备标签（与客户端一致）</label>
                <Input id="mesh-oauth-tags" className={inputClass} placeholder="tag:zakura-runner" disabled={busy} value={tags} onChange={(e) => setTags(e.target.value)} />
              </div>
              <div className="flex flex-wrap gap-2">
                <Button className={buttonClass} disabled={busy || !clientId.trim() || !clientSecret.trim() || !tagList.length} onClick={() => void run(connect)}>
                  {connected ? "更新授权" : "连接 OAuth"}
                </Button>
                {connected && (
                  <>
                    <Button className={buttonClass} variant="outline" disabled={busy || !tagList.length} onClick={() => void run(() => updateTags(false))}>更新标签</Button>
                    <Button className={buttonClass} variant="outline" disabled={busy || !tagList.length} onClick={() => void run(() => updateTags(true))}>写入访问规则</Button>
                  </>
                )}
              </div>
            </div>
          </DialogContent>
        </Dialog>
      )}
    </NetworkPage>
  );
}
