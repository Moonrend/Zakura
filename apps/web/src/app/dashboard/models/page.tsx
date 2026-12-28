"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import {
  modelCatalogRefreshSummary,
  modelCatalogUnmatchedReason,
  type ModelCatalogRefreshResult,
} from "@/lib/model-catalog";
import {
  listModelsByCapability,
  type ChatModelOption,
  type ModelCapabilityFilter,
} from "@/lib/cloud-agent";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import { Textarea } from "@/components/ui/textarea";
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

type CapabilityMeta = { capability?: string; id?: string; name: string };
type Upstream = { id: string; name: string };

type Deployment = {
  id: string;
  upstreamId: string;
  nativeModel: string;
  canonicalModel: string;
  displayName?: string | null;
  capability: string;
  weight: number;
  isDefault: boolean;
  status: string;
  options?: {
    reasoning?: {
      enabled?: boolean;
      effort?: string;
      budgetTokens?: number;
      summary?: string;
      includeThoughts?: boolean;
    };
  };
  meta?: Record<string, unknown>;
  upstream?: Upstream;
};

type LogicalModel = {
  canonicalModel: string;
  displayName: string;
  capability: string;
  isDefault: boolean;
  deployments: Deployment[];
};

const CAPABILITY_LABEL: Record<string, string> = {
  chat: "对话",
  embedding: "向量化",
  rerank: "重排序",
  image: "生图",
  evaluation: "评估",
};

const DEFAULT_CAPABILITIES: ModelCapabilityFilter[] = [
  "chat", "evaluation", "embedding", "rerank", "image",
];

function toSelectorItems(models: ChatModelOption[]): ModelRouteSelectorItem[] {
  return models.map((m) => ({
    value: m.alias,
    label: m.name,
    hint: m.upstream,
    keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
    providers: m.providers,
  }));
}

type FlatRow = Deployment & {
  modelName: string;
  providerName: string;
};

type ReasoningPreset = "default" | "off" | (string & {});

const REASONING_LABELS: Record<string, string> = {
  minimal: "最低",
  low: "低",
  medium: "中",
  high: "高",
  xhigh: "很高",
  max: "最高",
};

function reasoningLabel(value: string): string {
  const normalized = value.toLowerCase();
  return (
    REASONING_LABELS[normalized] ??
    value
      .split(/[-_\s]+/)
      .filter(Boolean)
      .map((part) => part.slice(0, 1).toUpperCase() + part.slice(1))
      .join(" ")
  );
}

function reasoningPresetsFromLevels(
  levels?: readonly string[],
): Array<{ value: ReasoningPreset; label: string }> {
  if (!levels) return [{ value: "default", label: "默认" }];
  const items: Array<{ value: ReasoningPreset; label: string }> = [
    { value: "default", label: "默认" },
  ];
  const seen = new Set<string>(["default"]);
  for (const raw of levels) {
    const value = String(raw).trim();
    if (!value) continue;
    const normalized = value.toLowerCase();
    if (normalized === "none") {
      if (!seen.has("off")) {
        items.push({ value: "off", label: "关闭" });
        seen.add("off");
      }
      continue;
    }
    if (seen.has(normalized)) continue;
    items.push({ value: value as ReasoningPreset, label: reasoningLabel(value) });
    seen.add(normalized);
  }
  return items;
}

function readReasoningLevelsFromMetaJson(raw: string): string[] | undefined {
  try {
    const meta = JSON.parse(raw) as { reasoningLevels?: unknown };
    return Array.isArray(meta.reasoningLevels)
      ? meta.reasoningLevels.map(String).filter(Boolean)
      : undefined;
  } catch {
    return undefined;
  }
}

function normalizeReasoningPreset(value?: string): ReasoningPreset {
  if (value?.trim() && value !== "none") return value.trim() as ReasoningPreset;
  return "default";
}

export default function ModelRoutesPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <ModelRoutesPageInner />
    </Suspense>
  );
}

