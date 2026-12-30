"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { Plus } from "lucide-react";
import { api } from "@/lib/api";
import { safeConnectionText } from "@/lib/connection-text";
import {
  modelCatalogRefreshSummary,
  modelCatalogUnmatchedReason,
  type ModelCatalogRefreshResult,
} from "@/lib/model-catalog";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { ListSkeleton, RowMenu } from "@/components/plugins/plugin-row-card";
import {
  EmptyState,
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsSection,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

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
  video: "视频生成",
  evaluation: "评估",
};

const CAPABILITY_DESCRIPTION: Record<string, string> = {
  chat: "对话、工具调用和后台任务使用的模型。",
  embedding: "把文本转成向量，用于记忆和检索。",
  rerank: "对检索结果重新排序。",
  image: "根据提示生成图片。",
  video: "根据提示生成视频。",
  evaluation: "评估工具调用是否需要人工确认。",
};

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
  const canManage = usePermissions().can("models.manage");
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
  const [editDep, setEditDep] = useState<FlatRow | null>(null);
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");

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
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");

  const capabilityItems = useMemo(() => {
    const items = capabilities.flatMap((item) => {
      const value = item.capability || item.id;
      return value ? [{ value, label: CAPABILITY_LABEL[value] ?? item.name }] : [];
    });
    return items.length ? items : Object.keys(CAPABILITY_LABEL).map((value) => ({
      value, label: CAPABILITY_LABEL[value],
    }));
  }, [capabilities]);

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

  // One section per capability, in the order the server lists capabilities.
  const sections = useMemo(() => {
    const order = capabilityItems.map((item) => item.value);
    const byCap = new Map<string, FlatRow[]>();
    for (const row of rows) {
      const list = byCap.get(row.capability);
      if (list) list.push(row);
      else byCap.set(row.capability, [row]);
    }
    return [...byCap.entries()].sort(([a], [b]) => {
      const ia = order.indexOf(a);
      const ib = order.indexOf(b);
      return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
    });
  }, [rows, capabilityItems]);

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
      const [upRes, modelRes] = await Promise.all([
        api<{ upstreams: Upstream[] }>("/api/model-upstreams"),
        api<{ models: LogicalModel[]; capabilities: CapabilityMeta[] }>(
          "/api/upstream-models?grouped=1",
        ),
      ]);
      setUpstreams(upRes.upstreams ?? []);
      setGroups(modelRes.models ?? []);
      if (modelRes.capabilities?.length) setCapabilities(modelRes.capabilities);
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
    setFormError("");
    setUpstreamId(upstreams[0]?.id ?? "");
    setNativeModel("");
    setCanonicalModel("");
    setDisplayName("");
    setCapability(capFilter !== "all" ? capFilter : "chat");
    setWeight("100");
    setReasoningPreset("default");
    setReasoningBudget("");
    setMetaJson("{}");
    setAddOpen(true);
  }

  function openEdit(d: FlatRow) {
    setEditDep(d);
    setFormError("");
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
    setAddOpen(true);
  }

  async function save() {
    if (!upstreamId || !nativeModel.trim()) {
      setFormError("请选择供应商并填写模型名称");
      return;
    }
    let parsedMeta: Record<string, unknown> | undefined;
    try {
      parsedMeta = metaJson.trim() ? JSON.parse(metaJson) : {};
    } catch {
      setFormError("元数据 JSON 格式不正确");
      return;
    }
    setFormError("");
    setBusy(true);
    try {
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
      }
      setAddOpen(false);
      await load();
    } catch (err) {
      setFormError(safeConnectionText(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove(model: FlatRow) {
    if (!(await confirm({
      title: "删除模型？",
      description: `将从「${model.providerName}」移除「${model.modelName}」，此操作不可恢复。`.replace(/[!-~]{18}/g, "$&\u200b"),
      confirmLabel: "删除模型",
      destructive: true,
    }))) return;
    try {
      await api(`/api/upstream-models/${model.id}`, { method: "DELETE" });
      toast.success("已删除");
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  const showFilter = groups.length > 0 && capabilityItems.length > 1;
  const filterItems = [{ value: "all", label: "全部能力" }, ...capabilityItems];

  return (
    <PageShell width="narrow">
      <PageHeader
        title="模型路由"
        description={canManage ? "把供应商提供的模型按能力登记，请求按权重分配到这些模型。" : permissionNeededText("models.manage")}
        actions={upstreams.length > 0 && canManage ? (
          <>
            {groups.length > 0 ? (
              <Button variant="secondary" loading={refreshingMeta} onClick={() => void refreshMeta()}>
                刷新模型信息
              </Button>
            ) : null}
            <Button leadingIcon={Plus} onClick={openAdd}>添加模型</Button>
          </>
        ) : null}
      />

      {loadError ? (
        <SettingsLoadError label="模型" error={`模型加载失败，${loadError}`} onRetry={() => void load()} />
      ) : null}

      {metadataRefresh?.unmatchedModels?.length ? (
        <div className="-mt-4">
          <Button variant="tertiary" size="compact" onClick={() => setUnmatchedOpen(true)}>
            查看 {metadataRefresh.unmatchedModels.length} 个未匹配模型
          </Button>
        </div>
      ) : null}

      {loading && groups.length === 0 ? (
        <ListSkeleton rows={4} label="正在加载模型" />
      ) : loadError && groups.length === 0 ? null : upstreams.length === 0 ? (
        <ListGroup>
          <EmptyState
            title="还没有供应商"
            description="添加模型前，先连接一个模型供应商。"
            action={canManage ? <Button render={<Link href="/dashboard/models/upstreams" />}>添加供应商</Button> : undefined}
          />
        </ListGroup>
      ) : groups.length === 0 ? (
        <ListGroup>
          <EmptyState
            title="还没有模型"
            description="从供应商导入模型，或手动添加一个。"
            action={canManage ? <Button leadingIcon={Plus} onClick={openAdd}>添加模型</Button> : undefined}
          />
        </ListGroup>
      ) : (
        <>
          {showFilter ? (
            <div className="-mb-4 flex justify-end">
              <Select
                size="compact"
                value={capFilter}
                onValueChange={(value) => setCapFilter(value)}
              >
                <SelectTrigger aria-label="筛选模型能力" className="w-36" placeholder="全部能力" />
                <SelectContent>
                  {filterItems.map((item, index) => (
                    <SelectItem key={item.value} index={index} value={item.value}>{item.label}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ) : null}
          {sections.length === 0 ? (
            <ListGroup>
              <EmptyState title="没有这种能力的模型" />
            </ListGroup>
          ) : sections.map(([cap, list]) => (
            <SettingsSection
              key={cap}
              title={CAPABILITY_LABEL[cap] ?? cap}
              description={CAPABILITY_DESCRIPTION[cap]}
              plain
            >
              <ListGroup aria-label={`${CAPABILITY_LABEL[cap] ?? cap}模型`}>
                {list.map((d) => (
                  <ListRow
                    key={d.id}
                    title={d.modelName}
                    description={d.nativeModel !== d.modelName ? `${d.providerName}，${d.nativeModel}` : d.providerName}
                    meta={d.weight !== 100 ? `权重 ${d.weight}` : undefined}
                    aria-haspopup={canManage ? "dialog" : undefined}
                    onClick={canManage ? () => openEdit(d) : undefined}
                    actions={canManage ? (
                      <RowMenu
                        label={`${d.modelName} 的更多操作`}
                        items={[
                          { label: "编辑", onSelect: () => openEdit(d) },
                          { label: "删除", destructive: true, onSelect: () => void remove(d) },
                        ]}
                      />
                    ) : undefined}
                  />
                ))}
              </ListGroup>
            </SettingsSection>
          ))}
        </>
      )}

      <Dialog open={addOpen} onOpenChange={setAddOpen}>
        <DialogContent size="lg">
          <form
            className="flex min-w-0 flex-col gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              void save();
            }}
          >
            <DialogHeader>
              <DialogTitle>{editDep ? "编辑模型" : "添加模型"}</DialogTitle>
              <DialogDescription>
                {editDep ? `供应商：${editDep.providerName}` : "选择供应商，填写它提供的模型名。"}
              </DialogDescription>
            </DialogHeader>

            <div className="flex min-w-0 flex-col gap-4">
              {!editDep ? (
                <Field>
                  <FieldLabel htmlFor="model-provider">供应商</FieldLabel>
                  <Select value={upstreamId} onValueChange={setUpstreamId}>
                    <SelectTrigger id="model-provider" className="w-full" placeholder="选择供应商" />
                    <SelectContent>
                      {upstreams.map((u, index) => (
                        <SelectItem key={u.id} index={index} value={u.id}>{u.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}
              <Field>
                <FieldLabel htmlFor="model-native">供应商模型名</FieldLabel>
                <Input
                  id="model-native"
                  value={nativeModel}
                  onChange={(e) => setNativeModel(e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="model-capability">能力</FieldLabel>
                <Select value={capability} onValueChange={setCapability}>
                  <SelectTrigger id="model-capability" className="w-full" placeholder="选择能力" />
                  <SelectContent>
                    {capabilityItems.map((c, index) => (
                      <SelectItem key={c.value} index={index} value={c.value}>{c.label}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>

              <AdvancedFields>
                <Field>
                  <FieldLabel htmlFor="model-display">显示名称</FieldLabel>
                  <Input
                    id="model-display"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                    placeholder="使用目录名称"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="model-canonical">统一模型名</FieldLabel>
                  <Input
                    id="model-canonical"
                    value={canonicalModel}
                    onChange={(e) => setCanonicalModel(e.target.value)}
                    placeholder="自动匹配"
                    spellCheck={false}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="model-weight">分配权重</FieldLabel>
                  <Input
                    id="model-weight"
                    type="number"
                    min={1}
                    value={weight}
                    onChange={(e) => setWeight(e.target.value)}
                  />
                </Field>
                {formReasoningPresets.length > 1 ? (
                  <Field>
                    <FieldLabel htmlFor="model-reasoning">默认思考强度</FieldLabel>
                    <Select
                      value={reasoningPreset}
                      onValueChange={(v) => {
                        setReasoningChanged(true);
                        setReasoningPreset(v as ReasoningPreset);
                        if (v === "default" || v === "off") setReasoningBudget("");
                      }}
                    >
                      <SelectTrigger id="model-reasoning" className="w-full" placeholder="默认" />
                      <SelectContent>
                        {formReasoningPresets.map((preset, index) => (
                          <SelectItem key={preset.value} index={index} value={preset.value}>
                            {preset.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}
                {formReasoningPresets.length > 1 && reasoningPreset !== "default" && reasoningPreset !== "off" ? (
                  <Field>
                    <FieldLabel htmlFor="model-budget">思考预算（Token）</FieldLabel>
                    <Input
                      id="model-budget"
                      type="number"
                      min={1}
                      value={reasoningBudget}
                      onChange={(e) => {
                        setReasoningChanged(true);
                        setReasoningBudget(e.target.value);
                      }}
                      placeholder="自动"
                    />
                  </Field>
                ) : null}
                <Field>
                  <FieldLabel htmlFor="model-meta">元数据 JSON</FieldLabel>
                  <Textarea
                    id="model-meta"
                    className="max-h-[40dvh] min-w-0 font-mono"
                    rows={6}
                    spellCheck={false}
                    value={metaJson}
                    onChange={(e) => setMetaJson(e.target.value)}
                  />
                </Field>
              </AdvancedFields>
            </div>

            {formError ? <p role="alert" className="text-body text-destructive wrap-anywhere">{formError}</p> : null}

            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setAddOpen(false)}>取消</Button>
              <Button type="submit" loading={busy}>{editDep ? "保存" : "添加模型"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={unmatchedOpen} onOpenChange={setUnmatchedOpen}>
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle>未匹配的模型</DialogTitle>
            <DialogDescription>
              刷新模型信息时，这些模型没有在模型目录中找到对应条目。
            </DialogDescription>
          </DialogHeader>
          <ul className="max-h-[50dvh] min-w-0 overflow-y-auto">
            {(metadataRefresh?.unmatchedModels ?? []).map((model) => (
              <li
                key={model.id}
                className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border-t border-border py-2.5 first:border-t-0"
              >
                <span className="min-w-0 text-body wrap-anywhere">{model.nativeModel}</span>
                <span className="text-caption text-muted-foreground">
                  {modelCatalogUnmatchedReason(model.reason)}
                </span>
              </li>
            ))}
          </ul>
          <DialogFooter>
            <Button variant="secondary" onClick={() => setUnmatchedOpen(false)}>关闭</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}
