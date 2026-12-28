"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { RunnerCard, RunnerError, RunnerPage, runnerDialog, useRunnerEvents } from "@/components/runner-page";
import { api } from "@/lib/api";
import {
  checkAllImageUpdates, checkNodeImageUpdates, fetchGlobalImageUpdates, listRuntimeNodes,
  refreshWorkspaceImage, runnerUpdateProgressText, statusLabel, updateRunner, upgradeNodeImage,
  type ImageUpdateNode, type RuntimeNode,
} from "@/lib/runners";
import { checkError, pendingEntries, updateActions, updateTarget, type UpdateAction, type UpdateTarget } from "@/lib/runner-updates";

type Mode = "page" | "chat" | "detail";

export function DeviceUpdates({ node, expanded, expand, back }: {
  node: RuntimeNode;
  expanded: boolean;
  expand: () => void;
  back: () => void;
}) {
  const [check, setCheck] = useState<ImageUpdateNode>();
  const [error, setError] = useState("");
  useEffect(() => {
    // Reuse the dashboard's cached status. Opening a page never pulls images.
    void fetchGlobalImageUpdates().then((status) => {
      setCheck(status.nodes.find((item) => item.nodeId === node.id));
    }).catch((err) => setError(err instanceof Error ? err.message : String(err)));
  }, [node.id]);
  const available = pendingEntries(check).length > 0;
  if (!expanded) return (
    <Button variant={available ? "default" : "outline"} onClick={expand}>
      {available ? "有更新" : "设备更新"}
    </Button>
  );
  return (
    <div className="w-full space-y-3">
      <UpdateList mode="detail" targets={[updateTarget(node, check)]} admin error={error} back={back}
        replaceCheck={(next) => { setCheck(next); setError(""); }} />
    </div>
  );
}

