"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  ChevronDown,
  ChevronRight,
  Loader2,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
  onReady?: (model: UpstreamModelItem) => void;
};

const CAPABILITY_ITEMS = [
  { value: "evaluation", label: "评估" },
  { value: "chat", label: "对话" },
  { value: "embedding", label: "向量化" },
  { value: "rerank", label: "重排序" },
  { value: "image", label: "生图" },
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

export function UpstreamModelSetup({
  upstreamId,
  protocol,
  autoSync = false,
  syncKey = 0,
  variant = "manage",
  confirmLabel = "使用所选模型",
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
      setPickerOpen(true);
      if (result.message) setSyncMessage(result.message);
      if ((result.models ?? []).length === 0) setManualOpen(true);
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
      toast.success(`已添加 ${result.synced} 个模型`);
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
      toast.success("模型已添加");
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
      const updated = await api<UpstreamModelItem>(`/api/upstream-models/${selected.id}`, {
        method: "PATCH",
        json: { isDefault: true },
      });
      setModels((current) =>
        current.map((model) => ({
          ...model,
          isDefault: model.id === updated.id,
        })),
      );
      onReady?.(updated);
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
      const result = await api<{ deleted: number }>("/api/upstream-models/batch-delete", { method: "POST", json: { ids, upstreamId } });
      ++modelRequestId.current;
      const deleted = new Set(ids);
      applyModels(modelsRef.current.filter(model => !deleted.has(model.id)));
      toast.success(`已删除 ${result.deleted} 个模型`);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="text-sm font-medium">
            {evaluationOnly ? "评估模型" : variant === "onboarding" ? "选择对话模型" : "模型"}
          </p>
          <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
            {evaluationOnly ? "Jev 用于工具审批，不用于对话。" : variant === "onboarding"
              ? "已自动读取提供商中的可用模型。选择一个作为默认模型。"
              : "从上游自动解析模型；不支持模型列表的服务也可手动添加。"}
          </p>
        </div>
        <div className="flex gap-2">
          {!evaluationOnly ? <Button
            size="sm"
            variant="outline"
            disabled={syncing || loading || saving}
            onClick={() => void fetchRemoteModels()}
          >
            <RefreshCw className={cn("size-3.5", syncing && "animate-spin")} />
            {syncing ? "正在解析" : "从供应商导入"}
          </Button> : null}
          <Button size="sm" variant="outline" disabled={saving} onClick={() => setManualOpen(true)}>
            <Plus className="size-3.5" />
            手动添加
          </Button>
        </div>
      </div>

      {syncing ? (
        <div className="flex items-center gap-2 rounded-lg border border-border bg-muted/20 px-3 py-3 text-xs text-muted-foreground" role="status">
          <Loader2 className="size-3.5 animate-spin" />
          正在连接提供商并解析模型…
        </div>
      ) : syncMessage ? (
        <p className="rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
          {syncMessage}
        </p>
      ) : null}

      <Dialog open={manualOpen} onOpenChange={setManualOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>手动添加模型</DialogTitle>
            <DialogDescription className="sr-only">
              填写模型 ID、规范名与能力类型以手动添加上游模型
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-3.5">
            <div className="space-y-1.5">
              <Label htmlFor={`native-model-${upstreamId}`}>模型 ID</Label>
              <Input
                id={`native-model-${upstreamId}`}
                value={nativeModel}
                onChange={(event) => setNativeModel(event.target.value)}
                placeholder="例如 claude-sonnet-4-20250514"
              />
            </div>
            {variant === "manage" ? (
              <div className="grid gap-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor={`canonical-model-${upstreamId}`}>规范名（可选）</Label>
                  <Input
                    id={`canonical-model-${upstreamId}`}
                    value={canonicalModel}
                    onChange={(event) => setCanonicalModel(event.target.value)}
                    placeholder="自动匹配"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor={`capability-model-${upstreamId}`}>能力</Label>
                  <Select
                    value={evaluationOnly ? "evaluation" : capability}
                    onValueChange={(value) => value && setCapability(value)}
                    items={capabilityItems}
                  >
                    <SelectTrigger id={`capability-model-${upstreamId}`} className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {capabilityItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setManualOpen(false)}>
              取消
            </Button>
            <Button disabled={saving || !nativeModel.trim()} onClick={() => void addManualModel()}>
              {saving ? <Loader2 className="animate-spin" /> : null}
              添加
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {loading && !syncing ? (
        <div className="flex items-center gap-2 py-5 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          加载模型…
        </div>
      ) : visibleModels.length > 0 ? (
        variant === "manage" ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Input className="w-full sm:max-w-64" disabled={saving} aria-label="搜索已添加模型" placeholder="搜索模型 ID、名称或能力" value={modelQuery} onChange={event => {setModelQuery(event.target.value); setMarked(new Set());}} />
              <Button size="sm" variant="outline" disabled={saving || !matchingModels.length} onClick={() => setMarked(marked.size === matchingModels.length ? new Set() : new Set(matchingModels.map(model => model.id)))}>{marked.size > 0 && marked.size === matchingModels.length ? "取消全选" : `全选当前结果（${matchingModels.length}）`}</Button>
              {marked.size > 0 && <Button size="sm" variant="destructive" disabled={saving} onClick={() => void removeModels(matchingModels.filter(model => marked.has(model.id)))}><Trash2 />删除已选（{marked.size}）</Button>}
            </div>
            <div className="flex max-h-80 flex-wrap gap-2 overflow-y-auto py-1" aria-label="已添加模型">
              {matchingModels.map(model => (
                <div key={model.id} className={cn("inline-flex max-w-full items-center rounded-full border px-2 text-xs", marked.has(model.id) && "border-primary bg-muted")}>
                  <Label
                    title={[model.displayName, model.nativeModel, CAPABILITY_LABEL[model.capability]].filter(Boolean).join(" · ")}
                    className="min-w-0 cursor-pointer gap-1.5 py-1.5 text-xs font-normal has-data-disabled:cursor-not-allowed has-data-disabled:opacity-50"
                  >
                    <Checkbox
                      checked={marked.has(model.id)}
                      disabled={saving}
                      aria-label={`选择 ${model.nativeModel}`}
                      className="size-3.5 after:-inset-1.5"
                      onCheckedChange={(checked) => setMarked((current) => {
                        const next = new Set(current);
                        if (checked) next.add(model.id);
                        else next.delete(model.id);
                        return next;
                      })}
                    />
                    <span className="truncate">{model.nativeModel}</span>
                    {model.isDefault && <span className="shrink-0 text-muted-foreground">默认</span>}
                  </Label>
                  <button type="button" disabled={saving} className="ml-1 rounded-full p-1 hover:bg-muted hover:text-destructive" aria-label={`删除 ${model.nativeModel}`} onClick={() => void removeModels([model])}><X className="size-3.5" /></button>
                </div>
              ))}
              {!matchingModels.length && <p className="text-sm text-muted-foreground">没有匹配的模型</p>}
            </div>
          </div>
        ) : (
          <div className="flex flex-wrap gap-2">
            {visibleModels.map(model => <button type="button" key={model.id} aria-pressed={selectedId === model.id} className={cn("flex items-center gap-2 rounded-full border px-3 py-1", selectedId === model.id && "border-primary bg-muted")} onClick={() => setSelectedId(model.id)}>{selectedId === model.id && <Check className="size-3" />}<ModelName model={model} /></button>)}
          </div>
        )
      ) : !syncing ? (
        <div className="rounded-lg border border-dashed px-4 py-8 text-center">
          <p className="text-sm text-muted-foreground">没有解析到可用模型</p>
          <Button className="mt-3" size="sm" variant="outline" onClick={() => setManualOpen(true)}>
            手动添加模型
          </Button>
        </div>
      ) : null}

      {variant === "onboarding" && visibleModels.length > 0 ? (
        <Button className="w-full" disabled={!selectedId || saving} onClick={() => void chooseDefault()}>
          {saving ? <Loader2 className="animate-spin" /> : null}
          {saving ? "正在保存…" : confirmLabel}
        </Button>
      ) : null}

      <Sheet open={pickerOpen} onOpenChange={setPickerOpen}>
        <SheetContent
          side="right"
          className="w-full gap-0 overflow-hidden p-0 sm:max-w-xl"
        >
          <SheetHeader className="border-b border-border bg-muted/20 pr-12">
            <SheetTitle className="flex items-center gap-2">
              选择要添加的模型
              <Badge variant="secondary">{remoteModels.length.toLocaleString()} 个</Badge>
            </SheetTitle>
            <SheetDescription>
              选择要导入此供应商的模型。{alreadyAdded > 0 && `已跳过 ${alreadyAdded} 个已添加的模型。`}
            </SheetDescription>
          </SheetHeader>

          <div className="border-b border-border px-4 py-3">
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={pickerSearch}
                onChange={(event) => setPickerSearch(event.target.value)}
                placeholder="搜索模型名或提供商…"
                className="pl-9 pr-9"
                autoFocus
              />
              {pickerSearch ? (
                <button
                  type="button"
                  className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                  onClick={() => setPickerSearch("")}
                  aria-label="清除搜索"
                >
                  <X className="size-3.5" />
                </button>
              ) : null}
            </div>
            <div className="mt-3 flex items-center justify-between text-xs text-muted-foreground">
              <span>显示 {filteredRemoteModels.length.toLocaleString()} 个模型</span>
              <span className="font-medium text-foreground">
                当前显示已选 {selectedVisibleCount.toLocaleString()} 个
                {selectedVisibleCount !== selectedRemoteCount
                  ? ` · 共已选 ${selectedRemoteCount.toLocaleString()} 个`
                  : ""}
              </span>
            </div>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
            {modelGroups.length > 0 ? (
              <div className="space-y-2">
                {modelGroups.map((group) => {
                  const collapsed = collapsedGroups.has(group.key);
                  const selectedCount = group.models.filter((model) => selectedRemoteIds.has(model.id)).length;
                  const allSelected = selectedCount === group.models.length;
                  return (
                    <section key={group.key} className="overflow-hidden rounded-lg border border-border/80 bg-card">
                      <div className="flex items-center gap-2 border-b border-border/70 px-3 py-2.5">
                        <button
                          type="button"
                          className="flex min-w-0 flex-1 items-center gap-2 text-left"
                          onClick={() => setCollapsedGroups((current) => {
                            const next = new Set(current);
                            if (next.has(group.key)) next.delete(group.key); else next.add(group.key);
                            return next;
                          })}
                          aria-expanded={!collapsed}
                        >
                          {collapsed ? <ChevronRight className="size-4 text-muted-foreground" /> : <ChevronDown className="size-4 text-muted-foreground" />}
                          <span className="truncate text-sm font-semibold">{group.label}</span>
                          <span className="text-xs text-muted-foreground">{group.models.length}</span>
                        </button>
                        <Checkbox
                          checked={allSelected}
                          indeterminate={selectedCount > 0 && !allSelected}
                          onCheckedChange={(checked) => setSelectedInScope(group.models, checked)}
                          aria-label={`选择当前显示的 ${group.label} 模型${selectedCount > 0 && !allSelected ? "（部分已选）" : ""}`}
                        />
                        <span className="sr-only">选择整组</span>
                      </div>
                      {!collapsed ? (
                        <div className="divide-y divide-border/60">
                          {group.models.map((model) => {
                            const checked = selectedRemoteIds.has(model.id);
                            return (
                              <label key={model.id} className={cn("flex cursor-pointer items-center gap-3 px-3 py-2.5 transition-colors hover:bg-muted/40", checked && "bg-muted/25")}>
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
                                  <span className="block truncate text-sm">{model.name || model.id}</span>
                                  <code className="mt-0.5 block truncate text-[11px] text-muted-foreground">{model.id}</code>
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
              <div className="rounded-lg border border-dashed px-4 py-10 text-center">
                <p className="text-sm font-medium">{pickerSearch ? "没有匹配的模型" : alreadyAdded ? "可发现的模型均已添加" : "供应商没有返回模型"}</p>
              </div>
            )}
          </div>

          <SheetFooter className="border-t border-border bg-background sm:flex-row sm:items-center sm:justify-between">
            <Button variant="ghost" onClick={() => setSelectedRemoteIds(new Set())} disabled={selectedRemoteCount === 0}>
              清空选择
            </Button>
            <div className="flex gap-2">
              <Button variant="outline" onClick={() => setPickerOpen(false)}>取消</Button>
              <Button disabled={saving || !selectedRemoteCount} onClick={() => void confirmRemoteModels()}>
                {saving ? <Loader2 className="animate-spin" /> : null}
                确定添加{selectedRemoteCount > 0 ? `（${selectedRemoteCount}）` : ""}
              </Button>
            </div>
          </SheetFooter>
        </SheetContent>
      </Sheet>
    </div>
  );
}

function ModelName({ model }: { model: UpstreamModelItem }) {
  return (
    <span className="min-w-0 flex-1">
      <span className="block truncate text-sm font-medium">
        {model.displayName || model.nativeModel}
      </span>
      <span className="mt-0.5 flex flex-wrap items-center gap-1.5">
        <code className="truncate text-[11px] text-muted-foreground">{model.nativeModel}</code>
        <Badge variant="outline">{CAPABILITY_LABEL[model.capability] ?? model.capability}</Badge>
      </span>
    </span>
  );
}
