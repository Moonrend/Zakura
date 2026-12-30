"use client";

import Link from "next/link";
import { useCallback, useEffect, useMemo, useState } from "react";
import { switchLabelHidden } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { listModelsByCapability, type ChatModelOption } from "@/lib/cloud-agent";
import { cn } from "@/lib/utils";

export type EmbeddingRoute = {
  id: string;
  name: string;
  slug: string;
  model: string;
  isDefault: boolean;
  options?: { dimensions?: number };
  upstream?: { name?: string; protocol?: string };
};

/** Built-in 向量只走模型路由，不再手填 baseUrl / model */
export type EmbeddingFormValue = {
  enabled: boolean;
  /** 逻辑模型 alias；空表示沿用团队默认 */
  model: string;
  /** 固定上游部署；null 表示该 alias 下自动路由 */
  routeId: string | null;
};

export function embeddingFromConfig(
  emb: Record<string, unknown>,
  models: ChatModelOption[],
): EmbeddingFormValue {
  const routeId = typeof emb.routeId === "string" ? emb.routeId.trim() : "";
  const routeSlug = typeof emb.routeSlug === "string" ? emb.routeSlug.trim() : "";

  if (routeId) {
    const matched = models.find((m) => m.providers.some((p) => p.id === routeId));
    return {
      enabled: emb.enabled === true,
      model: matched?.alias ?? routeSlug,
      routeId,
    };
  }

  if (routeSlug) {
    return {
      enabled: emb.enabled === true,
      model: routeSlug,
      routeId: null,
    };
  }

  const fallback = models.find((m) => m.isDefault) ?? models[0];
  return {
    enabled: emb.enabled === true,
    model: fallback?.alias ?? "",
    routeId: fallback?.defaultRouteId ?? null,
  };
}

export function embeddingToConfig(value: EmbeddingFormValue): Record<string, unknown> {
  const base: Record<string, unknown> = { enabled: value.enabled };
  if (!value.enabled) return base;
  if (value.routeId) {
    base.routeId = value.routeId;
  } else if (value.model) {
    base.routeSlug = value.model;
  }
  return base;
}

export function embeddingSummary(
  config: Record<string, unknown>,
  models: ChatModelOption[],
): string | null {
  const emb =
    config.embedding && typeof config.embedding === "object"
      ? (config.embedding as Record<string, unknown>)
      : null;
  if (!emb || emb.enabled !== true) return null;

  const routeId = typeof emb.routeId === "string" ? emb.routeId : "";
  const routeSlug = typeof emb.routeSlug === "string" ? emb.routeSlug : "";
  const byRoute = routeId
    ? models.find((m) => m.providers.some((p) => p.id === routeId))
    : undefined;
  const byAlias = routeSlug ? models.find((m) => m.alias === routeSlug) : undefined;
  const model = byRoute ?? byAlias ?? models.find((m) => m.isDefault);

  if (model) return `向量检索：${model.name}`;
  if (!routeId && !routeSlug) return "向量检索：团队默认";
  return "向量检索：已选模型";
}

type Props = {
  value: EmbeddingFormValue;
  onChange: (next: EmbeddingFormValue) => void;
  models: ChatModelOption[];
  modelsLoading?: boolean;
  onReloadModels?: () => void;
  className?: string;
};

export function EmbeddingConfigFields({
  value,
  onChange,
  models,
  modelsLoading = false,
  onReloadModels,
  className,
}: Props) {
  const patch = (p: Partial<EmbeddingFormValue>) => onChange({ ...value, ...p });
  const hasModels = models.length > 0;

  const items = useMemo<ModelRouteSelectorItem[]>(
    () =>
      models.map((m) => ({
        value: m.alias,
        label: m.name,
        hint: m.upstream,
        keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
        providers: m.providers,
      })),
    [models],
  );

  const displayModel =
    value.model || models.find((m) => m.isDefault)?.alias || models[0]?.alias || "";

  const selected = models.find((m) => m.alias === displayModel) ?? null;
  const selectedProvider = value.routeId
    ? selected?.providers.find((p) => p.id === value.routeId)
    : undefined;

  return (
    <div className={cn("flex flex-col gap-4", className)}>
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <p className="text-body font-medium">向量检索</p>
          <p className="text-caption text-muted-foreground">按语义找回相关记忆，需要一个向量模型。</p>
        </div>
        <Switch
          label="启用向量检索"
          className={switchLabelHidden}
          checked={value.enabled}
          onToggle={() => patch({ enabled: !value.enabled })}
        />
      </div>

      {value.enabled ? (
        modelsLoading ? (
          <div aria-label="正在加载向量模型" className="flex flex-col gap-2">
            <div className="h-4 w-16 rounded-[4px] bg-hover" />
            <div className="h-9 w-full rounded-[4px] bg-hover" />
          </div>
        ) : !hasModels ? (
          <p className="text-caption text-muted-foreground">
            还没有向量模型。
            <Link
              href="/dashboard/models/upstreams"
              className="ml-1 text-foreground underline underline-offset-4"
            >
              配置供应商
            </Link>
          </p>
        ) : (
          <div className="flex flex-col gap-2">
            <p aria-hidden className="text-body text-muted-foreground">向量模型</p>
            <ModelRouteSelector
              items={items}
              value={displayModel}
              routeId={value.routeId}
              onSelectionChange={(alias, routeId) => {
                if (!alias) return;
                patch({ model: alias, routeId });
              }}
              ariaLabel="向量模型"
              className="w-full"
              placeholder="选择模型"
            />
            <div className="flex items-center justify-between gap-2">
              <span className="min-w-0 truncate text-caption text-muted-foreground">
                {selectedProvider?.name ?? (selected?.upstream && `自动选择上游（${selected.upstream}）`)}
              </span>
              {onReloadModels && (
                <Button variant="ghost" size="compact" onClick={onReloadModels}>
                  刷新列表
                </Button>
              )}
            </div>
          </div>
        )
      ) : null}
    </div>
  );
}

export function useEmbeddingModels() {
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setModels(await listModelsByCapability("embedding"));
    } catch {
      setModels([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  return { models, loading, reload: load };
}

/** @deprecated 使用 useEmbeddingModels */
export function useEmbeddingRoutes() {
  const { models, loading, reload } = useEmbeddingModels();
  const routes = useMemo<EmbeddingRoute[]>(
    () =>
      models.flatMap((m) =>
        m.providers.map((p) => ({
          id: p.id,
          name: m.name,
          slug: m.alias,
          model: m.alias,
          isDefault: Boolean(m.isDefault && (!m.defaultRouteId || m.defaultRouteId === p.id)),
          upstream: { name: p.name },
        })),
      ),
    [models],
  );
  return { routes, loading, reload };
}

export function validateEmbeddingForm(
  value: EmbeddingFormValue,
  models: ChatModelOption[],
): string | null {
  if (!value.enabled) return null;
  if (models.length === 0) {
    return "请先添加或同步向量模型";
  }
  if (!value.model) return "请选择 向量模型";
  if (!models.some((m) => m.alias === value.model)) {
    return "请选择已有的 向量模型";
  }
  if (value.routeId && !models.some((m) => m.providers.some((p) => p.id === value.routeId))) {
    return "请选择已有的 向量模型";
  }
  return null;
}

/** @deprecated 已移除哨兵值 */
export const DEFAULT_ROUTE = "";
