"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { SettingsRow, SettingsSection } from "@/components/settings-shell";
import { safeConnectionText } from "@/lib/connection-text";
import { apiErrorCode, computerErrorMessage } from "@/lib/session-resources";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { createWorkspaceDisk, diskDeletionDescription, diskStateText, diskUnavailableReason, listWorkspaceDisks, workspaceDiskNodeUnavailableReason, type WorkspaceDisk, type WorkspaceInstance, type WorkspaceCleanup } from "@/lib/workspace-disks";
import { api } from "@/lib/api";
import { listRuntimeNodes, workspaceNodeUnavailableReason, type RuntimeNode } from "@/lib/runners";
import { WorkspaceDesktop } from "@/components/workspace-desktop";
import { FilePanel } from "@/components/chat/file-panel";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { WorkspaceResources, availableResources, resourceSummary, standardResources, type Resources } from "@/components/workspace-resources";

type ServerState = {
  resources?: Resources | null;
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
  const canManage = usePermissions().can("computers.manage");
  const base = `/api/spaces/${encodeURIComponent(spaceId)}`;
  const [loading, setLoading] = useState(false);
  const [reload, setReload] = useState(0);
  const [state, setState] = useState<ServerState | null>(null);
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [nodeId, setNodeId] = useState("");
  const [resources, setResources] = useState(standardResources);
  const [editing, setEditing] = useState<string | null>(null);
  const [resizeError, setResizeError] = useState("");
  useEffect(() => { setEditing(null); setResources(standardResources); }, [spaceId]);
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
  const [pane, setPane] = useState<"none" | "desktop" | "files">("none");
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
      }).catch(err => { if (alive) setError(err instanceof Error ? safeConnectionText(err) : "刷新失败"); });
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
  const resourceNode = initialized ? currentNode : nodes.find(node => node.id === (selectedDisk?.nodeId ?? nodeId));
  const limits = availableResources(resources, resourceNode) ? resources : standardResources;
  async function resize() {
    if (!editing || lock.current || pending || editing !== state?.workspaceInstance?.instanceId) return;
    lock.current = true; setBusy(true); setResizeError("");
    try {
      await api(`${base}/computer/resources`, { method: "PUT", json: { expectedInstanceId: editing, resources: limits } });
      await load(); setEditing(null); setError("");
    } catch (err) { setResizeError(err instanceof Error ? safeConnectionText(err) : "调整资源失败"); }
    finally { lock.current = false; setBusy(false); }
  }
  const nodeIssue = initialized && currentNode ? workspaceNodeUnavailableReason(currentNode) : null;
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
        await api(`${base}/computer/config`, { method: "PUT", json: { diskId: selected.id, workspaceKind: "container", enableComputer: true, resources: limits } });
      }
      await api(`${base}/computer/${kind === "create" ? "start" : kind}`, { method: "POST", json: {} });
      await load(); await onChanged?.();
    } catch (err) { setError(apiErrorCode(err) ? computerErrorMessage(err, "操作失败") : err instanceof Error ? safeConnectionText(err) : "操作失败"); await load().catch(() => {}); }
    finally { lock.current = false; setBusy(false); }
  }
  async function retire() {
    if (!deletion || deletion.base !== base || lock.current) return;
    lock.current = true; setBusy(true); setError("");
    try {
      await api(`${base}/computer`, { method: "DELETE", json: { expectedInstanceId: deletion.instanceId, requestId: deletion.requestId, deleteDisk } });
      setDeletion(null); setTerminal(false); setDiskId("new");
      await load(); await onChanged?.();
    } catch (err) { setError(err instanceof Error ? safeConnectionText(err) : "删除请求失败"); await load().catch(() => {}); }
    finally { lock.current = false; setBusy(false); }
  }
  async function migrate() {
    if (lock.current || !target) return;
    lock.current = true; setBusy(true); setError("");
    try {
      const result = await api<{ migration: Migration }>(`${base}/migrations`, { method: "POST", json: { targetNodeId: target } });
      setMigration(result.migration); setMigrating(false);
    } catch (err) { setError(err instanceof Error ? safeConnectionText(err) : "迁移失败"); }
    finally { lock.current = false; setBusy(false); }
  }
  const statusLabel = pending ? "正在检查工作区" : statusText[state?.space.workspaceStatus ?? ""] ?? "状态待确认";
  const nodeName = nodes.find(node => node.id === state?.space.runtimeNodeId)?.name ?? "当前节点不可用";
  const shownError = error || state?.space.lastError;

  return <>
    <SettingsSection
      id="workspace"
      title="主工作区"
      description={canManage ? "未指定电脑的对话都在这里运行，默认文件系统、ACP 与技能也在这里。" : `未指定电脑的对话都在这里运行。${permissionNeededText("computers.manage")}`}
      action={state ? <Button variant="ghost" size="compact" disabled={busy || loading} onClick={() => void load().catch(err => setError(String(err)))}>刷新</Button> : null}
    >
      {!state ? (
        error ? (
          <div role="alert" className="flex flex-wrap items-center gap-3 text-body">
            <span className="min-w-0 text-destructive">{error}</span>
            <Button variant="secondary" size="compact" onClick={() => setReload(value => value + 1)}>重试</Button>
          </div>
        ) : (
          <div role="status" className="wait-reveal flex min-h-12 flex-col justify-center gap-1.5">
            <span className="sr-only">正在加载</span>
            <div className="h-3.5 w-24 rounded-[4px] bg-hover" />
            <div className="h-3 w-48 rounded-[4px] bg-hover" />
          </div>
        )
      ) : initialized ? (
        <>
          <SettingsRow label={statusLabel} description={nodeIssue ? `${nodeName}，${nodeIssue}` : nodeName}>
            {!state.workspaceInstance ? (
              <Button variant="ghost" size="compact" disabled={busy || pending || loading || !canManage} onClick={() => { setError(""); setMigrating(true); }}>迁移节点</Button>
            ) : null}
            <Button
              variant="secondary"
              size="compact"
              loading={busy && !deletion && !migrating}
              disabled={pending || loading || !canManage}
              onClick={() => void action(running ? "stop" : "start")}
            >
              {running ? "停止" : state.space.workspaceStatus === "error" ? "重试" : "启动"}
            </Button>
          </SettingsRow>
          {state.workspaceDisk ? (
            <SettingsRow label="数据盘" description={`${state.workspaceDisk.name}，${diskStateText[state.workspaceDisk.state] ?? "状态待确认"}`} />
          ) : null}
          {state.workspaceInstance && state.space.workspaceKind === "container" ? (
            <SettingsRow label="资源限制" description={state.resources ? resourceSummary(state.resources) : "使用节点默认配置"}>
              <Button size="compact" variant="secondary" disabled={!canManage || busy || loading} onClick={() => {
                setResources(state.resources ?? { ...standardResources, storageGiB: 0 });
                setResizeError(""); setEditing(state.workspaceInstance!.instanceId);
              }}>调整资源</Button>
            </SettingsRow>
          ) : null}
          {migration ? (
            <SettingsRow
              label="迁移"
              description={<span role="status">{phaseText[migration.phase ?? ""] ?? (activeMigration(migration) ? "迁移中" : migration.status === "failed" ? "迁移失败" : "迁移已结束")}{migration.message ? `：${migration.message}` : ""}{migration.error ? `。${migration.error}` : ""}</span>}
            />
          ) : null}
          {state.workspaceCleanups?.map(job => (
            <SettingsRow
              key={job.id}
              label={`旧工作区等待清理${job.deleteDisk ? "，随后删除数据盘" : "，保留数据盘"}`}
              description={<span role="status">节点离线时，远端容器可能仍在运行。新工作区可以使用另一块盘。{job.lastError ? ` ${job.lastError}` : ""}</span>}
            />
          ))}
          <SettingsRow label="桌面" description="查看并操作工作区的图形桌面。">
            <Button variant="secondary" size="compact" onClick={() => setPane(pane === "desktop" ? "none" : "desktop")}>
              {pane === "desktop" ? "关闭桌面" : "打开桌面"}
            </Button>
          </SettingsRow>
          {pane === "desktop" ? (
            <div>
              <WorkspaceDesktop spaceId={spaceId} active={running && !pending && state.space.enableComputer} />
            </div>
          ) : null}
          <SettingsRow label="文件" description="浏览、上传和下载工作区里的文件。">
            <Button variant="secondary" size="compact" onClick={() => setPane(pane === "files" ? "none" : "files")}>
              {pane === "files" ? "收起文件" : "打开文件"}
            </Button>
          </SettingsRow>
          {pane === "files" ? (
            <div className="h-[65vh] min-h-96">
              <FilePanel agentId={workspace} fsEnabled={!pending} layout="page" />
            </div>
          ) : null}
          <SettingsRow label="终端" description={running ? "在工作区里打开一个命令行。" : "工作区运行后可用。"}>
            <Button variant="secondary" size="compact" disabled={!running || pending} onClick={() => setTerminal(true)}>打开终端</Button>
          </SettingsRow>
        </>
      ) : (
        <>
          <SettingsRow label="数据盘" description="新建一块盘，或选择保留了文件的旧盘重建。" htmlFor="workspace-disk">
            <Select value={diskId} onValueChange={(value) => { if (value) setDiskId(value); }}>
              <SelectTrigger id="workspace-disk" aria-label="数据盘" className="w-60 max-w-full" />
              <SelectContent>
                {diskOptions.map((item, index) => (
                  <SelectItem key={item.value} index={index} value={item.value} disabled={item.disabled}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingsRow>
          {diskId === "new" && online.length >= 1 ? (
            <SettingsRow label="节点" description="工作区容器和新数据盘所在的计算节点。" htmlFor="workspace-node">
              <Select value={nodeId || undefined} onValueChange={(value) => setNodeId(value ?? "")}>
                <SelectTrigger id="workspace-node" aria-label="节点" placeholder="选择节点" className="w-60 max-w-full" />
                <SelectContent>
                  {online.map((node, index) => (
                    <SelectItem key={node.id} index={index} value={node.id}>
                      {node.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </SettingsRow>
          ) : null}
          <WorkspaceResources value={limits} onChange={setResources} node={resourceNode} disabled={busy || !canManage} usedBytes={selectedDisk?.usedBytes} />
          {unavailable.length > 0 ? (
            <div className="flex flex-col gap-1 text-caption text-muted-foreground">
              <ul className="flex flex-col gap-1">
                {unavailable.map(node => (
                  <li key={node.id} className="wrap-anywhere">
                    {node.name}：{workspaceDiskNodeUnavailableReason(node)}
                  </li>
                ))}
              </ul>
              {unavailable.some(node => node.status === "online" && node.capabilities.docker !== true) ? (
                <p className="wrap-anywhere">
                  请先启动节点上的 Docker。要直接连接宿主机，请在
                  <Link className="mx-1 text-foreground underline underline-offset-2" href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/computer?tab=computers`}>
                    其他电脑
                  </Link>
                  添加「远程电脑」。
                </p>
              ) : null}
            </div>
          ) : null}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {!online.length ? (
              <Button variant="secondary" render={<Link href="/dashboard/runners" />}>连接节点</Button>
            ) : (
              <Button loading={busy} disabled={!canCreate || pending || !canManage} onClick={() => void action("create")}>创建工作区</Button>
            )}
          </div>
        </>
      )}
      {state && shownError ? <p role="alert" className="text-caption text-destructive wrap-anywhere">{shownError}</p> : null}
      <Dialog open={!!editing && editing === state?.workspaceInstance?.instanceId} onOpenChange={open => { if (!open && !busy) setEditing(null); }}>
        <DialogContent>
          <DialogHeader><DialogTitle>调整工作区资源</DialogTitle><DialogDescription>保留当前容器和数据盘。降低内存可能中断进程，数据盘不能缩至已用空间以下。</DialogDescription></DialogHeader>
          <WorkspaceResources value={limits} onChange={setResources} node={resourceNode} disabled={busy} usedBytes={state?.workspaceDisk?.usedBytes} />
          {(pending || nodeIssue) && <p className="text-caption text-muted-foreground">{nodeIssue || "工作区正在使用中，操作结束后可保存更改。"}</p>}
          {resizeError && <p role="alert" className="text-caption text-destructive wrap-anywhere">{resizeError}</p>}
          <DialogFooter>
            <Button variant="ghost" disabled={busy} onClick={() => setEditing(null)}>取消</Button>
            <Button loading={busy} disabled={!canManage || pending || !!nodeIssue} onClick={() => void resize()}>保存更改</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {deletionTarget ? (
        <SettingsRow label="删除工作区" description="停止平台访问，可选择保留数据盘以便重建。">
          <Button
            variant="destructive"
            size="compact"
            disabled={busy || loading || activeMigration(migration) || !canManage}
            onClick={() => {
              setDeleteDisk(false); setError("");
              setDeletion({ instanceId: deletionTarget, requestId: crypto.randomUUID(), legacy: Boolean(state?.legacyDeletionTarget), base });
            }}
          >
            删除工作区
          </Button>
        </SettingsRow>
      ) : null}
    </SettingsSection>

    {state && initialized ? (
      <WorkspaceTerminalDialog open={terminal} onOpenChange={setTerminal} ticketPath={`${base}/computers/${encodeURIComponent(state.computer.id)}/terminal-ticket`} />
    ) : null}

    <Dialog open={Boolean(deletion)} onOpenChange={open => { if (!open && !busy) setDeletion(null); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>删除工作区？</DialogTitle>
          <DialogDescription>立即停止平台访问。节点离线时，远端容器可能仍在运行，后台会在节点上线后清理。</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          {!deletion?.legacy ? (
            <Field orientation="horizontal">
              <Checkbox
                id="delete-workspace-disk"
                checked={deleteDisk}
                disabled={busy}
                onCheckedChange={(checked) => setDeleteDisk(checked)}
              />
              <FieldLabel htmlFor="delete-workspace-disk">同时永久删除数据盘</FieldLabel>
            </Field>
          ) : null}
          <p className="text-caption text-muted-foreground">{deletion?.legacy ? "保留旧工作区文件。平台将撤销访问并记录待核对的远端资源。" : deleteDisk ? diskDeletionDescription : "保留盘中的文件。原节点确认释放后，可以在数据盘中选择此盘重建。"}</p>
          {error ? <p role="alert" className="text-caption text-destructive">{error}</p> : null}
        </div>
        <DialogFooter>
          <Button variant="secondary" disabled={busy} onClick={() => setDeletion(null)}>取消</Button>
          <Button variant="destructive" loading={busy} onClick={() => void retire()}>{deleteDisk ? "删除工作区和数据盘" : "删除工作区"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog open={migrating} onOpenChange={(open) => { if (!busy) setMigrating(open); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>迁移节点</DialogTitle>
          <DialogDescription>
            迁移期间暂停任务，完成后切换到目标节点，源文件保留。
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field>
            <FieldLabel htmlFor="workspace-migration">目标节点</FieldLabel>
            <Select value={target || undefined} disabled={busy || !targets.length} onValueChange={(value) => setTarget(value ?? "")}>
              <SelectTrigger id="workspace-migration" placeholder={targets.length ? "选择目标节点" : "暂无可用目标节点"} className="w-full" />
              <SelectContent>
                {targets.map((node, index) => (
                  <SelectItem key={node.id} index={index} value={node.id}>
                    {node.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          {error ? <p role="alert" className="text-caption text-destructive">{error}</p> : null}
        </div>
        <DialogFooter>
          <Button type="button" variant="secondary" disabled={busy} onClick={() => setMigrating(false)}>
            取消
          </Button>
          <Button type="button" loading={busy} disabled={!target} onClick={() => void migrate()}>
            迁移
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
}
