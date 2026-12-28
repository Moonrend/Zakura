"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { Loader2, Plus, Settings, Trash2 } from "lucide-react";
import { AgentCard } from "@/components/agent-card";
import { AgentEditSheet } from "@/components/agent-edit-sheet";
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
import { SearchField } from "@/components/ui/search-field";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { api } from "@/lib/api";
import { fetchAgents, type AgentListItem } from "@/lib/agents";
import {
  deleteSpace,
  fetchSpace,
  updateSpace,
  type SpaceItem,
} from "@/lib/spaces";
import { WorkspaceStatus } from "../workspace-status";

const AGENT_KEYS = [
  { name: "name", weight: 3 },
  { name: "slug", weight: 2 },
  { name: "description", weight: 1 },
];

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
      <div className="space-y-3">
        <h1 className="text-xl font-semibold">{notFound ? "未找到该空间" : "空间加载失败"}</h1>
        <Link href="/dashboard/spaces" className="text-sm underline underline-offset-4">
          返回空间列表
        </Link>
      </div>
    );
  }

  return (
    <div className="@container space-y-4">
      <header className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 @2xl:flex">
        <div className="flex min-w-0 flex-1 flex-col items-start @2xl:flex-row @2xl:items-center @2xl:gap-3">
          <h1
            className="max-w-full truncate font-heading text-[28px] font-normal tracking-tight @2xl:text-[34px]"
            title={space.name}
          >
            {space.name}
          </h1>
          <Link
            href={`/dashboard/spaces/${encodeURIComponent(id)}/settings/computer`}
            title="工作区设置"
            className="inline-flex min-h-7 shrink-0 items-center rounded hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          >
            <WorkspaceStatus status={space.workspaceStatus} />
          </Link>
        </div>
        {agents.length > 0 && (
          <SearchField
            value={q}
            onValueChange={setQ}
            placeholder="搜索 Bot"
            className="col-span-2 row-start-2 @2xl:w-48 pointer-coarse:[&_input]:h-10"
          />
        )}
        <div className="flex items-center gap-2">
          <Button
            variant="ghost"
            size="icon"
            className="text-muted-foreground pointer-coarse:size-11"
            aria-label="空间设置"
            title="空间设置"
            onClick={openSettings}
          >
            <Settings />
          </Button>
          <Button className="pointer-coarse:h-11" onClick={() => setCreateOpen(true)}>
            <Plus />
            添加 Bot
          </Button>
        </div>
      </header>

      {filtered.length === 0 ? (
        <p role="status" className="py-8 text-center text-sm text-muted-foreground">
          {agents.length === 0 ? "还没有 Bot" : "没有匹配的 Bot"}
        </p>
      ) : (
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,16rem),1fr))] gap-3">
          {filtered.map((agent) => (
            <li key={agent.id} className="min-w-0">
              <AgentCard agent={agent} onSelect={() => openAgent(agent.id)} />
            </li>
          ))}
        </ul>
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
            空间内的所有 Bot 和数据都将永久删除。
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

      {/* 添加 Bot */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>添加 Bot</DialogTitle>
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
