"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import {
  AlertTriangle,
  Eye,
  ExternalLink,
  FileText,
  Loader2,
} from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { SkillMarkdown } from "@/components/skills/skill-markdown";
import { cn } from "@/lib/utils";
import {
  formatBytes,
  installSkill,
  resolveSkillSource,
  type SkillResolveResult,
} from "@/lib/skills";

type ResolvedSkill = SkillResolveResult["skills"][number];

export type SkillTargetScope =
  | { kind: "tenant"; label?: string }
  | { kind: "space"; spaceId: string; label?: string }
  | {
      kind: "agent";
      agentId: string;
      spaceId?: string;
      spaceName?: string;
      label?: string;
    };

export function SkillInstallDialog({
  open,
  onOpenChange,
  source,
  spaceId,
  targetScope,
  onInstalled,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  source: string;
  spaceId?: string;
  targetScope?: SkillTargetScope;
  onInstalled?: (installedNames: string[]) => void;
}) {
  const effectiveScope: SkillTargetScope = useMemo(() => {
    if (targetScope) return targetScope;
    if (spaceId) return { kind: "space", spaceId };
    return { kind: "tenant" };
  }, [targetScope, spaceId]);
  const resolveSpaceId =
    effectiveScope.kind === "space" ? effectiveScope.spaceId : undefined;
  const resolveAgentId =
    effectiveScope.kind === "agent" ? effectiveScope.agentId : undefined;

  const [loading, setLoading] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [resolved, setResolved] = useState<SkillResolveResult | null>(null);
  const [selectedSkills, setSelectedSkills] = useState<string[]>([]);
  const [activeSkill, setActiveSkill] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!source.trim()) return;
    setLoading(true);
    setError(null);
    setResolved(null);
    try {
      const res = await resolveSkillSource(
        source,
        resolveSpaceId,
        resolveAgentId,
      );
      setResolved(res);
      const names = res.skills.map((s) => s.name);
      setSelectedSkills(names);
      setActiveSkill(names[0] ?? null);
    } catch (err) {
      setError(safeConnectionText(err));
    } finally {
      setLoading(false);
    }
  }, [source, resolveSpaceId, resolveAgentId]);

  useEffect(() => {
    if (!open) return;
    void load();
  }, [open, load]);

  const active: ResolvedSkill | null = useMemo(() => {
    if (!resolved?.skills.length) return null;
    return (
      resolved.skills.find((s) => s.name === activeSkill) ?? resolved.skills[0]!
    );
  }, [resolved, activeSkill]);

  const multi = (resolved?.skills.length ?? 0) > 1;
  const canInstall =
    !loading &&
    !installing &&
    selectedSkills.length > 0 &&
    (effectiveScope.kind === "tenant"
      ? true
      : effectiveScope.kind === "space"
        ? Boolean(effectiveScope.spaceId)
        : Boolean(effectiveScope.agentId));
  const bundled = active?.files.filter((f) => f.path !== "SKILL.md") ?? [];

  async function install() {
    if (!canInstall) return;
    setInstalling(true);
    try {
      const res = await installSkill(
        effectiveScope.kind === "tenant"
          ? {
              scope: "tenant",
              source,
              names: selectedSkills,
            }
          : effectiveScope.kind === "space"
            ? {
                scope: "space",
                spaceId: effectiveScope.spaceId,
                source,
                names: selectedSkills,
              }
            : {
                scope: "agent",
                agentId: effectiveScope.agentId,
                source,
                names: selectedSkills,
              },
      );
      const names = res.skills.map((s) => s.name);
      const failed = (res.installs ?? []).filter((i) => i.status === "error");
      if (failed.length) {
        toast.warning(
          `部分安装失败：${failed.map((f) => f.name).join("、")}`,
          {
            description: res.warnings[0] && safeConnectionText(res.warnings[0]),
          },
        );
      } else {
        const destLabel =
          effectiveScope.kind === "tenant"
            ? "团队全局"
            : effectiveScope.kind === "space"
              ? effectiveScope.label
                ? `「${effectiveScope.label}」`
                : "当前空间"
              : effectiveScope.label
                ? `Agent「${effectiveScope.label}」`
                : "当前 Agent";
        toast.success(
          `已安装 ${names.join("、")} 到${destLabel}`,
          res.warnings.length ? { description: res.warnings[0] && safeConnectionText(res.warnings[0]) } : undefined,
        );
      }
      onInstalled?.(names);
      onOpenChange(false);
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setInstalling(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className={cn(
          "flex flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl",
          "h-[100dvh] max-h-[100dvh] max-w-full rounded-none",
          "sm:h-[min(86vh,780px)] sm:max-h-[86vh] sm:max-w-3xl sm:rounded-2xl",
        )}
      >
        <DialogHeader className="shrink-0 gap-1 px-4 py-3 pr-12 sm:px-5">
          <DialogTitle className="flex items-center gap-2 text-base">
            <span className="truncate">{active?.name ?? "安装技能"}</span>
            {active?.installed ? (
              <span className="shrink-0 text-xs font-normal text-muted-foreground">
                已注册
              </span>
            ) : null}
          </DialogTitle>
          <DialogDescription className="truncate font-mono text-xs">
            {safeConnectionText(source)}
          </DialogDescription>
        </DialogHeader>

        {loading ? (
          <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />
            正在解析来源…
          </div>
        ) : error ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 px-8 text-center">
            <AlertTriangle className="size-6 text-destructive" />
            <p className="text-sm text-destructive">{error}</p>
            <Button size="sm" variant="outline" onClick={() => void load()}>
              重试
            </Button>
          </div>
        ) : resolved && active ? (
          <>
            {multi ? (
              <Card size="sm" className="mx-4 shrink-0 gap-2 bg-muted/60 px-3 shadow-none sm:mx-5">
                <div className="flex items-center justify-between gap-2 text-sm">
                  <span aria-live="polite">已选 {selectedSkills.length} / {resolved.skills.length} 个技能</span>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={installing}
                    onClick={() => setSelectedSkills(
                      selectedSkills.length === resolved.skills.length ? [] : resolved.skills.map((s) => s.name),
                    )}
                  >
                    {selectedSkills.length === resolved.skills.length ? "全不选" : "全选"}
                  </Button>
                </div>
                <div role="group" aria-label="选择要安装的技能" className="grid max-h-[min(28dvh,12rem)] gap-1 overflow-y-auto sm:grid-cols-2">
                  {resolved.skills.map((skill) => {
                    const previewing = active.name === skill.name;
                    return (
                      <div key={skill.name} className={cn(
                        "flex min-w-0 items-center rounded-lg transition-colors hover:bg-hover",
                        previewing && "bg-popover shadow-surface-1",
                      )}>
                        <div className="flex size-11 shrink-0 items-center justify-center">
                          <Checkbox
                            aria-label={`选择安装 ${skill.name}`}
                            checked={selectedSkills.includes(skill.name)}
                            disabled={installing}
                            onCheckedChange={(checked) => setSelectedSkills((prev) =>
                              checked ? [...prev, skill.name] : prev.filter((name) => name !== skill.name),
                            )}
                          />
                        </div>
                        <button
                          type="button"
                          aria-label={`预览 ${skill.name}`}
                          aria-current={previewing ? "true" : undefined}
                          onClick={() => setActiveSkill(skill.name)}
                          className="flex min-h-11 min-w-0 flex-1 items-center justify-between gap-2 rounded-lg pr-3 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring active:bg-active"
                          title={skill.description}
                        >
                          <span className="truncate">{skill.name}</span>
                          <Eye aria-hidden className={cn("size-4 shrink-0", !previewing && "text-muted-foreground")} />
                        </button>
                      </div>
                    );
                  })}
                </div>
              </Card>
            ) : null}

            <ScrollArea className="min-h-0 flex-auto">
              <div key={active.name} className="px-4 py-4 motion-safe:animate-in motion-safe:fade-in motion-safe:duration-150 sm:px-6">
                <div className="mb-5 space-y-2">
                  <p className="text-sm leading-5">{active.description}</p>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-1">
                      <FileText className="size-3" />
                      {active.files.length} 个文件 ·{" "}
                      {formatBytes(active.sizeBytes)}
                    </span>
                    {active.version ? (
                      <span className="font-mono">
                        {active.version.slice(0, 12)}
                      </span>
                    ) : null}
                    {active.license ? <span>{active.license}</span> : null}
                    {active.homepage ? (
                      <a
                        href={active.homepage}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 hover:text-foreground hover:underline"
                      >
                        来源
                        <ExternalLink className="size-3" />
                      </a>
                    ) : null}
                  </div>
                </div>

                <SkillMarkdown content={active.body} />

                {bundled.length ? (
                  <div className="mt-6 rounded-xl bg-muted/50 p-3">
                    <p className="mb-1.5 text-xs text-muted-foreground">
                      捆绑文件（{bundled.length}）
                    </p>
                    <ul className="space-y-0.5 font-mono text-xs text-muted-foreground">
                      {bundled.map((f) => (
                        <li key={f.path} className="flex gap-2">
                          <span className="truncate">{f.path}</span>
                          <span className="shrink-0 opacity-60">
                            {formatBytes(f.size)}
                          </span>
                        </li>
                      ))}
                    </ul>
                  </div>
                ) : null}
              </div>
            </ScrollArea>
          </>
        ) : null}

        <div className="shrink-0 bg-muted/40">
          {resolved?.warnings.length ? (
            <p className="flex items-start gap-1.5 px-4 py-2 text-xs text-warning-foreground sm:px-5">
              <AlertTriangle className="mt-0.5 size-3 shrink-0" />
              <span>{safeConnectionText(resolved.warnings[0])}</span>
            </p>
          ) : null}

          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-5">
            <p className="text-xs text-muted-foreground">
              {effectiveScope.kind === "tenant"
                ? "为团队所有空间安装并启用。"
                : effectiveScope.kind === "space"
                  ? effectiveScope.label
                    ? `为「${effectiveScope.label}」的所有 Agent 安装并启用。`
                    : "为当前空间所有 Agent 安装并启用。"
                  : effectiveScope.label
                    ? `仅为「${effectiveScope.label}」安装并启用。`
                    : "仅为当前 Agent 安装并启用。"}
            </p>
            <div className="ml-auto flex items-center gap-2">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => onOpenChange(false)}
              >
                取消
              </Button>
              <Button
                size="sm"
                disabled={!canInstall}
                onClick={() => void install()}
              >
                {installing ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : null}
                {multi && selectedSkills.length > 1
                  ? `安装 ${selectedSkills.length} 个`
                  : active?.installed
                    ? "重新安装"
                    : "安装"}
              </Button>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function SkillLabel({ children }: { children: React.ReactNode }) {
  return <Label className="text-xs text-muted-foreground">{children}</Label>;
}
