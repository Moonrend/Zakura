"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Plus } from "lucide-react";
import {
  EmptyState,
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsLoadError,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { createSpace, fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { WorkspaceStatus } from "./workspace-status";

export default function SpacesListPage() {
  const canCreate = usePermissions().can("spaces.manage");
  const router = useRouter();
  const [list, setList] = useState<SpaceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [createError, setCreateError] = useState("");

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      setList(await fetchSpaces());
      setLoadError("");
    } catch (err) {
      if (!silent) setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      if (!silent) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    // 静默轮询：工作区状态可能随时变化（容器启停、迁移等）
    const timer = setInterval(() => void load(true), 15_000);
    return () => clearInterval(timer);
  }, [load]);

  function openCreate() {
    setName("");
    setDescription("");
    setCreateError("");
    setOpen(true);
  }

  async function create(event: React.FormEvent) {
    event.preventDefault();
    if (!name.trim() || busy) return;
    setBusy(true);
    setCreateError("");
    try {
      const res = await createSpace({
        name: name.trim(),
        description: description.trim() || undefined,
      });
      setOpen(false);
      router.push(`/dashboard/spaces/${res.id}`);
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <PageShell>
      <PageHeader
        title="空间"
        actions={
          canCreate ? (
            <Button leadingIcon={Plus} onClick={openCreate}>
              新建空间
            </Button>
          ) : null
        }
      />

      {loading ? (
        <ListSkeleton />
      ) : loadError ? (
        <SettingsLoadError label="空间" error={loadError} onRetry={() => void load()} />
      ) : list.length === 0 ? (
        <ListGroup>
          <EmptyState
            title="还没有空间"
            description={canCreate ? "空间把 Bot、工作区和插件放在一起。" : permissionNeededText("spaces.manage")}
            action={canCreate ? <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={openCreate}>新建空间</Button> : undefined}
          />
        </ListGroup>
      ) : (
        <ListGroup aria-label="空间">
          {list.map((space) => (
            <ListRow
              key={space.id}
              href={`/dashboard/spaces/${encodeURIComponent(space.id)}`}
              title={space.isDefault ? <>{space.name}<span className="ml-2 font-normal text-caption text-muted-foreground">默认</span></> : space.name}
              description={
                space.description?.trim()
                  ? `${space.agentCount} 个 Bot，${space.description.trim()}`
                  : `${space.agentCount} 个 Bot`
              }
              meta={<WorkspaceStatus status={space.workspaceStatus} />}
            />
          ))}
        </ListGroup>
      )}

      <Dialog open={open} onOpenChange={(v) => { if (!busy) setOpen(v); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>新建空间</DialogTitle>
          </DialogHeader>
          <form className="flex flex-col gap-4" onSubmit={(event) => void create(event)}>
            <Field>
              <FieldLabel htmlFor="space-name">名称</FieldLabel>
              <Input
                id="space-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如 research-team"
                autoFocus
                required
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="space-desc">描述</FieldLabel>
              <Input
                id="space-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="可选"
              />
            </Field>
            {createError ? <p role="alert" className="text-caption text-destructive">{createError}</p> : null}
            <DialogFooter className="mt-2">
              <Button type="button" variant="secondary" disabled={busy} onClick={() => setOpen(false)}>
                取消
              </Button>
              <Button type="submit" loading={busy} disabled={!name.trim()}>
                新建空间
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}
