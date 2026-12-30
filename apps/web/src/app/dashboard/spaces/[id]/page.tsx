"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { Plus } from "lucide-react";
import { AgentCard } from "@/components/agent-card";
import { AgentEditSheet } from "@/components/agent-edit-sheet";
import {
  EmptyState,
  ListGroup,
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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
  const { confirm } = useConfirmDialog();
  const { can } = usePermissions();
  const canAgents = can("agents.manage");
  const canEdit = can("spaces.manage");
  const canDelete = can("spaces.delete");

  const [space, setSpace] = useState<SpaceItem | null>(null);
  const [agents, setAgents] = useState<AgentListItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [q, setQ] = useState("");
  const filtered = useFuzzySearch(agents, q, { keys: AGENT_KEYS });
  const [createOpen, setCreateOpen] = useState(false);
  const [agentName, setAgentName] = useState("");
  const [createBusy, setCreateBusy] = useState(false);
  const [createError, setCreateError] = useState("");
  const [editName, setEditName] = useState("");
  const [editDesc, setEditDesc] = useState("");
  const [saveError, setSaveError] = useState("");
  const [deleteError, setDeleteError] = useState("");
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
        setEditName(s.name);
        setEditDesc(s.description);
        setAgents(agentRows.filter((a) => a.spaceId === s.id));
        setLoadError("");
      } catch (err) {
        const status = (err as { status?: number }).status;
        if (status === 404) setNotFound(true);
        else setLoadError(err instanceof Error ? err.message : String(err));
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [id],
  );

  useEffect(() => {
    void load();
  }, [load]);

  const profileDirty = Boolean(space) && (editName !== space?.name || editDesc !== space?.description);

  async function saveSettings(event: React.FormEvent) {
    event.preventDefault();
    if (!space || busy) return;
    if (!editName.trim()) {
      setSaveError("请填写名称");
      return;
    }
    setBusy(true);
    setSaveError("");
    try {
      const updated = await updateSpace(space.id, {
        name: editName.trim(),
        description: editDesc.trim(),
      });
      setSpace(updated);
      setEditName(updated.name);
      setEditDesc(updated.description);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function removeSpace() {
    if (!space) return;
    const ok = await confirm({
      title: `删除「${space.name}」？`,
      description: "空间内的所有 Bot 和数据都将永久删除。",
      confirmLabel: "删除空间",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    setDeleteError("");
    try {
      await deleteSpace(space.id);
      router.push("/dashboard/spaces");
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  async function createAgent(event: React.FormEvent) {
    event.preventDefault();
    if (!agentName.trim() || createBusy) return;
    setCreateBusy(true);
    setCreateError("");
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
      setCreateError(err instanceof Error ? err.message : String(err));
    } finally {
      setCreateBusy(false);
    }
  }

  function openCreate() {
    setAgentName("");
    setCreateError("");
    setCreateOpen(true);
  }

  if (loading) {
    return (
      <PageShell width="narrow">
        <PageLoading rows={1} className="max-w-48" />
        <ListSkeleton />
      </PageShell>
    );
  }
  if (notFound || !space) {
    return (
      <PageShell width="narrow">
        <PageHeader
          title={notFound ? "未找到该空间" : "空间加载失败"}
          back={{ href: "/dashboard/spaces", label: "空间" }}
        />
        {!notFound && loadError ? (
          <SettingsLoadError label="空间" error={loadError} onRetry={() => void load()} />
        ) : null}
      </PageShell>
    );
  }

  const settingsBase = `/dashboard/spaces/${encodeURIComponent(id)}/settings`;

  return (
    <PageShell width="narrow">
      <PageHeader
        title={space.name}
        description={space.description || undefined}
        actions={
          canAgents ? (
            <Button leadingIcon={Plus} onClick={openCreate}>
              添加 Bot
            </Button>
          ) : null
        }
      />

      <SettingsSection title="Bot" plain>
        <div className="flex flex-col gap-3">
          {agents.length > 8 ? (
            <SearchField value={q} onValueChange={setQ} placeholder="搜索 Bot" className="max-w-64" />
          ) : null}
          <ListGroup aria-label="Bot">
            {agents.length === 0 ? (
              <EmptyState
                title="还没有 Bot"
                description={canAgents ? "添加一个 Bot，就能在聊天里使用这个空间的工作区和插件。" : permissionNeededText("agents.manage")}
                action={canAgents ? <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={openCreate}>添加 Bot</Button> : undefined}
              />
            ) : filtered.length === 0 ? (
              <EmptyState title="没有匹配的 Bot" />
            ) : (
              filtered.map((agent) => (
                <AgentCard key={agent.id} agent={agent} onSelect={() => openAgent(agent.id)} />
              ))
            )}
          </ListGroup>
        </div>
      </SettingsSection>

      <SettingsSection title="工作区">
        <SettingsRow label="状态" description="Bot 执行命令和读写文件的地方。">
          <WorkspaceStatus status={space.workspaceStatus} />
          <Button variant="secondary" size="compact" render={<Link href={`${settingsBase}/computer`} />}>
            管理
          </Button>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="基本信息" description={canEdit ? undefined : permissionNeededText("spaces.manage")}>
        <form onSubmit={(event) => void saveSettings(event)} className="flex flex-col">
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="space-edit-name">名称</FieldLabel>
              <Input
                id="space-edit-name"
                disabled={!canEdit}
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="space-edit-desc">描述</FieldLabel>
              <Textarea
                id="space-edit-desc"
                disabled={!canEdit}
                value={editDesc}
                onChange={(e) => setEditDesc(e.target.value)}
                rows={2}
              />
            </Field>
          </div>
          {saveError ? <p role="alert" className="mt-3 text-caption text-destructive">{saveError}</p> : null}
          <SettingsFooter className="mt-4">
            <Button type="submit" variant="secondary" loading={busy && profileDirty} disabled={!profileDirty || !canEdit}>
              保存
            </Button>
          </SettingsFooter>
        </form>
      </SettingsSection>

      <SettingsSection aria-label="删除空间">
        <SettingsRow
          label="删除空间"
          description={
            deleteError ? (
              <span role="alert" className="text-destructive">{deleteError}</span>
            ) : (
              canDelete ? "永久删除空间内的所有 Bot 和数据。" : permissionNeededText("spaces.delete")
            )
          }
        >
          <Button variant="destructive" size="compact" disabled={busy || !canDelete} onClick={() => void removeSpace()}>
            删除空间
          </Button>
        </SettingsRow>
      </SettingsSection>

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

      <Dialog open={createOpen} onOpenChange={(open) => { if (!createBusy) setCreateOpen(open); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>添加 Bot</DialogTitle>
          </DialogHeader>
          <form className="flex flex-col gap-4" onSubmit={(event) => void createAgent(event)}>
            <Field>
              <FieldLabel htmlFor="agent-create-name">名称</FieldLabel>
              <Input
                id="agent-create-name"
                value={agentName}
                onChange={(e) => setAgentName(e.target.value)}
                placeholder="例如 research-bot"
                autoFocus
                required
              />
            </Field>
            {createError ? <p role="alert" className="text-caption text-destructive">{createError}</p> : null}
            <DialogFooter className="mt-2">
              <Button type="button" variant="secondary" disabled={createBusy} onClick={() => setCreateOpen(false)}>
                取消
              </Button>
              <Button type="submit" loading={createBusy} disabled={!agentName.trim()}>
                添加 Bot
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}

export default function SpaceDetailPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceDetailPageContent />
    </Suspense>
  );
}
