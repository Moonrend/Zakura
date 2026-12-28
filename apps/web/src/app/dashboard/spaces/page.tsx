"use client";

import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { ChevronRight, Loader2, Plus } from "lucide-react";
import { SettingsSection, SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { createSpace, fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { WorkspaceStatus } from "./workspace-status";

export default function SpacesListPage() {
  const router = useRouter();
  const [list, setList] = useState<SpaceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      setList(await fetchSpaces());
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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

  function resetCreate() {
    setName("");
    setDescription("");
  }

  function openCreate() {
    resetCreate();
    setOpen(true);
  }

  async function create() {
    if (!name.trim()) {
      toast.error("请填写名称");
      return;
    }
    setBusy(true);
    try {
      const res = await createSpace({
        name: name.trim(),
        description: description.trim() || undefined,
      });
      setOpen(false);
      resetCreate();
      router.push(`/dashboard/spaces/${res.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="空间"
        className="items-center"
        actions={
          <Button className="pointer-coarse:h-11" onClick={openCreate}>
            <Plus />
            新建空间
          </Button>
        }
      />

      {loading ? (
        <PageLoading />
      ) : list.length === 0 ? (
        <p className="py-8 text-center text-sm text-muted-foreground">还没有空间</p>
      ) : (
        <SettingsSection>
          <FluidList role="list" gapClick={false} className="-mx-2 -my-2 space-y-1">
            {list.map((space) => (
              <FluidItem role="listitem" key={space.id}>
                <Link
                  href={`/dashboard/spaces/${encodeURIComponent(space.id)}`}
                  className="flex min-h-14 items-center gap-3 rounded-lg px-2 active:bg-selected focus-visible:ring-2 focus-visible:ring-ring sm:gap-6"
                >
                  <span className="flex min-w-0 flex-1 items-baseline gap-2">
                    <span className="truncate font-medium sm:text-[15px]" title={space.name}>
                      {space.name}
                    </span>
                    {space.isDefault && <span className="shrink-0 text-xs text-muted-foreground">默认</span>}
                  </span>
                  <span className="shrink-0 text-sm text-muted-foreground tabular-nums">
                    {space.agentCount} 个 Bot
                  </span>
                  <span className="flex w-12 shrink-0">
                    <WorkspaceStatus status={space.workspaceStatus} />
                  </span>
                  <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                </Link>
              </FluidItem>
            ))}
          </FluidList>
        </SettingsSection>
      )}

      <Dialog
        open={open}
        onOpenChange={(v) => {
          setOpen(v);
          if (!v) resetCreate();
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>新建空间</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="space-name">名称</Label>
              <Input
                id="space-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如 research-team"
                autoFocus
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !busy) void create();
                }}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="space-desc">描述</Label>
              <Input
                id="space-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="可选"
              />
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setOpen(false)}>
                取消
              </Button>
              <Button disabled={busy} onClick={() => void create()}>
                {busy ? <Loader2 className="animate-spin" /> : null}
                {busy ? "创建中…" : "创建"}
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
