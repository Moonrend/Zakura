"use client";

import { useEffect, useState } from "react";
import { RotateCcw } from "lucide-react";
import { ModelRouteSelector } from "@/components/models/model-route-selector";
import {
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
} from "@/components/settings-shell";
import { useSpaceSettings } from "@/components/space-settings-layout";
import { modelSelectTriggerClass, SpaceSettingsSection } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tooltip } from "@/components/ui/tooltip";
import type { SaveStatus } from "@/hooks/use-auto-save";
import { api } from "@/lib/api";
import { listModelsByCapability, type ChatModelOption, type ModelCapabilityFilter } from "@/lib/cloud-agent";
import { safeConnectionText } from "@/lib/connection-text";

const groups = [
  ["对话与上下文", [
    ["model", "chat", "对话", "Bot 和会话单独选择的模型优先。", "自动路由"],
    ["visionModel", "chat", "图片理解", "用于未指定模型且带图片的对话，请选择支持图片输入的模型。", "跟随对话模型"],
    ["compactModel", "chat", "上下文压缩", "为长对话生成摘要。所选模型不可用时跟随对话模型。", "跟随对话模型"],
  ]],
  ["后台任务", [
    ["toolModel", "chat", "辅助模型", "为标题和记忆任务提供默认模型，建议选择响应快的模型。", "跟随对话模型"],
    ["titleModel", "chat", "会话标题", "根据对话内容生成标题。", "跟随辅助模型"],
    ["memoryModel", "chat", "记忆提取", "从对话中整理需要长期保留的信息。", "跟随辅助模型"],
  ]],
  ["媒体生成", [
    ["imageModel", "image", "图片生成", "用于网关的图片生成请求。", "自动路由"],
    ["videoModel", "video", "视频生成", "用于网关的视频生成请求。", "自动路由"],
  ]],
  ["检索与评估", [
    ["embeddingModel", "embedding", "向量化", "用于文本向量和未指定路由的记忆检索。", "自动路由"],
    ["rerankModel", "rerank", "重排序", "用于网关的检索结果重排序请求。", "自动路由"],
    ["evaluationModel", "evaluation", "工具评估", "仅在启用 Jev 智能审批且未指定评估模型时使用。", "交由人工确认"],
  ]],
] as const;

type Config = { cloud: Record<string, string | undefined> };
type Inventory = Partial<Record<ModelCapabilityFilter, ChatModelOption[]>>;

export default function SpaceModelsPage() {
  const { spaceId } = useSpaceSettings();
  return <ModelSettings key={spaceId} spaceId={spaceId} />;
}

function ModelSettings({ spaceId }: { spaceId: string }) {
  const path = `/api/spaces/${encodeURIComponent(spaceId)}/gateway/config`;
  const [config, setConfig] = useState<Config | null>(null);
  const [models, setModels] = useState<Inventory>({});
  const [saving, setSaving] = useState("");
  const [status, setStatus] = useState<SaveStatus>("idle");
  const [saveError, setSaveError] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let active = true;
    setError("");
    const capabilities = new Set(groups.flatMap(([, rows]) => rows.map(([, cap]) => cap)));
    void Promise.all([
      api<Config>(path, { cacheTtlMs: false }),
      Promise.all([...capabilities].map(async (cap) => [cap, await listModelsByCapability(cap, true)] as const)),
    ]).then(([result, inventory]) => {
      if (!active) return;
      setConfig(result);
      setModels(Object.fromEntries(inventory));
    }).catch((err) => { if (active) setError(safeConnectionText(err)); });
    return () => { active = false; };
  }, [path, reload]);

  useEffect(() => {
    if (status !== "saved") return;
    const timer = window.setTimeout(() => setStatus("idle"), 1600);
    return () => window.clearTimeout(timer);
  }, [status]);

  async function save(key: string, alias: string | null, route: string | null) {
    setSaving(key);
    setStatus("saving");
    setSaveError(null);
    try {
      setConfig(await api<Config>(path, { method: "PUT", json: { [key]: alias, [`${key}RouteId`]: route } }));
      setStatus("saved");
    } catch (err) {
      setSaveError(safeConnectionText(err));
      setStatus("error");
    } finally {
      setSaving("");
    }
  }

  return (
    <PageShell width="narrow">
      <PageHeader
        title="模型"
        description="每种用途在当前空间使用的默认模型。重置后恢复该用途的默认行为。"
        actions={<SettingsSaveIndicator status={status} error={saveError} />}
      />
      {error ? (
        <SettingsLoadError label="模型设置" error={error} onRetry={() => setReload(reload + 1)} />
      ) : !config ? (
        <PageLoading rows={6} />
      ) : (
        groups.map(([group, rows]) => (
          <SpaceSettingsSection key={group} title={group}>
            {rows.map(([key, capability, label, description, fallback]) => {
              const list = models[capability] ?? [];
              const alias = config.cloud[key];
              const route = config.cloud[`${key}RouteId`];
              const selected = list.find((m) => route ? m.providers.some((p) => p.id === route) : m.alias === alias);
              const pinned = selected?.providers.find((p) => p.id === route);
              const configured = Boolean(alias || route);
              const missing = configured && !selected;
              return (
                <SettingsRow
                  key={key}
                  label={label}
                  description={
                    <>
                      {description}
                      {missing ? <span className="block text-destructive">{alias || route} 已不可用，请重新选择或重置。</span> : null}
                      {pinned ? <span className="block">固定提供商：{pinned.name}</span> : null}
                    </>
                  }
                >
                  <div className="flex max-w-full items-center gap-1" aria-busy={saving === key}>
                    <ModelRouteSelector
                      ariaLabel={`选择${label.endsWith("模型") ? label : `${label}模型`}`}
                      items={list.map((m) => ({ value: m.alias, label: m.name, providers: m.providers, hint: m.upstream, keywords: [m.alias, m.upstream ?? ""] }))}
                      value={selected?.alias ?? null}
                      routeId={route ?? null}
                      placeholder={missing ? "选择其他模型" : list.length ? fallback : "暂无可用模型"}
                      disabled={!!saving || !list.length}
                      onSelectionChange={(value, id) => void save(key, value, id)}
                      align="end"
                      className={modelSelectTriggerClass}
                    />
                    <Tooltip content={`重置为${fallback}`}>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`重置${label}`}
                        disabled={!configured || !!saving}
                        onClick={() => void save(key, null, null)}
                      >
                        <RotateCcw />
                      </Button>
                    </Tooltip>
                  </div>
                </SettingsRow>
              );
            })}
          </SpaceSettingsSection>
        ))
      )}
    </PageShell>
  );
}
