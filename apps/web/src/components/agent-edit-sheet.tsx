"use client";

import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { AgentKeyPermissions } from "@/components/permissions/agent-key-permissions";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Maximize2, MessageSquare, Minimize2, Puzzle } from "lucide-react";
import type { CloudAgentFollowUpMode } from "@zakura/shared";
import { toast } from "sonner";
import { api, invalidateApiCache } from "@/lib/api";
import { fetchAgentProfile, type AgentListItem } from "@/lib/agents";
import { BotAppearancePicker, type BotAppearance } from "./bot-appearance-picker";
import {
  gatewaySpaceId,
  getCloudConfig,
  listChatModels,
  saveCloudConfig,
  type ChatModelOption,
} from "@/lib/cloud-agent";
import { chatAgentHref } from "@/lib/nav";
import { useAutoSave } from "@/hooks/use-auto-save";
import { cn } from "@/lib/utils";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { SettingsRow, SettingsSaveIndicator, switchLabelHidden } from "@/components/settings-shell";
import { modelSelectTriggerClass } from "@/components/space-settings-section";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip } from "@/components/ui/tooltip";

const DEFAULT_MODEL_VALUE = "__default__";
type AgentFormState = BotAppearance & {
  name: string;
  description: string;
  systemPrompt: string;
  model: string;
  modelRouteId: string | null;
  compactModel: string;
  compactModelRouteId: string | null;
  autoCompact: boolean;
  backgroundCompact: boolean;
  followUpMode: CloudAgentFollowUpMode;
};

type AgentFormPatch = Partial<AgentFormState>;

export interface AgentEditSheetProps {
  agentId: string | null;
  spaceId?: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onUpdated?: (patch: Partial<AgentListItem>) => void;
  onDeleted?: (agentId: string) => void;
  hideChatButton?: boolean;
  extraSection?: (
    mode: CloudAgentFollowUpMode,
    change: (mode: CloudAgentFollowUpMode) => void,
  ) => React.ReactNode;
}

/** Bot settings in one dialog. Every field saves on its own. */
export function AgentEditSheet(props: AgentEditSheetProps) {
  const { agentId, spaceId } = props;
  if (!agentId || gatewaySpaceId(agentId) || agentId.startsWith("grp_")) return null;
  // A pending save, its queue and its callbacks belong to exactly one Bot.
  return <AgentEditor key={`${spaceId}:${agentId}`} {...props} agentId={agentId} />;
}

