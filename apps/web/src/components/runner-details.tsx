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
import { deleteRuntimeNode, fetchRunnerInstall, patchRuntimeNode, reissueRunnerInstall, type RunnerInstallBundle, type RuntimeNode } from "@/lib/runners";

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

type InstallState =
  | { kind: "loading" }
  | { kind: "expired"; revision: string; manual: boolean; pending: boolean }
  | { kind: "error"; message: string; retry: boolean }
  | { kind: "ready"; bundle: RunnerInstallBundle };

function Install({ node }: { node: RuntimeNode }) {
  const [state, setState] = useState<InstallState>({ kind: "loading" });
  const [tailscale, setTailscale] = useState(Boolean(node.labels?.enableTailscale));
  const pending = useRef(false);
  const request = useCallback(async (revision?: string, manual = false) => {
    if (pending.current) return;
    pending.current = true;
    setState(revision ? { kind: "expired", revision, manual, pending: true } : { kind: "loading" });
    try {
      const bundle = revision ? await reissueRunnerInstall(node.id, revision) : await fetchRunnerInstall(node.id);
      if (bundle.node?.id !== node.id || !bundle.install) throw new Error("Invalid install response");
      setState({ kind: "ready", bundle });
    } catch (err) {
      const failure = err instanceof ApiError ? err : null;
      const code = failure?.body.code;
      const version = failure?.body.revision;
      if (!revision && failure?.status === 409 && code === "runner_install_expired" && typeof version === "string" && version) {
        setState({ kind: "expired", revision: version, manual: failure.body.mayHaveManualInstall === true, pending: false });
      } else if (failure?.status === 403 || failure?.status === 404) {
        const message = code === "runner_install_disabled" ? "此设备已禁用或凭据已撤销，请联系管理员。" :
          code === "runner_install_managed" ? "请通过原 Compose 部署重新连接此设备。" : "设备不存在或无权管理此设备。";
        setState({ kind: "error", message, retry: false });
      } else {
        // A lost POST response may already have committed. Retry only the read.
        const message = code === "runner_install_unconfigured" ? "请管理员检查 Zakura Server 的设备证书和 HTTPS 地址。" :
          failure?.status === 409 ? "设备状态已变化，请重新获取安装命令。" :
          revision ? "未能确认生成结果，请重试以获取当前命令。" : "未能获取安装命令，请检查网络后重试。";
        setState({ kind: "error", message, retry: true });
      }
    } finally {
      pending.current = false;
    }
  }, [node.id]);
  const load = useCallback(() => { void request(); }, [request]);
  useEffect(load, [load]);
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
  if (state.kind === "expired") return (
    <div className="space-y-3 text-sm">
      <div id="runner-reissue-note" className="space-y-2">
        <p>安装命令已失效。生成新命令会停用旧连接凭据，保留设备配置和关联。</p>
        {state.manual && <p className="text-muted-foreground">新命令不会覆盖旧版手动安装。如有，请先联系管理员迁移。</p>}
      </div>
      <Button type="button" aria-describedby="runner-reissue-note" disabled={state.pending || node.status !== "offline"}
        onClick={() => void request(state.revision, state.manual)}>
        {state.pending ? "正在生成…" : "生成新安装命令"}
      </Button>
    </div>
  );
  const { bundle } = state;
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