function ModelRoutesPageInner() {
  const { confirm } = useConfirmDialog();
  const searchParams = useSearchParams();
  const [upstreams, setUpstreams] = useState<Upstream[]>([]);
  const [groups, setGroups] = useState<LogicalModel[]>([]);
  const [capabilities, setCapabilities] = useState<CapabilityMeta[]>([]);
  const [capFilter, setCapFilter] = useState(
    () => searchParams.get("capability") ?? "all",
  );
  const [refreshingMeta, setRefreshingMeta] = useState(false);
  const [metadataRefresh, setMetadataRefresh] = useState<ModelCatalogRefreshResult | null>(null);
  const [addOpen, setAddOpen] = useState(false);
  const [unmatchedOpen, setUnmatchedOpen] = useState(false);
  const [metaOpen, setMetaOpen] = useState(false);
  const [metaDraft, setMetaDraft] = useState("{}");
  const [editDep, setEditDep] = useState<FlatRow | null>(null);
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  const [upstreamId, setUpstreamId] = useState("");
  const [nativeModel, setNativeModel] = useState("");
  const [canonicalModel, setCanonicalModel] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [capability, setCapability] = useState("chat");
  const [weight, setWeight] = useState("100");
  const [reasoningPreset, setReasoningPreset] = useState<ReasoningPreset>("default");
  const [reasoningBudget, setReasoningBudget] = useState("");
  const [reasoningChanged, setReasoningChanged] = useState(false);
  const [metaJson, setMetaJson] = useState("{}");
  const [defaultModels, setDefaultModels] = useState<
    Partial<Record<ModelCapabilityFilter, ChatModelOption[]>>
  >({});
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");

  const capabilityItems = useMemo(() => {
    const items = capabilities.flatMap((item) => {
      const value = item.capability || item.id;
      return value ? [{ value, label: CAPABILITY_LABEL[value] ?? item.name }] : [];
    });
    return items.length ? items : DEFAULT_CAPABILITIES.map((value) => ({
      value, label: CAPABILITY_LABEL[value],
    }));
  }, [capabilities]);

  const upstreamItems = useMemo(
    () => upstreams.map((u) => ({ value: u.id, label: u.name })),
    [upstreams],
  );

  const rows = useMemo<FlatRow[]>(() => {
    const names = new Map(upstreams.map((u) => [u.id, u.name]));
    return groups.flatMap((group) => (group.deployments ?? [])
      .filter((d) => capFilter === "all" || d.capability === capFilter)
      .map((d) => ({
        ...d,
        modelName: d.displayName || group.displayName || d.nativeModel,
        providerName: d.upstream?.name || names.get(d.upstreamId) || "供应商不可用",
      })));
  }, [groups, upstreams, capFilter]);
  const availableDefaults = DEFAULT_CAPABILITIES.filter((cap) => defaultModels[cap]?.length);

  const allSelected =
    rows.length > 0 && rows.every((r) => selected.has(r.id));
  const formReasoningPresets = useMemo(() => {
    const presets = reasoningPresetsFromLevels(readReasoningLevelsFromMetaJson(metaJson));
    if (!presets.some((item) => item.value === reasoningPreset)) {
      presets.push({
        value: reasoningPreset,
        label: reasoningPreset === "off" ? "关闭" : reasoningLabel(reasoningPreset),
      });
    }
    return presets;
  }, [metaJson, reasoningPreset]);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const [upRes, modelRes, ...capEntries] = await Promise.all([
        api<{ upstreams: Upstream[] }>("/api/model-upstreams"),
        api<{ models: LogicalModel[]; capabilities: CapabilityMeta[] }>(
          "/api/upstream-models?grouped=1",
        ),
        ...DEFAULT_CAPABILITIES.map(async (capability) => {
          const models = await listModelsByCapability(capability);
          return [capability, models] as const;
        }),
      ]);
      setUpstreams(upRes.upstreams ?? []);
      setGroups(modelRes.models ?? []);
      setSelected(new Set());
      if (modelRes.capabilities?.length) setCapabilities(modelRes.capabilities);
      setDefaultModels(Object.fromEntries(capEntries));
    } catch (err) {
      setLoadError(safeConnectionText(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function refreshMeta() {
    setRefreshingMeta(true);
    try {
      const res = await api<ModelCatalogRefreshResult>("/api/model-catalog/refresh", { method: "POST", json: {} });
      setMetadataRefresh(res);
      const failures = Object.entries(res.failed ?? {});
      const summary = modelCatalogRefreshSummary(res);
      if (failures.length > 0) {
        toast.warning(summary, {
          description: failures.map(([source, error]) => `${source}: ${error}`).join("；"),
        });
      } else if (res.unmatched > 0 || res.matched === 0) {
        toast.warning(summary);
      } else if (res.updated === 0) {
        toast.info(summary);
      } else {
        toast.success(summary);
      }
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setRefreshingMeta(false);
    }
  }

  function openAdd() {
    setEditDep(null);
    setUpstreamId(upstreams[0]?.id ?? "");
    setNativeModel("");
    setCanonicalModel("");
    setDisplayName("");
    setCapability(capFilter !== "all" ? capFilter : "chat");
    setWeight("100");
    setReasoningPreset("default");
    setReasoningBudget("");
    setMetaJson("{}");
    setMetaOpen(false);
    setAddOpen(true);
  }

  function openEdit(d: FlatRow) {
    setEditDep(d);
    setUpstreamId(d.upstreamId);
    setNativeModel(d.nativeModel);
    setCanonicalModel(d.canonicalModel);
    setDisplayName(d.displayName ?? "");
    setCapability(d.capability);
    setWeight(String(d.weight));
    setReasoningChanged(false);
    setReasoningPreset(
      d.options?.reasoning
        ? d.options.reasoning.enabled === false
          ? "off"
          : normalizeReasoningPreset(d.options.reasoning.effort)
        : "default",
    );
    setReasoningBudget(
      d.options?.reasoning?.budgetTokens != null
        ? String(d.options.reasoning.budgetTokens)
        : "",
    );
    setMetaJson(JSON.stringify(d.meta ?? {}, null, 2));
    setMetaOpen(false);
    setAddOpen(true);
  }

  async function save() {
    if (!upstreamId || !nativeModel.trim()) {
      toast.error("请选择供应商并填写模型名称");
      return;
    }
    setBusy(true);
    try {
      let parsedMeta: Record<string, unknown> | undefined;
      try {
        parsedMeta = metaJson.trim() ? JSON.parse(metaJson) : {};
      } catch {
        toast.error("元数据 JSON 格式不正确");
        setBusy(false);
        return;
      }
      const options = {
        ...(reasoningPreset === "default"
          ? {}
          : reasoningPreset === "off"
            ? { reasoning: { enabled: false } }
            : {
                reasoning: {
                  enabled: true,
                  effort: reasoningPreset,
                  ...(reasoningBudget.trim()
                    ? { budgetTokens: Number(reasoningBudget) || undefined }
                    : {}),
                },
              }),
      };
      if (editDep) {
        const otherOptions = { ...editDep.options };
        delete otherOptions.reasoning;
        await api(`/api/upstream-models/${editDep.id}`, {
          method: "PATCH",
          json: {
            nativeModel: nativeModel.trim(),
            canonicalModel: canonicalModel.trim() || undefined,
            displayName: displayName.trim() || null,
            capability,
            weight: Number(weight) || 100,
            options: reasoningChanged
              ? { ...otherOptions, ...options }
              : editDep.options,
            meta: parsedMeta,
          },
        });
        toast.success("已更新");
      } else {
        await api("/api/upstream-models", {
          method: "POST",
          json: {
            upstreamId,
            nativeModel: nativeModel.trim(),
            canonicalModel: canonicalModel.trim() || undefined,
            displayName: displayName.trim() || undefined,
            capability,
            weight: Number(weight) || 100,
            options,
            meta: parsedMeta,
          },
        });
        toast.success("已添加");
      }
      setAddOpen(false);
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove(model: FlatRow) {
    if (!(await confirm({
      title: "删除模型？",
      description: `将从「${model.providerName}」移除「${model.modelName}」，此操作不可恢复。`.replace(/[!-~]{18}/g, "$&\u200b"),
      confirmLabel: "删除模型",
    }))) return;
    try {
      await api(`/api/upstream-models/${model.id}`, { method: "DELETE" });
      toast.success("已删除");
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  async function removeSelected() {
    const ids = [...selected];
    if (ids.length === 0) return;
    if (!(await confirm({
      title: `删除选中的 ${ids.length} 个模型？`,
      description: "此操作不可恢复。",
      confirmLabel: "删除",
    }))) return;
    try {
      await api("/api/upstream-models/batch-delete", {
        method: "POST",
        json: { ids },
      });
      toast.success(`已删除 ${ids.length} 个模型`);
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  async function setCapabilityDefault(
    capability: ModelCapabilityFilter,
    alias: string | null,
    routeId: string | null,
  ) {
    if (!alias) return;
    const models = defaultModels[capability] ?? [];
    const item = models.find((m) => m.alias === alias);
    if (!item) {
      toast.error("未找到该模型");
      return;
    }
    const effectiveRouteId =
      routeId || item.defaultRouteId || item.providers[0]?.id || null;
    try {
      await api(`/api/model-routes/default`, {
        method: "PUT",
        json: {
          capability,
          modelId: alias,
          ...(effectiveRouteId ? { routeId: effectiveRouteId } : {}),
        },
      });
      toast.success(`${item.name} 已设为默认${CAPABILITY_LABEL[capability] ?? capability}模型`);
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  return (
    <div className="settings-page min-w-0">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">模型</h1>
        {upstreams.length > 0 ? (
          <div className="flex flex-wrap items-center gap-2">
            {groups.length > 0 && (
              <Button
                variant="outline"
                className="h-9 rounded-[6px] px-3"
                disabled={refreshingMeta}
                onClick={() => void refreshMeta()}
              >
                {refreshingMeta ? "刷新中…" : "刷新模型信息"}
              </Button>
            )}
            <Button className="h-9 rounded-[6px] px-3" onClick={openAdd}>添加模型</Button>
          </div>
        ) : !loading && !loadError ? (
          <Link
            href="/dashboard/models/upstreams"
            className="inline-flex h-9 items-center rounded-[6px] bg-primary px-3 text-sm text-primary-foreground hover:bg-primary/80"
          >
            配置供应商
          </Link>
        ) : null}
      </header>

      {loadError && (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-sm">
          <span className="[overflow-wrap:anywhere]">模型加载失败，{loadError}</span>
          <Button variant="outline" className="rounded-[6px]" onClick={() => void load()}>重试</Button>
        </div>
      )}
      {availableDefaults.length > 0 && (
        <section aria-labelledby="model-defaults" className="space-y-3">
          <h2 id="model-defaults" className="text-xl font-normal">默认模型</h2>
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,15rem),1fr))] gap-4">
            {availableDefaults.map((cap) => {
              const models = defaultModels[cap] ?? [];
              const active = models.find((m) => m.isDefault);
              return (
                <div key={cap} role="group" aria-labelledby={`default-${cap}`} className="min-w-0 space-y-2">
                  <p id={`default-${cap}`} className="text-sm">{CAPABILITY_LABEL[cap]}</p>
                  <ModelRouteSelector
                    items={toSelectorItems(models)}
                    value={active?.alias ?? null}
                    routeId={active?.defaultRouteId ?? null}
                    onSelectionChange={(alias, routeId) => void setCapabilityDefault(cap, alias, routeId)}
                    placeholder="选择模型"
                    className="h-9 w-full max-w-none justify-between rounded-[6px] border border-input bg-transparent px-3 text-sm font-normal text-foreground"
                  />
                </div>
              );
            })}
          </div>
        </section>
      )}

      {metadataRefresh?.unmatchedModels?.length ? (
        <button
          type="button"
          className="block text-sm underline underline-offset-4"
          onClick={() => setUnmatchedOpen(true)}
        >
          查看 {metadataRefresh.unmatchedModels.length} 个未匹配模型
        </button>
      ) : null}

      {groups.length > 0 ? (
        <section aria-label="已添加的模型">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b pb-3">
            <div className="flex items-center gap-3">
              {rows.length > 0 && (
                <Checkbox
                  checked={allSelected}
                  onCheckedChange={(checked) => setSelected(new Set(checked ? rows.map((r) => r.id) : []))}
                  aria-label="全选当前模型"
                />
              )}
              <Select
                value={capFilter}
                onValueChange={(value) => {
                  if (value != null) {
                    setSelected(new Set());
                    setCapFilter(value);
                  }
                }}
                items={[{ value: "all", label: "全部能力" }, ...capabilityItems]}
              >
                <SelectTrigger aria-label="筛选模型能力" className="w-32 rounded-[6px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">全部能力</SelectItem>
                  {capabilityItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {selected.size > 0 && (
              <Button variant="outline" className="rounded-[6px]" onClick={() => void removeSelected()}>
                删除已选（{selected.size}）
              </Button>
            )}
          </div>
          {rows.length === 0 ? (
            <p className="py-6 text-sm text-muted-foreground">暂无符合条件的模型</p>
          ) : (
            <ul className="divide-y">
              {rows.map((d) => (
                <li key={d.id} className="flex items-center gap-3 py-3">
                  <Checkbox
                    checked={selected.has(d.id)}
                    onCheckedChange={(checked) => setSelected((prev) => {
                      const next = new Set(prev);
                      if (checked) next.add(d.id);
                      else next.delete(d.id);
                      return next;
                    })}
                    aria-label={`选择 ${d.providerName} 的 ${d.modelName}`}
                  />
                  <div className="min-w-0 flex-1 space-y-1 [overflow-wrap:anywhere]">
                    <p className="text-base">{d.modelName}</p>
                    <p className="text-sm text-muted-foreground">
                      {[d.providerName, CAPABILITY_LABEL[d.capability] ?? d.capability,
                        d.nativeModel !== d.modelName ? d.nativeModel : null].filter(Boolean).join(" · ")}
                    </p>
                  </div>
                  <div className="flex items-center gap-1">
                    <Button
                      variant="ghost"
                      className="h-9 rounded-[6px] px-2"
                      aria-label={`编辑 ${d.providerName} 的 ${d.modelName}`}
                      onClick={() => openEdit(d)}
                    >
                      编辑
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-9 rounded-[6px] text-muted-foreground"
                      aria-label={`删除 ${d.providerName} 的 ${d.modelName}`}
                      title="删除模型"
                      onClick={() => void remove(d)}
                    >
                      <Trash2 />
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </section>
      ) : loading ? (
        <p role="status" className="text-sm text-muted-foreground">正在加载模型…</p>
      ) : !loadError ? (
        <p className="border-t py-6 text-sm text-muted-foreground">
          {upstreams.length ? "尚未添加模型" : "添加模型前，请先连接供应商。"}
        </p>
      ) : null}

      <Sheet open={addOpen} onOpenChange={setAddOpen}>
        <SheetContent
          side="right"
          className="gap-0 overflow-hidden border-l p-0 shadow-none data-[side=right]:w-full sm:max-w-xl"
        >
          <SheetHeader className="border-b border-border pr-12">
            <SheetTitle className="text-xl font-normal">{editDep ? "编辑模型" : "添加模型"}</SheetTitle>
          </SheetHeader>

          <div className="min-h-0 flex-1 overflow-y-auto p-4">
            <div className="space-y-4">
              {!editDep ? (
                <div>
                  <Label htmlFor="model-provider">供应商</Label>
                  <Select
                    value={upstreamId || null}
                    onValueChange={(v) => {
                      if (v != null) setUpstreamId(v);
                    }}
                    items={upstreamItems}
                  >
                    <SelectTrigger id="model-provider" className="mt-2 w-full rounded-[6px]">
                      <SelectValue className="min-w-0 truncate" placeholder="选择供应商" />
                    </SelectTrigger>
                    <SelectContent>
                      {upstreamItems.map((u) => (
                        <SelectItem key={u.value} value={u.value} className="[&>span]:min-w-0">
                          <span className="whitespace-normal [overflow-wrap:anywhere]">{u.label}</span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              ) : (
                <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">
                  供应商 · {editDep.providerName}
                </p>
              )}
              <div>
                <Label htmlFor="model-native">供应商模型名</Label>
                <Input
                  id="model-native"
                  className="mt-2 h-9 rounded-[6px]"
                  value={nativeModel}
                  onChange={(e) => setNativeModel(e.target.value)}
                  required
                />
              </div>
              <div>
                <Label htmlFor="model-canonical">统一模型名（可选）</Label>
                <Input
                  id="model-canonical"
                  className="mt-2 h-9 rounded-[6px]"
                  value={canonicalModel}
                  onChange={(e) => setCanonicalModel(e.target.value)}
                />
              </div>
              <div>
                <Label htmlFor="model-display">显示名称（可选）</Label>
                <Input
                  id="model-display"
                  className="mt-2 h-9 rounded-[6px]"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  placeholder="使用目录名称"
                />
              </div>
              <div>
                <Label htmlFor="model-capability">能力</Label>
                <Select
                  value={capability}
                  onValueChange={(v) => {
                    if (v != null) setCapability(v);
                  }}
                  items={capabilityItems}
                >
                  <SelectTrigger id="model-capability" className="mt-2 w-full rounded-[6px]">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {capabilityItems.map((c) => (
                      <SelectItem key={c.value} value={c.value}>
                        {c.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div>
                <Label htmlFor="model-weight">分配权重</Label>
                <Input
                  id="model-weight"
                  className="mt-2 h-9 rounded-[6px]"
                  type="number"
                  min={1}
                  value={weight}
                  onChange={(e) => setWeight(e.target.value)}
                />
              </div>
              {formReasoningPresets.length > 1 && (
                <div className="space-y-4">
                  <div>
                    <Label htmlFor="model-reasoning">默认思考强度</Label>
                    <Select
                      value={reasoningPreset}
                      onValueChange={(v) => {
                        if (!v) return;
                        setReasoningChanged(true);
                        setReasoningPreset(v as ReasoningPreset);
                        if (v === "default" || v === "off") setReasoningBudget("");
                      }}
                      items={formReasoningPresets}
                    >
                      <SelectTrigger id="model-reasoning" className="mt-2 w-full rounded-[6px]">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {formReasoningPresets.map((preset) => (
                          <SelectItem key={preset.value} value={preset.value}>
                            {preset.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  {reasoningPreset !== "default" && reasoningPreset !== "off" ? (
                    <div>
                      <Label htmlFor="model-budget">思考预算（Token）</Label>
                      <Input
                        id="model-budget"
                        className="mt-2 h-9 rounded-[6px]"
                        type="number"
                        min={1}
                        value={reasoningBudget}
                        onChange={(e) => {
                          setReasoningChanged(true);
                          setReasoningBudget(e.target.value);
                        }}
                        placeholder="自动"
                      />
                    </div>
                  ) : null}
                </div>
              )}
              <Button
                type="button"
                variant="outline"
                className="rounded-[6px]"
                onClick={() => {
                  setMetaDraft(metaJson);
                  setMetaOpen(true);
                }}
              >
                编辑元数据 JSON
              </Button>
            </div>
          </div>

          <div className="flex shrink-0 justify-end gap-2 border-t p-4">
            <Button className="h-9 rounded-[6px] px-3" disabled={busy} onClick={() => void save()}>
              {busy ? "保存中…" : editDep ? "保存" : "添加模型"}
            </Button>
          </div>
        </SheetContent>
      </Sheet>

      <Dialog open={unmatchedOpen} onOpenChange={setUnmatchedOpen}>
        <DialogContent className="overflow-y-auto rounded-[6px] shadow-none sm:max-w-lg">
          <DialogHeader className="pr-8">
            <DialogTitle className="text-xl font-normal">
              未匹配模型（{metadataRefresh?.unmatchedModels?.length ?? 0}）
            </DialogTitle>
            <DialogDescription className="sr-only">
              刷新模型目录元数据时未能匹配的模型名称及原因
            </DialogDescription>
          </DialogHeader>
          <ul className="min-w-0 divide-y border-t">
            {(metadataRefresh?.unmatchedModels ?? []).map((model) => (
              <li
                key={model.id}
                className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-3"
              >
                <span className="min-w-0 text-sm [overflow-wrap:anywhere]">
                  {model.nativeModel}
                </span>
                <span className="text-sm text-muted-foreground">
                  {modelCatalogUnmatchedReason(model.reason)}
                </span>
              </li>
            ))}
          </ul>
        </DialogContent>
      </Dialog>

      <Dialog open={metaOpen} onOpenChange={setMetaOpen}>
        <DialogContent className="overflow-y-auto rounded-[6px] shadow-none sm:max-w-lg" showCloseButton={false}>
          <DialogHeader>
            <DialogTitle className="text-xl font-normal">编辑元数据 JSON</DialogTitle>
          </DialogHeader>
          <Textarea
            aria-label="模型元数据 JSON"
            className="max-h-[50dvh] min-w-0 rounded-[6px] font-mono text-sm"
            rows={10}
            value={metaDraft}
            onChange={(e) => setMetaDraft(e.target.value)}
          />
          <DialogFooter>
            <Button className="rounded-[6px]" variant="outline" onClick={() => setMetaOpen(false)}>
              取消
            </Button>
            <Button
              className="rounded-[6px]"
              onClick={() => {
                try {
                  JSON.parse(metaDraft.trim() || "{}");
                } catch {
                  toast.error("元数据 JSON 格式不正确");
                  return;
                }
                setMetaJson(metaDraft);
                setMetaOpen(false);
              }}
            >
              完成
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
