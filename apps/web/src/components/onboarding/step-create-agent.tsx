"use client";

import { SettingsSection } from "@/components/settings-shell";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Loader2,
  Pipette,
  RotateCcw,
} from "lucide-react";
import { toast } from "sonner";
import { AgentCharacter } from "@/components/chat/agent-character";
import type { Mood } from "@/components/chat/agent-character/state";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { Button } from "@/components/ui/button";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import {
  BOT_COLOR_PRESETS,
  BOT_SHAPE_PRESETS,
  normalizeBotShape,
  resolveBotColor,
  resolveBotEyeColor,
} from "@/lib/bot-appearance";
import { listChatModels, type ChatModelOption } from "@/lib/cloud-agent";
import type { DefaultChatMode } from "@/lib/default-chat-mode";
import { cn } from "@/lib/utils";

const DEFAULT_MODEL_VALUE = "__default__";
const CLICK_MOODS: readonly Mood[] = [
  "idle",
  "listening",
  "thinking",
  "working",
];

const DEFAULT_MODE_OPTIONS: ReadonlyArray<{
  value: DefaultChatMode;
  title: string;
  description: string;
}> = [
  {
    value: "agent",
    title: "Agent 模式",
    description: "项目与任务",
  },
  {
    value: "bot",
    title: "Bot 模式",
    description: "单聊与群聊",
  },
];

export type AssistantAgentDraft = {
  name: string;
  description: string;
  systemPrompt: string;
  enableMemory: boolean;
  avatarColor: string | null;
  avatarShape: string | null;
  model: string;
  modelRouteId: string | null;
  userNickname: string;
  defaultChatMode: DefaultChatMode;
};

type Props = {
  draft: AssistantAgentDraft;
  hasChatModel: boolean;
  defaultModelLabel?: string | null;
  busy?: boolean;
  onDraftChange: (patch: Partial<AssistantAgentDraft>) => void;
  onBack: () => void;
  onConfigureAi: () => void;
  onSubmit: () => Promise<void> | void;
};

