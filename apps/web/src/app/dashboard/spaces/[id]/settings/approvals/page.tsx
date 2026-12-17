"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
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

        {config.policy === "ai" ? (
          <>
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
          </>
        ) : null}
      </SettingsSection>

      <SettingsSection
        title="工具匹配规则"
        description="每行一条工具名或匹配规则，支持 Claude 钩子通配符（如 Bash(git push*)、mcp__github__*）。强制审查优先于信任放行。"
      >
        <MatcherEditor
          key={`${spaceId}-dangerous`}
          label="强制审查的工具"
          description="将默认只读工具或特定命令纳入审查范围。"
          value={config.dangerousTools ?? []}
          placeholder={"fs_read\nBash(git push*)\nmcp__github__*"}
          onSave={(dangerousTools) => update({ dangerousTools })}
        />
        <MatcherEditor
          key={`${spaceId}-safe`}
          label="信任放行的工具"
          description="添加信任的低风险工具。在“始终人工确认”策略下仍需逐次确认。"
          value={config.safeTools ?? []}
          placeholder={"mcp__docs__search\nmcp__docs__get_page"}
          onSave={(safeTools) => update({ safeTools })}
        />
      </SettingsSection>
    </div>
  );
}

function MatcherEditor({
  label,
  description,
  value,
  placeholder,
  onSave,
}: {
  label: string;
  description: string;
  value: string[];
  placeholder: string;
  onSave: (value: string[]) => void;
}) {
  const [draft, setDraft] = useState(value.join("\n"));
  const [editing, setEditing] = useState(false);

  return (
    <div className="space-y-2 border-t border-border/60 pt-3 first:border-t-0 first:pt-0">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-medium">{label}</span>
        {!editing ? (
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              setDraft(value.join("\n"));
              setEditing(true);
            }}
          >
            编辑
          </Button>
        ) : null}
      </div>
      {editing ? (
        <>
          <Textarea
            aria-label={label}
            value={draft}
            rows={3}
            placeholder={placeholder}
            className="font-mono text-xs"
            onChange={(event) => setDraft(event.target.value)}
          />
          <div className="flex justify-end gap-2">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => setEditing(false)}
            >
              取消
            </Button>
            <Button
              size="sm"
              variant="outline"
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
          </div>
        </>
      ) : value.length ? (
        <ul className="space-y-1 text-xs">
          {value.map((matcher) => (
            <li key={matcher} className="break-all font-mono">
              {matcher}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-xs text-muted-foreground">未添加自定义规则</p>
      )}
      <p className="text-xs text-muted-foreground">{description}</p>
    </div>
  );
}
