"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { api } from "@/lib/api";
import {
  checkError, pendingSummary, runnerNeedsReinstall, updateActions, updateConsequence, updateDevice, updateTarget,
  type UpdateOutcome, type UpdateTarget,
} from "@/lib/runner-updates";
import { checkAllImageUpdates, listRuntimeNodes, type ImageUpdateNode } from "@/lib/runners";
import { cn } from "@/lib/utils";

const TRIGGER_EVENT = "zakura:acp-start-failed";

type Run = UpdateOutcome & { running?: boolean };

/** After a workspace fails to start in chat: the devices with pending updates and one 更新 for all of them. */
export function WorkspaceImageUpgradeDialog() {
  const [open, setOpen] = useState(false);
  const [targets, setTargets] = useState<UpdateTarget[] | null>(null);
  const [admin, setAdmin] = useState(false);
  const [error, setError] = useState("");
  const [runs, setRuns] = useState<Record<string, Run>>({});
  const [running, setRunning] = useState(false);
  const request = useRef(0);

  const load = useCallback(async () => {
    const current = ++request.current;
    setError("");
    try {
      const [devices, status, me] = await Promise.all([
        listRuntimeNodes(), checkAllImageUpdates(),
        // Chat is outside the dashboard's MeProvider.
        api<{ isPlatformAdmin: boolean }>("/api/me"),
      ]);
      if (current !== request.current) return;
      const byId = new Map(status.nodes.map((item) => [item.nodeId, item]));
      setAdmin(me.isPlatformAdmin === true);
      setTargets(devices.filter((node) => !runnerNeedsReinstall(node)).map((node) => updateTarget(node, byId.get(node.id))));
    } catch (err) {
      if (current === request.current) setError(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    const show = () => {
      setOpen(true);
      setRuns({});
      setTargets(null);
      void load();
    };
    window.addEventListener(TRIGGER_EVENT, show);
    return () => window.removeEventListener(TRIGGER_EVENT, show);
  }, [load]);

  const replaceCheck = (check: ImageUpdateNode) => setTargets((old) =>
    old?.map((item) => item.id === check.nodeId ? { ...item, check } : item) ?? old);
  const shown = (targets ?? []).filter((item) => runs[item.id] || pendingSummary(item.check) || checkError(item.check));
  const updatable = shown.filter((item) => updateActions(item, admin).length > 0);

  async function update() {
    if (running || !updatable.length) return;
    setRunning(true);
    await Promise.all(updatable.map(async (target) => {
      const set = (next: Run) => setRuns((old) => ({ ...old, [target.id]: next }));
      const result = await updateDevice(target, admin, { progress: (text) => set({ text, running: true }), checked: replaceCheck });
      set(result ?? { text: "" });
    }));
    setRunning(false);
  }

  const results = Object.values(runs);
  const description = !targets ? "正在检查设备更新…"
    : running ? "正在更新，关闭窗口不会中断更新。"
    : results.length ? (results.some((item) => item.failed) ? "部分设备更新失败，原因见下方。" : "更新完成，可以重新启动工作区。")
    : !shown.length ? "未发现可用更新，启动失败可能有其他原因。"
    : updatable.length ? updateConsequence(updatable.flatMap((item) => updateActions(item, admin)))
    : "这些设备有更新，请联系平台管理员更新。";

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent size="lg">
        <DialogHeader>
          <DialogTitle className="pr-7">工作区启动失败</DialogTitle>
          <DialogDescription>{error ? "未能检查设备更新。" : description}</DialogDescription>
        </DialogHeader>
        {error ? (
          <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 text-body">
            <span className="min-w-0 text-destructive wrap-anywhere">{error}</span>
            <Button variant="secondary" size="compact" onClick={() => void load()}>重试</Button>
          </div>
        ) : !targets ? (
          <div className="min-h-12"><PageLoading /></div>
        ) : shown.length > 0 ? (
          <ul className="flex min-w-0 flex-col gap-3">
            {shown.map((target) => {
              const run = runs[target.id];
              const problem = checkError(target.check);
              const text = run?.text || pendingSummary(target.check) || (problem ? `检查失败，${problem}` : "");
              return (
                <li key={target.id} className="flex min-w-0 flex-col gap-0.5">
                  <span className="text-body font-medium wrap-anywhere">{target.name}</span>
                  <span role={run?.failed ? "alert" : "status"}
                    className={cn("text-caption wrap-anywhere", run?.failed && !run.running ? "text-destructive" : "text-muted-foreground")}>
                    {text}
                  </span>
                </li>
              );
            })}
          </ul>
        ) : null}
        <DialogFooter className="items-center">
          <Button variant="ghost" className="mr-auto" render={<Link href="/dashboard/runners" />} onClick={() => setOpen(false)}>
            查看设备
          </Button>
          {updatable.length > 0 ? (
            <>
              <Button variant="secondary" onClick={() => setOpen(false)}>取消</Button>
              <Button loading={running} onClick={() => void update()}>更新</Button>
            </>
          ) : (
            <Button variant="secondary" onClick={() => setOpen(false)}>关闭</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function notifyAcpStartFailed(): void {
  window.dispatchEvent(new CustomEvent(TRIGGER_EVENT));
}
