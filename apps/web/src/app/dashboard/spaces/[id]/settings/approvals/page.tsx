"use client";

import { SpaceSettingsSection } from "@/components/space-settings-section";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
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
import { api } from "@/lib/api";
import { useSpaceSettings } from "@/components/space-settings-layout";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import {
  SettingsRow,
  SettingsSaveIndicator,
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
  const [spaceModel, setSpaceModel] = useState("");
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
      api<{ cloud: { evaluationModel?: string } }>(`/api/spaces/${encodeURIComponent(spaceId)}/gateway/config`, { cacheTtlMs: false }),
    ])
      .then(([loadedConfig, availableModels, defaults]) => {
        if (!alive) return;
        setSpaceModel(defaults.cloud.evaluationModel ?? "");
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
    <div className="settings-page min-w-0 [overflow-wrap:anywhere]">
      <header className="flex items-center justify-between gap-2">
        <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">审批</h1>
        {status !== "idle" && <SettingsSaveIndicator status={status} error={error} />}
      </header>

      <SpaceSettingsSection>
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
              <SelectTrigger aria-label="执行策略" className="w-44">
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
            <div className="mt-3 rounded-xl bg-surface-2 p-3 sm:p-4">
              <SettingsRow
                label="审批模型"
                description="模型无法确定或建议拒绝时，转为人工确认。"
              >
                {evalItems.length > 0 ? (
                  <ModelRouteSelector
                    items={[{ value: "__inherit__", label: spaceModel ? `Space 默认 · ${spaceModel}` : "跟随 Space（人工确认）" }, ...evalItems]}
                    value={selectedRouteId || (!legacyLlm && !gate?.routeAlias ? "__inherit__" : undefined)}
                    placeholder={
                      legacyLlm
                        ? `原模型：${gate?.llmModel || "传统模型"}`
                        : selectedRouteId
                          ? "已选模型不可用"
                          : "选择评估模型"
                    }
                    onSelectionChange={(routeId) => {
                      if (routeId === "__inherit__") {
                        update({ aiGate: { ...gate, provider: "jev", routeId: "", routeAlias: "", llmModel: "" } });
                        return;
                      }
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
                  <SelectTrigger aria-label="审查范围" className="w-52">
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
                htmlFor="approval-read-only"
                label="自动放行已知只读工具"
                description="读取文件、目录、技能、会话和网页可免审。命令和外部工具仍需审查。"
              >
                <Switch
                  id="approval-read-only"
                  checked={config.autoAllowReadOnly !== false}
                  onCheckedChange={(value) =>
                    update({ autoAllowReadOnly: Boolean(value) })
                  }
                />
              </SettingsRow>
            </div>
          </Disclosure>
        </div>
      </SpaceSettingsSection>

      <MatcherEditor
        key={`${spaceId}-dangerous`}
        label="强制审查的工具"
        description="优先于信任规则，只读工具也会审查。"
        value={config.dangerousTools ?? []}
        inlinePlaceholder="例如 Bash(git push*) 或 mcp__github__*"
        placeholder={"fs_read\nBash(git push*)\nmcp__github__*"}
        onSave={(dangerousTools) => update({ dangerousTools })}
      />

      <MatcherEditor
        key={`${spaceId}-safe`}
        label="信任放行的工具"
        description="选择“始终人工确认”时仍需逐次确认。"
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
      <SpaceSettingsSection
        title={label}
        description={description}
        action={
          <Button
            size="sm"
            variant="outline"
            aria-label={`批量编辑${label}`}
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
          <ul className="space-y-1 text-sm">
            {value.map((matcher) => (
              <li key={matcher} className="flex items-center justify-between gap-2 py-1">
                <code className="min-w-0 whitespace-pre-wrap">{matcher}</code>
                <Button size="icon" variant="ghost" aria-label={`移除 ${matcher}`} onClick={() => removeSingleRule(matcher)}>
                  <X />
                </Button>
              </li>
            ))}
          </ul>
        ) : null}

        <form
          onSubmit={addSingleRule}
          className="flex flex-wrap items-center gap-2 pt-1"
        >
          <Input
            aria-label={`添加${label}规则`}
            value={inlineRule}
            onChange={(event) => setInlineRule(event.target.value)}
            placeholder={inlinePlaceholder}
            className="h-9 min-w-0 max-w-md flex-1 font-mono text-sm"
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
      </SpaceSettingsSection>

      <Dialog open={editing} onOpenChange={setEditing}>
        <DialogContent className="overflow-y-auto [overflow-wrap:anywhere] sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{label}</DialogTitle>
            <DialogDescription>
              每行一条规则，* 代表任意字符。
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
