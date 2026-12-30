"use client";

import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, ChevronRight, Plus, RefreshCw, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldLabel } from "@/components/ui/field";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import { Tooltip } from "@/components/ui/tooltip";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { EmptyState, ListGroup, ListRow } from "@/components/settings-shell";
import { api } from "@/lib/api";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { cn } from "@/lib/utils";

export type UpstreamModelItem = {
  id: string;
  nativeModel: string;
  canonicalModel: string;
  displayName?: string | null;
  capability: string;
  isDefault?: boolean;
};

type Props = {
  upstreamId: string;
  protocol?: string;
  /** 首次挂载后立即尝试从上游解析模型。 */
  autoSync?: boolean;
  /** 连接信息保存后递增此值，以重新解析模型。 */
  syncKey?: number;
  /** onboarding 只需选择对话模型；manage 可管理全部能力。 */
  variant?: "onboarding" | "manage";
  confirmLabel?: string;
  /** The onboarding confirm button. Secondary by default, so it doesn't compete with the page's own primary action. */
  confirmVariant?: "primary" | "secondary";
  onReady?: (model: UpstreamModelItem) => void | Promise<void>;
};

const CAPABILITY_ITEMS = [
  { value: "evaluation", label: "评估" },
  { value: "chat", label: "对话" },
  { value: "embedding", label: "向量化" },
  { value: "rerank", label: "重排序" },
  { value: "image", label: "生图" },
  { value: "video", label: "视频生成" },
];

const CAPABILITY_LABEL = Object.fromEntries(
  CAPABILITY_ITEMS.map((item) => [item.value, item.label]),
);

type SyncResult = {
  synced: number;
  unmatchedModels?: Array<{
    nativeModel: string;
    canonicalModel?: string;
  }>;
};

type RemoteModel = {
  id: string;
  name?: string;
  ownedBy?: string;
  capability?: string;
};

type ModelGroup = {
  key: string;
  label: string;
  models: RemoteModel[];
};

function formatUnmatchedModels(models?: SyncResult["unmatchedModels"]): string | null {
  if (!models?.length) return null;
  return `以下模型匹配失败，需要手动选数据：${models
    .map((model) => model.nativeModel)
    .join("、")}`;
}

function modelLabel(model: UpstreamModelItem) {
  return model.displayName && model.displayName !== model.nativeModel
    ? `${model.displayName}（${model.nativeModel}）`
    : model.nativeModel;
}

