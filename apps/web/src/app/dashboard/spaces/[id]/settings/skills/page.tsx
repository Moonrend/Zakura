"use client";

import { useCallback, useEffect, useState } from "react";
import { useParams } from "next/navigation";
import { FileText, FolderPlus, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { SettingsHeader, SettingsSection } from "@/components/settings-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Switch } from "@/components/ui/switch";
import { SkillMarkdown } from "@/components/skills/skill-markdown";
import { SkillStorePanel } from "@/components/skills/skill-store-panel";
import {
  deleteSkill,
  listSpaceSkills,
  parseSkillBody,
  readSpaceSkillFile,
  registerSpaceSkill,
  setSkillItemAutoUpdate,
  setSpaceSkillEnabled,
  updateSkill,
  type SkillRecord,
} from "@/lib/skills";
import { cn } from "@/lib/utils";

export default function SpaceSkillsPage() {
  const { id } = useParams<{ id: string }>();
  const { confirm } = useConfirmDialog();
  const [skills, setSkills] = useState<SkillRecord[]>([]);
  const [unregistered, setUnregistered] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<string | null>(null);
  const [workspacePath, setWorkspacePath] = useState("");
  const [preview, setPreview] = useState<{
    title: string;
    name: string;
    content: string;
  } | null>(null);
  const [previewLoadingId, setPreviewLoadingId] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await listSpaceSkills(id);
      setSkills(res.skills);
      setUnregistered(res.unregistered);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  async function act(key: string, action: () => Promise<unknown>) {
    setBusy(key);
    try {
      await action();
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  async function toggleEnabled(skill: SkillRecord, enabled: boolean) {
    setBusy(skill.id);
    setSkills((prev) =>
      prev.map((item) => (item.id === skill.id ? { ...item, enabled } : item)),
    );
    try {
      await setSpaceSkillEnabled(id, skill.id, enabled);
    } catch (err) {
      setSkills((prev) =>
        prev.map((item) =>
          item.id === skill.id ? { ...item, enabled: !enabled } : item,
        ),
      );
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  async function openPreview(skill: SkillRecord) {
    setPreviewLoadingId(skill.id);
    try {
      const file = await readSpaceSkillFile(id, skill.id, "SKILL.md");
      setPreview({
        title: skill.title || skill.name,
        name: skill.name,
        content: parseSkillBody(file.content),
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setPreviewLoadingId(null);
    }
  }

  async function remove(skill: SkillRecord) {
    if (
      !(await confirm({
        title: `从本空间移除 ${skill.name}？`,
        description: "将移除空间工作区中的技能文件，空间内 Agent 将不再使用该技能。",
        confirmLabel: "移除",
        destructive: true,
      }))
    ) {
      return;
    }
    await act(skill.id, () => deleteSkill(skill.id, id));
  }

  return (
    <div className="settings-page">
      <SettingsHeader title="技能" />

      <SettingsSection title="已安装技能">
        {unregistered.length > 0 ? (
          <div className="flex flex-wrap items-center gap-2 pb-1 text-xs text-muted-foreground">
            <FolderPlus className="size-3.5 shrink-0" />
            <span>未登记目录：</span>
            {unregistered.map((name) => {
              const path = name.startsWith("/") ? name : `/skills/${name}`;
              return (
                <button
                  key={name}
                  type="button"
                  disabled={busy !== null}
                  onClick={() =>
                    void act(`reg:${name}`, () => registerSpaceSkill(id, path))
                  }
                  className="inline-flex items-center gap-1 rounded border border-border bg-background px-2 py-0.5 font-mono text-foreground transition-colors hover:bg-muted disabled:opacity-50"
                >
                  {busy === `reg:${name}` ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : null}
                  {name}
                </button>
              );
            })}
          </div>
        ) : null}

        {loading ? (
          <p className="text-sm text-muted-foreground">加载中…</p>
        ) : !skills.length ? (
          <p className="text-sm text-muted-foreground">
            尚未安装技能。可从下方商店一键安装，空间内所有 Agent 自动共享。
          </p>
        ) : (
          <div className="divide-y divide-border">
            {skills.map((skill) => {
              const enabled = skill.enabled !== false;
              const removable = !skill.builtin || Boolean(skill.installationId);
              return (
                <div
                  key={skill.id}
                  className={cn(
                    "group flex flex-wrap items-center gap-3 py-3 transition-opacity",
                    !enabled && "opacity-60",
                  )}
                >
                  <button
                    type="button"
                    onClick={() => void openPreview(skill)}
                    className="min-w-0 flex-1 text-left"
                  >
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="truncate text-sm font-medium group-hover:underline">
                        {skill.title || skill.name}
                      </span>
                      {skill.title && skill.title !== skill.name ? (
                        <code className="text-[11px] text-muted-foreground">
                          {skill.name}
                        </code>
                      ) : null}
                      {skill.builtin ? (
                        <Badge variant="secondary" className="text-[10px]">
                          内置
                        </Badge>
                      ) : null}
                      {skill.version ? (
                        <span className="font-mono text-[11px] text-muted-foreground">
                          {skill.version.slice(0, 12)}
                        </span>
                      ) : null}
                    </div>
                    <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
                      {skill.description}
                    </p>
                    {skill.status === "conflict" ? (
                      <p className="mt-1 text-xs text-destructive">
                        {skill.error}。请先移除冲突安装，再选择来源。
                      </p>
                    ) : null}
                  </button>

                  <div className="flex shrink-0 flex-wrap items-center gap-2.5">
                    {!skill.builtin && skill.repoKey ? (
                      <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
                        自动更新
                        <Switch
                          checked={skill.autoUpdate ?? false}
                          disabled={busy !== null || skill.status === "conflict"}
                          onCheckedChange={(auto) =>
                            void act(skill.id, () =>
                              setSkillItemAutoUpdate(skill.id, Boolean(auto), id),
                            )
                          }
                        />
                      </label>
                    ) : null}

                    {skill.updateAvailable ? (
                      <Button
                        size="xs"
                        variant="outline"
                        disabled={busy !== null || skill.status === "conflict"}
                        onClick={() =>
                          void act(skill.id, () => updateSkill(skill.id, id))
                        }
                      >
                        有更新
                      </Button>
                    ) : null}

                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      title="预览 SKILL.md"
                      aria-label={`预览 ${skill.name}`}
                      disabled={previewLoadingId === skill.id}
                      onClick={() => void openPreview(skill)}
                    >
                      {previewLoadingId === skill.id ? (
                        <Loader2 className="size-3.5 animate-spin" />
                      ) : (
                        <FileText className="size-3.5 text-muted-foreground" />
                      )}
                    </Button>

                    <Switch
                      aria-label={`启用 ${skill.name}`}
                      checked={enabled}
                      disabled={busy === skill.id || skill.status === "conflict"}
                      onCheckedChange={(next) =>
                        void toggleEnabled(skill, Boolean(next))
                      }
                    />

                    {removable ? (
                      <Button
                        size="xs"
                        variant="ghost"
                        disabled={busy !== null}
                        onClick={() => void remove(skill)}
                      >
                        移除
                      </Button>
                    ) : null}
                  </div>
                </div>
              );
            })}
          </div>
        )}

        <form
          className="flex flex-wrap gap-2 pt-1"
          onSubmit={(event) => {
            event.preventDefault();
            const trimmed = workspacePath.trim();
            if (!trimmed) return;
            void act("register", async () => {
              await registerSpaceSkill(id, trimmed);
              setWorkspacePath("");
            });
          }}
        >
          <Input
            className="min-w-0 flex-1 font-mono text-xs"
            aria-label="工作区技能目录"
            value={workspacePath}
            onChange={(event) => setWorkspacePath(event.target.value)}
            placeholder="/skills/my-skill"
          />
          <Button
            variant="outline"
            size="sm"
            disabled={!workspacePath.trim() || busy !== null}
          >
            登记工作区目录
          </Button>
        </form>
      </SettingsSection>

      <SettingsSection title="安装技能">
        <SkillStorePanel
          agents={[]}
          spaceId={id}
          onInstalled={() => void load()}
        />
      </SettingsSection>

      <Dialog
        open={Boolean(preview)}
        onOpenChange={(open) => {
          if (!open) setPreview(null);
        }}
      >
        <DialogContent
          className={cn(
            "flex flex-col gap-0 overflow-hidden p-0",
            "h-[100dvh] max-h-[100dvh] max-w-full rounded-none",
            "sm:h-[min(84vh,700px)] sm:max-h-[84vh] sm:max-w-2xl sm:rounded-xl",
          )}
        >
          <DialogHeader className="shrink-0 border-b border-border px-4 py-3 pr-12 sm:px-5">
            <DialogTitle className="truncate text-base">
              {preview?.title}
            </DialogTitle>
            <DialogDescription className="truncate font-mono text-[11px]">
              /skills/{preview?.name}/SKILL.md
            </DialogDescription>
          </DialogHeader>
          <ScrollArea className="min-h-0 flex-1">
            <div className="px-4 py-4 sm:px-6">
              <SkillMarkdown content={preview?.content ?? ""} />
            </div>
          </ScrollArea>
        </DialogContent>
      </Dialog>
    </div>
  );
}
