"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { MoreHorizontal, Plus } from "lucide-react";
import { safeConnectionText } from "@/lib/connection-text";
import {
  EmptyState,
  ListGroup,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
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
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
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

  function openCreate() {
    setError("");
    setCreating(true);
  }

  const empty = data !== null && data.disks.length === 0;

  return (
    <>
      <SettingsSection
        id="disks"
        title="数据盘"
        description="工作区的文件保存在数据盘上。删除工作区时可以保留盘，之后用它重建。"
        plain={!data || empty}
        action={
          data && !empty ? (
            <>
              <Button size="compact" variant="ghost" disabled={busy} onClick={() => void perform(load)}>
                刷新
              </Button>
              <Button size="compact" variant="secondary" leadingIcon={Plus} disabled={busy} onClick={openCreate}>
                新建数据盘
              </Button>
            </>
          ) : null
        }
      >
        {!data ? (
          error ? (
            <SettingsLoadError label="数据盘" error={error} onRetry={() => void perform(load)} />
          ) : (
            <ListSkeleton rows={2} />
          )
        ) : empty ? (
          <ListGroup>
            <EmptyState
              title="暂无数据盘"
              description="创建工作区时会自动新建一块盘，也可以提前创建。"
              action={
                <Button size="compact" variant="secondary" leadingIcon={Plus} disabled={busy} onClick={openCreate}>
                  新建数据盘
                </Button>
              }
            />
            {error ? <p role="alert" className="px-3 pb-3 text-caption text-destructive">{error}</p> : null}
          </ListGroup>
        ) : (
          <>
            {data.disks.map((disk) => {
              const node = nodes.find((item) => item.id === disk.nodeId);
              const online = node?.status === "online";
              const reusable = !diskUnavailableReason(disk, node);
              const canRefresh =
                !disk.nodeRemovedAt &&
                online &&
                ["pending", "available", "attached"].includes(disk.state);
              const canDelete =
                Boolean(disk.nodeRemovedAt) ||
                (disk.state === "available" && !disk.attachedInstanceId);
              const notes: Array<{ text: string; error?: boolean }> = [];
              if (!disk.nodeRemovedAt && (disk.state === "release_pending" || disk.state === "delete_pending")) {
                notes.push({ text: "等待原节点确认旧工作区已停止并释放文件。完成前不能重新使用此盘。" });
              }
              if (disk.lastError) notes.push({ text: disk.lastError, error: true });
              for (const job of data.cleanups.filter((item) => item.diskId === disk.id)) {
                notes.push({
                  text: `${job.deleteDisk ? "盘删除待完成" : "旧工作区清理待完成"}${job.lastError ? `：${job.lastError}` : "，后台自动重试。"}`,
                });
              }
              return (
                <SettingsRow
                  key={disk.id}
                  label={disk.name}
                  description={
                    <>
                      <span className="block">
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
                      </span>
                      <span className="block">
                        {usage(disk.usedBytes)}
                        {disk.sampledAt
                          ? `，采样于 ${new Date(disk.sampledAt).toLocaleString()}`
                          : ""}
                        {diskUsageIsStale(disk, online) && disk.sampledAt
                          ? "（旧数据）"
                          : ""}
                      </span>
                      {notes.map((note) => (
                        <span
                          key={note.text}
                          role={note.error ? undefined : "status"}
                          className={note.error ? "block text-destructive" : "block"}
                        >
                          {note.text}
                        </span>
                      ))}
                    </>
                  }
                >
                  {reusable ? (
                    <Button
                      size="compact"
                      variant="secondary"
                      render={
                        <Link
                          href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/computer?tab=workspace&disk=${encodeURIComponent(disk.id)}`}
                        />
                      }
                    >
                      用于重建
                    </Button>
                  ) : null}
                  <DropdownMenu size="compact">
                    <DropdownTrigger
                      disabled={busy}
                      render={
                        <Button variant="ghost" size="icon-compact" aria-label={`${disk.name} 的更多操作`}>
                          <MoreHorizontal />
                        </Button>
                      }
                    />
                    <DropdownContent align="end">
                      <MenuItem
                        index={0}
                        label={disk.state === "pending" ? "重试创建" : "刷新用量"}
                        disabled={!canRefresh}
                        onSelect={() => void perform(() => refreshWorkspaceDisk(spaceId, disk.id))}
                      />
                      <MenuItem
                        index={1}
                        label="重命名"
                        disabled={disk.state === "delete_pending"}
                        onSelect={() => {
                          setError("");
                          setEditing(disk.id);
                          setDraft(disk.name);
                        }}
                      />
                      <MenuItem
                        index={2}
                        label={disk.nodeRemovedAt ? "移除记录" : "删除"}
                        destructive
                        disabled={!canDelete}
                        onSelect={() => void remove(disk)}
                      />
                    </DropdownContent>
                  </DropdownMenu>
                </SettingsRow>
              );
            })}
            {error ? <p role="alert" className="text-caption text-destructive wrap-anywhere">{error}</p> : null}
          </>
        )}
      </SettingsSection>

      <Dialog
        open={creating}
        onOpenChange={(open) => {
          if (!busy) setCreating(open);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>新建数据盘</DialogTitle>
            <DialogDescription>
              数据盘绑定到所选节点。
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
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
            <Field>
              <FieldLabel htmlFor="disk-name">名称</FieldLabel>
              <Input
                id="disk-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                maxLength={100}
                placeholder="例如：主数据盘"
                autoFocus
                required
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="disk-node">存放节点</FieldLabel>
              <Select
                value={nodeId || undefined}
                disabled={busy || !eligible.length}
                onValueChange={(value) => setNodeId(value ?? "")}
              >
                <SelectTrigger
                  id="disk-node"
                  className="w-full"
                  placeholder={eligible.length ? "选择节点" : "暂无可用节点"}
                />
                <SelectContent>
                  {eligible.map((node, index) => (
                    <SelectItem key={node.id} index={index} value={node.id}>
                      {node.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {unavailable.length > 0 ? (
              <ul className="flex flex-col gap-1 text-caption text-muted-foreground">
                {unavailable.map((node) => (
                  <li key={node.id} className="wrap-anywhere">
                    {node.name}：{diskNodeUnavailableReason(node)}
                  </li>
                ))}
              </ul>
            ) : null}
            {!eligible.length ? (
              <p className="text-caption text-muted-foreground">
                需要在线且支持数据盘的节点。请在
                <Link className="mx-1 text-foreground underline underline-offset-2" href="/dashboard/runners">
                  计算节点
                </Link>
                更新或连接节点。
              </p>
            ) : null}
            {error ? <p role="alert" className="text-caption text-destructive">{error}</p> : null}
            <DialogFooter className="mt-2">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => setCreating(false)}
              >
                取消
              </Button>
              <Button
                type="submit"
                loading={busy}
                disabled={!name.trim() || !nodeId}
              >
                新建数据盘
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
        <DialogContent>
          <DialogHeader>
            <DialogTitle>重命名数据盘</DialogTitle>
            <DialogDescription className="sr-only">
              修改数据盘的显示名称
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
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
            <Field>
              <FieldLabel htmlFor="rename-disk-name">名称</FieldLabel>
              <Input
                id="rename-disk-name"
                value={draft}
                onChange={(event) => setDraft(event.target.value)}
                maxLength={100}
                autoFocus
                required
              />
            </Field>
            {error ? <p role="alert" className="text-caption text-destructive">{error}</p> : null}
            <DialogFooter className="mt-2">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => setEditing(null)}
              >
                取消
              </Button>
              <Button type="submit" loading={busy} disabled={!draft.trim()}>
                保存
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
