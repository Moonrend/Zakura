"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { motion } from "framer-motion";
import { toast } from "sonner";
import { Loader2, Plus } from "lucide-react";
import { SettingsHeader } from "@/components/settings-shell";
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
import { Empty, EmptyContent, EmptyDescription, EmptyTitle } from "@/components/ui/empty";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import {
  createSpace,
  fetchSpaces,
  type SpaceItem,
} from "@/lib/spaces";
import { cn } from "@/lib/utils";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

function workspaceStatusView(status: string): {
  label: string;
  tone: "ready" | "busy" | "error" | "idle";
} {
  switch (status) {
    case "running":
    case "ready":
      return { label: "运行中", tone: "ready" };
    case "starting":
    case "provisioning":
      return { label: "启动中", tone: "busy" };
    case "error":
    case "failed":
      return { label: "异常", tone: "error" };
    default:
      return { label: "已停止", tone: "idle" };
  }
}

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
        title="Spaces"
        actions={
          <Button size="sm" onClick={openCreate}>
            <Plus />
            新建空间
          </Button>
        }
      />

      {loading ? (
        <PageLoading />
      ) : list.length === 0 ? (
        <Empty>
          <EmptyTitle>还没有空间</EmptyTitle>
          <EmptyDescription>创建一个空间，把相关的 Agent 放到同一台共享电脑上</EmptyDescription>
          <EmptyContent>
            <Button size="sm" onClick={openCreate}>
              <Plus />
              新建空间
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <FluidList
          axis="xy"
          gapClick={{ maxDistance: 16 }}
          className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3"
          highlightClassName="rounded-2xl"
        >
          {list.map((space, index) => {
            const status = workspaceStatusView(space.workspaceStatus);
            const initial = space.name.trim().slice(0, 1).toUpperCase() || "S";
            return (
              <motion.div
                key={space.id}
                layout
                initial={{ opacity: 0, y: 8, scale: 0.98 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                transition={{
                  duration: 0.24,
                  delay: Math.min(index * 0.035, 0.21),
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
                <FluidItem className="h-full">
                  <Link
                    href={`/dashboard/spaces/${space.id}`}
                    className="flex h-full min-h-[9.5rem] flex-col rounded-2xl bg-card p-4 shadow-surface-2 transition-shadow duration-200 ease-fluid hover:shadow-surface-3 focus-visible:relative focus-visible:z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  >
                    <div className="flex items-start justify-between gap-2">
                      <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-surface-2 text-sm font-medium text-foreground/90 dark:bg-muted/70">
                        {initial}
                      </span>
                      <span
                        className={cn(
                          "shrink-0 text-xs",
                          status.tone === "error"
                            ? "text-destructive"
                            : status.tone === "ready"
                              ? "text-success"
                              : status.tone === "busy"
                                ? "text-warning"
                                : "text-muted-foreground",
                        )}
                      >
                        {status.label}
                      </span>
                    </div>
                    <div className="mt-auto pt-4">
                      <div className="flex items-baseline gap-1.5">
                        <h3 className="min-w-0 truncate text-[15px] font-medium tracking-tight text-foreground">
                          {space.name}
                        </h3>
                        {space.isDefault ? (
                          <span className="shrink-0 text-xs text-muted-foreground">
                            默认
                          </span>
                        ) : null}
                      </div>
                      <p className="mt-1 line-clamp-2 text-xs text-muted-foreground">
                        {space.description || space.slug}
                      </p>
                      <div className="mt-2.5 text-xs text-muted-foreground/75">
                        {space.agentCount} 个 Agent
                      </div>
                    </div>
                  </Link>
                </FluidItem>
              </motion.div>
            );
          })}
        </FluidList>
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
