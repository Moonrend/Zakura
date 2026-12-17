"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { listChatModels, type ChatModelOption } from "@/lib/cloud-agent";
import type { SaveStatus } from "@/hooks/use-auto-save";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import {
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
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
import { Textarea } from "@/components/ui/textarea";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

type ModelMapRow = { id: string; from: string; to: string };
type GatewayConfig = {
  cloud: {
    model?: string;
    modelRouteId?: string | null;
    gatewayModelMap?: Record<string, string>;
    gatewayRequestDefaults?: Record<string, Record<string, unknown>>;
  };
};

export function SpaceGatewaySettings({ spaceId }: { spaceId: string }) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [model, setModel] = useState("");
  const [modelRouteId, setModelRouteId] = useState<string | null>(null);
  const [chatModels, setChatModels] = useState<ChatModelOption[]>([]);
  const [mapRows, setMapRows] = useState<ModelMapRow[]>([]);
  const mapRowsRef = useRef(mapRows);
  mapRowsRef.current = mapRows;
  const [saving, setSaving] = useState(false);
  const [savingMap, setSavingMap] = useState(false);
  const [saveStatus, setSaveStatus] = useState<SaveStatus>("idle");
  const [saveError, setSaveError] = useState<string | null>(null);
  const savedTimerRef = useRef<number | null>(null);
  const [defaults, setDefaults] = useState("");
  const [defaultsDraft, setDefaultsDraft] = useState("");
  const [defaultsOpen, setDefaultsOpen] = useState(false);
  const [savingDefaults, setSavingDefaults] = useState(false);

  useEffect(() => {
    return () => {
      if (savedTimerRef.current !== null) {
        window.clearTimeout(savedTimerRef.current);
      }
    };
  }, []);

  function markSaving() {
    if (savedTimerRef.current !== null) {
      window.clearTimeout(savedTimerRef.current);
      savedTimerRef.current = null;
    }
    setSaveError(null);
    setSaveStatus("saving");
  }

  function markSaved() {
    setSaveError(null);
    setSaveStatus("saved");
    if (savedTimerRef.current !== null) {
      window.clearTimeout(savedTimerRef.current);
    }
    savedTimerRef.current = window.setTimeout(() => {
      setSaveStatus("idle");
      savedTimerRef.current = null;
    }, 2400);
  }

  function markSaveError(err: unknown) {
    const message = err instanceof Error ? err.message : String(err);
    setSaveError(message);
    setSaveStatus("error");
    toast.error(message);
  }

  useEffect(() => {
    let cancelled = false;
    void Promise.all([
      api<GatewayConfig>(`/api/spaces/${spaceId}/gateway/config`),
      listChatModels(),
    ])
      .then(([config, models]) => {
        if (cancelled) return;
        setModel(config.cloud.model ?? "");
        setModelRouteId(config.cloud.modelRouteId ?? null);
        const formattedDefaults = config.cloud.gatewayRequestDefaults
          ? JSON.stringify(config.cloud.gatewayRequestDefaults, null, 2)
          : "";
        setDefaults(formattedDefaults);
        setDefaultsDraft(formattedDefaults);
        setMapRows(
          Object.entries(config.cloud.gatewayModelMap ?? {}).map(
            ([from, to], i) => ({
              id: `${i}-${from}`,
              from,
              to,
            }),
          ),
        );
        setChatModels(models);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [spaceId]);

  const modelItems = useMemo<ModelRouteSelectorItem[]>(
    () =>
      chatModels.map((item) => ({
        value: item.alias,
        label: item.name || item.alias,
        hint:
          item.providers.map((provider) => provider.name).join(" / ") ||
          item.upstream,
        providers: item.providers,
        reasoning: item.reasoning,
        reasoningLevels: item.reasoningLevels,
        defaultReasonLevel: item.defaultReasonLevel,
      })),
    [chatModels],
  );

  async function saveModel(alias: string, routeId: string | null) {
    const previous = { model, modelRouteId };
    setModel(alias);
    setModelRouteId(routeId);
    setSaving(true);
    markSaving();
    try {
      await api(`/api/spaces/${spaceId}/gateway/config`, {
        method: "PUT",
        json: { model: alias || null, modelRouteId: routeId },
      });
      markSaved();
    } catch (err) {
      setModel(previous.model);
      setModelRouteId(previous.modelRouteId);
      markSaveError(err);
    } finally {
      setSaving(false);
    }
  }

  async function saveMap(rows: ModelMapRow[]) {
    const gatewayModelMap: Record<string, string> = {};
    for (const row of rows) {
      if (row.from.trim() && row.to.trim()) {
        gatewayModelMap[row.from.trim()] = row.to.trim();
      }
    }
    setSavingMap(true);
    markSaving();
    try {
      await api(`/api/spaces/${spaceId}/gateway/config`, {
        method: "PUT",
        json: {
          gatewayModelMap: Object.keys(gatewayModelMap).length
            ? gatewayModelMap
            : null,
        },
      });
      markSaved();
    } catch (err) {
      markSaveError(err);
    } finally {
      setSavingMap(false);
    }
  }

  function updateRow(
    id: string,
    patch: Partial<Pick<ModelMapRow, "from" | "to">>,
  ) {
    setSaveStatus("dirty");
    setMapRows((rows) =>
      rows.map((row) => (row.id === id ? { ...row, ...patch } : row)),
    );
  }

  async function saveDefaults() {
    setSavingDefaults(true);
    markSaving();
    try {
      const trimmed = defaultsDraft.trim();
      const value = trimmed ? JSON.parse(trimmed) : null;
      await api(`/api/spaces/${spaceId}/gateway/config`, {
        method: "PUT",
        json: { gatewayRequestDefaults: value },
      });
      const normalized = value ? JSON.stringify(value, null, 2) : "";
      setDefaults(normalized);
      setDefaultsDraft(normalized);
      setDefaultsOpen(false);
      markSaved();
      toast.success("请求默认参数已保存");
    } catch (err) {
      markSaveError(err);
    } finally {
      setSavingDefaults(false);
    }
  }

  if (loading) return <PageLoading />;
  if (error) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        模型设置加载失败：{error}
      </p>
    );
  }

  return (
    <>
      <SettingsSection
        title="AI Gateway 模型路由"
        description="客户端未指定模型或请求默认路由时使用，并支持将指定请求模型名转发到目标模型。"
        action={
          <SettingsSaveIndicator status={saveStatus} error={saveError} />
        }
      >
        <SettingsRow
          label="默认路由模型"
          description={
            defaults.trim()
              ? "已配置协议默认请求参数"
              : "可按协议配置默认请求参数"
          }
        >
          <ModelRouteSelector
            items={modelItems}
            value={
              model || chatModels.find((item) => item.isDefault)?.alias || ""
            }
            routeId={modelRouteId}
            onSelectionChange={(alias, routeId) => {
              if (alias) void saveModel(alias, routeId);
            }}
            disabled={!chatModels.length || saving}
            placeholder={chatModels.length ? "选择模型" : "暂无模型"}
            className="h-8 w-56 justify-between rounded-lg border border-input bg-transparent px-2.5 font-normal text-foreground sm:w-64"
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              setDefaultsDraft(defaults);
              setDefaultsOpen(true);
            }}
          >
            默认请求参数
          </Button>
        </SettingsRow>

        <div className="space-y-3 border-t border-border/60 pt-3.5">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 space-y-0.5">
              <div className="text-sm font-medium text-foreground">
                模型名转发
              </div>
              <p className="text-xs text-muted-foreground">
                将客户端请求的模型名转发到指定模型；未设置时透传客户端请求的模型名。
              </p>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={savingMap}
              onClick={() => {
                setMapRows((rows) => [
                  ...rows,
                  { id: crypto.randomUUID(), from: "", to: "" },
                ]);
              }}
            >
              <Plus className="size-3.5" />
              添加映射
            </Button>
          </div>

          <AnimatePresence initial={false}>
            {mapRows.length > 0 ? (
              <motion.div
                key="gateway-map-list"
                initial={{ height: 0, opacity: 0 }}
                animate={{ height: "auto", opacity: 1 }}
                exit={{ height: 0, opacity: 0 }}
                transition={{ duration: 0.2, ease: FLUID_EASE }}
                className="overflow-hidden"
              >
                <div className="space-y-2 rounded-xl bg-surface-2/60 p-3 ring-1 ring-border/65">
                  <AnimatePresence initial={false}>
                    {mapRows.map((row) => (
                      <motion.div
                        key={row.id}
                        initial={{ height: 0, opacity: 0 }}
                        animate={{ height: "auto", opacity: 1 }}
                        exit={{ height: 0, opacity: 0 }}
                        transition={{ duration: 0.18, ease: FLUID_EASE }}
                        className="overflow-hidden"
                      >
                        <div className="flex items-center gap-2 py-0.5">
                          <Input
                            aria-label="客户端模型名"
                            value={row.from}
                            placeholder="客户端模型名"
                            className="min-w-0 flex-1 bg-background font-mono text-xs"
                            onChange={(event) =>
                              updateRow(row.id, { from: event.target.value })
                            }
                            onBlur={() => void saveMap(mapRowsRef.current)}
                          />
                          <span
                            aria-hidden="true"
                            className="shrink-0 text-xs text-muted-foreground"
                          >
                            →
                          </span>
                          <Input
                            aria-label="实际模型名"
                            value={row.to}
                            placeholder="实际模型名"
                            className="min-w-0 flex-1 bg-background font-mono text-xs"
                            onChange={(event) =>
                              updateRow(row.id, { to: event.target.value })
                            }
                            onBlur={() => void saveMap(mapRowsRef.current)}
                          />
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="ghost"
                            disabled={savingMap}
                            aria-label="删除转发"
                            className="shrink-0 text-muted-foreground hover:text-destructive"
                            onClick={() => {
                              const next = mapRowsRef.current.filter(
                                (item) => item.id !== row.id,
                              );
                              setMapRows(next);
                              void saveMap(next);
                            }}
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </motion.div>
                    ))}
                  </AnimatePresence>
                </div>
              </motion.div>
            ) : (
              <p className="text-xs text-muted-foreground">暂无转发映射。</p>
            )}
          </AnimatePresence>
        </div>
      </SettingsSection>

      <Dialog
        open={defaultsOpen}
        onOpenChange={(open) => {
          if (!savingDefaults) setDefaultsOpen(open);
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>协议请求默认参数</DialogTitle>
            <DialogDescription>
              按 chat、responses、messages 分别设置 JSON
              默认参数。客户端显式传入的参数优先；留空保存可清除默认值。
            </DialogDescription>
          </DialogHeader>
          <Textarea
            aria-label="协议请求默认参数 JSON"
            rows={7}
            className="font-mono text-xs"
            value={defaultsDraft}
            onChange={(event) => setDefaultsDraft(event.target.value)}
            placeholder={
              '{\n  "chat": { "response_format": { "type": "json_object" } },\n  "responses": { "text": { "format": { "type": "json_object" } } }\n}'
            }
          />
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={savingDefaults}
              onClick={() => setDefaultsOpen(false)}
            >
              取消
            </Button>
            <Button
              type="button"
              disabled={savingDefaults}
              onClick={() => void saveDefaults()}
            >
              {savingDefaults ? "保存中…" : "保存"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
