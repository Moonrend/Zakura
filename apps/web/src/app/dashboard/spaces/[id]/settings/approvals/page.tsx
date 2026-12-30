"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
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
import { modelSelectTriggerClass, SpaceSettingsSection } from "@/components/space-settings-section";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import {
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  switchLabelHidden,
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
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip } from "@/components/ui/tooltip";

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
  // Members without 管理工具审批 still see the rules, read-only.
  const canManage = usePermissions().can("approvals.manage");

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

  const header = (
    <PageHeader
      title="审批"
      description={canManage ? "Bot 调用工具前是否需要确认。" : `Bot 调用工具前是否需要确认。${permissionNeededText("approvals.manage")}`}
      actions={<SettingsSaveIndicator status={status} error={error} />}
    />
  );

  if (!config) {
    return (
      <PageShell width="narrow">
        {header}
        {loadError ? (
          <SettingsLoadError label="审批设置" error={loadError} onRetry={() => setReload((v) => v + 1)} />
        ) : (
          <PageLoading rows={4} />
        )}
      </PageShell>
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
    <PageShell width="narrow">
      {header}

      <SpaceSettingsSection aria-label="执行策略">
        <SettingsRow label="执行策略" description="AI 智能审批会先让模型判断，只把拿不准的调用交给你。">
          <Select
            disabled={!canManage}
            value={config.policy}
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
            <SelectTrigger aria-label="执行策略" className="w-56" />
            <SelectContent>
              {POLICIES.map((option, index) => (
                <SelectItem key={option.value} index={index} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>

        {config.policy === "ai" ? (
          <SettingsRow
            label="审批模型"
            description="模型无法确定或建议拒绝时，转为人工确认。"
          >
            {evalItems.length > 0 ? (
              <ModelRouteSelector
                ariaLabel="选择审批模型"
                disabled={!canManage}
                items={[{ value: "__inherit__", label: spaceModel ? `Space 默认（${spaceModel}）` : "跟随 Space（人工确认）" }, ...evalItems]}
                value={selectedRouteId || (!legacyLlm && !gate?.routeAlias ? "__inherit__" : undefined)}
                placeholder={
                  legacyLlm
                    ? `原模型：${gate?.llmModel || "传统模型"}`
                    : selectedRouteId
                      ? "已选模型不可用"
                      : "选择评估模型"
                }
                align="end"
                className={modelSelectTriggerClass}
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
                variant="secondary"
                size="compact"
                disabled={!canManage}
                render={<Link href="/dashboard/models/upstreams?provider=typesafe" />}
              >
                添加评估模型
              </Button>
            )}
          </SettingsRow>
        ) : null}

        {config.policy === "ai" ? (
          <SettingsRow label="审查范围" description="只审查有风险的调用更快，全部审查更稳妥。">
            <Select
              disabled={!canManage}
              value={config.scope}
              onValueChange={(value) => {
                if (value === "risky" || value === "all") {
                  update({ scope: value });
                }
              }}
            >
              <SelectTrigger aria-label="审查范围" className="w-56" />
              <SelectContent>
                {SCOPES.map((item, index) => (
                  <SelectItem key={item.value} index={index} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingsRow>
        ) : null}

        {config.policy === "ai" ? (
          <SettingsRow
            label="自动放行已知只读工具"
            description="读取文件、目录、技能、会话和网页可免审。命令和外部工具仍需审查。"
          >
            <Switch
              label="自动放行已知只读工具"
              className={switchLabelHidden}
              checked={config.autoAllowReadOnly !== false}
              disabled={!canManage}
              onToggle={() => update({ autoAllowReadOnly: config.autoAllowReadOnly === false })}
            />
          </SettingsRow>
        ) : null}
      </SpaceSettingsSection>

      <MatcherEditor
        key={`${spaceId}-dangerous`}
        label="强制审查的工具"
        description="优先于信任规则，只读工具也会审查。"
        value={config.dangerousTools ?? []}
        inlinePlaceholder="例如 Bash(git push*) 或 mcp__github__*"
        placeholder={"fs_read\nBash(git push*)\nmcp__github__*"}
        onSave={(dangerousTools) => update({ dangerousTools })}
        disabled={!canManage}
      />

      <MatcherEditor
        key={`${spaceId}-safe`}
        label="信任放行的工具"
        description="选择“始终人工确认”时仍需逐次确认。"
        value={config.safeTools ?? []}
        inlinePlaceholder="例如 mcp__docs__search"
        placeholder={"mcp__docs__search\nmcp__docs__get_page"}
        onSave={(safeTools) => update({ safeTools })}
        disabled={!canManage}
      />
    </PageShell>
  );
}

function MatcherEditor({
  label,
  description,
  value,
  inlinePlaceholder,
  placeholder,
  onSave,
  disabled = false,
}: {
  label: string;
  description: string;
  value: string[];
  inlinePlaceholder: string;
  placeholder: string;
  onSave: (value: string[]) => void;
  disabled?: boolean;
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
            size="compact"
            variant="secondary"
            aria-label={`批量编辑${label}`}
            disabled={disabled}
            onClick={() => {
              setDraft(value.join("\n"));
              setEditing(true);
            }}
          >
            批量编辑
          </Button>
        }
      >
        {value.map((matcher) => (
          <div key={matcher} className="flex items-center justify-between gap-2">
            <code className="min-w-0 font-mono text-caption whitespace-pre-wrap">{matcher}</code>
            <Tooltip content="移除">
              <Button size="icon-compact" variant="ghost" aria-label={`移除 ${matcher}`} disabled={disabled} onClick={() => removeSingleRule(matcher)}>
                <X />
              </Button>
            </Tooltip>
          </div>
        ))}

        <form onSubmit={addSingleRule} className="flex items-center gap-2">
          <Input
            aria-label={`添加${label}规则`}
            value={inlineRule}
            onChange={(event) => setInlineRule(event.target.value)}
            placeholder={inlinePlaceholder}
            disabled={disabled}
            className="min-w-0 flex-1 font-mono"
          />
          <Button
            type="submit"
            variant="secondary"
            leadingIcon={Plus}
            disabled={disabled || !inlineRule.trim()}
          >
            添加
          </Button>
        </form>
      </SpaceSettingsSection>

      <Dialog open={editing} onOpenChange={setEditing}>
        <DialogContent size="lg">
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
            className="font-mono"
            onChange={(event) => setDraft(event.target.value)}
          />
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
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
