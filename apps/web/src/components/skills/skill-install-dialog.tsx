"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useState } from "react";
import { AlertTriangle, Check, ExternalLink, X } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { Label } from "@/components/ui/label";
import { SkillMarkdown } from "@/components/skills/skill-markdown";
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

/** preview → choose (only when the source holds several skills) → done. Forward only. */
type Step = "preview" | "choose" | "done";

type InstallOutcome = {
  installed: string[];
  failed: Array<{ name: string; error?: string | null }>;
  warnings: string[];
};

const optionClass =
  "flex min-h-11 min-w-0 cursor-pointer items-center gap-3 rounded-[4px] px-3 py-2 hover:bg-hover has-data-disabled:pointer-events-none has-data-disabled:opacity-50";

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

  const [step, setStep] = useState<Step>("preview");
  const [loading, setLoading] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [installError, setInstallError] = useState<string | null>(null);
  const [resolved, setResolved] = useState<SkillResolveResult | null>(null);
  const [selectedSkills, setSelectedSkills] = useState<string[]>([]);
  const [activeSkill, setActiveSkill] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<InstallOutcome | null>(null);

  const load = useCallback(async () => {
    if (!source.trim()) return;
    setStep("preview");
    setOutcome(null);
    setInstallError(null);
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

  const scopeNote =
    effectiveScope.kind === "tenant"
      ? "为团队所有空间安装并启用。"
      : effectiveScope.kind === "space"
        ? effectiveScope.label
          ? `为「${effectiveScope.label}」的所有 Agent 安装并启用。`
          : "为当前空间所有 Agent 安装并启用。"
        : effectiveScope.label
          ? `仅为「${effectiveScope.label}」安装并启用。`
          : "仅为当前 Agent 安装并启用。";

  const singleSelected =
    selectedSkills.length === 1
      ? resolved?.skills.find((s) => s.name === selectedSkills[0])
      : undefined;
  const installLabel =
    selectedSkills.length > 1
      ? `安装 ${selectedSkills.length} 个`
      : (multi ? singleSelected?.installed : active?.installed)
        ? "重新安装"
        : "安装";

  async function install() {
    if (!canInstall) return;
    setInstalling(true);
    setInstallError(null);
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
      const failed = (res.installs ?? [])
        .filter((i) => i.status === "error")
        .map((i) => ({ name: i.name, error: i.error }));
      const failedNames = new Set(failed.map((f) => f.name));
      setOutcome({
        installed: names.filter((n) => !failedNames.has(n)),
        failed,
        warnings: res.warnings,
      });
      setStep("done");
      onInstalled?.(names);
    } catch (err) {
      setInstallError(safeConnectionText(err));
    } finally {
      setInstalling(false);
    }
  }

  const allSelected = resolved ? selectedSkills.length === resolved.skills.length : false;
  const warning =
    step === "done" ? outcome?.warnings[0] : resolved?.warnings[0];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="xl" className="flex h-[min(86dvh,760px)] flex-col p-0">
        <DialogHeader className="mb-0 shrink-0 px-6 pt-6 pb-4">
          <DialogTitle className="pr-7">安装技能</DialogTitle>
          <DialogDescription className="truncate font-mono text-caption">
            {safeConnectionText(source)}
          </DialogDescription>
        </DialogHeader>

        <div className="min-h-0 flex-1 overflow-y-auto px-6 pb-6">
          {loading ? (
            <div aria-label="正在解析来源" className="flex flex-col gap-3">
              <div className="h-5 w-48 rounded-[4px] bg-hover" />
              <div className="h-4 w-80 max-w-full rounded-[4px] bg-hover" />
              <div className="mt-3 flex flex-col gap-2">
                {[0, 1, 2, 3, 4].map((i) => (
                  <div key={i} className="h-4 rounded-[4px] bg-hover" style={{ width: `${90 - i * 12}%` }} />
                ))}
              </div>
            </div>
          ) : error ? (
            <div className="flex flex-col items-start gap-3">
              <p role="alert" className="text-body text-destructive wrap-anywhere">{error}</p>
              <Button size="compact" variant="secondary" onClick={() => void load()}>
                重试
              </Button>
            </div>
          ) : step === "done" && outcome ? (
            <DoneContent outcome={outcome} destLabel={destLabel} />
          ) : step === "choose" && resolved ? (
            <div role="group" aria-label="选择要安装的技能" className="flex flex-col gap-0.5">
              <label className={optionClass}>
                <Checkbox
                  checked={allSelected}
                  indeterminate={!allSelected && selectedSkills.length > 0}
                  disabled={installing}
                  onCheckedChange={(checked) =>
                    setSelectedSkills(checked ? resolved.skills.map((s) => s.name) : [])
                  }
                />
                <span className="min-w-0 flex-1 text-body font-medium">全选</span>
                <span aria-live="polite" className="shrink-0 text-caption text-muted-foreground">
                  已选 {selectedSkills.length} / {resolved.skills.length}
                </span>
              </label>
              {resolved.skills.map((skill) => (
                <label key={skill.name} className={optionClass}>
                  <Checkbox
                    checked={selectedSkills.includes(skill.name)}
                    disabled={installing}
                    onCheckedChange={(checked) => setSelectedSkills((prev) =>
                      checked ? [...prev, skill.name] : prev.filter((name) => name !== skill.name),
                    )}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-body font-medium">{skill.name}</span>
                    {skill.description ? (
                      <span className="block truncate text-caption text-muted-foreground">{skill.description}</span>
                    ) : null}
                  </span>
                  {skill.installed ? (
                    <span className="shrink-0 text-caption text-muted-foreground">已注册</span>
                  ) : null}
                </label>
              ))}
            </div>
          ) : resolved && active ? (
            <div className="flex flex-col gap-6">
              {multi ? (
                <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
                  <p className="min-w-0 flex-1 basis-56 text-caption text-muted-foreground">
                    来源里有 {resolved.skills.length} 个技能，下一步选择要安装的。
                  </p>
                  <Select value={active.name} onValueChange={setActiveSkill}>
                    <SelectTrigger aria-label="预览技能" placeholder="预览技能" className="w-56" />
                    <SelectContent>
                      {resolved.skills.map((skill, i) => (
                        <SelectItem key={skill.name} index={i} value={skill.name}>
                          {skill.name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              ) : null}

              <div className="flex flex-col gap-1">
                <p className="flex items-baseline gap-2 text-body">
                  <span className="truncate font-medium">{active.name}</span>
                  {active.installed ? (
                    <span className="shrink-0 text-caption text-muted-foreground">已注册</span>
                  ) : null}
                </p>
                {active.description ? <p className="text-body text-muted-foreground">{active.description}</p> : null}
                <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted-foreground">
                  <span>{active.files.length} 个文件，{formatBytes(active.sizeBytes)}</span>
                  {active.version ? <span className="font-mono">{active.version.slice(0, 12)}</span> : null}
                  {active.license ? <span>{active.license}</span> : null}
                  {active.homepage ? (
                    <a
                      href={active.homepage}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 hover:text-foreground hover:underline"
                    >
                      来源
                      <ExternalLink aria-hidden className="size-3" />
                    </a>
                  ) : null}
                </p>
              </div>

              <SkillMarkdown content={active.body} />

              {bundled.length ? (
                <div className="flex flex-col gap-1.5 border-t border-border pt-4">
                  <p className="text-caption text-muted-foreground">捆绑文件（{bundled.length}）</p>
                  <ul className="flex flex-col gap-0.5 font-mono text-caption text-muted-foreground">
                    {bundled.map((f) => (
                      <li key={f.path} className="flex gap-2">
                        <span className="truncate">{f.path}</span>
                        <span className="shrink-0">{formatBytes(f.size)}</span>
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          ) : null}
        </div>

        <DialogFooter className="mt-0 shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-border px-6 py-4">
          <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1">
            {installError ? (
              <p role="alert" className="text-caption text-destructive wrap-anywhere">{installError}</p>
            ) : step !== "done" ? (
              <p className="text-caption text-muted-foreground">{scopeNote}</p>
            ) : null}
            {warning && !loading ? (
              <p className="flex items-start gap-1.5 text-caption text-muted-foreground">
                <AlertTriangle aria-hidden className="mt-0.5 size-3 shrink-0" />
                <span className="wrap-anywhere">{safeConnectionText(warning)}</span>
              </p>
            ) : null}
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {step === "done" ? (
              <Button variant="primary" onClick={() => onOpenChange(false)}>
                完成
              </Button>
            ) : (
              <>
                <Button variant="secondary" onClick={() => onOpenChange(false)}>
                  取消
                </Button>
                {step === "preview" && multi ? (
                  <Button variant="primary" disabled={loading || !resolved} onClick={() => setStep("choose")}>
                    下一步
                  </Button>
                ) : (
                  <Button
                    variant="primary"
                    disabled={!canInstall}
                    loading={installing}
                    onClick={() => void install()}
                  >
                    {installLabel}
                  </Button>
                )}
              </>
            )}
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DoneContent({ outcome, destLabel }: { outcome: InstallOutcome; destLabel: string }) {
  const { installed, failed } = outcome;
  return (
    <div className="flex flex-col gap-3" aria-live="polite">
      <p className="text-body">
        {failed.length === 0
          ? `已安装到${destLabel}。`
          : installed.length
            ? `已安装 ${installed.length} 个到${destLabel}，${failed.length} 个失败。`
            : "安装失败。"}
      </p>
      <ul className="flex flex-col gap-1">
        {installed.map((name) => (
          <li key={name} className="flex items-center gap-2 text-body">
            <Check aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
            <span className="truncate">{name}</span>
          </li>
        ))}
        {failed.map((f) => (
          <li key={f.name} className="flex items-start gap-2 text-body">
            <X aria-hidden className="mt-0.5 size-3.5 shrink-0 text-destructive" />
            <span className="min-w-0">
              <span className="block truncate">{f.name}</span>
              <span className="block text-caption text-destructive wrap-anywhere">
                {f.error ? safeConnectionText(f.error) : "安装失败"}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function SkillLabel({ children }: { children: React.ReactNode }) {
  return <Label className="text-caption text-muted-foreground">{children}</Label>;
}
