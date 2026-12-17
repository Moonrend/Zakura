"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { AnimatePresence, motion } from "framer-motion";
import { Plus, X } from "lucide-react";
import type {
  SpaceToolApprovalConfig,
  ToolApprovalPolicy,
  ToolApprovalScope,
} from "@zakura/shared";
import {
  listModelsByCapability,
  type ChatModelOption,
} from "@/lib/cloud-agent";
import { fetchSpaceApprovals, saveSpaceApprovals } from "@/lib/spaces";
import { useSpaceSettings } from "@/components/space-settings-layout";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import {
  SettingsHeader,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { useAutoSave } from "@/hooks/use-auto-save";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Disclosure } from "@/components/ui/disclosure";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

const POLICIES: Array<{ value: ToolApprovalPolicy; label: string }> = [
  { value: "allow_all", label: "自动允许" },
  { value: "ai", label: "AI 智能审批" },
  { value: "always_ask", label: "始终人工确认" },
];

const SCOPES: Array<{ value: ToolApprovalScope; label: string }> = [
  { value: "risky", label: "有风险或未知的调用" },
  { value: "all", label: "全部调用" },
];

export default function SpaceApprovalsPage() {
  const { spaceId } = useSpaceSettings();
  const [config, setConfig] = useState<SpaceToolApprovalConfig | null>(null);
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);

  const persist = useCallback(
    async (patch: Partial<SpaceToolApprovalConfig>) => {
      const saved = await saveSpaceApprovals(spaceId, patch);
      setConfig(saved);
    },
    [spaceId],
  );

  const { status, error, saveNow } = useAutoSave(persist);

  useEffect(() => {
    let alive = true;
    setConfig(null);
    setLoadError("");
    void Promise.all([
      fetchSpaceApprovals(spaceId),
      listModelsByCapability("evaluation"),
    ])
      .then(([loadedConfig, availableModels]) => {
        if (!alive) return;
        setConfig(loadedConfig);
        setModels(availableModels);
      })
      .catch((err) => {
        if (alive) {
          setLoadError(err instanceof Error ? err.message : String(err));
        }
      });
    return () => {
      alive = false;
    };
  }, [spaceId, reload]);

  const evalItems = useMemo<ModelRouteSelectorItem[]>(
    () =>
      models.flatMap((model) =>
        model.providers.map((route) => ({
          value: route.id,
          label: model.name,
          hint: route.name,
          keywords: [model.alias, route.name],
        })),
      ),
    [models],
  );

  if (!config) {
    return loadError ? (
      <div className="space-y-3">
        <p role="alert" className="text-sm text-destructive">
          {loadError}
        </p>
        <Button
          variant="outline"
          size="sm"
          onClick={() => setReload((v) => v + 1)}
        >
          重试
        </Button>
      </div>
    ) : (
      <PageLoading />
    );
  }

  const update = (patch: Partial<SpaceToolApprovalConfig>) => {
    setConfig((current) => (current ? { ...current, ...patch } : current));
    saveNow(patch);
  };

  const gate = config.aiGate;
  const legacyModel = models.find((model) => model.alias === gate?.routeAlias);
  const selectedRouteId =
    gate?.routeId ??
    (legacyModel?.providers.length === 1
      ? legacyModel.providers[0]?.id
      : undefined);
  const legacyLlm =
    !gate?.routeId &&
    !gate?.routeAlias &&
    (gate?.provider === "llm" || Boolean(gate?.llmModel));

  return (
    <div className="settings-page">
      <SettingsHeader
        title="审批"
        actions={<SettingsSaveIndicator status={status} error={error} />}
      />

      <SettingsSection title="审批策略">
        <div>
          <SettingsRow label="执行策略">
            <Select
              value={config.policy}
              items={POLICIES}
              onValueChange={(value) => {
                if (
                  value === "allow_all" ||
                  value === "ai" ||
                  value === "always_ask"
                ) {
                  update({ policy: value });
                }
              }}
            >
              <SelectTrigger className="w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {POLICIES.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingsRow>

          <Disclosure open={config.policy === "ai"}>
            <div className="mt-2.5 divide-y divide-border/60 border-t border-border/60 pt-1">
              <SettingsRow
                label="审批模型"
                description="由独立评估模型（如 Jev）实时判定调用风险；低置信度或建议拒绝时转人工确认。"
              >
                {evalItems.length > 0 ? (
                  <ModelRouteSelector
                    items={evalItems}
                    value={selectedRouteId}
                    placeholder={
                      legacyLlm
                        ? `原模型：${gate?.llmModel || "传统模型"}`
                        : selectedRouteId
                          ? "已选模型不可用"
                          : "选择评估模型"
                    }
                    onSelectionChange={(routeId) => {
                      const model = models.find((item) =>
                        item.providers.some((route) => route.id === routeId),
                      );
                      if (!routeId || !model) return;
                      const aiGate = {
                        ...config.aiGate,
                        provider: "jev" as const,
                        routeId,
                        routeAlias: model.alias,
                      };
                      update({ aiGate });
                    }}
                  />
                ) : (
                  <Button
                    variant="outline"
                    size="sm"
                    nativeButton={false}
                    render={
                      <Link href="/dashboard/models/upstreams?provider=typesafe" />
                    }
                  >
                    添加评估模型
                  </Button>
                )}
              </SettingsRow>

              <SettingsRow label="审查范围">
                <Select
                  value={config.scope}
                  items={SCOPES}
                  onValueChange={(value) => {
                    if (value === "risky" || value === "all") {
                      update({ scope: value });
                    }
                  }}
                >
                  <SelectTrigger className="w-52">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {SCOPES.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </SettingsRow>

              <SettingsRow
                label="自动放行已知只读工具"
                description="包括读取文件、列目录、读取技能、查询会话与网页检索；执行命令与外部工具仍需审查。"
              >
                <Switch
                  aria-label="自动放行已知只读工具"
                  checked={config.autoAllowReadOnly !== false}
                  onCheckedChange={(value) =>
                    update({ autoAllowReadOnly: Boolean(value) })
                  }
                />
              </SettingsRow>
            </div>
          </Disclosure>
        </div>
      </SettingsSection>

      <MatcherEditor
        key={`${spaceId}-dangerous`}
        label="强制审查的工具"
        description="将默认只读工具或特定命令纳入审查范围，优先于信任放行。"
        value={config.dangerousTools ?? []}
        inlinePlaceholder="例如 Bash(git push*) 或 mcp__github__*"
        placeholder={"fs_read\nBash(git push*)\nmcp__github__*"}
        onSave={(dangerousTools) => update({ dangerousTools })}
      />

      <MatcherEditor
        key={`${spaceId}-safe`}
        label="信任放行的工具"
        description="添加信任的低风险工具。在“始终人工确认”策略下仍需逐次确认。"
        value={config.safeTools ?? []}
        inlinePlaceholder="例如 mcp__docs__search"
        placeholder={"mcp__docs__search\nmcp__docs__get_page"}
        onSave={(safeTools) => update({ safeTools })}
      />
    </div>
  );
}

