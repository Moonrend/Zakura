"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { AnimatePresence, motion } from "framer-motion";
import { toast } from "sonner";
import { Loader2, Plus, Trash2 } from "lucide-react";
import { AgentCard } from "@/components/agent-card";
import { AgentEditSheet } from "@/components/agent-edit-sheet";
import { SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { Empty, EmptyDescription, EmptyTitle } from "@/components/ui/empty";
import { FluidList } from "@/components/ui/fluid-hover";
import { NoSearchResult, SearchField } from "@/components/ui/search-field";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { api } from "@/lib/api";
import { fetchAgents, type AgentListItem } from "@/lib/agents";
import {
  deleteSpace,
  fetchSpace,
  updateSpace,
  type SpaceItem,
} from "@/lib/spaces";
import { cn } from "@/lib/utils";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

const AGENT_KEYS = [
  { name: "name", weight: 3 },
  { name: "slug", weight: 2 },
  { name: "description", weight: 1 },
];

function spaceWorkspaceView(status: string): {
  label: "运行中" | "启动中" | "已停止" | "异常";
  toneClass: string;
} {
  switch (status) {
    case "running":
    case "ready":
      return { label: "运行中", toneClass: "text-success" };
    case "starting":
    case "provisioning":
      return { label: "启动中", toneClass: "text-warning" };
    case "error":
    case "failed":
      return { label: "异常", toneClass: "text-destructive" };
    default:
      return { label: "已停止", toneClass: "text-muted-foreground" };
  }
}

function SpaceDetailPageContent() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();
  const urlAgentId = searchParams.get("agent");

  const [space, setSpace] = useState<SpaceItem | null>(null);
  const [agents, setAgents] = useState<AgentListItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [q, setQ] = useState("");
  const filtered = useFuzzySearch(agents, q, { keys: AGENT_KEYS });
  const [createOpen, setCreateOpen] = useState(false);
  const [agentName, setAgentName] = useState("");
  const [createBusy, setCreateBusy] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [editName, setEditName] = useState("");
  const [editDesc, setEditDesc] = useState("");
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [editingAgentId, setEditingAgentId] = useState<string | null>(urlAgentId);

  useEffect(() => {
    setEditingAgentId(urlAgentId);
  }, [urlAgentId]);

  const openAgent = useCallback(
    (targetAgentId: string) => {
      setEditingAgentId(targetAgentId);
      router.replace(
        `/dashboard/spaces/${encodeURIComponent(id)}?agent=${encodeURIComponent(targetAgentId)}`,
        { scroll: false },
      );
    },
    [id, router],
  );

  const closeAgent = useCallback(() => {
    setEditingAgentId(null);
    if (searchParams.get("agent")) {
      router.replace(`/dashboard/spaces/${encodeURIComponent(id)}`, {
        scroll: false,
      });
    }
  }, [id, router, searchParams]);

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const [s, agentRows] = await Promise.all([fetchSpace(id), fetchAgents()]);
        setSpace(s);
        setAgents(agentRows.filter((a) => a.spaceId === s.id));
      } catch (err) {
        const status = (err as { status?: number }).status;
        if (status === 404) setNotFound(true);
        else toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [id],
  );

  useEffect(() => {
    void load();
  }, [load]);

  function openSettings() {
    if (!space) return;
    setEditName(space.name);
    setEditDesc(space.description);
    setSettingsOpen(true);
  }

  async function saveSettings() {
    if (!space || !editName.trim()) {
      toast.error("请填写名称");
      return;
    }
    setBusy(true);
    try {
      const updated = await updateSpace(space.id, {
        name: editName.trim(),
        description: editDesc.trim(),
      });
      setSpace(updated);
      setSettingsOpen(false);
      toast.success("已保存");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function removeSpace() {
    if (!space) return;
    setBusy(true);
    try {
      await deleteSpace(space.id);
      router.push("/dashboard/spaces");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  async function createAgent() {
    if (!agentName.trim()) {
      toast.error("请填写名称");
      return;
    }
    setCreateBusy(true);
    try {
      const res = await api<AgentListItem>("/api/agents", {
        method: "POST",
        json: { name: agentName.trim(), spaceId: id, createApiKey: false },
      });
      setCreateOpen(false);
      setAgentName("");
      await load(true);
      openAgent(res.id);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCreateBusy(false);
    }
  }

  if (loading) return <PageLoading />;
  if (notFound || !space) {
    return (
      <div className="settings-page">
        <SettingsHeader title="Space" />
        <Empty title="未找到该空间">
          <EmptyTitle>未找到该空间</EmptyTitle>
          <EmptyDescription>可能已被删除</EmptyDescription>
        </Empty>
      </div>
    );
  }

  const workspaceView = spaceWorkspaceView(space.workspaceStatus);

  return (
    <div className="settings-page">
      <SettingsHeader
        title={space.name}
        description={
          <>
            {space.description ? (
              <>
                <span>{space.description}</span>
                <span aria-hidden="true" className="mx-1.5 text-muted-foreground/50">
                  ·
                </span>
              </>
            ) : null}
            <Link
              href={`/dashboard/spaces/${encodeURIComponent(id)}/settings/computer`}
              className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline"
            >
              <span>工作区：</span>
              <span className={workspaceView.toneClass}>
                {workspaceView.label}
              </span>
            </Link>
          </>
        }
        actions={
          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={openSettings}>
              空间设置
            </Button>
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <Plus />
              添加 Agent
            </Button>
          </div>
        }
      />

      {agents.length === 0 ? (
        <div className="flex flex-col items-center justify-center py-24">
          <div className="mb-5 flex size-12 items-center justify-center rounded-xl bg-muted">
            <Plus className="size-5 text-muted-foreground" strokeWidth={1.5} />
          </div>
          <p className="text-base font-medium">还没有 Agent</p>
          <p className="mx-auto mt-1.5 max-w-xs text-center text-sm text-muted-foreground">
            创建第一个 Agent，共享本空间的工具、技能与工作区。
          </p>
          <Button size="sm" className="mt-6" onClick={() => setCreateOpen(true)}>
            <Plus />
            添加 Agent
          </Button>
        </div>
      ) : (
        <div className="space-y-5">
          {agents.length > 4 ? (
            <SearchField
              value={q}
              onValueChange={setQ}
              placeholder="搜索名称、slug 或描述"
              className="max-w-sm"
            />
          ) : null}
          {filtered.length === 0 ? (
            <NoSearchResult query={q} />
          ) : (
            <FluidList
              axis="xy"
              gapClick={false}
              className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
              highlightClassName="rounded-2xl"
            >
              <AnimatePresence initial={false}>
                {filtered.map((a) => (
                  <motion.div
                    key={a.id}
                    layout
                    initial={{ opacity: 0, scale: 0.96, y: 6 }}
                    animate={{ opacity: 1, scale: 1, y: 0 }}
                    exit={{
                      opacity: 0,
                      scale: 0.96,
                      transition: { duration: 0.14 },
                    }}
                    transition={{
                      duration: 0.2,
                      ease: FLUID_EASE,
                      layout: {
                        type: "spring",
                        stiffness: 460,
                        damping: 36,
                        mass: 0.7,
                      },
                    }}
                    className="h-full"
                  >
                    <AgentCard
                      agent={a}
                      onSelect={(item) => openAgent(item.id)}
                    />
                  </motion.div>
                ))}
              </AnimatePresence>
            </FluidList>
          )}
        </div>
      )}

      <AgentEditSheet
        agentId={editingAgentId}
        spaceId={space.id}
        open={Boolean(editingAgentId)}
        onOpenChange={(open) => {
          if (!open) closeAgent();
        }}
        onUpdated={(patch) => {
          if (!editingAgentId) return;
          setAgents((prev) =>
            prev.map((a) => (a.id === editingAgentId ? { ...a, ...patch } : a)),
          );
        }}
        onDeleted={(deletedId) => {
          setAgents((prev) => prev.filter((a) => a.id !== deletedId));
          closeAgent();
        }}
      />

      {/* 设置 Dialog */}
      <Dialog open={settingsOpen} onOpenChange={setSettingsOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>空间设置</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="space-edit-name">名称</Label>
              <Input
                id="space-edit-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="space-edit-desc">描述</Label>
              <Textarea
                id="space-edit-desc"
                value={editDesc}
                onChange={(e) => setEditDesc(e.target.value)}
                rows={3}
              />
            </div>
            <DialogFooter className="items-center justify-between gap-2 sm:justify-between">
              <Button
                size="sm"
                variant="destructive"
                onClick={() => setDeleteOpen(true)}
              >
                <Trash2 />
                删除空间
              </Button>
              <Button disabled={busy} onClick={() => void saveSettings()}>
                {busy ? <Loader2 className="animate-spin" /> : null}
                保存
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>

      {/* 删除确认 */}
      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>删除空间？</DialogTitle>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">
            将级联删除空间内的所有 Agent 及其数据，此操作不可撤销。
          </p>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteOpen(false)}>
              取消
            </Button>
            <Button variant="destructive" disabled={busy} onClick={() => void removeSpace()}>
              {busy ? <Loader2 className="animate-spin" /> : null}
              确认删除
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 添加 Agent */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>添加 Agent</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="agent-create-name">名称</Label>
              <Input
                id="agent-create-name"
                value={agentName}
                onChange={(e) => setAgentName(e.target.value)}
                placeholder="例如 research-bot"
                autoFocus
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !createBusy) void createAgent();
                }}
              />
            </div>
            <DialogFooter>
              <Button className="w-full" disabled={createBusy} onClick={() => void createAgent()}>
                {createBusy ? <Loader2 className="animate-spin" /> : null}
                {createBusy ? "创建中…" : "创建"}
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export default function SpaceDetailPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceDetailPageContent />
    </Suspense>
  );
}
