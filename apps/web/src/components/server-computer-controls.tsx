"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/checkbox";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { createWorkspaceDisk, diskDeletionDescription, diskStateText, diskUnavailableReason, listWorkspaceDisks, workspaceDiskNodeUnavailableReason, type WorkspaceDisk, type WorkspaceInstance, type WorkspaceCleanup } from "@/lib/workspace-disks";
import { api } from "@/lib/api";
import { listRuntimeNodes, workspaceNodeUnavailableReason, type RuntimeNode } from "@/lib/runners";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { WorkspaceDesktop } from "@/components/workspace-desktop";
import { FilePanel } from "@/components/chat/file-panel";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { toast } from "sonner";

type ServerState = {
  computer: { id: string };
  legacyDeletionTarget?: string;
  workspaceOperation?: { operation: string };
  workspaceInstance?: WorkspaceInstance | null;
  workspaceDisk?: WorkspaceDisk | null;
  workspaceCleanups?: WorkspaceCleanup[];
  space: { runtimeNodeId: string | null; workspaceKind: string; enableComputer: boolean; workspaceStatus: string; lastError: string | null; workspaceGeneration?: number };
};
type Migration = { id: string; status: string; phase?: string | null; message?: string | null; error?: string | null; progressPct?: number };
const statusText: Record<string, string> = { ready: "尚未启动", idle: "尚未启动", running: "运行中", starting: "启动中", stopped: "已停止", error: "启动失败" };
const phaseText: Record<string, string> = { queued: "准备迁移", preflight: "检查目标节点", quiescing: "暂停任务", stopping: "停止工作区", exporting: "读取文件", copying: "迁移文件", importing: "迁移文件", verifying: "校验文件", switching: "切换节点", restarting: "启动工作区", restoring: "恢复运行", completed: "迁移完成", failed: "迁移失败" };
const activeMigration = (migration: Migration | null) => !!migration && !["completed", "succeeded", "failed", "cancelled"].includes(migration.status);

