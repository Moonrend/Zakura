"use client";

import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import Link from "next/link";
import {
  Check,
  ChevronUp,
  Loader2,
  MessageSquare,
  Pencil,
  Pipette,
  Play,
  Puzzle,
  RotateCcw,
  Sparkles,
  Trash2,
  X,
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
  SheetClose,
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

function BotIdentity({
  state,
  onName,
  onColor,
  onShape,
  onReset,
}: {
  state: AgentFormState;
  onName: (name: string) => void;
  onColor: (color: string | null, immediate?: boolean) => void;
  onShape: (shape: string) => void;
  onReset: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const [previewIndex, setPreviewIndex] = useState(0);
  const trigger = useRef<HTMLButtonElement>(null);
  const id = useId();
  const name = state.name || "Agent";
  const shape = normalizeBotShape(state.avatarShape);
  const color = resolveBotColor(name, state.avatarColor);
  const preset = state.avatarColor
    ? BOT_COLOR_PRESETS.find((item) => item.value.toLowerCase() === color.toLowerCase())
    : null;
  const custom = Boolean(state.avatarColor && !preset);
  const colorLabel = state.avatarColor ? preset?.label ?? color : "跟随名称自动配色";
  const shapeLabel = BOT_SHAPE_PRESETS.find((option) => option.id === shape)?.label;
  const colors = [
    { id: "auto", label: "跟随名称自动配色", value: resolveBotColor(name, null) },
    ...BOT_COLOR_PRESETS,
  ];
  const mood = expanded ? PREVIEW_MOODS[previewIndex] : "idle";

  function toggleAppearance() {
    setExpanded(!expanded);
    setPreviewIndex(0);
  }

  return (
    <div
      onKeyDown={(event) => {
        if (expanded && event.key === "Escape" && !event.nativeEvent.isComposing) {
          event.preventDefault();
          event.stopPropagation();
          toggleAppearance();
          trigger.current?.focus();
        }
      }}
    >
      <div className="flex items-center gap-4">
        <button
          ref={trigger}
          type="button"
          aria-label="编辑头像"
          aria-description={`${shapeLabel}，${colorLabel}`}
          title={expanded ? "收起头像设置" : "编辑头像"}
          aria-expanded={expanded}
          aria-controls={id}
          onClick={toggleAppearance}
          className="group relative flex size-16 shrink-0 cursor-pointer items-center justify-center rounded-full hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2"
        >
          <AgentCharacter
            ariaHidden
            mood={mood}
            name={name}
            color={state.avatarColor}
            shape={shape}
            className="size-14"
            svgClassName="size-14"
          />
          <span className="absolute right-0 bottom-0 grid size-6 place-items-center rounded-full border bg-popover group-hover:bg-muted">
            {expanded ? <ChevronUp className="size-4" /> : <Pencil className="size-3.5" />}
          </span>
        </button>
        <div className="min-w-0 flex-1 space-y-2">
          <Label htmlFor="agent-sheet-name">名称</Label>
          <Input
            id="agent-sheet-name"
            value={state.name}
            onChange={(event) => onName(event.target.value)}
            placeholder="Bot 名称"
            autoComplete="off"
            className="h-10 font-medium md:text-base"
          />
        </div>
      </div>

      <div id={id} hidden={!expanded}>
        {expanded && (
          <div className="mt-3 space-y-3 border-b pb-4">
            <div className="flex flex-wrap items-center justify-between gap-x-2">
              <button
                type="button"
                className="flex min-h-10 cursor-pointer items-center gap-2 rounded text-sm hover:underline focus-visible:outline-2"
                onClick={() => setPreviewIndex((index) => (index + 1) % PREVIEW_MOODS.length)}
              >
                <Play className="size-3.5" />
                预览动作
                <span aria-live="polite" className="text-muted-foreground">{moodLabels[mood]}</span>
              </button>
              {(state.avatarColor || shape !== "blob") && (
                <button
                  type="button"
                  className="flex min-h-10 cursor-pointer items-center gap-1 rounded text-sm text-muted-foreground hover:text-foreground focus-visible:outline-2"
                  onClick={() => {
                    onReset();
                    trigger.current?.focus();
                  }}
                >
                  <RotateCcw className="size-3.5" />恢复默认
                </button>
              )}
            </div>
            <fieldset className="min-w-0">
              <legend className="mb-1 text-sm font-medium">
                颜色
                <span className="ml-2 font-normal text-muted-foreground">
                  {colorLabel}
                </span>
              </legend>
              <div className="grid grid-cols-7 gap-y-1">
                {colors.map((option) => {
                  const auto = option.id === "auto";
                  const selected = auto ? !state.avatarColor : preset?.id === option.id;
                  return (
                    <label
                      key={option.id}
                      title={option.label}
                      className="relative grid h-11 place-items-center rounded-md hover:bg-muted has-focus-visible:outline-2"
                    >
                      <input
                        type="radio"
                        name={`${id}-color`}
                        aria-label={option.label}
                        checked={selected}
                        onChange={() => onColor(auto ? null : option.value)}
                        className="absolute inset-0 size-full cursor-pointer opacity-0"
                      />
                      <span
                        style={{ backgroundColor: option.value, color: resolveBotEyeColor(option.value) }}
                        className={cn(
                          "pointer-events-none grid size-7 place-items-center rounded-full border border-foreground/15",
                          selected && "outline-2 outline-offset-2 outline-foreground",
                        )}
                      >
                        {auto ? <Sparkles className="size-4" /> : selected && <Check className="size-4" />}
                      </span>
                    </label>
                  );
                })}
                <label title="自定义颜色" className="relative grid h-11 place-items-center rounded-md hover:bg-muted has-focus-visible:outline-2">
                  <input
                    type="color"
                    aria-label="选择自定义头像颜色"
                    value={/^#[0-9a-f]{6}$/i.test(color) ? color : "#228aff"}
                    onChange={(event) => onColor(event.target.value, false)}
                    className="absolute inset-0 size-full cursor-pointer opacity-0"
                  />
                  <span
                    style={custom ? { backgroundColor: color, color: resolveBotEyeColor(color) } : undefined}
                    className={cn(
                      "pointer-events-none grid size-7 place-items-center rounded-full border border-dashed border-muted-foreground",
                      custom && "border-solid outline-2 outline-offset-2 outline-foreground",
                    )}
                  >
                    <Pipette className="size-4" />
                  </span>
                </label>
              </div>
            </fieldset>
            <fieldset className="min-w-0">
              <legend className="mb-2 text-sm font-medium">样式</legend>
              <div className="grid grid-cols-4 gap-1">
                {BOT_SHAPE_PRESETS.map((option) => (
                  <label
                    key={option.id}
                    className={cn(
                      "relative flex flex-col items-center gap-1 rounded-lg py-1.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground",
                      "has-focus-visible:outline-2 has-focus-visible:outline-offset-1",
                      shape === option.id && "bg-muted font-medium text-foreground ring-1 ring-foreground/60 ring-inset",
                    )}
                  >
                    <input
                      type="radio"
                      name={`${id}-shape`}
                      aria-label={option.label}
                      checked={shape === option.id}
                      onChange={() => onShape(option.id)}
                      className="absolute inset-0 size-full cursor-pointer opacity-0"
                    />
                    <AgentCharacter
                      mood="idle"
                      staticFrame
                      ariaHidden
                      name={name}
                      color={state.avatarColor}
                      shape={option.id}
                      className="pointer-events-none size-8"
                      svgClassName="size-8"
                    />
                    {option.label}
                  </label>
                ))}
              </div>
            </fieldset>
          </div>
        )}
      </div>
    </div>
  );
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

  const validAgentId = agentId && !gatewaySpaceId(agentId) ? agentId : null;

  useEffect(() => {
    if (!open || !validAgentId) return;
    let alive = true;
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
    const label = state?.name?.trim() || "此 Bot";
    const confirmed = await confirm({
      title: `删除 Bot「${label}」？`,
      description: "将永久删除此 Bot 及其对话记录，此操作不可撤销。",
      confirmLabel: "删除",
      destructive: true,
    });
    if (!confirmed) return;

    setDeleting(true);
    try {
      await api(`/api/agents/${encodeURIComponent(validAgentId)}`, {
        method: "DELETE",
      });
      toast.success("已删除 Bot");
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
      <SheetContent
        showCloseButton={false}
        className={cn(
          "gap-0 border-l border-border/70 bg-popover p-0 shadow-surface-6 data-[side=right]:w-full sm:max-w-md",
          "[&_label:has(:focus-visible)]:outline-foreground [&_button:focus-visible]:outline-foreground",
        )}
      >
        <SheetHeader className="shrink-0 flex-row items-center gap-3 border-b border-border/60 py-2 pr-2 pl-4 sm:pl-5">
          <SheetTitle className="shrink-0">编辑 Bot</SheetTitle>
          <SheetDescription className="sr-only">修改名称、头像、简介、系统提示词和默认模型。</SheetDescription>
          <div role="status" className="ml-auto min-w-0">
            <SettingsSaveIndicator status={combinedStatus} error={combinedError} className="max-w-full" />
          </div>
          <SheetClose render={<Button variant="ghost" size="icon" className="size-10" />} aria-label="关闭">
            <X className="size-4" />
          </SheetClose>
        </SheetHeader>

        {loading && !ready ? (
          <div className="space-y-4 px-5 py-6">
            <ProgressLinear indeterminate />
            <p role="status" className="text-sm text-muted-foreground">正在加载设置…</p>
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
            <div className="min-h-0 flex-1 space-y-5 overflow-y-auto overscroll-contain px-4 py-5 sm:px-5">
              <BotIdentity
                key={validAgentId}
                state={state}
                onName={(name) => updateText("name", name)}
                onColor={updateAvatarColor}
                onShape={updateAvatarShape}
                onReset={resetAppearance}
              />

              <div className="space-y-1.5">
                <Label htmlFor="agent-sheet-description">简介</Label>
                <Textarea
                  id="agent-sheet-description"
                  rows={2}
                  value={state.description}
                  onChange={(e) => updateText("description", e.target.value)}
                  placeholder="这个 Bot 能帮你做什么？"
                  className="h-20 resize-y field-sizing-fixed"
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="agent-sheet-prompt">系统提示词</Label>
                <Textarea
                  id="agent-sheet-prompt"
                  rows={9}
                  value={state.systemPrompt}
                  onChange={(e) => updateText("systemPrompt", e.target.value)}
                  placeholder="描述角色、语气和行为边界…"
                  className="h-[clamp(7rem,calc(100dvh-31rem),20rem)] resize-y field-sizing-fixed leading-relaxed"
                />
              </div>

              <fieldset className="min-w-0">
                <legend className="mb-1.5 text-sm font-medium">默认模型</legend>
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
                  className="h-11 w-full max-w-none justify-between rounded-lg border border-input bg-transparent px-3 text-sm font-normal text-foreground"
                />
              </fieldset>

              {extraSection}
            </div>

            <SheetFooter className={cn(
              "shrink-0 flex-row flex-wrap items-center justify-between gap-2 border-t border-border/60 px-3 py-3 sm:px-5",
              "pb-[max(0.75rem,env(safe-area-inset-bottom))] [&_[data-slot=button]]:min-h-10",
            )}>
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
                    onClick={flush}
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