export function RunnerUpdates({ mode }: { mode: "page" | "chat" }) {
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [checks, setChecks] = useState<ImageUpdateNode[]>([]);
  const [admin, setAdmin] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const request = useRef(0);
  const load = useCallback(async (force = false) => {
    const current = ++request.current;
    try {
      const [devices, status, me] = await Promise.all([
        listRuntimeNodes(), force ? checkAllImageUpdates() : fetchGlobalImageUpdates(),
        // Chat is outside the dashboard's MeProvider.
        api<{ isPlatformAdmin: boolean }>("/api/me"),
      ]);
      if (current !== request.current) return;
      setNodes(devices);
      setAdmin(me.isPlatformAdmin === true);
      setChecks(status.nodes);
      setError(status.hasErrors && !status.nodes.some(checkError) ? "部分设备检查失败，请重试。" : "");
    } catch (err) {
      if (current === request.current) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (current === request.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    // check-all can pull images. Don't repeat that POST on StrictMode's effect replay.
    if (request.current === 0) void load(mode === "chat");
  }, [load, mode]);
  useRunnerEvents(load);

  const byId = new Map(checks.map((item) => [item.nodeId, item]));
  const targets = nodes.map((node) => updateTarget(node, byId.get(node.id)));
  const content = loading ? <PageLoading /> : (
    <UpdateList mode={mode} targets={targets} admin={admin} error={error} reload={load}
      replaceCheck={(next) => {
        request.current++;
        setChecks((old) => [...old.filter((item) => item.nodeId !== next.nodeId), next]);
      }} />
  );
  if (mode === "page" && loading) return <RunnerPage title="设备更新">{content}</RunnerPage>;
  return content;
}

type Outcome = { text: string; failed?: boolean };

function UpdateList({ mode, targets, admin, error, reload, replaceCheck, back }: {
  mode: Mode;
  back?: () => void;
  targets: UpdateTarget[];
  admin: boolean;
  error: string;
  reload?: (force?: boolean) => Promise<void>;
  replaceCheck: (check: ImageUpdateNode) => void;
}) {
  const [selection, setSelection] = useState<UpdateAction[]>([]);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<Record<string, Outcome>>({});
  const detail = mode === "detail";
  const Surface = detail ? "div" : RunnerCard;
  const rows = targets
    .filter(({ id, check }) => mode !== "chat" || results[id]?.text || pendingEntries(check).length || checkError(check))
    .map((target) => ({ target, actions: updateActions(target, admin, detail) }));
  const pending = rows.flatMap((row) => row.actions);
  const setResult = (id: string, result: Outcome) => setResults((prev) => ({ ...prev, [id]: result }));

  async function check(id: string) {
    setBusy(true);
    setResult(id, { text: "正在检查…" });
    try {
      replaceCheck(await checkNodeImageUpdates(id, { allowPullFallback: true }));
      setResult(id, { text: "" });
    } catch (err) {
      setResult(id, { failed: true, text: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
    }
  }

  async function run() {
    if (busy || !selection.length) return;
    setSelection([]);
    setBusy(true);
    // Different devices can run concurrently. On each device finish workspace
    // operations before restarting its agent, which disconnects the RPC channel.
    await Promise.all(rows.map(async ({ target, actions }) => {
      const id = target.id;
      const selected = actions.filter((item) => selection.some((action) => action.key === item.key));
      if (!selected.length) return;
      const failures: string[] = [];
      for (const action of selected) {
        setResult(id, { text: `正在${action.label}…` });
        try {
          if (action.kind === "runner") {
            await updateRunner(id, {}, (progress) => setResult(id, { text: runnerUpdateProgressText(progress) }));
          } else if (action.entry) {
            await upgradeNodeImage(id, action.entry);
          } else {
            await refreshWorkspaceImage(id, { recreateRunning: true });
          }
        } catch (err) {
          failures.push(`${action.label}失败，${err instanceof Error ? err.message : String(err)}`);
        }
      }
      try {
        const next = await checkNodeImageUpdates(id, { allowPullFallback: false });
        replaceCheck(next);
        const remaining = updateActions({ ...target, check: next }, admin);
        if (!failures.length && remaining.some((item) => selected.some((action) => action.key === item.key))) {
          failures.push("更新尚未生效，请重新检查。");
        }
      } catch (err) {
        failures.push(`复查失败，${err instanceof Error ? err.message : String(err)}`);
      }
      setResult(id, failures.length ? { failed: true, text: failures.join("。") } : { text: "更新完成" });
    }));
    setBusy(false);
  }

  async function checkAll() {
    setBusy(true);
    setResults({});
    await reload?.(true);
    setBusy(false);
  }

  const controls = <>
    {!detail && pending.length > 1 && <Button disabled={busy} onClick={() => setSelection(pending)}>全部更新</Button>}
    {mode === "page" && targets.some((item) => item.status === "online" && !item.shared) && (
      <Button variant="outline" disabled={busy} onClick={checkAll}>全部检查</Button>
    )}
  </>;
  const content = <>
    {error && (detail ? <p role="alert">{error}</p> : <RunnerError error={error} retry={checkAll} />)}
    {!rows.length && !error && <p className="text-muted-foreground">{!targets.length ? "暂无设备" : "未发现可用更新"}</p>}
    <ul className="space-y-2">
      {rows.map(({ target, actions }) => {
        const { id, name, status, shared, check: probe } = target;
        const canCheck = status === "online" && !shared;
        const problem = checkError(probe);
        const available = pendingEntries(probe).length > 0;
        const state = status !== "online" ? statusLabel(status) : shared ? (available ? "共享设备有更新，请联系管理员" : "共享设备") :
          available ? (admin ? "" : "有更新，请联系平台管理员") : problem ? "" :
          probe?.entries?.length ? "未发现更新" : "暂无检查结果";
        const result = results[id];
        return (
          <li key={id}>
            <Surface className={`flex flex-wrap items-center justify-between gap-x-4 gap-y-2 ${mode === "chat" ? "bg-muted/60" : ""}`}>
              {(!detail || state || problem || result?.text) && <div className="min-w-0 space-y-1">
                {!detail && <Link className="block text-base hover:underline" href={`/dashboard/runners?device=${encodeURIComponent(id)}`}>{name}</Link>}
                {state && !result?.text && <p className="text-muted-foreground">{state}</p>}
                {problem && <p role="alert">检查失败，{problem}</p>}
                {result?.text && <p role={result.failed ? "alert" : "status"}>{result.text}</p>}
              </div>}
              {(actions.length > 0 || (mode !== "chat" && canCheck) || back) && (
                <div className={detail ? "grid w-full grid-cols-2 gap-2 [&>button]:min-w-0" : "flex min-w-0 flex-wrap items-center gap-2"}>
                  {actions.map((action) => (
                    <Button key={action.key} disabled={busy} variant={action.kind === "runner" ? "default" : "outline"}
                      className={`h-auto min-h-8 max-w-full py-1 whitespace-normal ${detail && actions.length > 2 ? "col-span-2" : ""}`} onClick={() => setSelection([action])}>
                      {action.label}
                    </Button>
                  ))}
                  {mode !== "chat" && canCheck && (
                    <Button variant="ghost" disabled={busy} aria-label={`检查更新，${name}`} onClick={() => void check(id)}>
                      {!detail && actions.length ? "检查" : "检查更新"}
                    </Button>
                  )}
                  {back && <Button variant="ghost" onClick={back} disabled={busy}>返回</Button>}
                </div>
              )}
            </Surface>
          </li>
        );
      })}
    </ul>
    <Dialog open={selection.length > 0} onOpenChange={(open) => { if (!open) setSelection([]); }}>
      <DialogContent className={runnerDialog}>
        <DialogHeader>
          <DialogTitle className="pr-8">{selection.length > 1 ? `更新全部 ${selection.length} 项？` : `${selection[0]?.label}？`}</DialogTitle>
          <DialogDescription>
            {selection.some((action) => action.kind === "workspace") && "将拉取镜像并重建使用它的容器，运行中的任务可能中断。"}
            {selection.some((action) => action.kind === "runner") && "设备代理将重启，连接会短暂中断。"}
          </DialogDescription>
        </DialogHeader>
        <ul className="space-y-2">
          {selection.map((action) => <li key={action.key}>{action.target.name}{selection.length > 1 && ` · ${action.label}`}</li>)}
        </ul>
        <DialogFooter>
          <Button variant="outline" onClick={() => setSelection([])}>取消</Button>
          <Button disabled={busy || selection.some((item) => !pending.some((current) => current.key === item.key))} onClick={run}>确认更新</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
  if (mode === "page") return <RunnerPage title="设备更新" actions={controls}>{content}</RunnerPage>;
  return <>{pending.length > 1 && !detail && <div>{controls}</div>}{content}</>;
}