function AgentEditor({
  agentId,
  spaceId,
  open,
  onOpenChange,
  onUpdated,
  onDeleted,
  hideChatButton,
  extraSection,
}: AgentEditSheetProps & { agentId: string }) {
  const [state, setState] = useState<AgentFormState | null>(null);
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [spaceDefaults, setSpaceDefaults] = useState<{ model?: string; compactModel?: string }>();
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [deleting, setDeleting] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [deleteError, setDeleteError] = useState("");

  const [expanded, setExpanded] = useState(false);
  const [closing, setClosing] = useState(false);
  const failed = useRef<AgentFormPatch>({});
  const prompt = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (!open) return;
    setState(null);
    setExpanded(false);
    setConfirmingDelete(false);
    setDeleteError("");
    let alive = true;
    setLoading(true);
    setLoadError(null);
    invalidateApiCache(`/api/agents/${agentId}`);

    void Promise.all([fetchAgentProfile(agentId), getCloudConfig(agentId), listChatModels()])
      .then(([detail, configRes, availableModels]) => {
        if (!alive) return;
        if (detail.id !== agentId || (spaceId && detail.spaceId !== spaceId)) {
          throw new Error("此 Bot 不在当前空间");
        }
        setModels(availableModels);
        setSpaceDefaults(configRes.spaceDefaults);
        setState({
          avatarUrl: detail.avatarUrl ?? null,
          followUpMode: configRes.cloud.followUpMode === "queue" ? "queue" : "steer",
          name: detail.name,
          avatarColor:
            detail.avatarColor ||
            (typeof detail.config?.avatarColor === "string" ? detail.config.avatarColor : null),
          avatarShape:
            detail.avatarShape ||
            (typeof detail.config?.avatarShape === "string" ? detail.config.avatarShape : null),
          description: detail.description ?? "",
          systemPrompt: configRes.cloud.systemPrompt ?? "",
          model: configRes.cloud.model ?? "",
          modelRouteId: configRes.cloud.modelRouteId ?? null,
          compactModel: configRes.cloud.compactModel ?? "",
          compactModelRouteId: configRes.cloud.compactModelRouteId ?? null,
          autoCompact: configRes.cloud.autoCompact !== false,
          backgroundCompact: configRes.cloud.backgroundCompact !== false,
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
  }, [open, agentId, spaceId, reloadNonce]);

  const persist = useCallback(
    async (patch: AgentFormPatch) => {
      const changes = { ...failed.current, ...patch };
      failed.current = changes;
      const { model, modelRouteId, compactModel, compactModelRouteId, autoCompact, backgroundCompact, systemPrompt, followUpMode, ...profile } = changes;
      const cloud = { model, modelRouteId, compactModel, compactModelRouteId, autoCompact, backgroundCompact, systemPrompt, followUpMode };
      if (profile.name !== undefined) {
        profile.name = profile.name.trim();
        if (!profile.name) throw new Error("名称不能为空");
      }
      if (Object.keys(profile).length) {
        await api(`/api/agents/${encodeURIComponent(agentId)}`, { method: "PATCH", json: profile });
        invalidateApiCache("/api/agents");
        // A later cloud-config failure must not replay a successful rename.
        failed.current = cloud;
        onUpdated?.(profile);
      }
      if (Object.values(cloud).some((value) => value !== undefined)) {
        await saveCloudConfig(agentId, {
          ...cloud,
          model: model === "" ? null : model,
          compactModel: compactModel === "" ? null : compactModel,
        });
      }
      failed.current = {};
    },
    [agentId, onUpdated],
  );

  const { status, error, schedule, saveNow, flush } = useAutoSave(persist);
  const pending = status === "dirty" || status === "saving";

  // Closing waits for the last edit to save; a failed save keeps the dialog open.
  function handleOpenChange(next: boolean) {
    if (next || deleting) return;
    if (pending) {
      setClosing(true);
      flush();
    } else {
      failed.current = {};
      onOpenChange(false);
    }
  }

  useEffect(() => {
    if (!closing || pending) return;
    setClosing(false);
    if (status === "saved") onOpenChange(false);
  }, [closing, pending, status, onOpenChange]);

  const defaultModel = useMemo(
    () => models.find((m) => m.alias === spaceDefaults?.model) ?? models.find((m) => m.isDefault) ?? models[0] ?? null,
    [models, spaceDefaults],
  );

  const modelItems = useMemo<ModelRouteSelectorItem[]>(() => {
    const list: ModelRouteSelectorItem[] = [
      {
        value: DEFAULT_MODEL_VALUE,
        label: defaultModel ? `Space 默认（${defaultModel.name}）` : "暂无可用模型",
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

  const compactSelection = models.find((model) => state?.compactModelRouteId
    ? model.providers.some((provider) => provider.id === state.compactModelRouteId)
    : model.alias === state?.compactModel);
  const missingCompact = !!(state?.compactModel || state?.compactModelRouteId) && !compactSelection;
  const compactItems = useMemo(() => [
    { value: DEFAULT_MODEL_VALUE, label: spaceDefaults?.compactModel ? `Space 默认（${spaceDefaults.compactModel}）` : "跟随对话模型" },
    ...modelItems.slice(1, models.length + 1),
  ], [modelItems, models.length, spaceDefaults]);

  function update(patch: AgentFormPatch, immediate = false) {
    setState((prev) => prev && { ...prev, ...patch });
    if (immediate) saveNow(patch);
    else schedule(patch);
  }

  async function handleDelete() {
    if (!agentId || deleting) return;
    setDeleting(true);
    setDeleteError("");
    try {
      await api(`/api/agents/${encodeURIComponent(agentId)}`, {
        method: "DELETE",
      });
      toast.success("已删除 Bot");
      onOpenChange(false);
      onDeleted?.(agentId);
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleting(false);
    }
  }

  const scope = `?scope=${encodeURIComponent(`agent:${agentId}`)}`;
  const plugins = spaceId
    ? `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/plugins`
    : "/dashboard/plugins";
  const label = state?.name?.trim() || "此 Bot";

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        size="lg"
        className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 wrap-anywhere"
        onKeyDown={(event) => {
          // Esc first leaves the enlarged prompt, then closes the dialog.
          if (event.key === "Escape" && expanded) {
            event.stopPropagation();
            event.preventDefault();
            setExpanded(false);
          }
        }}
      >
        <div className="flex min-h-16 shrink-0 items-center gap-3 px-6 pt-6 pr-14 pb-4">
          <DialogTitle className="min-w-0 flex-1 truncate">Bot 设置</DialogTitle>
          <DialogDescription className="sr-only">修改后自动保存。</DialogDescription>
          <div className="flex shrink-0 items-center gap-2">
            {status !== "idle" && status !== "dirty" ? (
              <SettingsSaveIndicator status={status} error={error} />
            ) : null}
            {status === "error" ? (
              <Button variant="secondary" size="compact" onClick={() => saveNow(failed.current)}>
                重试
              </Button>
            ) : null}
          </div>
        </div>

        {loading ? (
          <div role="status" className="wait-reveal flex flex-col gap-4 px-6 pb-6">
            <span className="sr-only">正在加载</span>
            <div className="flex items-center gap-4">
              <div className="size-20 shrink-0 rounded-full bg-hover" />
              <div className="flex flex-1 flex-col gap-2">
                <div className="h-9 rounded-[4px] bg-hover" />
                <div className="h-14 rounded-[4px] bg-hover" />
              </div>
            </div>
            <div className="h-12 rounded-[4px] bg-hover" />
            <div className="h-36 rounded-[4px] bg-hover" />
          </div>
        ) : loadError ? (
          <div role="alert" className="flex flex-wrap items-center gap-3 px-6 pb-6 text-body">
            <span className="min-w-0 text-destructive">{loadError}</span>
            <Button variant="secondary" size="compact" onClick={() => setReloadNonce((n) => n + 1)}>
              重试
            </Button>
          </div>
        ) : state ? (
          <>
            <div
              className={cn(
                "min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 pb-6",
                expanded && "flex flex-col",
              )}
            >
              <div hidden={expanded} className="flex flex-col gap-6">
                <div className="flex items-start gap-4">
                  <BotAppearancePicker
                    name={state.name.trim() || "Bot"}
                    value={{
                      avatarColor: state.avatarColor,
                      avatarShape: state.avatarShape,
                      avatarUrl: state.avatarUrl,
                    }}
                    onSave={({ avatarShape, avatarColor, avatarUrl }) =>
                      update(
                        {
                          avatarShape,
                          avatarColor,
                          ...(avatarUrl !== state.avatarUrl && { avatarUrl }),
                        },
                        true,
                      )
                    }
                  />
                  <div className="flex min-w-0 flex-1 flex-col gap-3">
                    <Field>
                      <FieldLabel htmlFor="agent-sheet-name">名称</FieldLabel>
                      <Input
                        id="agent-sheet-name"
                        autoComplete="off"
                        value={state.name}
                        placeholder="Bot 名称"
                        onChange={(e) => update({ name: e.target.value })}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="agent-sheet-description">简介</FieldLabel>
                      <Textarea
                        id="agent-sheet-description"
                        rows={2}
                        value={state.description}
                        onChange={(e) => update({ description: e.target.value })}
                      />
                    </Field>
                  </div>
                </div>

                <div className="flex flex-col [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border">
                  <SettingsRow label="模型" description="未单独选择时使用 Space 默认模型。">
                    <ModelRouteSelector
                      ariaLabel="选择模型"
                      items={modelItems}
                      value={state.model || DEFAULT_MODEL_VALUE}
                      routeId={state.model ? state.modelRouteId : null}
                      onSelectionChange={(value, route) => {
                        const model = value && value !== DEFAULT_MODEL_VALUE ? value : "";
                        update({ model, modelRouteId: model ? route : null }, true);
                      }}
                      disabled={!models.length && !state.model}
                      align="end"
                      className={modelSelectTriggerClass}
                    />
                  </SettingsRow>
                  <SettingsRow
                    label="压缩模型"
                    description={
                      missingCompact ? (
                        <>
                          {state.compactModel || "已选路由"} 暂不可用，当前跟随对话模型。
                          <button
                            type="button"
                            className="ml-1 rounded-[2px] text-foreground underline underline-offset-2"
                            onClick={() => update({ compactModel: "", compactModelRouteId: null }, true)}
                          >
                            清除失效设置
                          </button>
                        </>
                      ) : (
                        "为长对话生成摘要。"
                      )
                    }
                  >
                    <ModelRouteSelector
                      ariaLabel="选择压缩模型"
                      items={compactItems}
                      value={compactSelection?.alias ?? DEFAULT_MODEL_VALUE}
                      routeId={compactSelection ? state.compactModelRouteId : null}
                      onSelectionChange={(value, route) => {
                        const compactModel = value && value !== DEFAULT_MODEL_VALUE ? value : "";
                        update({ compactModel, compactModelRouteId: compactModel ? route : null }, true);
                      }}
                      align="end"
                      className={modelSelectTriggerClass}
                    />
                  </SettingsRow>
                  <SettingsRow label="自动压缩上下文" description="接近上下文上限时自动整理早先的对话。">
                    <Switch
                      label="自动压缩上下文"
                      className={switchLabelHidden}
                      checked={state.autoCompact}
                      onToggle={() => update({ autoCompact: !state.autoCompact }, true)}
                    />
                  </SettingsRow>
                  {state.autoCompact ? (
                    <SettingsRow label="提前生成摘要" description="接近容量上限时在后台处理，可能额外消耗模型用量。">
                      <Switch
                        label="提前生成摘要"
                        className={switchLabelHidden}
                        checked={state.backgroundCompact}
                        onToggle={() => update({ backgroundCompact: !state.backgroundCompact }, true)}
                      />
                    </SettingsRow>
                  ) : null}
                </div>

                <Accordion type="single" collapsible className="-mx-3">
                  <AccordionItem value="key-permissions" highlight="trigger">
                    <AccordionTrigger>API 密钥权限</AccordionTrigger>
                    <AccordionContent>
                      <div className="pt-2 text-foreground">
                        <AgentKeyPermissions agentId={agentId} />
                      </div>
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              </div>

              <div className={cn("flex min-h-0 flex-col gap-2", expanded ? "flex-1" : "mt-6")}>
                <div className="flex items-center justify-between gap-2">
                  <label htmlFor="agent-sheet-prompt" className="text-body font-medium">
                    系统提示词
                  </label>
                  <Tooltip content={expanded ? "缩小" : "放大"}>
                    <Button
                      variant="ghost"
                      size="icon-compact"
                      aria-expanded={expanded}
                      aria-controls="agent-sheet-prompt"
                      aria-label={expanded ? "缩小提示词" : "放大提示词"}
                      onClick={() => {
                        setExpanded(!expanded);
                        prompt.current?.focus({ preventScroll: true });
                      }}
                    >
                      {expanded ? <Minimize2 /> : <Maximize2 />}
                    </Button>
                  </Tooltip>
                </div>
                <Textarea
                  id="agent-sheet-prompt"
                  ref={prompt}
                  rows={9}
                  value={state.systemPrompt}
                  onChange={(e) => update({ systemPrompt: e.target.value })}
                  className={expanded ? "max-h-none min-h-[50dvh] flex-1" : "min-h-36 max-h-[22rem]"}
                />
              </div>

              {extraSection && !expanded ? (
                <div className="mt-4">
                  <AdvancedFields>
                    {extraSection(state.followUpMode, (followUpMode) =>
                      update({ followUpMode }, true),
                    )}
                  </AdvancedFields>
                </div>
              ) : null}
            </div>

            {!expanded ? (
              <div className="flex shrink-0 flex-wrap items-center gap-2 border-t border-border px-6 py-4">
                {confirmingDelete ? (
                  <>
                    <p role="alert" className="mr-auto min-w-0 flex-1 basis-48 text-caption text-pretty">
                      {deleteError ? (
                        <span className="text-destructive">{deleteError}</span>
                      ) : (
                        `永久删除「${label}」及其对话记录，不能撤销。`
                      )}
                    </p>
                    <Button variant="secondary" disabled={deleting} onClick={() => setConfirmingDelete(false)}>
                      取消
                    </Button>
                    <Button variant="destructive" loading={deleting} onClick={() => void handleDelete()}>
                      删除 Bot
                    </Button>
                  </>
                ) : (
                  <>
                    <Button
                      variant="ghost"
                      leadingIcon={Puzzle}
                      render={<Link href={plugins + scope} onClick={flush} />}
                    >
                      插件
                    </Button>
                    {onDeleted ? (
                      <Button
                        variant="ghost"
                        disabled={pending}
                        onClick={() => {
                          setDeleteError("");
                          setConfirmingDelete(true);
                        }}
                      >
                        删除 Bot
                      </Button>
                    ) : null}
                    {!hideChatButton ? (
                      <Button
                        className="ml-auto"
                        leadingIcon={MessageSquare}
                        render={<Link href={chatAgentHref(agentId)} onClick={flush} />}
                      >
                        开始对话
                      </Button>
                    ) : null}
                  </>
                )}
              </div>
            ) : null}
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
