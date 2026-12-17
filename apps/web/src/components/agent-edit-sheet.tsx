"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import {
  Check,
  Loader2,
  MessageSquare,
  Pipette,
  Puzzle,
  RotateCcw,
  Sparkles,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api, invalidateApiCache } from "@/lib/api";
import { fetchAgent, type AgentListItem } from "@/lib/agents";
import {
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";
import {
  gatewaySpaceId,
  getCloudConfig,
  listChatModels,
  saveCloudConfig,
  type ChatModelOption,
} from "@/lib/cloud-agent";
import { chatAgentHref } from "@/lib/nav";
import { useAutoSave, type SaveStatus } from "@/hooks/use-auto-save";
import { AgentCharacter } from "@/components/chat/agent-character";
import { labels as moodLabels, type Mood } from "@/components/chat/agent-character/state";
import { cn } from "@/lib/utils";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { SettingsSaveIndicator } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ProgressLinear } from "@/components/ui/progress-linear";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Textarea } from "@/components/ui/textarea";

const DEFAULT_MODEL_VALUE = "__default__";
const PREVIEW_MOODS: readonly Mood[] = [
  "idle",
  "listening",
  "thinking",
  "working",
];

type AgentFormState = {
  agentId: string;
  spaceId: string;
  name: string;
  avatarColor: string | null;
  avatarShape: string | null;
  description: string;
  systemPrompt: string;
  model: string;
  modelRouteId: string | null;
};

type AgentFormPatch = Partial<Omit<AgentFormState, "agentId">> & {
  targetAgentId?: string;
};

export interface AgentEditSheetProps {
  agentId: string | null;
  spaceId?: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onUpdated?: (patch: Partial<AgentListItem>) => void;
  onDeleted?: (agentId: string) => void;
  hideChatButton?: boolean;
  extraSection?: React.ReactNode;
  externalSaveStatus?: SaveStatus;
  externalSaveError?: string | null;
}

function mergeSaveStatus(primary: SaveStatus, secondary?: SaveStatus): SaveStatus {
  if (!secondary || secondary === "idle") return primary;
  if (primary === "error" || secondary === "error") return "error";
  if (primary === "saving" || secondary === "saving") return "saving";
  if (primary === "dirty" || secondary === "dirty") return "dirty";
  if (primary === "saved" || secondary === "saved") return "saved";
  return "idle";
}

