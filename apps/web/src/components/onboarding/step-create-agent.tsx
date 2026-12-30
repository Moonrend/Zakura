"use client";

import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Check, Pipette, RotateCcw } from "lucide-react";
import { toast } from "sonner";
import { AuthField, authQuietLinkClass } from "@/components/auth-screen";
import { AgentCharacter } from "@/components/chat/agent-character";
import type { Mood } from "@/components/chat/agent-character/state";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import {
  ChoiceList,
  OnboardingAdvanced,
  OnboardingNav,
} from "@/components/onboarding/onboarding-stepper";
import {
  SettingsRow,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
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
    CLICK_MOODS[manualMoodIdx % CLICK_MOODS.length] ?? "idle";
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

  const swatchClass =
    "relative inline-flex size-6 items-center justify-center rounded-full ring-1 ring-black/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50 dark:ring-white/15";
  const swatchSelected = "ring-2 ring-foreground ring-offset-2 ring-offset-card dark:ring-foreground";

  return (
    <form
      onSubmit={handleFormSubmit}
      aria-busy={leaving}
      className="flex flex-1 flex-col gap-8"
    >
      <SettingsSection title="使用方式" plain>
        <ChoiceList
          label="默认使用方式"
          value={draft.defaultChatMode}
          disabled={leaving}
          onChange={(mode) => onDraftChange({ defaultChatMode: mode })}
          options={DEFAULT_MODE_OPTIONS.map((option) => ({
            value: option.value,
            title: option.title,
            description: option.description,
          }))}
        />
      </SettingsSection>

      <SettingsSection title="助手">
        <SettingsRow label="名称" htmlFor="onboarding-agent-name">
          <Input
            id="onboarding-agent-name"
            className="w-60"
            value={draft.name}
            disabled={leaving}
            onChange={(e) => onDraftChange({ name: e.target.value })}
            placeholder="Zakura"
            required
          />
        </SettingsRow>
        {!isBotDefault ? (
          <SettingsRow
            label="你的称呼"
            description="选填。进入对话后，助手会用它和你打招呼。"
            htmlFor="onboarding-user-nickname"
          >
            <Input
              id="onboarding-user-nickname"
              className="w-60"
              value={draft.userNickname}
              disabled={leaving}
              onChange={(e) => onDraftChange({ userNickname: e.target.value })}
              placeholder="例如 小林"
              autoComplete="nickname"
            />
          </SettingsRow>
        ) : null}
        <SettingsRow
          label="对话模型"
          description={modelReady ? "默认跟随空间的默认模型。" : "还没有连接模型。"}
        >
          {modelReady ? (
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
              className="h-9 w-60 max-w-full justify-between rounded-[4px] border border-border bg-transparent px-3 text-body text-foreground hover:bg-hover"
            />
          ) : (
            <Button
              type="button"
              variant="secondary"
              size="compact"
              disabled={leaving}
              onClick={onConfigureAi}
            >
              连接模型
            </Button>
          )}
        </SettingsRow>
        <SettingsRow label="长期记忆" description="记住对话中的偏好和事实。">
          <Switch
            label="长期记忆"
            className={switchLabelHidden}
            checked={draft.enableMemory}
            disabled={leaving}
            onToggle={() => onDraftChange({ enableMemory: !draft.enableMemory })}
          />
        </SettingsRow>
      </SettingsSection>

      <SettingsSection
        title="外观"
        action={
          hasCustomAppearance ? (
            <button
              type="button"
              disabled={leaving}
              onClick={() => onDraftChange({ avatarColor: null, avatarShape: null })}
              className={authQuietLinkClass + " text-body"}
            >
              恢复默认
            </button>
          ) : null
        }
      >
        <div className="flex flex-wrap items-start gap-6">
          <button
            type="button"
            onClick={() => {
              setManualMoodIdx((idx) => (idx + 1) % CLICK_MOODS.length);
              setHopKey((k) => k + 1);
            }}
            aria-label="点击切换助手动作"
            className="flex size-20 shrink-0 items-center justify-center rounded-[4px] focus-visible:outline-2 focus-visible:outline-ring"
          >
            <AgentCharacter
              mood={activeMood}
              characterMode="onboarding"
              hopKey={hopKey}
              name={displayName}
              color={draft.avatarColor}
              shape={activeShape}
              className="size-18"
              svgClassName="size-16"
            />
          </button>

          <div className="flex min-w-0 flex-1 basis-64 flex-col gap-4">
            <div role="radiogroup" aria-label="助手配色" className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                role="radio"
                aria-checked={!draft.avatarColor}
                aria-label="跟随名称自动配色"
                title="跟随名称自动配色"
                disabled={leaving}
                onClick={() => onDraftChange({ avatarColor: null })}
                style={{ backgroundColor: autoColor }}
                className={cn(swatchClass, !draft.avatarColor && swatchSelected)}
              >
                <RotateCcw className="size-2.5" style={{ color: resolveBotEyeColor(autoColor) }} />
              </button>

              {BOT_COLOR_PRESETS.slice(0, 8).map((preset) => {
                const selected = activeColorNorm === preset.value.toLowerCase();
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
                    className={cn(swatchClass, selected && swatchSelected)}
                  >
                    {selected ? (
                      <Check className="size-3 stroke-[2.5]" style={{ color: resolveBotEyeColor(preset.value) }} />
                    ) : null}
                  </button>
                );
              })}

              <label
                title="自定义颜色"
                style={isCustomColor ? { backgroundColor: resolvedColor } : undefined}
                className={cn(
                  swatchClass,
                  "cursor-pointer bg-background text-muted-foreground ring-border hover:text-foreground has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ring",
                  isCustomColor && swatchSelected,
                )}
              >
                <input
                  type="color"
                  aria-label="选择自定义颜色"
                  disabled={leaving}
                  value={/^#[0-9a-fA-F]{6}$/.test(resolvedColor) ? resolvedColor : "#228aff"}
                  onChange={(e) => onDraftChange({ avatarColor: e.target.value })}
                  className="sr-only"
                />
                <Pipette
                  className="size-2.5"
                  style={isCustomColor ? { color: resolveBotEyeColor(resolvedColor) } : undefined}
                />
              </label>
            </div>

            <div role="radiogroup" aria-label="助手造型" className="grid grid-cols-4 gap-1 sm:grid-cols-8">
              {BOT_SHAPE_PRESETS.slice(0, 8).map((preset) => {
                const selected = activeShape === preset.id;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    disabled={leaving}
                    onClick={() =>
                      onDraftChange({ avatarShape: preset.id === "blob" ? null : preset.id })
                    }
                    className="flex min-w-0 flex-col items-center gap-1 rounded-[4px] px-1 py-1.5 text-caption text-muted-foreground hover:bg-hover hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring disabled:opacity-50 aria-checked:bg-selected aria-checked:font-medium aria-checked:text-foreground"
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
                    <span className="max-w-full truncate">{preset.label}</span>
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      </SettingsSection>

      <OnboardingAdvanced>
        <div className="flex flex-col gap-4">
          <AuthField label="职责简介" htmlFor="onboarding-agent-desc" action={<span className="text-muted-foreground">选填</span>}>
            <Textarea
              id="onboarding-agent-desc"
              rows={2}
              value={draft.description}
              disabled={leaving}
              onChange={(e) => onDraftChange({ description: e.target.value })}
            />
          </AuthField>
          <AuthField label="系统提示词" htmlFor="onboarding-agent-prompt" action={<span className="text-muted-foreground">选填</span>}>
            <Textarea
              id="onboarding-agent-prompt"
              rows={5}
              value={draft.systemPrompt}
              disabled={leaving}
              onChange={(e) => onDraftChange({ systemPrompt: e.target.value })}
              placeholder="留空使用默认提示词"
            />
          </AuthField>
        </div>
      </OnboardingAdvanced>

      <OnboardingNav
        disabled={leaving}
        onBack={onBack}
        next={{
          label: "完成",
          type: "submit",
          loading: leaving,
          disabled: !draft.name.trim(),
        }}
      />
    </form>
  );
}
