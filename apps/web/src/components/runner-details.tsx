"use client";

import { useCallback, useEffect, useRef, useState } from "react";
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
import { ApiError } from "@/lib/api";
import { deleteRuntimeNode, fetchRunnerInstall, patchRuntimeNode, pickInstallPackage, type RunnerInstallBundle, type RuntimeNode } from "@/lib/runners";

type View = "details" | "rename" | "delete" | "update";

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
  const canInstall = editable || (isPlatformAdmin && shared && node.kind !== "local");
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
      {canInstall && !online && !node.executable && <RunnerInstall node={node} />}
      {editable && <>
        <div className="flex flex-wrap items-center gap-2">
          {isPlatformAdmin && !reinstall && (online || view === "update") && (
            <DeviceUpdates node={node} expanded={view === "update"} expand={() => setView("update")} back={back} />
          )}
          {view === "details" && (
            <>
              <Button variant="outline" onClick={() => { setName(node.name); setView("rename"); }}>重命名</Button>
              <Button variant="ghost" onClick={() => setView("delete")}>删除</Button>
            </>
          )}
        </div>
      </>}
    </>
  );
}

type InstallState =
  | { kind: "loading" }
  | { kind: "error"; message: string; retry: boolean }
  | { kind: "ready"; bundle: RunnerInstallBundle };

export function RunnerInstall({ node, initial, mesh, compact }: { node: RuntimeNode; initial?: RunnerInstallBundle; mesh?: boolean; compact?: boolean }) {
  const [state, setState] = useState<InstallState>(initial ? { kind: "ready", bundle: initial } : { kind: "loading" });
  const [tailscale, setTailscale] = useState(mesh ?? Boolean(node.labels?.enableTailscale));
  const pending = useRef(false);
  const request = useCallback(async () => {
    if (pending.current) return;
    pending.current = true;
    setState({ kind: "loading" });
    try {
      const bundle = await fetchRunnerInstall(node.id);
      if (bundle.node?.id !== node.id || !bundle.install) throw new Error("Invalid install response");
      setState({ kind: "ready", bundle });
    } catch (err) {
      const failure = err instanceof ApiError ? err : null;
      const code = failure?.body.code;
      if (failure?.status === 403 || failure?.status === 404) {
        const message = code === "runner_install_disabled" ? "此设备已禁用或凭据已撤销，请联系管理员。" :
          code === "runner_install_managed" ? "请通过原 Compose 部署重新连接此设备。" : "设备不存在或无权管理此设备。";
        setState({ kind: "error", message, retry: false });
      } else {
        const message = code === "runner_install_unconfigured" ? "请管理员检查 Zakura Server 的设备证书和 HTTPS 地址。" :
          failure?.status === 409 ? "设备状态已变化，请重新获取安装命令。" :
          "未能获取安装命令，请检查网络后重试。";
        setState({ kind: "error", message, retry: true });
      }
    } finally {
      pending.current = false;
    }
  }, [node.id]);
  const load = useCallback(() => { void request(); }, [request]);
  useEffect(() => { if (!initial) load(); }, [initial, load]);
  const expires = state.kind === "ready" ? state.bundle.install.installExpires : undefined;
  useEffect(() => {
    if (!expires) return;
    const remaining = expires * 1000 - Date.now();
    if (remaining <= 0) {
      // Avoid a read loop if the browser clock is ahead of the server.
      setState({ kind: "error", message: "命令已过期，请核对系统时间后重新获取。", retry: true });
      return;
    }
    const timer = window.setTimeout(load, remaining);
    return () => window.clearTimeout(timer);
  }, [expires, load]);
  if (state.kind === "loading") return <PageLoading />;
  if (state.kind === "error") return state.retry ? <RunnerError error={state.message} retry={load} /> : <p role="alert">{state.message}</p>;
  const { bundle } = state;
  const install = pickInstallPackage(bundle, tailscale);
  return (
    <div className="space-y-4">
      {bundle.installTailscale && (
        <Label className="w-fit cursor-pointer gap-2 py-2">
          <Checkbox checked={tailscale} onCheckedChange={setTailscale} className="motion-reduce:transition-none" />
          使用 Tailscale 组网
        </Label>
      )}
      {tailscale && !bundle.installTailscale && <p role="status" className="text-sm text-muted-foreground">Tailscale 不可用，以下命令将直接连接服务器。</p>}
      <RunnerInstallPanel key={String(tailscale)} install={install} compact={compact} />
    </div>
  );
}
