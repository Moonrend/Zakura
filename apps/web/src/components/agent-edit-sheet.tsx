"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import {
  ChevronDown,
  Loader2,
  Maximize2,
  MessageSquare,
  Minimize2,
  Puzzle,
  Trash2,
  X,
} from "lucide-react";
import type { CloudAgentFollowUpMode } from "@zakura/shared";
import { toast } from "sonner";
import { api, invalidateApiCache } from "@/lib/api";
import { fetchAgent, type AgentListItem } from "@/lib/agents";
import { BotAppearancePicker, type BotAppearance } from "./bot-appearance-picker";
import styles from "./agent-edit-sheet.module.css";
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
import { SettingsSaveIndicator } from "@/components/settings-shell";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { ProgressLinear } from "@/components/ui/progress-linear";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";

const DEFAULT_MODEL_VALUE = "__default__";
type AgentFormState = BotAppearance & {
  name: string;
  description: string;
  systemPrompt: string;
  model: string;
  modelRouteId: string | null;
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
  const { confirm } = useConfirmDialog();
  const [state, setState] = useState<AgentFormState | null>(null);
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [deleting, setDeleting] = useState(false);

  const [expanded, setExpanded] = useState(false);
  const [closing, setClosing] = useState(false);
  const failed = useRef<AgentFormPatch>({});
  const prompt = useRef<HTMLTextAreaElement>(null);
  const close = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    setState(null);
    setExpanded(false);
    let alive = true;
    setLoading(true);
    setLoadError(null);
    invalidateApiCache(`/api/agents/${agentId}`);

    void Promise.all([fetchAgent(agentId), getCloudConfig(agentId), listChatModels()])
      .then(([detail, configRes, availableModels]) => {
        if (!alive) return;
        if (detail.id !== agentId || (spaceId && detail.spaceId !== spaceId)) {
          throw new Error("此 Bot 不在当前空间");
        }
        setModels(availableModels);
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
      const { model, modelRouteId, systemPrompt, followUpMode, ...profile } = changes;
      if (profile.name !== undefined) {
        profile.name = profile.name.trim();
        if (!profile.name) throw new Error("名称不能为空");
      }
      if (Object.keys(profile).length) {
        await api(`/api/agents/${encodeURIComponent(agentId)}`, { method: "PATCH", json: profile });
        invalidateApiCache("/api/agents");
        // A later cloud-config failure must not replay a successful rename.
        failed.current = { model, modelRouteId, systemPrompt, followUpMode };
        onUpdated?.(profile);
      }
      if (model !== undefined || systemPrompt !== undefined || followUpMode !== undefined) {
        await saveCloudConfig(agentId, {
          model: model === "" ? null : model,
          modelRouteId,
          systemPrompt,
          followUpMode,
        });
      }
      failed.current = {};
    },
    [agentId, onUpdated],
  );

  const { status, error, schedule, saveNow, flush } = useAutoSave(persist);
  const pending = status === "dirty" || status === "saving";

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
    () => models.find((m) => m.isDefault) ?? models[0] ?? null,
    [models],
  );

  const modelItems = useMemo<ModelRouteSelectorItem[]>(() => {
    const list: ModelRouteSelectorItem[] = [
      {
        value: DEFAULT_MODEL_VALUE,
        label: defaultModel ? `默认 · ${defaultModel.name}` : "暂无可用模型",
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

  function update(patch: AgentFormPatch, immediate = false) {
    setState((prev) => prev && { ...prev, ...patch });
    if (immediate) saveNow(patch);
    else schedule(patch);
  }

  async function handleDelete() {
    if (!agentId || deleting) return;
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
      await api(`/api/agents/${encodeURIComponent(agentId)}`, {
        method: "DELETE",
      });
      toast.success("已删除 Bot");
      onOpenChange(false);
      onDeleted?.(agentId);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleting(false);
    }
  }

  const scope = `?scope=${encodeURIComponent(`agent:${agentId}`)}`;
  const plugins = spaceId
    ? `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/plugins`
    : "/dashboard/plugins";

  return (
    <Sheet
      open={open}
      onOpenChange={(next, details) => {
        if (details.reason === "escape-key" && expanded) {
          details.cancel();
          setExpanded(false);
          return;
        }
        handleOpenChange(next);
      }}
    >
      <SheetContent
        initialFocus={close}
        showCloseButton={false}
        className={cn(
          styles.editor,
          "gap-0 bg-background p-0 data-[side=right]:w-full sm:max-w-[460px]",
        )}
      >
        <SheetTitle className="sr-only">编辑 Bot</SheetTitle>
        <div className="flex shrink-0 items-center justify-end gap-2 px-3 pt-2">
          <div role="status" className="flex min-w-0 items-center gap-1">
            {status !== "idle" && status !== "dirty" && (
              <SettingsSaveIndicator status={status} error={error} />
            )}
            {status === "error" && (
              <button className={styles.action} onClick={() => saveNow(failed.current)}>
                重试
              </button>
            )}
          </div>
          <SheetClose ref={close} className={styles.action} aria-label="关闭">
            <X className="size-5" />
          </SheetClose>
        </div>
        {loading ? (
          <div className="px-6 py-4">
            <ProgressLinear indeterminate />
          </div>
        ) : loadError ? (
          <div className="space-y-3 px-6 py-4">
            <p role="alert" className="text-destructive">
              {loadError}
            </p>
            <button className={styles.primary} onClick={() => setReloadNonce((n) => n + 1)}>
              重试
            </button>
          </div>
        ) : (
          state && (
            <>
              <div
                className={cn(
                  "min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-6 sm:px-6",
                  expanded && "flex flex-col",
                )}
              >
                <div hidden={expanded}>
                  <div className="flex flex-col items-center gap-2 pt-1 pb-5">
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
                    <input
                      id="agent-sheet-name"
                      aria-label="名称"
                      autoComplete="off"
                      className={styles.name}
                      title={state.name}
                      value={state.name}
                      placeholder="Bot 名称"
                      onChange={(e) => update({ name: e.target.value })}
                    />
                  </div>
                  <label className={styles.caption} htmlFor="agent-sheet-description">
                    简介
                  </label>
                  <textarea
                    id="agent-sheet-description"
                    rows={2}
                    value={state.description}
                    onChange={(e) => update({ description: e.target.value })}
                    className={cn(styles.field, "mt-2 min-h-11 resize-y")}
                  />
                  <fieldset className="mt-5 flex min-w-0 items-center gap-4 rounded-xl bg-card px-3 py-1 shadow-surface-2">
                    <legend className="sr-only">默认模型</legend>
                    <span aria-hidden className={cn(styles.caption, "shrink-0")}>
                      模型
                    </span>
                    <ModelRouteSelector
                      items={modelItems}
                      value={state.model || DEFAULT_MODEL_VALUE}
                      routeId={state.model ? state.modelRouteId : null}
                      onSelectionChange={(value, route) => {
                        const model = value && value !== DEFAULT_MODEL_VALUE ? value : "";
                        update({ model, modelRouteId: model ? route : null }, true);
                      }}
                      disabled={!models.length && !state.model}
                      align="end"
                      className="h-11 max-w-none flex-1 justify-end gap-2 rounded-[6px] px-2 text-sm font-normal text-foreground disabled:opacity-100"
                    />
                  </fieldset>
                </div>
                <div className={cn("flex items-center justify-between", !expanded && "mt-3")}>
                  <label className={styles.caption} htmlFor="agent-sheet-prompt">
                    系统提示词
                  </label>
                  <button
                    type="button"
                    className={styles.action}
                    aria-expanded={expanded}
                    aria-controls="agent-sheet-prompt"
                    aria-label={expanded ? "缩小提示词" : "展开提示词"}
                    onClick={() => {
                      setExpanded(!expanded);
                      prompt.current?.focus({ preventScroll: true });
                    }}
                  >
                    {expanded ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
                  </button>
                </div>
                <textarea
                  id="agent-sheet-prompt"
                  ref={prompt}
                  rows={9}
                  value={state.systemPrompt}
                  onChange={(e) => update({ systemPrompt: e.target.value })}
                  className={cn(
                    styles.field,
                    expanded
                      ? "min-h-24 flex-1 resize-none"
                      : [
                          "resize-y h-[clamp(9rem,calc(100dvh-35rem),22rem)]",
                          !hideChatButton && "max-md:h-[clamp(9rem,calc(100dvh-38rem),22rem)]",
                        ],
                  )}
                />
                <details className="group mt-4 rounded-xl bg-card px-3 shadow-surface-2 open:pb-3" hidden={expanded}>
                  <summary className="flex min-h-12 list-none items-center justify-between text-sm transition-colors hover:text-muted-foreground active:text-foreground [&::-webkit-details-marker]:hidden">
                    更多设置
                    <ChevronDown className="mr-2 size-4 transition-transform duration-150 ease-fluid group-open:rotate-180 motion-reduce:transition-none" />
                  </summary>
                  {extraSection?.(state.followUpMode, (followUpMode) =>
                    update({ followUpMode }, true),
                  )}
                  <div className="flex items-center justify-between gap-2 pt-2">
                    <Link className={styles.action} href={plugins + scope}>
                      <Puzzle className="size-4" />
                      插件
                    </Link>
                    {onDeleted && (
                      <button
                        type="button"
                        className={styles.action}
                        disabled={deleting || pending}
                        onClick={() => void handleDelete()}
                      >
                        {deleting ? (
                          <Loader2 className="size-4 animate-spin" />
                        ) : (
                          <Trash2 className="size-4" />
                        )}
                        删除 Bot
                      </button>
                    )}
                  </div>
                </details>
              </div>
              {!hideChatButton && !expanded && (
                <div className="flex shrink-0 justify-end bg-popover px-4 py-3 pb-[max(12px,env(safe-area-inset-bottom))] sm:px-6">
                  <Link href={chatAgentHref(agentId)} className={styles.primary} onClick={flush}>
                    <MessageSquare className="size-4" />
                    开始对话
                  </Link>
                </div>
              )}
            </>
          )
        )}
      </SheetContent>
    </Sheet>
  );
}