export function UpstreamModelSetup({
  upstreamId,
  protocol,
  autoSync = false,
  syncKey = 0,
  variant = "manage",
  confirmLabel = "使用所选模型",
  confirmVariant = "secondary",
  onReady,
}: Props) {
  const { confirm } = useConfirmDialog();
  const [modelQuery, setModelQuery] = useState("");
  const [marked, setMarked] = useState<Set<string>>(new Set());
  const evaluationOnly = protocol === "typesafe";
  const capabilityItems = evaluationOnly ? CAPABILITY_ITEMS.filter(item => item.value === "evaluation") : CAPABILITY_ITEMS;
  const lastAutoSyncKey = useRef<string | null>(null);
  const modelRequestId = useRef(0);
  const modelsRef = useRef<UpstreamModelItem[]>([]);
  const [models, setModels] = useState<UpstreamModelItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [syncMessage, setSyncMessage] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [manualOpen, setManualOpen] = useState(false);
  const [nativeModel, setNativeModel] = useState("");
  const [canonicalModel, setCanonicalModel] = useState("");
  const [capability, setCapability] = useState("chat");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [remoteModels, setRemoteModels] = useState<RemoteModel[]>([]);
  const [alreadyAdded, setAlreadyAdded] = useState(0);
  const [pickerSearch, setPickerSearch] = useState("");
  const [selectedRemoteIds, setSelectedRemoteIds] = useState<Set<string>>(new Set());
  const [collapsedGroups, setCollapsedGroups] = useState<Set<string>>(new Set());

  const visibleModels = useMemo(
    () => models.filter((model) => variant === "manage" || model.capability === "chat"),
    [models, variant],
  );

  const matchingModels = useMemo(() => {
    const query = modelQuery.trim().toLowerCase();
    return visibleModels.filter((model) => [model.nativeModel, model.displayName, model.canonicalModel, CAPABILITY_LABEL[model.capability]].some(value => value?.toLowerCase().includes(query)));
  }, [visibleModels, modelQuery]);

  const filteredRemoteModels = useMemo(() => {
    const query = pickerSearch.trim().toLowerCase();
    if (!query) return remoteModels;
    return remoteModels.filter((model) =>
      [model.id, model.name, model.ownedBy].filter(Boolean).some((value) =>
        String(value).toLowerCase().includes(query),
      ),
    );
  }, [pickerSearch, remoteModels]);

  const modelGroups = useMemo<ModelGroup[]>(() => {
    const groups = new Map<string, RemoteModel[]>();
    for (const model of filteredRemoteModels) {
      const key = model.ownedBy?.trim() || model.id.split("/")[0] || "其他模型";
      const group = groups.get(key);
      if (group) group.push(model); else groups.set(key, [model]);
    }
    return [...groups.entries()]
      .map(([key, groupModels]) => ({ key, label: key, models: groupModels }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [filteredRemoteModels]);

  // 组选择的作用域永远是当前搜索结果，而不是远程模型全集。
  const visibleRemoteIds = useMemo(
    () => new Set(filteredRemoteModels.map((model) => model.id)),
    [filteredRemoteModels],
  );
  const selectedVisibleCount = filteredRemoteModels.filter((model) =>
    selectedRemoteIds.has(model.id),
  ).length;
  const selectedRemoteCount = selectedRemoteIds.size;

  function setSelectedInScope(scope: RemoteModel[], checked: boolean) {
    setSelectedRemoteIds((current) => {
      const next = new Set(current);
      for (const model of scope) {
        // 防止未来调用方传入过滤范围之外的模型。
        if (!visibleRemoteIds.has(model.id)) continue;
        if (checked) next.add(model.id);
        else next.delete(model.id);
      }
      return next;
    });
  }

  const applyModels = useCallback((nextModels: UpstreamModelItem[]) => {
    modelsRef.current = nextModels;
    setModels(nextModels);
    setMarked(current => new Set(nextModels.filter(model => current.has(model.id)).map(model => model.id)));
    const preferred =
      nextModels.find((model) => model.capability === "chat" && model.isDefault) ??
      nextModels.find((model) => model.capability === "chat");
    if (preferred) setSelectedId((current) => current ?? preferred.id);
    else setSelectedId(null);
  }, []);

  const load = useCallback(async (fallbackModels: UpstreamModelItem[] = []) => {
    const requestId = ++modelRequestId.current;
    setLoading(true);
    try {
      const res = await api<{ models: UpstreamModelItem[] }>(
        `/api/upstream-models?upstreamId=${encodeURIComponent(upstreamId)}`,
      );
      const nextModels = res.models.length > 0 ? res.models : fallbackModels;
      if (requestId === modelRequestId.current) applyModels(nextModels);
      return nextModels;
    } catch (error) {
      if (requestId === modelRequestId.current) {
        toast.error(error instanceof Error ? error.message : String(error));
        if (fallbackModels.length > 0) applyModels(fallbackModels);
      }
      return fallbackModels;
    } finally {
      if (requestId === modelRequestId.current) setLoading(false);
    }
  }, [applyModels, upstreamId]);

  const fetchRemoteModels = useCallback(async () => {
    setSyncing(true);
    setSyncMessage(null);
    try {
      const result = await api<{ models: RemoteModel[]; message?: string }>(
        `/api/model-upstreams/${upstreamId}/models`,
        { cacheTtlMs: false },
      );
      const existingIds = new Set(
        modelsRef.current.map((model) => model.nativeModel),
      );
      const discovered = result.models ?? [];
      const available = discovered.filter(model => !existingIds.has(model.id));
      setAlreadyAdded(discovered.length - available.length);
      setRemoteModels(available);
      setSelectedRemoteIds(new Set());
      setPickerSearch("");
      setCollapsedGroups(new Set());
      if (result.message) setSyncMessage(result.message);
      // 供应商什么都没返回时直接手动添加，两个对话框不叠开。
      if (discovered.length === 0) setManualOpen(true);
      else setPickerOpen(true);
    } catch (error) {
      setSyncMessage(error instanceof Error ? error.message : String(error));
      setManualOpen(true);
    } finally {
      setSyncing(false);
    }
  }, [upstreamId]);

  async function confirmRemoteModels() {
    setSaving(true);
    try {
      const result = await api<SyncResult>(`/api/model-upstreams/${upstreamId}/sync-models`, {
        method: "POST",
        json: { modelIds: [...selectedRemoteIds] },
      });
      const unmatchedText = formatUnmatchedModels(result.unmatchedModels);
      setSyncMessage(
        `已添加 ${result.synced} 个模型` + (unmatchedText ? `；${unmatchedText}` : ""),
      );
      setPickerOpen(false);
      await load();
      if (unmatchedText) toast.message(unmatchedText);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  useEffect(() => {
    setSelectedId(null);
    setSyncMessage(null);
    setManualOpen(false);
    const requestKey = `${upstreamId}:${syncKey}`;
    if (autoSync && !evaluationOnly && lastAutoSyncKey.current !== requestKey) {
      lastAutoSyncKey.current = requestKey;
      void load().then(() => fetchRemoteModels());
      return;
    }
    void load();
  }, [autoSync, evaluationOnly, fetchRemoteModels, load, syncKey, upstreamId]);

  async function addManualModel() {
    if (!nativeModel.trim()) {
      toast.error("请填写模型 ID");
      return;
    }
    setSaving(true);
    try {
      const created = await api<UpstreamModelItem>("/api/upstream-models", {
        method: "POST",
        json: {
          upstreamId,
          nativeModel: nativeModel.trim(),
          canonicalModel: canonicalModel.trim() || undefined,
          capability: evaluationOnly ? "evaluation" : capability,
        },
      });
      setNativeModel("");
      setCanonicalModel("");
      setManualOpen(false);
      setSelectedId(created.capability === "chat" ? created.id : selectedId);
      await load();
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  async function chooseDefault() {
    const selected = models.find((model) => model.id === selectedId);
    if (!selected) {
      toast.error("请选择一个对话模型");
      return;
    }
    setSaving(true);
    try {
      await onReady?.(selected);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  async function removeModels(items: UpstreamModelItem[]) {
    if (saving || !items.length) return;
    const title = items.length === 1 ? `删除模型「${items[0]!.nativeModel}」？` : `删除选中的 ${items.length} 个模型？`;
    if (!(await confirm({ title, description: "该供应商中与所选模型关联的路由也将删除。", confirmLabel: "删除模型" }))) return;
    setSaving(true);
    try {
      const ids = items.map(model => model.id);
      await api<{ deleted: number }>("/api/upstream-models/batch-delete", { method: "POST", json: { ids, upstreamId } });
      ++modelRequestId.current;
      const deleted = new Set(ids);
      applyModels(modelsRef.current.filter(model => !deleted.has(model.id)));
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  function toggleMarked(id: string, checked: boolean) {
    setMarked((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  function submitManual(event: FormEvent) {
    event.preventDefault();
    if (saving || !nativeModel.trim()) return;
    void addManualModel();
  }

  const allMarked = matchingModels.length > 0 && marked.size === matchingModels.length;
  const manage = variant === "manage";

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="min-w-0">
        <p className="text-subtitle font-medium">
          {evaluationOnly ? "评估模型" : variant === "onboarding" ? "选择对话模型" : "模型"}
        </p>
        <p className="mt-0.5 text-caption text-pretty text-muted-foreground">
          {evaluationOnly ? "Jev 用于工具审批，不用于对话。" : variant === "onboarding"
            ? "已自动读取提供商中的可用模型。选择一个作为默认模型。"
            : "从上游自动解析模型；不支持模型列表的服务也可手动添加。"}
        </p>
      </div>

      <div className="flex min-w-0 flex-wrap items-center gap-2">
        {manage && visibleModels.length > 0 ? (
          <Input
            size="compact"
            className="min-w-40 flex-1 sm:max-w-64"
            disabled={saving}
            aria-label="搜索已添加模型"
            placeholder="搜索模型 ID、名称或能力"
            value={modelQuery}
            onChange={(event) => { setModelQuery(event.target.value); setMarked(new Set()); }}
          />
        ) : null}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {!evaluationOnly ? (
            <Button
              size="compact"
              variant="secondary"
              leadingIcon={RefreshCw}
              loading={syncing}
              disabled={loading || saving}
              onClick={() => void fetchRemoteModels()}
            >
              从供应商导入
            </Button>
          ) : null}
          <Button size="compact" variant="secondary" leadingIcon={Plus} disabled={saving} onClick={() => setManualOpen(true)}>
            手动添加
          </Button>
        </div>
      </div>

      {syncing ? (
        <p className="text-caption text-muted-foreground" role="status">正在连接提供商并解析模型…</p>
      ) : syncMessage ? (
        <p className="text-caption text-pretty text-muted-foreground wrap-anywhere">{syncMessage}</p>
      ) : null}

      {loading && !syncing ? (
        <ModelRowsSkeleton />
      ) : visibleModels.length > 0 ? (
        manage ? (
          <div className="flex min-w-0 flex-col gap-2">
            <div className="flex min-h-7 flex-wrap items-center justify-between gap-2 px-4">
              <Field orientation="horizontal" className="w-auto">
                <Checkbox
                  id={`mark-all-${upstreamId}`}
                  checked={allMarked}
                  indeterminate={marked.size > 0 && !allMarked}
                  disabled={saving || !matchingModels.length}
                  onCheckedChange={() => setMarked(allMarked ? new Set() : new Set(matchingModels.map(model => model.id)))}
                />
                <FieldLabel htmlFor={`mark-all-${upstreamId}`} className="text-caption text-muted-foreground">
                  全选当前结果（{matchingModels.length}）
                </FieldLabel>
              </Field>
              {marked.size > 0 ? (
                <Button
                  size="compact"
                  variant="destructive"
                  leadingIcon={Trash2}
                  disabled={saving}
                  onClick={() => void removeModels(matchingModels.filter(model => marked.has(model.id)))}
                >
                  删除已选（{marked.size}）
                </Button>
              ) : null}
            </div>
            <ListGroup aria-label="已添加模型">
              {matchingModels.length ? matchingModels.map(model => (
                <ListRow
                  key={model.id}
                  leading={
                    <Checkbox
                      checked={marked.has(model.id)}
                      disabled={saving}
                      aria-label={`选择 ${model.nativeModel}`}
                      onCheckedChange={(checked) => toggleMarked(model.id, checked)}
                    />
                  }
                  title={model.nativeModel}
                  description={model.displayName && model.displayName !== model.nativeModel ? model.displayName : undefined}
                  meta={CAPABILITY_LABEL[model.capability] ?? model.capability}
                  actions={
                    <Tooltip content="删除">
                      <Button
                        variant="ghost"
                        size="icon-compact"
                        disabled={saving}
                        aria-label={`删除 ${model.nativeModel}`}
                        onClick={() => void removeModels([model])}
                      >
                        <Trash2 />
                      </Button>
                    </Tooltip>
                  }
                />
              )) : (
                <EmptyState title="没有匹配的模型" />
              )}
            </ListGroup>
          </div>
        ) : (
          <div className="max-h-80 min-w-0 overflow-y-auto rounded-xl border border-border bg-card p-1">
            <RadioGroup
              aria-label="对话模型"
              value={selectedId ?? undefined}
              onValueChange={(value) => setSelectedId(value)}
            >
              {visibleModels.map((model, index) => (
                <RadioItem key={model.id} index={index} value={model.id} label={modelLabel(model)} />
              ))}
            </RadioGroup>
          </div>
        )
      ) : !syncing ? (
        <div className="rounded-xl border border-border bg-card">
          <EmptyState
            title="没有解析到可用模型"
            description="可以手动填写模型 ID 添加。"
            action={
              <Button size="compact" variant="secondary" leadingIcon={Plus} onClick={() => setManualOpen(true)}>
                手动添加
              </Button>
            }
          />
        </div>
      ) : null}

      {variant === "onboarding" && visibleModels.length > 0 ? (
        <Button className="w-full" variant={confirmVariant} loading={saving} disabled={!selectedId} onClick={() => void chooseDefault()}>
          {confirmLabel}
        </Button>
      ) : null}

      <Dialog open={manualOpen} onOpenChange={setManualOpen}>
        <DialogContent>
          <form onSubmit={submitManual}>
            <DialogHeader>
              <DialogTitle>手动添加模型</DialogTitle>
              <DialogDescription className="sr-only">
                填写模型 ID、规范名与能力类型以手动添加上游模型
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-4">
              <Field>
                <FieldLabel htmlFor={`native-model-${upstreamId}`}>模型 ID</FieldLabel>
                <Input
                  id={`native-model-${upstreamId}`}
                  value={nativeModel}
                  autoFocus
                  onChange={(event) => setNativeModel(event.target.value)}
                  placeholder="例如 claude-sonnet-4-20250514"
                />
              </Field>
              {manage ? (
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor={`canonical-model-${upstreamId}`}>规范名（可选）</FieldLabel>
                    <Input
                      id={`canonical-model-${upstreamId}`}
                      value={canonicalModel}
                      onChange={(event) => setCanonicalModel(event.target.value)}
                      placeholder="自动匹配"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor={`capability-model-${upstreamId}`}>能力</FieldLabel>
                    <Select
                      value={evaluationOnly ? "evaluation" : capability}
                      onValueChange={(value) => value && setCapability(value)}
                    >
                      <SelectTrigger id={`capability-model-${upstreamId}`} placeholder="选择能力" />
                      <SelectContent>
                        {capabilityItems.map((item, index) => (
                          <SelectItem key={item.value} index={index} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                </div>
              ) : null}
            </div>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setManualOpen(false)}>
                取消
              </Button>
              <Button type="submit" loading={saving} disabled={!nativeModel.trim()}>
                添加模型
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={pickerOpen} onOpenChange={setPickerOpen}>
        <DialogContent size="lg">
          <DialogHeader className="pr-8">
            <DialogTitle>选择要添加的模型</DialogTitle>
            <DialogDescription>
              供应商提供 {remoteModels.length.toLocaleString()} 个可添加的模型。
              {alreadyAdded > 0 && `已跳过 ${alreadyAdded} 个已添加的模型。`}
            </DialogDescription>
          </DialogHeader>

          <div className="flex min-w-0 flex-col gap-3">
            <Input
              type="search"
              value={pickerSearch}
              onChange={(event) => setPickerSearch(event.target.value)}
              placeholder="搜索模型名或提供商…"
              aria-label="搜索模型"
              autoFocus
            />
            <div className="flex min-h-7 flex-wrap items-center justify-between gap-2 text-caption text-muted-foreground">
              <span>
                显示 {filteredRemoteModels.length.toLocaleString()} 个，已选 {selectedVisibleCount.toLocaleString()} 个
                {selectedVisibleCount !== selectedRemoteCount
                  ? `，共已选 ${selectedRemoteCount.toLocaleString()} 个`
                  : ""}
              </span>
              {selectedRemoteCount > 0 ? (
                <Button size="compact" variant="ghost" onClick={() => setSelectedRemoteIds(new Set())}>
                  清空选择
                </Button>
              ) : null}
            </div>

            <div className="-mx-2 max-h-[60dvh] min-h-0 overflow-y-auto px-2">
              {modelGroups.length > 0 ? (
                <div className="flex flex-col gap-2">
                  {modelGroups.map((group) => {
                    const collapsed = collapsedGroups.has(group.key);
                    const selectedCount = group.models.filter((model) => selectedRemoteIds.has(model.id)).length;
                    const allSelected = selectedCount === group.models.length;
                    return (
                      <section key={group.key} className="flex flex-col">
                        <div className="flex min-h-9 items-center gap-2 border-b border-border px-2">
                          <button
                            type="button"
                            className="flex min-h-9 min-w-0 flex-1 items-center gap-2 rounded-[4px] text-left outline-none focus-visible:ring-1 focus-visible:ring-[color:var(--focus-ring,#6B97FF)]"
                            onClick={() => setCollapsedGroups((current) => {
                              const next = new Set(current);
                              if (next.has(group.key)) next.delete(group.key); else next.add(group.key);
                              return next;
                            })}
                            aria-expanded={!collapsed}
                          >
                            {collapsed
                              ? <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                              : <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />}
                            <span className="truncate text-body font-medium">{group.label}</span>
                            <span className="text-caption text-muted-foreground">{group.models.length}</span>
                          </button>
                          <Checkbox
                            checked={allSelected}
                            indeterminate={selectedCount > 0 && !allSelected}
                            onCheckedChange={(checked) => setSelectedInScope(group.models, checked)}
                            aria-label={`选择当前显示的 ${group.label} 模型${selectedCount > 0 && !allSelected ? "（部分已选）" : ""}`}
                          />
                        </div>
                        {!collapsed ? (
                          <div className="flex flex-col py-1">
                            {group.models.map((model) => {
                              const checked = selectedRemoteIds.has(model.id);
                              return (
                                <label
                                  key={model.id}
                                  className={cn(
                                    "flex min-h-11 cursor-pointer items-center gap-3 rounded-[4px] px-2 py-1.5 hover:bg-hover",
                                    checked && "bg-selected",
                                  )}
                                >
                                  <Checkbox
                                    checked={checked}
                                    onCheckedChange={(value) => setSelectedRemoteIds((current) => {
                                      const next = new Set(current);
                                      if (value) next.add(model.id); else next.delete(model.id);
                                      return next;
                                    })}
                                    aria-label={`选择 ${model.name || model.id}`}
                                  />
                                  <span className="min-w-0 flex-1">
                                    <span className="block truncate text-body">{model.name || model.id}</span>
                                    {model.name && model.name !== model.id ? (
                                      <span className="block truncate text-caption text-muted-foreground">{model.id}</span>
                                    ) : null}
                                  </span>
                                </label>
                              );
                            })}
                          </div>
                        ) : null}
                      </section>
                    );
                  })}
                </div>
              ) : (
                <EmptyState
                  className="px-0"
                  title={pickerSearch ? "没有匹配的模型" : alreadyAdded ? "可发现的模型均已添加" : "供应商没有返回模型"}
                />
              )}
            </div>
          </div>

          <DialogFooter>
            <Button variant="secondary" onClick={() => setPickerOpen(false)}>取消</Button>
            <Button loading={saving} disabled={!selectedRemoteCount} onClick={() => void confirmRemoteModels()}>
              {selectedRemoteCount > 0 ? `添加 ${selectedRemoteCount.toLocaleString()} 个模型` : "添加模型"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ModelRowsSkeleton() {
  // 加载很快时不闪一下占位。
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setVisible(true), 300);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div
      aria-busy="true"
      aria-label="加载模型"
      className={cn("flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1", !visible && "invisible")}
    >
      {[0, 1, 2].map((row) => (
        <div key={row} className="flex min-h-11 items-center gap-3 px-3 py-2">
          <span className="size-4 shrink-0 rounded-[4px] bg-hover" />
          <span className="h-3 w-48 max-w-[60%] rounded-[4px] bg-hover" />
          <span className="ml-auto h-3 w-10 rounded-[4px] bg-hover" />
        </div>
      ))}
    </div>
  );
}
