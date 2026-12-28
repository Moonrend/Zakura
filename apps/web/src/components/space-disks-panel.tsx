"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { SpaceSettingsSection } from "@/components/space-settings-section";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { listRuntimeNodes, type RuntimeNode } from "@/lib/runners";
import {
  createWorkspaceDisk,
  deleteWorkspaceDisk,
  diskDeletionDescription,
  diskNodeUnavailableReason,
  diskStateText,
  diskUnavailableReason,
  diskUsageIsStale,
  listWorkspaceDisks,
  refreshWorkspaceDisk,
  renameWorkspaceDisk,
  type WorkspaceDisk,
  type WorkspaceDisks,
} from "@/lib/workspace-disks";

function usage(bytes: number | null) {
  if (bytes === null) return "尚未采样";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index++;
  }
  return `${value.toLocaleString(undefined, { maximumFractionDigits: 1 })} ${units[index]}`;
}

export function SpaceDisksPanel({ spaceId }: { spaceId: string }) {
  const [data, setData] = useState<WorkspaceDisks | null>(null);
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [nodeId, setNodeId] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const lock = useRef(false);
  const requests = useRef(new Map<string, string>());
  const { confirm } = useConfirmDialog();

  const load = useCallback(async () => {
    const [next, available] = await Promise.all([
      listWorkspaceDisks(spaceId),
      listRuntimeNodes(),
    ]);
    setData(next);
    setNodes(available);
  }, [spaceId]);

  useEffect(() => {
    let alive = true;
    setData(null);
    setError("");
    setCreating(false);
    setEditing(null);
    requests.current.clear();
    void Promise.all([listWorkspaceDisks(spaceId), listRuntimeNodes()])
      .then(([next, available]) => {
        if (!alive) return;
        setData(next);
        setNodes(available);
        const usable = available.filter((node) => !diskNodeUnavailableReason(node));
        setNodeId(usable.length === 1 ? usable[0].id : "");
      })
      .catch((err) => {
        if (alive) {
          setError(err instanceof Error ? safeConnectionText(err) : "加载数据盘失败");
        }
      });
    return () => {
      alive = false;
    };
  }, [spaceId]);

  const pending = data?.cleanups.some((job) => job.pending) ?? false;

  useEffect(() => {
    if (!pending) return;
    const timer = window.setInterval(() => {
      void load().catch(() => {});
    }, 5000);
    return () => window.clearInterval(timer);
  }, [load, pending]);

  async function perform(action: () => Promise<unknown>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try {
      await action();
      await load();
    } catch (err) {
      setError(err instanceof Error ? safeConnectionText(err) : "操作失败");
      await load().catch(() => {});
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }

  async function remove(disk: WorkspaceDisk) {
    if (
      !(await confirm({
        title: `${disk.nodeRemovedAt ? "移除" : "删除"}“${disk.name}”？`,
        description: disk.nodeRemovedAt
          ? "原节点已删除。只移除平台中的数据盘记录，不会同步或删除远端文件。"
          : diskDeletionDescription,
        confirmLabel: disk.nodeRemovedAt ? "移除盘记录" : "永久删除数据盘",
      }))
    ) {
      return;
    }
    const requestId = requests.current.get(disk.id) ?? crypto.randomUUID();
    requests.current.set(disk.id, requestId);
    await perform(() => deleteWorkspaceDisk(spaceId, disk.id, requestId));
  }

  const eligible = useMemo(
    () => nodes.filter((node) => !diskNodeUnavailableReason(node)),
    [nodes],
  );
  const unavailable = useMemo(
    () => nodes.filter((node) => Boolean(diskNodeUnavailableReason(node))),
    [nodes],
  );
  const eligibleItems = useMemo(
    () => eligible.map((node) => ({ value: node.id, label: node.name })),
    [eligible],
  );

  return (
    <>
      <SpaceSettingsSection
        action={
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void perform(load)}
            >
              刷新
            </Button>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => {
                setError("");
                setCreating(true);
              }}
            >
              新建数据盘
            </Button>
          </div>
        }
      >
        {error ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null}

        {!data ? (
          <p className="text-sm text-muted-foreground">
            {error ? "点击刷新重试。" : "正在加载…"}
          </p>
        ) : data.disks.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            暂无数据盘
          </p>
        ) : (
          <ul className="divide-y border-y">
            {data.disks.map((disk) => {
              const node = nodes.find((item) => item.id === disk.nodeId);
              const online = node?.status === "online";
              const reusable = !diskUnavailableReason(disk, node);
              return (
                <li
                  key={disk.id}
                  className="space-y-2 py-3"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 flex-1 basis-52 space-y-1">
                      <p className="break-words text-sm font-medium">
                        {disk.name}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        {disk.nodeRemovedAt ? (
                          "原节点已删除，已停止同步"
                        ) : (
                          <>
                            {node?.name ?? "原节点不可用"}，
                            {diskStateText[disk.state] ?? "状态待确认"}
                            {!online
                              ? "，节点离线"
                              : disk.state === "available" &&
                                  node?.capabilities.docker !== true
                                ? "（启动节点 Docker 后可用于工作区容器）"
                                : ""}
                          </>
                        )}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        {usage(disk.usedBytes)}
                        {disk.sampledAt
                          ? `，采样于 ${new Date(disk.sampledAt).toLocaleString()}`
                          : ""}
                        {diskUsageIsStale(disk, online) && disk.sampledAt
                          ? "（旧数据）"
                          : ""}
                      </p>
                    </div>
                    <div className="flex flex-wrap gap-1">
                      {reusable ? (
                        <Button
                          size="sm"
                          variant="outline"
                          nativeButton={false}
                          render={
                            <Link
                              href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/computer?tab=workspace&disk=${encodeURIComponent(disk.id)}`}
                            />
                          }
                        >
                          用于重建
                        </Button>
                      ) : null}
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={
                          busy ||
                          Boolean(disk.nodeRemovedAt) ||
                          !online ||
                          !["pending", "available", "attached"].includes(
                            disk.state,
                          )
                        }
                        onClick={() =>
                          void perform(() => refreshWorkspaceDisk(spaceId, disk.id))
                        }
                      >
                        {disk.state === "pending" ? "重试创建" : "刷新用量"}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={busy || disk.state === "delete_pending"}
                        onClick={() => {
                          setError("");
                          setEditing(disk.id);
                          setDraft(disk.name);
                        }}
                      >
                        改名
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={
                          busy ||
                          (!disk.nodeRemovedAt &&
                            (disk.state !== "available" ||
                              Boolean(disk.attachedInstanceId)))
                        }
                        onClick={() => void remove(disk)}
                      >
                        {disk.nodeRemovedAt ? "移除记录" : "删除"}
                      </Button>
                    </div>
                  </div>
                  {!disk.nodeRemovedAt &&
                  (disk.state === "release_pending" ||
                    disk.state === "delete_pending") ? (
                    <p role="status" className="text-xs text-muted-foreground">
                      等待原节点确认旧工作区已停止并释放文件。完成前不能重新使用此盘。
                    </p>
                  ) : null}
                  {disk.lastError ? (
                    <p className="break-words text-xs text-destructive">
                      {disk.lastError}
                    </p>
                  ) : null}
                  {data.cleanups
                    .filter((job) => job.diskId === disk.id)
                    .map((job) => (
                      <p
                        key={job.id}
                        role="status"
                        className="break-words text-xs text-muted-foreground"
                      >
                        {job.deleteDisk ? "盘删除待完成" : "旧工作区清理待完成"}
                        {job.lastError
                          ? `：${job.lastError}`
                          : "，后台自动重试。"}
                      </p>
                    ))}
                </li>
              );
            })}
          </ul>
        )}
      </SpaceSettingsSection>

      <Dialog
        open={creating}
        onOpenChange={(open) => {
          if (!busy) setCreating(open);
        }}
      >
        <DialogContent className="rounded-[6px] shadow-none overflow-y-auto [overflow-wrap:anywhere] sm:max-w-md">
          <DialogHeader>
            <DialogTitle>新建数据盘</DialogTitle>
            <DialogDescription>
              数据盘绑定到所选节点。
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault();
              if (!name.trim() || !nodeId) return;
              void perform(async () => {
                await createWorkspaceDisk(spaceId, name.trim(), nodeId);
                setCreating(false);
                setName("");
              });
            }}
          >
            <div className="space-y-2">
              <Label htmlFor="disk-name">名称</Label>
              <Input
                id="disk-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                maxLength={100}
                placeholder="例如：主数据盘"
                autoFocus
                required
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="disk-node">存放节点</Label>
              <Select
                value={nodeId || null}
                items={eligibleItems}
                disabled={busy || !eligibleItems.length}
                onValueChange={(value) => setNodeId(value ?? "")}
              >
                <SelectTrigger id="disk-node" className="w-full">
                  <SelectValue
                    placeholder={eligibleItems.length ? "选择节点" : "暂无可用节点"}
                  />
                </SelectTrigger>
                <SelectContent>
                  {eligible.map((node) => (
                    <SelectItem key={node.id} value={node.id}>
                      {node.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {unavailable.length > 0 ? (
              <ul className="space-y-1 text-xs text-muted-foreground">
                {unavailable.map((node) => (
                  <li key={node.id} className="break-words">
                    {node.name}：{diskNodeUnavailableReason(node)}
                  </li>
                ))}
              </ul>
            ) : null}
            {!eligible.length ? (
              <p className="text-xs text-muted-foreground">
                需要在线且支持数据盘的节点。请在
                <Link className="mx-1 underline" href="/dashboard/runners">
                  计算节点
                </Link>
                更新或连接节点。
              </p>
            ) : null}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={busy}
                onClick={() => setCreating(false)}
              >
                取消
              </Button>
              <Button
                type="submit"
                disabled={busy || !name.trim() || !nodeId}
              >
                {busy ? "创建中…" : "创建"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(editing)}
        onOpenChange={(open) => {
          if (!open && !busy) setEditing(null);
        }}
      >
        <DialogContent className="rounded-[6px] shadow-none overflow-y-auto [overflow-wrap:anywhere] sm:max-w-md">
          <DialogHeader>
            <DialogTitle>重命名数据盘</DialogTitle>
            <DialogDescription className="sr-only">
              修改数据盘的显示名称
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault();
              if (!editing || !draft.trim()) return;
              const targetId = editing;
              void perform(async () => {
                await renameWorkspaceDisk(spaceId, targetId, draft.trim());
                setEditing(null);
              });
            }}
          >
            <div className="space-y-2">
              <Label htmlFor="rename-disk-name">名称</Label>
              <Input
                id="rename-disk-name"
                aria-label="数据盘名称"
                value={draft}
                onChange={(event) => setDraft(event.target.value)}
                maxLength={100}
                autoFocus
                required
              />
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={busy}
                onClick={() => setEditing(null)}
              >
                取消
              </Button>
              <Button type="submit" disabled={busy || !draft.trim()}>
                {busy ? "保存中…" : "保存"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