export function ServerComputerControls({ spaceId, onChanged }: { spaceId: string; onChanged?: () => Promise<void> }) {
  const base = `/api/spaces/${encodeURIComponent(spaceId)}`;
  const [loading, setLoading] = useState(false);
  const [reload, setReload] = useState(0);
  const [state, setState] = useState<ServerState | null>(null);
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [nodeId, setNodeId] = useState("");
  const [disks, setDisks] = useState<WorkspaceDisk[]>([]);
  const search = useSearchParams();
  const [diskId, setDiskId] = useState(search.get("disk") ?? "new");
  useEffect(() => {
    const requestedDisk = search.get("disk");
    if (requestedDisk) setDiskId(requestedDisk);
  }, [search]);
  const [deletion, setDeletion] = useState<{ instanceId: string; requestId: string; legacy: boolean; base: string } | null>(null);
  const [deleteDisk, setDeleteDisk] = useState(false);
  const [target, setTarget] = useState("");
  const [migrating, setMigrating] = useState(false);
  const [migration, setMigration] = useState<Migration | null>(null);
  const [pane, setPane] = useState<"desktop" | "files">("desktop");
  const [terminal, setTerminal] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const lock = useRef(false);
  const { confirm } = useConfirmDialog();
  const workspace = useMemo(() => ({ spaceId }), [spaceId]);
  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [next, storage] = await Promise.all([api<ServerState>(`${base}/computer`, { cacheTtlMs: false }), listWorkspaceDisks(spaceId)]);
      setState(next); setDisks(storage.disks);
      return next;
    } finally { setLoading(false); }
  }, [base, spaceId]);
  useEffect(() => {
    let alive = true;
    setState(null); setDeletion(null); setMigration(null); setError("");
    void Promise.allSettled([api<ServerState>(`${base}/computer`, { cacheTtlMs: false }), listRuntimeNodes(), api<{ migrations: Migration[] }>(`${base}/migrations`, { cacheTtlMs: false }), listWorkspaceDisks(spaceId)]).then(([next, available, jobs, storage]) => {
      if (!alive) return;
      if (next.status === "fulfilled") setState(next.value);
      if (available.status === "fulfilled") {
        setNodes(available.value);
        const online = available.value.filter(node => !workspaceDiskNodeUnavailableReason(node));
        setNodeId(prev => (prev && online.some(node => node.id === prev) ? prev : online[0]?.id ?? ""));
      }
      if (jobs.status === "fulfilled") setMigration(jobs.value.migrations[0] ?? null);
      if (storage.status === "fulfilled") setDisks(storage.value.disks);
      const failure = [next, available, jobs, storage].find(result => result.status === "rejected");
      if (failure?.status === "rejected") setError(failure.reason instanceof Error ? failure.reason.message : "加载工作区失败");
    });
    return () => { alive = false; };
  }, [base, reload, spaceId]);
  useEffect(() => {
    if (!state?.workspaceOperation && state?.space.workspaceStatus !== "starting" && !state?.workspaceCleanups?.some(job => job.pending) && !activeMigration(migration)) return;
    let alive = true;
    const timer = window.setInterval(() => {
      void Promise.all([api<ServerState>(`${base}/computer`, { cacheTtlMs: false }), migration && activeMigration(migration) ? api<{ migration: Migration }>(`/api/migrations/${encodeURIComponent(migration.id)}`, { cacheTtlMs: false }) : Promise.resolve(null)]).then(([next, job]) => {
        if (!alive) return;
        setState(next);
        if (job) setMigration(job.migration);
      }).catch(err => { if (alive) setError(err instanceof Error ? err.message : "刷新失败"); });
    }, 2500);
    return () => { alive = false; window.clearInterval(timer); };
  }, [base, state?.workspaceOperation, state?.space.workspaceStatus, state?.workspaceCleanups, migration]);

  const initialized = Boolean(state?.space.runtimeNodeId);
  const deletionTarget = state?.workspaceInstance?.instanceId || state?.legacyDeletionTarget;
  const running = state?.space.workspaceStatus === "running";
  const pending = Boolean(state?.workspaceOperation) || activeMigration(migration);
  const online = nodes.filter(node => !workspaceDiskNodeUnavailableReason(node));
  const targets = nodes.filter(node => !workspaceNodeUnavailableReason(node) && node.id !== state?.space.runtimeNodeId);
  const unavailable = nodes.filter(node => workspaceDiskNodeUnavailableReason(node));
  const selectedDisk = disks.find(disk => disk.id === diskId);
  const canCreate = diskId === "new" ? online.some(node => node.id === nodeId) : Boolean(selectedDisk && !diskUnavailableReason(selectedDisk, nodes.find(node => node.id === selectedDisk.nodeId)));
  const currentNode = nodes.find(node => node.id === state?.space.runtimeNodeId);
  const nodeIssue = initialized && currentNode ? workspaceNodeUnavailableReason(currentNode) : null;
  const targetItems = useMemo(
    () => targets.map((node) => ({ value: node.id, label: node.name })),
    [targets],
  );
  const diskOptions = useMemo(
    () => [
      { value: "new", label: "创建新数据盘", disabled: false },
      ...disks.map((disk) => {
        const reason = diskUnavailableReason(disk, nodes.find((node) => node.id === disk.nodeId));
        return {
          value: disk.id,
          label: `${disk.name}（${reason ?? "保留文件重建"}）`,
          disabled: Boolean(reason),
        };
      }),
    ],
    [disks, nodes],
  );
  const diskSelectItems = useMemo(
    () => diskOptions.map(({ value, label }) => ({ value, label })),
    [diskOptions],
  );
  const onlineNodeItems = useMemo(
    () => online.map((node) => ({ value: node.id, label: node.name })),
    [online],
  );
  async function action(kind: "create" | "start" | "stop") {
    if (lock.current || !state || pending || loading) return;
    if (kind === "stop" && !await confirm({ title: "停止工作区？", description: "使用工作区的任务会暂时停止，持久文件保留。", confirmLabel: "停止" })) return;
    lock.current = true; setBusy(true); setError("");
    try {
      if (kind === "create") {
        let selected = selectedDisk;
        if (diskId === "new") {
          selected = (await createWorkspaceDisk(spaceId, "工作区数据", nodeId)).disk;
          setDiskId(selected.id);
        }
        if (!selected || selected.state !== "available") throw new Error("数据盘尚未确认创建完成，请到数据盘页面刷新后重试。");
        await api(`${base}/computer/config`, { method: "PUT", json: { diskId: selected.id, workspaceKind: "container", enableComputer: true } });
      }
      await api(`${base}/computer/${kind === "create" ? "start" : kind}`, { method: "POST", json: {} });
      await load(); await onChanged?.();
    } catch (err) { setError(err instanceof Error ? err.message : "操作失败"); await load().catch(() => {}); }
    finally { lock.current = false; setBusy(false); }
  }
  async function retire() {
    if (!deletion || deletion.base !== base || lock.current) return;
    lock.current = true; setBusy(true); setError("");
    try {
      await api(`${base}/computer`, { method: "DELETE", json: { expectedInstanceId: deletion.instanceId, requestId: deletion.requestId, deleteDisk } });
      setDeletion(null); setTerminal(false); setDiskId("new");
      await load(); await onChanged?.();
    } catch (err) { setError(err instanceof Error ? err.message : "删除请求失败"); await load().catch(() => {}); }
    finally { lock.current = false; setBusy(false); }
  }
  async function migrate() {
    if (lock.current || !target) return;
    lock.current = true; setBusy(true); setError("");
    try {
      const result = await api<{ migration: Migration }>(`${base}/migrations`, { method: "POST", json: { targetNodeId: target } });
      setMigration(result.migration); setMigrating(false); toast.success("迁移已开始");
    } catch (err) { setError(err instanceof Error ? err.message : "迁移失败"); }
    finally { lock.current = false; setBusy(false); }
  }
  return <section className="space-y-4">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p className="text-xs text-muted-foreground">空间主工作区容器，承载代码执行、文件系统与远程桌面。</p>
      <Button size="sm" variant="ghost" nativeButton={false} render={<Link href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/computer?tab=disks`} />}>管理数据盘</Button>
    </div>
    <Dialog open={Boolean(deletion)} onOpenChange={open => { if (!open && !busy) setDeletion(null); }}><DialogContent><DialogHeader><DialogTitle>删除工作区？</DialogTitle><DialogDescription>立即停止平台访问。节点离线时，远端容器可能仍在运行，后台会在节点上线后清理。可以先在其他在线节点用新盘创建工作区。</DialogDescription></DialogHeader>
      {!deletion?.legacy ? (
        <div className="flex items-center gap-2">
          <Checkbox
            id="delete-workspace-disk"
            checked={deleteDisk}
            disabled={busy}
            onCheckedChange={(checked) => setDeleteDisk(Boolean(checked))}
          />
          <Label htmlFor="delete-workspace-disk" className="font-normal">
            同时永久删除数据盘
          </Label>
        </div>
      ) : null}
      <p className="text-sm text-muted-foreground">{deletion?.legacy ? "保留旧工作区文件。平台将撤销访问并记录待核对的远端资源。" : deleteDisk ? diskDeletionDescription : "保留盘中的文件。原节点确认释放后，可以在数据盘页面选择此盘重建。"}</p>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      <DialogFooter><Button variant="outline" disabled={busy} onClick={() => setDeletion(null)}>取消</Button><Button variant="destructive" disabled={busy} onClick={() => void retire()}>{busy ? "正在提交…" : deleteDisk ? "删除工作区和数据盘" : "删除工作区，保留盘"}</Button></DialogFooter>
    </DialogContent></Dialog>
    <Dialog open={migrating} onOpenChange={(open) => { if (!busy) setMigrating(open); }}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>迁移节点</DialogTitle>
          <DialogDescription>
            迁移期间暂停任务，完成后切换到目标节点，源文件保留。
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label htmlFor="workspace-migration">目标节点</Label>
          <Select
            value={target || null}
            items={targetItems}
            disabled={busy || !targetItems.length}
            onValueChange={(value) => setTarget(value ?? "")}
          >
            <SelectTrigger id="workspace-migration" className="w-full">
              <SelectValue placeholder={targetItems.length ? "选择目标节点" : "暂无可用目标节点"} />
            </SelectTrigger>
            <SelectContent>
              {targets.map((node) => (
                <SelectItem key={node.id} value={node.id}>
                  {node.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
        <DialogFooter>
          <Button type="button" variant="outline" disabled={busy} onClick={() => setMigrating(false)}>
            取消
          </Button>
          <Button type="button" disabled={busy || !target} onClick={() => void migrate()}>
            {busy ? "迁移中…" : "迁移"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    {state ? <>
      <div className="space-y-3 rounded-2xl bg-card p-5 shadow-surface-2">
        {initialized ? <>
          <div className="flex flex-wrap items-center justify-between gap-3"><div className="min-w-0"><p className="text-sm font-medium">{pending ? "正在检查工作区" : statusText[state.space.workspaceStatus] ?? "状态待确认"}</p><p className="mt-1 break-words text-xs text-muted-foreground">{nodes.find(node => node.id === state.space.runtimeNodeId)?.name ?? "当前节点不可用"}</p></div>
            <div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={busy} onClick={() => void load().catch(err => setError(String(err)))}>刷新</Button><Button size="sm" variant="outline" disabled={busy || pending || loading} onClick={() => void action(running ? "stop" : "start")}>{busy ? "处理中…" : running ? "停止" : state.space.workspaceStatus === "error" ? "重试" : "启动"}</Button>{!state.workspaceInstance ? <Button size="sm" variant="outline" disabled={busy || pending || loading} onClick={() => { setError(""); setMigrating(true); }}>迁移节点</Button> : null}</div>
          </div>
        </> : <>
          <div className="space-y-2">
            <Label htmlFor="workspace-disk">数据盘</Label>
            <Select
              value={diskId}
              items={diskSelectItems}
              onValueChange={(value) => { if (value) setDiskId(value); }}
            >
              <SelectTrigger id="workspace-disk" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {diskOptions.map((item) => (
                  <SelectItem key={item.value} value={item.value} disabled={item.disabled}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {diskId === "new" && online.length >= 1 ? (
            <div className="space-y-2">
              <Label htmlFor="workspace-node">节点</Label>
              <Select
                value={nodeId || null}
                items={onlineNodeItems}
                onValueChange={(value) => setNodeId(value ?? "")}
              >
                <SelectTrigger id="workspace-node" className="w-full">
                  <SelectValue placeholder="选择节点" />
                </SelectTrigger>
                <SelectContent>
                  {online.map((node) => (
                    <SelectItem key={node.id} value={node.id}>
                      {node.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ) : null}
          {!online.length ? <Button size="sm" variant="outline" nativeButton={false} render={<Link href="/dashboard/runners" />}>连接节点</Button> : <Button size="sm" disabled={busy || !canCreate || pending} onClick={() => void action("create")}>{busy ? "正在创建…" : "创建工作区"}</Button>}
        </>}
        {nodeIssue ? <p role="status" className="break-words text-xs text-muted-foreground">{nodeIssue}</p> : null}
        {!initialized && unavailable.length > 0 ? (
          <div className="space-y-1.5 text-xs text-muted-foreground">
            <ul className="space-y-1">
              {unavailable.map(node => (
                <li key={node.id} className="break-words">
                  {node.name}：{workspaceDiskNodeUnavailableReason(node)}
                </li>
              ))}
            </ul>
            {unavailable.some(node => node.status === "online" && node.capabilities.docker !== true) ? (
              <p className="break-words">
                主工作区为容器隔离环境，需先启动节点上的 Docker（如 OrbStack / Docker Desktop）；如需免 Docker 直接接入宿主机，可前往
                <Link className="mx-1 underline" href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/computer?tab=computers`}>
                  其他电脑
                </Link>
                添加「远程电脑」。
              </p>
            ) : null}
          </div>
        ) : null}
        {migration ? <p role="status" className="break-words text-xs text-muted-foreground">{phaseText[migration.phase ?? ""] ?? (activeMigration(migration) ? "迁移中" : migration.status === "failed" ? "迁移失败" : "迁移已结束")}{migration.message ? ` · ${migration.message}` : ""}{migration.error ? ` · ${migration.error}` : ""}</p> : null}
        {error || state.space.lastError ? <p role="alert" className="break-words text-xs text-destructive">{error || state.space.lastError}</p> : null}
      </div>
      {state.workspaceDisk ? <p className="text-xs text-muted-foreground">数据盘：{state.workspaceDisk.name}，{diskStateText[state.workspaceDisk.state] ?? "状态待确认"}</p> : null}
      {state.workspaceCleanups?.map(job => <div key={job.id} role="status" className="space-y-1 text-sm"><p>旧工作区等待清理{job.deleteDisk ? "，随后删除数据盘" : "，保留数据盘"}。</p><p className="text-xs text-muted-foreground">节点离线时，远端容器可能仍在运行。新工作区可以使用另一块盘。{job.lastError ? ` ${job.lastError}` : ""}</p></div>)}
      {initialized ? <>
        <div className="flex flex-wrap gap-2"><Button size="sm" variant={pane === "desktop" ? "secondary" : "ghost"} onClick={() => setPane("desktop")}>桌面</Button><Button size="sm" variant={pane === "files" ? "secondary" : "ghost"} onClick={() => setPane("files")}>文件</Button><Button size="sm" variant="ghost" disabled={!running || pending} onClick={() => setTerminal(true)}>终端</Button></div>
        {pane === "desktop" ? <WorkspaceDesktop spaceId={spaceId} active={running && !pending && state.space.enableComputer} /> : <div className="h-[65vh] min-h-96"><FilePanel agentId={workspace} fsEnabled={!pending} layout="page" /></div>}
        <WorkspaceTerminalDialog open={terminal} onOpenChange={setTerminal} ticketPath={`${base}/computers/${encodeURIComponent(state.computer.id)}/terminal-ticket`} />
      </> : null}
    </> : error ? <div className="space-y-3"><p role="alert" className="text-sm text-destructive">{error}</p><Button size="sm" variant="outline" onClick={() => setReload(value => value + 1)}>重试</Button></div> : <p className="text-sm text-muted-foreground">正在加载…</p>}
    <div className="flex justify-end border-t pt-4"><Button variant="destructive" disabled={!deletionTarget || busy || loading || activeMigration(migration)} onClick={() => {
      if (!deletionTarget) return;
      setDeleteDisk(false); setError("");
      setDeletion({ instanceId: deletionTarget, requestId: crypto.randomUUID(), legacy: Boolean(state?.legacyDeletionTarget), base });
    }}>删除工作区</Button></div>
  </section>;
}