function MatcherEditor({
  label,
  description,
  value,
  inlinePlaceholder,
  placeholder,
  onSave,
}: {
  label: string;
  description: string;
  value: string[];
  inlinePlaceholder: string;
  placeholder: string;
  onSave: (value: string[]) => void;
}) {
  const [draft, setDraft] = useState(value.join("\n"));
  const [inlineRule, setInlineRule] = useState("");
  const [editing, setEditing] = useState(false);

  function addSingleRule(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = inlineRule.trim();
    if (!trimmed) return;
    if (!value.includes(trimmed)) {
      onSave([...value, trimmed]);
    }
    setInlineRule("");
  }

  function removeSingleRule(target: string) {
    onSave(value.filter((item) => item !== target));
  }

  return (
    <>
      <SettingsSection
        title={label}
        description={description}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setDraft(value.join("\n"));
              setEditing(true);
            }}
          >
            批量编辑
          </Button>
        }
      >
        {value.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            <AnimatePresence initial={false}>
              {value.map((matcher) => (
                <motion.span
                  key={matcher}
                  layout
                  initial={{ opacity: 0, scale: 0.92 }}
                  animate={{ opacity: 1, scale: 1 }}
                  exit={{ opacity: 0, scale: 0.92 }}
                  transition={{
                    duration: 0.16,
                    ease: FLUID_EASE,
                    layout: {
                      type: "spring",
                      stiffness: 500,
                      damping: 38,
                      mass: 0.7,
                    },
                  }}
                  className="inline-flex max-w-full items-center gap-1.5 rounded-lg bg-surface-2 py-1 pr-1.5 pl-2.5 font-mono text-xs text-foreground ring-1 ring-border/70"
                >
                  <span className="truncate">{matcher}</span>
                  <button
                    type="button"
                    aria-label={`移除 ${matcher}`}
                    title={`移除 ${matcher}`}
                    onClick={() => removeSingleRule(matcher)}
                    className="inline-flex size-4 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-hover hover:text-destructive focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
                  >
                    <X className="size-3" />
                  </button>
                </motion.span>
              ))}
            </AnimatePresence>
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">未添加自定义规则</p>
        )}

        <form
          onSubmit={addSingleRule}
          className="flex flex-wrap items-center gap-2 pt-1"
        >
          <Input
            aria-label={`添加${label}规则`}
            value={inlineRule}
            onChange={(event) => setInlineRule(event.target.value)}
            placeholder={inlinePlaceholder}
            className="h-8 max-w-xs flex-1 font-mono text-xs"
          />
          <Button
            type="submit"
            size="sm"
            variant="outline"
            disabled={!inlineRule.trim()}
          >
            <Plus className="size-3.5" />
            添加
          </Button>
        </form>
      </SettingsSection>

      <Dialog open={editing} onOpenChange={setEditing}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{label}</DialogTitle>
            <DialogDescription>
              每行一条工具名或匹配规则，支持通配符（如 Bash(git
              push*)、mcp__github__*）。
            </DialogDescription>
          </DialogHeader>
          <Textarea
            aria-label={label}
            value={draft}
            rows={6}
            placeholder={placeholder}
            className="font-mono text-xs"
            onChange={(event) => setDraft(event.target.value)}
          />
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setEditing(false)}
            >
              取消
            </Button>
            <Button
              type="button"
              onClick={() => {
                const next = [
                  ...new Set(
                    draft
                      .split("\n")
                      .map((line) => line.trim())
                      .filter(Boolean),
                  ),
                ];
                onSave(next);
                setEditing(false);
              }}
            >
              保存规则
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