export function AgentEditSheet({
  agentId,
  spaceId,
  open,
  onOpenChange,
  onUpdated,
  onDeleted,
  hideChatButton = false,
  extraSection,
  externalSaveStatus,
  externalSaveError,
}: AgentEditSheetProps) {
  const { confirm } = useConfirmDialog();
  const [state, setState] = useState<AgentFormState | null>(null);
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [deleting, setDeleting] = useState(false);
  const [previewMoodIdx, setPreviewMoodIdx] = useState(0);

  const validAgentId = agentId && !gatewaySpaceId(agentId) ? agentId : null;

  useEffect(() => {
    if (!open || !validAgentId) return;
    let alive = true;
    setPreviewMoodIdx(0);
    setLoading(true);
    setLoadError(null);
    invalidateApiCache(`/api/agents/${validAgentId}`);

    void Promise.all([
      fetchAgent(validAgentId),
      getCloudConfig(validAgentId),
      listChatModels(),
    ])
      .then(([detail, configRes, availableModels]) => {
        if (!alive) return;
        setModels(availableModels);
        setState({
          agentId: detail.id,
          spaceId: detail.spaceId || spaceId || "",
          name: detail.name,
          avatarColor:
            detail.avatarColor ||
            (typeof detail.config?.avatarColor === "string"
              ? detail.config.avatarColor
              : null),
          avatarShape:
            detail.avatarShape ||
            (typeof detail.config?.avatarShape === "string"
              ? detail.config.avatarShape
              : null),
          description: detail.description ?? "",
          systemPrompt: configRes.cloud.systemPrompt ?? "",
          model: configRes.cloud.model ?? "",
          modelRouteId: configRes.cloud.modelRouteId ?? null,
        });
      })
      .catch((err) => {
        if (!alive) return;
        setLoadError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (alive) setLoading(false);
      });

    return () => {
      alive = false;
    };
  }, [open, validAgentId, spaceId, reloadNonce]);

  const persist = useCallback(
    async (patch: AgentFormPatch) => {
      const id = patch.targetAgentId ?? validAgentId;
      if (!id) return;

      const agentPatch: {
        name?: string;
        description?: string;
        avatarColor?: string | null;
        avatarShape?: string | null;
      } = {};

      if (patch.name !== undefined) {
        const trimmed = patch.name.trim();
        if (!trimmed) throw new Error("名称不能为空");
        agentPatch.name = trimmed;
      }
      if (patch.description !== undefined) {
        agentPatch.description = patch.description;
      }
      if (patch.avatarColor !== undefined) {
        agentPatch.avatarColor = patch.avatarColor || null;
      }
      if (patch.avatarShape !== undefined) {
        agentPatch.avatarShape =
          patch.avatarShape && patch.avatarShape !== "blob"
            ? patch.avatarShape
            : null;
      }

      if (Object.keys(agentPatch).length > 0) {
        await api(`/api/agents/${encodeURIComponent(id)}`, {
          method: "PATCH",
          json: agentPatch,
        });
        invalidateApiCache(`/api/agents/${id}`);
        invalidateApiCache("/api/agents");
        onUpdated?.(agentPatch);
      }

      const cloudPatch: Parameters<typeof saveCloudConfig>[1] = {};
      if (patch.systemPrompt !== undefined) {
        cloudPatch.systemPrompt = patch.systemPrompt;
      }
      if (patch.model !== undefined) {
        cloudPatch.model = patch.model || null;
      }
      if (patch.modelRouteId !== undefined) {
        cloudPatch.modelRouteId = patch.modelRouteId;
      }

      if (Object.keys(cloudPatch).length > 0) {
        await saveCloudConfig(id, cloudPatch);
      }
    },
    [validAgentId, onUpdated],
  );

  const { status, error, schedule, saveNow, flush } = useAutoSave(persist, {
    debounceMs: 500,
  });

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) flush();
      onOpenChange(nextOpen);
    },
    [flush, onOpenChange],
  );

  const defaultModel = useMemo(
    () => models.find((m) => m.isDefault) ?? models[0] ?? null,
    [models],
  );

  const modelItems = useMemo<ModelRouteSelectorItem[]>(() => {
    const list: ModelRouteSelectorItem[] = [
      {
        value: DEFAULT_MODEL_VALUE,
        label: defaultModel ? `跟随默认（${defaultModel.name}）` : "跟随默认",
      },
      ...models.map((m) => ({
        value: m.alias,
        label: m.name,
        hint: m.upstream,
        keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
        providers: m.providers,
      })),
    ];
    if (state?.model && !list.some((item) => item.value === state.model)) {
      list.push({
        value: state.model,
        label: state.model,
        providers: [],
      });
    }
    return list;
  }, [models, defaultModel, state?.model]);

  function updateText(
    key: "name" | "description" | "systemPrompt",
    value: string,
  ) {
    if (!validAgentId) return;
    setState((prev) => (prev ? { ...prev, [key]: value } : prev));
    schedule({ targetAgentId: validAgentId, [key]: value });
  }

  function updateAvatarColor(nextColor: string | null, immediate = true) {
    if (!validAgentId) return;
    const normalized = nextColor?.trim() || null;
    setState((prev) => (prev ? { ...prev, avatarColor: normalized } : prev));
    if (immediate) {
      saveNow({ targetAgentId: validAgentId, avatarColor: normalized });
    } else {
      schedule({ targetAgentId: validAgentId, avatarColor: normalized });
    }
  }

  function updateAvatarShape(nextShape: string | null) {
    if (!validAgentId) return;
    const normalized =
      nextShape && normalizeBotShape(nextShape) !== "blob"
        ? normalizeBotShape(nextShape)
        : null;
    setState((prev) => (prev ? { ...prev, avatarShape: normalized } : prev));
    saveNow({ targetAgentId: validAgentId, avatarShape: normalized });
  }

  function resetAppearance() {
    if (!validAgentId) return;
    setState((prev) =>
      prev ? { ...prev, avatarColor: null, avatarShape: null } : prev,
    );
    saveNow({
      targetAgentId: validAgentId,
      avatarColor: null,
      avatarShape: null,
    });
  }

  async function handleDelete() {
    if (!validAgentId || deleting) return;
    const label = state?.name?.trim() || "该 Agent";
    const confirmed = await confirm({
      title: `删除 Agent「${label}」？`,
      description: "将永久删除该 Agent 及其对话记录，此操作不可撤销。",
      confirmLabel: "删除",
      destructive: true,
    });
    if (!confirmed) return;

    setDeleting(true);
    try {
      await api(`/api/agents/${encodeURIComponent(validAgentId)}`, {
        method: "DELETE",
      });
      toast.success("已删除 Agent");
      onOpenChange(false);
      onDeleted?.(validAgentId);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleting(false);
    }
  }

  const combinedStatus = mergeSaveStatus(status, externalSaveStatus);
  const combinedError = error || externalSaveError || null;
  const ready = Boolean(state && state.agentId === validAgentId && !loading);

  return (
    <Sheet open={open} onOpenChange={handleOpenChange}>
      <SheetContent className="flex w-full flex-col gap-0 border-l border-border/70 bg-popover p-0 shadow-surface-6 sm:max-w-md">
        <SheetHeader className="sticky top-0 z-10 border-b border-border/60 bg-popover/95 px-5 py-3.5 pr-12 backdrop-blur-sm">
          <div className="flex items-center justify-between gap-2.5">
            <div className="flex min-w-0 items-center gap-2.5">
              <span className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-surface-2 text-foreground/90 dark:bg-muted/70">
                <AgentCharacter
                  mood="idle"
                  name={state?.name ?? "Agent"}
                  color={state?.avatarColor}
                  shape={state?.avatarShape}
                />
              </span>
              <SheetTitle className="truncate">
                {ready && state?.name.trim() ? state.name.trim() : "Agent 设置"}
              </SheetTitle>
            </div>
            <SettingsSaveIndicator status={combinedStatus} error={combinedError} />
          </div>
          <SheetDescription className="sr-only">Agent 设置</SheetDescription>
        </SheetHeader>

        {loading && !ready ? (
          <div className="space-y-4 px-5 py-6">
            <ProgressLinear indeterminate />
            <p className="text-xs text-muted-foreground">正在加载 Agent 配置…</p>
          </div>
        ) : loadError ? (
          <div className="space-y-3 px-5 py-6">
            <p role="alert" className="text-sm text-destructive">
              {loadError}
            </p>
            <Button
              variant="outline"
              size="sm"
              onClick={() => setReloadNonce((n) => n + 1)}
            >
              重试
            </Button>
          </div>
        ) : state && validAgentId ? (
          <>
            <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
              {(() => {
                const activeShape = normalizeBotShape(state.avatarShape);
                const resolvedColor = resolveBotColor(
                  state.name || "Agent",
                  state.avatarColor,
                );
                const autoColor = resolveBotColor(state.name || "Agent", null);
                const activeColorNorm = state.avatarColor
                  ? resolveBotColor(state.name || "Agent", state.avatarColor).toLowerCase()
                  : null;
                const matchedPreset = activeColorNorm
                  ? BOT_COLOR_PRESETS.find(
                      (p) => p.value.toLowerCase() === activeColorNorm,
                    )
                  : null;
                const isCustomColor = Boolean(activeColorNorm && !matchedPreset);
                const hasCustomAppearance =
                  Boolean(state.avatarColor) || activeShape !== "blob";
                const previewMood =
                  PREVIEW_MOODS[previewMoodIdx % PREVIEW_MOODS.length] ?? "idle";
                const activeShapeLabel =
                  BOT_SHAPE_PRESETS.find((s) => s.id === activeShape)?.label ??
                  "水滴";
                const activeColorLabel = !state.avatarColor
                  ? "跟随名称自动配色"
                  : (matchedPreset?.label ?? state.avatarColor);

                return (
                  <div className="space-y-3 rounded-2xl border border-border/60 bg-surface-2/45 p-3.5 dark:bg-muted/25">
                    <div className="flex items-center gap-3">
                      <button
                        type="button"
                        onClick={() =>
                          setPreviewMoodIdx(
                            (idx) => (idx + 1) % PREVIEW_MOODS.length,
                          )
                        }
                        title="点击切换表情预览"
                        aria-label="点击切换 Bot 表情预览"
                        className="press group relative flex size-14 shrink-0 items-center justify-center rounded-2xl bg-background shadow-surface-2 ring-1 ring-border/60 transition-shadow hover:shadow-surface-3"
                      >
                        <AgentCharacter
                          mood={previewMood}
                          name={state.name || "Agent"}
                          color={state.avatarColor}
                          shape={activeShape}
                          className="size-12"
                          svgClassName="size-11"
                        />
                      </button>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-sm font-medium text-foreground">
                            Bot 头像样式与颜色
                          </span>
                          {hasCustomAppearance ? (
                            <button
                              type="button"
                              onClick={resetAppearance}
                              className="press inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-muted-foreground transition-colors hover:bg-hover hover:text-foreground"
                            >
                              <RotateCcw className="size-3" />
                              默认
                            </button>
                          ) : null}
                        </div>
                        <p className="mt-0.5 truncate text-xs text-muted-foreground">
                          {activeShapeLabel} · {activeColorLabel} ·{" "}
                          {moodLabels[previewMood]}（点击头像预览动作）
                        </p>
                      </div>
                    </div>

                    <div className="space-y-1.5">
                      <span className="block text-xs font-medium text-muted-foreground">
                        颜色
                      </span>
                      <div
                        role="radiogroup"
                        aria-label="Bot 头像颜色"
                        className="flex flex-wrap items-center gap-2"
                      >
                        <button
                          type="button"
                          role="radio"
                          aria-checked={!state.avatarColor}
                          aria-label="自动配色（跟随名称）"
                          title="自动配色（跟随名称）"
                          onClick={() => updateAvatarColor(null)}
                          style={{ backgroundColor: autoColor }}
                          className={cn(
                            "press relative inline-flex size-7 items-center justify-center rounded-full ring-1 ring-black/10 transition-transform dark:ring-white/15",
                            !state.avatarColor &&
                              "ring-2 ring-foreground ring-offset-2 ring-offset-popover",
                          )}
                        >
                          <Sparkles
                            className="size-3.5"
                            style={{ color: resolveBotEyeColor(autoColor) }}
                          />
                        </button>

                        {BOT_COLOR_PRESETS.map((preset) => {
                          const selected =
                            activeColorNorm === preset.value.toLowerCase();
                          const checkColor = resolveBotEyeColor(preset.value);
                          return (
                            <button
                              key={preset.id}
                              type="button"
                              role="radio"
                              aria-checked={selected}
                              aria-label={preset.label}
                              title={preset.label}
                              onClick={() => updateAvatarColor(preset.value)}
                              style={{ backgroundColor: preset.value }}
                              className={cn(
                                "press relative inline-flex size-7 items-center justify-center rounded-full ring-1 ring-black/10 transition-transform dark:ring-white/15",
                                selected &&
                                  "ring-2 ring-foreground ring-offset-2 ring-offset-popover",
                              )}
                            >
                              {selected ? (
                                <Check
                                  className="size-3.5 stroke-[2.6]"
                                  style={{ color: checkColor }}
                                />
                              ) : null}
                            </button>
                          );
                        })}

                        <label
                          title="自定义颜色"
                          aria-label="自定义颜色"
                          style={
                            isCustomColor
                              ? { backgroundColor: resolvedColor }
                              : undefined
                          }
                          className={cn(
                            "press relative inline-flex size-7 cursor-pointer items-center justify-center rounded-full border border-dashed border-border bg-background text-muted-foreground transition-colors hover:text-foreground",
                            isCustomColor &&
                              "border-solid ring-2 ring-foreground ring-offset-2 ring-offset-popover",
                          )}
                        >
                          <input
                            type="color"
                            aria-label="选择自定义头像颜色"
                            value={
                              /^#[0-9a-fA-F]{6}$/.test(resolvedColor)
                                ? resolvedColor
                                : "#228aff"
                            }
                            onChange={(e) =>
                              updateAvatarColor(e.target.value, false)
                            }
                            className="sr-only"
                          />
                          <Pipette
                            className="size-3.5"
                            style={
                              isCustomColor
                                ? { color: resolveBotEyeColor(resolvedColor) }
                                : undefined
                            }
                          />
                        </label>
                      </div>
                    </div>

                    <div className="space-y-1.5">
                      <span className="block text-xs font-medium text-muted-foreground">
                        样式
                      </span>
                      <div
                        role="radiogroup"
                        aria-label="Bot 头像样式"
                        className="grid grid-cols-4 gap-1.5"
                      >
                        {BOT_SHAPE_PRESETS.map((preset) => {
                          const selected = activeShape === preset.id;
                          return (
                            <button
                              key={preset.id}
                              type="button"
                              role="radio"
                              aria-checked={selected}
                              onClick={() => updateAvatarShape(preset.id)}
                              className={cn(
                                "press flex flex-col items-center gap-1 rounded-xl border px-1.5 py-2 text-[11px] transition-colors",
                                selected
                                  ? "border-foreground/55 bg-background font-medium text-foreground shadow-surface-1"
                                  : "border-transparent bg-background/55 text-muted-foreground hover:bg-background hover:text-foreground",
                              )}
                            >
                              <AgentCharacter
                                mood="idle"
                                staticFrame
                                ariaHidden
                                name={state.name || "Agent"}
                                color={state.avatarColor}
                                shape={preset.id}
                                className="size-7"
                                svgClassName="size-7"
                              />
                              <span className="truncate leading-tight">
                                {preset.label}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  </div>
                );
              })()}

              <div className="space-y-1.5">
                <Label htmlFor="agent-sheet-name">名称</Label>
                <Input
                  id="agent-sheet-name"
                  value={state.name}
                  onChange={(e) => updateText("name", e.target.value)}
                  placeholder="Agent 名称"
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="agent-sheet-description">简介</Label>
                <Textarea
                  id="agent-sheet-description"
                  rows={2}
                  value={state.description}
                  onChange={(e) => updateText("description", e.target.value)}
                  placeholder="简述该 Agent 的职责与定位"
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="agent-sheet-prompt">系统提示词</Label>
                <Textarea
                  id="agent-sheet-prompt"
                  rows={9}
                  value={state.systemPrompt}
                  onChange={(e) => updateText("systemPrompt", e.target.value)}
                  placeholder="定义 Agent 的角色、语气与行为边界…"
                />
              </div>

              <div className="space-y-1.5">
                <Label>默认模型</Label>
                <ModelRouteSelector
                  items={modelItems}
                  value={state.model || DEFAULT_MODEL_VALUE}
                  routeId={state.model ? state.modelRouteId : null}
                  onSelectionChange={(selectedValue, selectedRouteId) => {
                    const nextModel =
                      !selectedValue || selectedValue === DEFAULT_MODEL_VALUE
                        ? ""
                        : selectedValue;
                    const nextRouteId = nextModel ? selectedRouteId : null;
                    setState((prev) =>
                      prev
                        ? { ...prev, model: nextModel, modelRouteId: nextRouteId }
                        : prev,
                    );
                    saveNow({
                      targetAgentId: validAgentId,
                      model: nextModel,
                      modelRouteId: nextRouteId,
                    });
                  }}
                  disabled={!models.length && !state.model}
                  placeholder={!models.length ? "暂无可用模型" : "选择模型"}
                  className="h-9 w-full max-w-none justify-between rounded-md border border-input bg-transparent px-3 font-normal text-foreground"
                />
              </div>

              {extraSection}
            </div>

            <SheetFooter className="mt-auto flex-row items-center justify-between gap-2 border-t border-border/60 px-5 py-3.5">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={deleting}
                onClick={() => void handleDelete()}
                className="text-destructive hover:bg-destructive/10 hover:text-destructive"
              >
                {deleting ? <Loader2 className="size-3.5 animate-spin" /> : <Trash2 className="size-3.5" />}
                删除
              </Button>
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  nativeButton={false}
                  onClick={() => handleOpenChange(false)}
                  render={
                    <Link
                      href={
                        state.spaceId
                          ? `/dashboard/spaces/${encodeURIComponent(state.spaceId)}/settings/plugins?scope=${encodeURIComponent(`agent:${validAgentId}`)}`
                          : `/dashboard/plugins?scope=${encodeURIComponent(`agent:${validAgentId}`)}`
                      }
                    />
                  }
                >
                  <Puzzle className="size-3.5" />
                  插件
                </Button>
                {!hideChatButton ? (
                  <Button
                    size="sm"
                    nativeButton={false}
                    render={<Link href={chatAgentHref(validAgentId)} />}
                  >
                    <MessageSquare className="size-3.5" />
                    开始对话
                  </Button>
                ) : null}
              </div>
            </SheetFooter>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
