"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { Loader2, MessageSquare, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, invalidateApiCache } from "@/lib/api";
import { fetchAgent, type AgentListItem } from "@/lib/agents";
import {
  gatewaySpaceId,
  getCloudConfig,
  listChatModels,
  saveCloudConfig,
  type ChatModelOption,
} from "@/lib/cloud-agent";
import { chatAgentHref } from "@/lib/nav";
import { useAutoSave, type SaveStatus } from "@/hooks/use-auto-save";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { SettingsRow, SettingsSaveIndicator } from "@/components/settings-shell";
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
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

const DEFAULT_MODEL_VALUE = "__default__";

type AgentFormState = {
  agentId: string;
  name: string;
  description: string;
  systemPrompt: string;
  model: string;
  modelRouteId: string | null;
  enableMemory: boolean;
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
          name: detail.name,
          description: detail.description ?? "",
          systemPrompt: configRes.cloud.systemPrompt ?? "",
          model: configRes.cloud.model ?? "",
          modelRouteId: configRes.cloud.modelRouteId ?? null,
          enableMemory: Boolean(detail.enableMemory),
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
  }, [open, validAgentId, reloadNonce]);

  const persist = useCallback(
    async (patch: AgentFormPatch) => {
      const id = patch.targetAgentId ?? validAgentId;
      if (!id) return;

      const agentPatch: {
        name?: string;
        description?: string;
        enableMemory?: boolean;
      } = {};

      if (patch.name !== undefined) {
        const trimmed = patch.name.trim();
        if (!trimmed) throw new Error("名称不能为空");
        agentPatch.name = trimmed;
      }
      if (patch.description !== undefined) {
        agentPatch.description = patch.description;
      }
      if (patch.enableMemory !== undefined) {
        agentPatch.enableMemory = patch.enableMemory;
      }

      if (Object.keys(agentPatch).length > 0) {
        await api(`/api/agents/${encodeURIComponent(id)}`, {
          method: "PATCH",
          json: agentPatch,
        });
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
      <SheetContent className="flex w-full flex-col gap-0 bg-background p-0 shadow-none sm:max-w-md">
        <SheetHeader className="px-5 pt-5 pb-2 pr-12">
          <div className="flex items-center justify-between gap-2">
            <SheetTitle className="truncate">
              {ready && state?.name.trim() ? state.name.trim() : "Agent 设置"}
            </SheetTitle>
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
                  rows={8}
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

              <SettingsRow
                label="长期记忆"
                htmlFor="agent-sheet-memory"
                description="跨会话记住偏好与关键事实"
                className="pt-1"
              >
                <Switch
                  id="agent-sheet-memory"
                  checked={state.enableMemory}
                  onCheckedChange={(checked) => {
                    const next = Boolean(checked);
                    setState((prev) =>
                      prev ? { ...prev, enableMemory: next } : prev,
                    );
                    saveNow({
                      targetAgentId: validAgentId,
                      enableMemory: next,
                    });
                  }}
                />
              </SettingsRow>

              {extraSection}
            </div>

            <SheetFooter className="mt-auto flex-row items-center justify-between gap-2 px-5 py-4">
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
            </SheetFooter>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