export function StepCreateAgent({
  draft,
  hasChatModel,
  defaultModelLabel,
  busy,
  onDraftChange,
  onBack,
  onConfigureAi,
  onSubmit,
}: Props) {
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [manualMoodIdx, setManualMoodIdx] = useState(0);
  const [typingMood, setTypingMood] = useState<Mood | null>(null);
  const [hopKey, setHopKey] = useState(0);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    let alive = true;
    void listChatModels()
      .then((rows) => {
        if (alive) setModels(rows);
      })
      .catch(() => {
        if (alive) setModels([]);
      });
    return () => {
      alive = false;
    };
  }, [hasChatModel]);

  const defaultModel = useMemo(
    () => models.find((m) => m.isDefault) ?? models[0] ?? null,
    [models],
  );

  const modelReady = hasChatModel || models.length > 0;

  const modelItems = useMemo<ModelRouteSelectorItem[]>(() => {
    const resolvedDefaultName =
      defaultModelLabel ?? defaultModel?.name ?? undefined;
    const list: ModelRouteSelectorItem[] = [
      {
        value: DEFAULT_MODEL_VALUE,
        label: resolvedDefaultName
          ? `默认（${resolvedDefaultName}）`
          : "跟随默认模型",
      },
      ...models.map((m) => ({
        value: m.alias,
        label: m.name,
        hint: m.upstream,
        keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
        providers: m.providers,
      })),
    ];
    if (draft.model && !list.some((item) => item.value === draft.model)) {
      list.push({
        value: draft.model,
        label: draft.model,
        providers: [],
      });
    }
    return list;
  }, [defaultModel, defaultModelLabel, draft.model, models]);

  const activeShape = normalizeBotShape(draft.avatarShape);
  const displayName = draft.name.trim() || "Zakura";
  const resolvedColor = resolveBotColor(displayName, draft.avatarColor);
  const autoColor = resolveBotColor(displayName, null);
  const activeColorNorm = draft.avatarColor
    ? resolveBotColor(displayName, draft.avatarColor).toLowerCase()
    : null;
  const matchedPreset = activeColorNorm
    ? BOT_COLOR_PRESETS.find((p) => p.value.toLowerCase() === activeColorNorm)
    : null;
  const isCustomColor = Boolean(activeColorNorm && !matchedPreset);
  const hasCustomAppearance =
    Boolean(draft.avatarColor) || activeShape !== "blob";
  const activeMood: Mood =
    typingMood ?? CLICK_MOODS[manualMoodIdx % CLICK_MOODS.length] ?? "idle";
  const isBotDefault = draft.defaultChatMode === "bot";
  const leaving = Boolean(busy || submitting);

  async function handleFormSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (leaving) return;
    if (!draft.name.trim()) {
      toast.error("请填写助手名称");
      return;
    }
    setSubmitting(true);
    try {
      await onSubmit();
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <form
      onSubmit={handleFormSubmit}
      aria-busy={leaving}
      className="space-y-6"
    >
      <div className="grid items-start gap-4 md:grid-cols-[minmax(0,1fr)_300px]">
        <SettingsSection>
          <fieldset className="space-y-2">
            <legend className="text-sm font-medium">默认使用方式</legend>
            <div className="grid grid-cols-2 gap-2">
              {DEFAULT_MODE_OPTIONS.map((option) => (
                <label
                  key={option.value}
                  className="flex cursor-pointer items-start gap-2 rounded-xl p-3 text-sm transition-colors hover:bg-hover has-checked:bg-selected has-focus-visible:ring-2 has-focus-visible:ring-ring"
                >
                  <input
                    type="radio"
                    name="default-mode"
                    className="mt-1 accent-foreground"
                    value={option.value}
                    checked={draft.defaultChatMode === option.value}
                    disabled={leaving}
                    onChange={() => {
                      onDraftChange({ defaultChatMode: option.value });
                      setHopKey((k) => k + 1);
                    }}
                  />
                  <span>{option.title}<span className="block text-muted-foreground">{option.description}</span></span>
                </label>
              ))}
            </div>
          </fieldset>

          <div
            className={cn(
              "grid gap-4",
              !isBotDefault && "sm:grid-cols-2",
            )}
          >
            <div className="space-y-2">
              <Label htmlFor="onboarding-agent-name">助手名称</Label>
              <Input
                id="onboarding-agent-name"
                value={draft.name}
                disabled={leaving}
                onFocus={() => setTypingMood("listening")}
                onBlur={() => setTypingMood(null)}
                onChange={(e) => onDraftChange({ name: e.target.value })}
                placeholder="Zakura"
                required
              />
            </div>

            {!isBotDefault ? (
              <div className="space-y-2">
                <Label htmlFor="onboarding-user-nickname">
                  你的称呼
                  <span className="ml-1 text-xs font-normal text-muted-foreground">
                    （选填）
                  </span>
                </Label>
                <Input
                  id="onboarding-user-nickname"
                  value={draft.userNickname}
                  disabled={leaving}
                  onFocus={() => setTypingMood("listening")}
                  onBlur={() => setTypingMood(null)}
                  onChange={(e) =>
                    onDraftChange({ userNickname: e.target.value })
                  }
                  placeholder="例如 小林"
                  autoComplete="nickname"
                />
              </div>
            ) : null}
          </div>

          <div className="space-y-2">
            <Label htmlFor="onboarding-agent-desc">
              职责简介
              <span className="ml-1 text-xs font-normal text-muted-foreground">
                （选填）
              </span>
            </Label>
            <Textarea
              id="onboarding-agent-desc"
              rows={2}
              className="min-h-10"
              value={draft.description}
              disabled={leaving}
              onFocus={() => setTypingMood("writing")}
              onBlur={() => setTypingMood(null)}
              onChange={(e) => onDraftChange({ description: e.target.value })}
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="onboarding-agent-prompt">
              系统提示词
              <span className="ml-1 text-xs font-normal text-muted-foreground">
                （选填）
              </span>
            </Label>
            <Textarea
              id="onboarding-agent-prompt"
              rows={5}
              value={draft.systemPrompt}
              disabled={leaving}
              onFocus={() => setTypingMood("writing")}
              onBlur={() => setTypingMood(null)}
              onChange={(e) => onDraftChange({ systemPrompt: e.target.value })}
              placeholder="留空使用默认提示词"
            />
          </div>
        </SettingsSection>
        <SettingsSection>
          <div className="space-y-4">
            <div className="flex flex-col items-center pt-1 text-center">
              <button
                type="button"
                onClick={() => {
                  setManualMoodIdx((idx) => (idx + 1) % CLICK_MOODS.length);
                  setHopKey((k) => k + 1);
                }}
                title="点击互动"
                aria-label="点击切换助手动作"
                className="press group relative flex size-20 items-center justify-center rounded-[6px]"
              >
                <AgentCharacter
                  mood={activeMood}
                  characterMode="onboarding"
                  followPointer
                  hopKey={hopKey}
                  name={displayName}
                  color={draft.avatarColor}
                  shape={activeShape}
                  className="size-18"
                  svgClassName="size-16"
                />
              </button>

              {hasCustomAppearance && (
                <button
                  type="button"
                  disabled={leaving}
                  onClick={() => {
                    onDraftChange({ avatarColor: null, avatarShape: null });
                    setHopKey((k) => k + 1);
                  }}
                  className="text-sm underline underline-offset-4"
                >
                  重置外观
                </button>
              )}
            </div>

            <div
              role="radiogroup"
              aria-label="助手配色"
              className="flex flex-wrap items-center justify-center gap-1"
            >
              <button
                type="button"
                role="radio"
                aria-checked={!draft.avatarColor}
                aria-label="跟随名称自动配色"
                title="跟随名称自动配色"
                disabled={leaving}
                onClick={() => onDraftChange({ avatarColor: null })}
                style={{ backgroundColor: autoColor }}
                className={cn(
                  "press relative inline-flex size-6 items-center justify-center rounded-full ring-1 ring-black/10 transition-transform dark:ring-white/15",
                  !draft.avatarColor &&
                    "ring-2 ring-foreground ring-offset-2 ring-offset-card",
                )}
              >
                <RotateCcw
                  className="size-2.5"
                  style={{ color: resolveBotEyeColor(autoColor) }}
                />
              </button>

              {BOT_COLOR_PRESETS.slice(0, 8).map((preset) => {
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
                    disabled={leaving}
                    onClick={() => onDraftChange({ avatarColor: preset.value })}
                    style={{ backgroundColor: preset.value }}
                    className={cn(
                      "press relative inline-flex size-6 items-center justify-center rounded-full ring-1 ring-black/10 transition-transform dark:ring-white/15",
                      selected &&
                        "ring-2 ring-foreground ring-offset-2 ring-offset-card",
                    )}
                  >
                    {selected ? (
                      <Check
                        className="size-3 stroke-[2.5]"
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
                  isCustomColor ? { backgroundColor: resolvedColor } : undefined
                }
                className={cn(
                  "press relative inline-flex size-6 cursor-pointer items-center justify-center rounded-full border border-border bg-background text-muted-foreground transition-colors hover:text-foreground",
                  isCustomColor &&
                    "ring-2 ring-foreground ring-offset-2 ring-offset-card",
                )}
              >
                <input
                  type="color"
                  aria-label="选择自定义颜色"
                  disabled={leaving}
                  value={
                    /^#[0-9a-fA-F]{6}$/.test(resolvedColor)
                      ? resolvedColor
                      : "#228aff"
                  }
                  onChange={(e) =>
                    onDraftChange({ avatarColor: e.target.value })
                  }
                  className="sr-only"
                />
                <Pipette
                  className="size-2.5"
                  style={
                    isCustomColor
                      ? { color: resolveBotEyeColor(resolvedColor) }
                      : undefined
                  }
                />
              </label>
            </div>

            <FluidList
              axis="xy"
              gapClick={{ maxDistance: 8 }}
              highlightClassName="rounded-[6px]"
              role="radiogroup"
              aria-label="助手造型"
              className="grid grid-cols-4 gap-1"
            >
              {BOT_SHAPE_PRESETS.slice(0, 8).map((preset) => {
                const selected = activeShape === preset.id;
                return (
                  <FluidItem key={preset.id}>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      disabled={leaving}
                      onClick={() => {
                        onDraftChange({
                          avatarShape:
                            preset.id === "blob" ? null : preset.id,
                        });
                        setHopKey((k) => k + 1);
                      }}
                      className={cn(
                        "press flex w-full flex-col items-center gap-1 rounded-[6px] px-1 py-1.5 text-xs transition-colors",
                        selected
                          ? "bg-card font-medium text-foreground ring-1 ring-inset ring-foreground/40"
                          : "text-muted-foreground hover:text-foreground",
                      )}
                    >
                      <AgentCharacter
                        mood="idle"
                        staticFrame
                        ariaHidden
                        name={displayName}
                        color={draft.avatarColor}
                        shape={preset.id}
                        className="size-6"
                        svgClassName="size-6"
                      />
                      <span className="truncate leading-tight">
                        {preset.label}
                      </span>
                    </button>
                  </FluidItem>
                );
              })}
            </FluidList>
          </div>

          <div className="space-y-1 text-sm">
            <div className="flex items-center justify-between gap-3 py-3">
              <span className="shrink-0 text-muted-foreground">对话模型</span>
              {modelReady ? (
                <div className="min-w-0 max-w-44 flex-1">
                  <ModelRouteSelector
                    items={modelItems}
                    value={draft.model || DEFAULT_MODEL_VALUE}
                    routeId={draft.model ? draft.modelRouteId : null}
                    onSelectionChange={(selectedValue, selectedRouteId) => {
                      const nextModel =
                        !selectedValue || selectedValue === DEFAULT_MODEL_VALUE
                          ? ""
                          : selectedValue;
                      onDraftChange({
                        model: nextModel,
                        modelRouteId: nextModel ? selectedRouteId : null,
                      });
                    }}
                    disabled={leaving || (!models.length && !draft.model)}
                    placeholder="跟随默认"
                    className="h-9 w-full max-w-none justify-between rounded-[6px] border bg-background px-2 text-sm font-normal text-foreground"
                  />
                </div>
              ) : (
                <div className="flex items-center gap-2">
                  <span className="text-muted-foreground">未连接</span>
                  <button
                    type="button"
                    disabled={leaving}
                    onClick={onConfigureAi}
                    className="font-medium text-foreground underline underline-offset-2 hover:opacity-80"
                  >
                    连接模型
                  </button>
                </div>
              )}
            </div>

            <div className="flex items-center justify-between gap-3 py-3">
              <Label
                htmlFor="onboarding-agent-memory"
                className="cursor-pointer text-sm font-normal text-muted-foreground"
              >
                长期记忆
              </Label>
              <Switch
                className="mr-3"
                id="onboarding-agent-memory"
                checked={draft.enableMemory}
                disabled={leaving}
                onCheckedChange={(checked) =>
                  onDraftChange({ enableMemory: Boolean(checked) })
                }
              />
            </div>
          </div>
        </SettingsSection>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
        <Button
          type="button"
          variant="ghost"
          disabled={leaving}
          onClick={onBack}
        >
          <ArrowLeft className="size-4" />
          上一步
        </Button>

        <Button type="submit" disabled={!draft.name.trim() || leaving}>
          {leaving ? <Loader2 className="animate-spin" /> : null}
          {leaving ? "正在进入…" : isBotDefault ? "进入 Bot" : "进入 Agent"}
          {!leaving ? <ArrowRight className="size-4" /> : null}
        </Button>
      </div>
    </form>
  );
}
