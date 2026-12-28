"use client";

import { useCallback, useEffect, useState } from "react";
import { useMe } from "@/components/me-context";
import { RunnerInstallPanel } from "@/components/runner-install-panel";
import { RunnerError, runnerStatus, runnerSystem, useCanManageRunners } from "@/components/runner-page";
import { DeviceUpdates } from "@/components/runner-updates";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import { deleteRuntimeNode, fetchRunnerInstall, patchRuntimeNode, type RunnerInstallBundle, type RuntimeNode } from "@/lib/runners";

type View = "details" | "rename" | "delete" | "install" | "update";

export function RunnerDetails({ node, close, reload }: { node: RuntimeNode; close: () => void; reload: () => void }) {
  const { isPlatformAdmin } = useMe();
  const canManage = useCanManageRunners();
  const [view, setView] = useState<View>("details");
  const [name, setName] = useState(node.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const shared = node.access === "shared" || node.isShared;
  const editable = canManage && !shared && node.kind !== "local";
  const online = node.status === "online";
  const firstConnection = node.status === "offline" && !node.lastSeenAt;
  const reinstall = node.needsReinstall || node.kind === "runner";
  const summary = [runnerSystem(node), runnerStatus(node), shared && "共享"].filter(Boolean).join(" · ");

  function back() {
    setError("");
    setView("details");
  }

  async function submit() {
    if (!editable || busy) return;
    setBusy(true);
    setError("");
    try {
      if (view === "delete") {
        await deleteRuntimeNode(node.id);
        close();
      } else if (view === "rename" && name.trim()) {
        await patchRuntimeNode(node.id, { name: name.trim() });
        back();
      }
      reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (editable && (view === "delete" || view === "rename")) {
    const deleting = view === "delete";
    return (
      <form className="space-y-4" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
        {deleting ? (
          <DialogHeader>
            <DialogTitle className="pr-8 leading-6">删除「{node.name}」？</DialogTitle>
            <DialogDescription>请先迁移或删除工作区。删除设备会撤销连接、停止同步清理任务，保留盘将无法用于重建。远端文件和容器会保留。</DialogDescription>
          </DialogHeader>
        ) : (
          <>
            <DialogTitle>重命名设备</DialogTitle>
            <div className="space-y-2">
              <Label htmlFor="runner-name">设备名称</Label>
              <Input id="runner-name" autoFocus required value={name} onChange={(event) => setName(event.target.value)} />
            </div>
          </>
        )}
        {error && <p role="alert">{error}</p>}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={back} disabled={busy}>取消</Button>
          <Button type="submit" variant={deleting ? "destructive" : "default"}
            disabled={busy || (!deleting && (!name.trim() || name.trim() === node.name))}>
            {deleting ? "删除设备" : "保存"}
          </Button>
        </DialogFooter>
      </form>
    );
  }

  return (
    <>
      <DialogHeader className="gap-1 pr-8">
        <DialogTitle className="text-[28px] leading-9 font-normal tracking-tight md:text-[32px] md:leading-10">{node.name}</DialogTitle>
        <DialogDescription>{summary}</DialogDescription>
      </DialogHeader>
      {editable && <>
        {(firstConnection || (view === "install" && (!online || reinstall))) && <Install node={node} />}
        <div className="flex flex-wrap items-center gap-2">
          {isPlatformAdmin && !reinstall && (online || view === "update") && (
            <DeviceUpdates node={node} expanded={view === "update"} expand={() => setView("update")} back={back} />
          )}
          {view === "details" ? (
            <>
              {!firstConnection && (reinstall || node.status === "offline") && (
                <Button onClick={() => setView("install")}>{reinstall ? "重新安装" : "重新连接"}</Button>
              )}
              <Button variant="outline" onClick={() => { setName(node.name); setView("rename"); }}>重命名</Button>
              <Button variant="ghost" onClick={() => setView("delete")}>删除</Button>
            </>
          ) : view === "install" && <Button variant="ghost" onClick={back}>返回</Button>}
        </div>
      </>}
    </>
  );
}

function Install({ node }: { node: RuntimeNode }) {
  const [bundle, setBundle] = useState<RunnerInstallBundle | null>(null);
  const [error, setError] = useState("");
  const [tailscale, setTailscale] = useState(Boolean(node.labels?.enableTailscale));
  const load = useCallback(async () => {
    setError("");
    try {
      setBundle(await fetchRunnerInstall(node.id));
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setError(message.includes("registration token is no longer available") ? "连接凭据已失效，请重新添加设备。" : message);
    }
  }, [node.id]);
  useEffect(() => { void load(); }, [load]);
  if (error) return <RunnerError error={error} retry={load} />;
  if (!bundle) return <PageLoading />;
  const install = tailscale ? bundle.installTailscale : bundle.install;
  return (
    <div className="space-y-4">
      {(bundle.installTailscale || tailscale || bundle.tailscaleError) && (
        <Label className="w-fit cursor-pointer gap-2 py-2">
          <Checkbox checked={tailscale} onCheckedChange={setTailscale} className="motion-reduce:transition-none" />
          使用 Tailscale 组网
        </Label>
      )}
      {install ? <RunnerInstallPanel key={String(tailscale)} install={install} /> : (
        <RunnerError error={bundle.tailscaleError || "未生成安装命令，请检查组网配置。"} retry={load} />
      )}
    </div>
  );
}
