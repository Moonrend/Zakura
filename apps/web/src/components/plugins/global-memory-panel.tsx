"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { MoreHorizontal, Plus } from "lucide-react";
import { api } from "@/lib/api";
import {
  EmbeddingConfigFields,
  embeddingFromConfig,
  embeddingSummary,
  embeddingToConfig,
  useEmbeddingModels,
  validateEmbeddingForm,
  type EmbeddingFormValue,
} from "@/components/embedding-config-fields";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import {
  EmptyState,
  ListGroup,
  ListRow,
  SettingsLoadError,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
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

type KindMeta = {
  kind: string;
  name: string;
  description: string;
  storesLocally: boolean;
};

type Provider = {
  id: string;
  name: string;
  slug: string;
  kind: string;
  config: Record<string, unknown>;
  isDefault: boolean;
  status: string;
  meta?: KindMeta;
};

type Payload = {
  providers: Provider[];
  note?: string;
};

const KIND_ITEMS = [
  { value: "builtin", label: "内置向量记忆" },
  { value: "traditional", label: "轻量文本记忆" },
  { value: "mem0", label: "Mem0" },
  { value: "openviking", label: "OpenViking" },
];

const KIND_LABELS: Record<string, string> = Object.fromEntries(
  KIND_ITEMS.map((item) => [item.value, item.label]),
);

const EMPTY_EMBEDDING: EmbeddingFormValue = {
  enabled: false,
  model: "",
  routeId: null,
};

export function GlobalMemoryPanel({
  onChanged,
}: {
  onChanged?: () => void;
} = {}) {
  const { confirm } = useConfirmDialog();
  const [data, setData] = useState<Payload | null>(null);
  const [kinds, setKinds] = useState<KindMeta[]>([]);
  const [open, setOpen] = useState(false);
  const [edit, setEdit] = useState<Provider | null>(null);
  const [name, setName] = useState("");
  const [kind, setKind] = useState("builtin");
  const [isDefault, setIsDefault] = useState(false);
  const [maxChars, setMaxChars] = useState("32000");
  const [embedding, setEmbedding] = useState<EmbeddingFormValue>(EMPTY_EMBEDDING);
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [headerName, setHeaderName] = useState("Authorization");
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  const {
    models: embeddingModels,
    loading: modelsLoading,
    reload: reloadModels,
  } = useEmbeddingModels();

  const [loadError, setLoadError] = useState("");
  const load = useCallback(async () => {
    setLoadError("");
    try {
      const res = await api<Payload & { kinds?: KindMeta[] }>("/api/memory-providers");
      setData(res);
      if (res.kinds) setKinds(res.kinds);
      else {
        const meta = await api<{ kinds: KindMeta[] }>("/api/memory-providers/meta");
        setKinds(meta.kinds);
      }
    } catch (err) {
      setLoadError(safeConnectionText(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const kindMeta = useMemo(() => {
    return new Map(kinds.map((k) => [k.kind, k]));
  }, [kinds]);

  function resetForm(p?: Provider | null) {
    setEdit(p ?? null);
    setName(p?.name ?? "");
    setKind(p?.kind ?? "builtin");
    setIsDefault(p?.isDefault ?? false);
    setMaxChars(String(p?.config.maxChars ?? 32000));
    const emb =
      p?.config.embedding && typeof p.config.embedding === "object"
        ? (p.config.embedding as Record<string, unknown>)
        : {};
    setEmbedding(embeddingFromConfig(emb, embeddingModels));
    setBaseUrl(String(p?.config.baseUrl ?? ""));
    setApiKey("");
    setHeaderName(String(p?.config.headerName ?? "Authorization"));
    setFormError(null);
  }

  function openCreate() {
    resetForm(null);
    if (embeddingModels.length > 0) {
      const preferred = embeddingModels.find((m) => m.isDefault) ?? embeddingModels[0];
      setEmbedding({
        enabled: false,
        model: preferred?.alias ?? "",
        routeId: preferred?.defaultRouteId ?? null,
      });
    }
    setOpen(true);
  }

  function openEdit(p: Provider) {
    resetForm(p);
    setOpen(true);
  }

  useEffect(() => {
    if (!open || !edit || kind !== "builtin") return;
    const emb =
      edit.config.embedding && typeof edit.config.embedding === "object"
        ? (edit.config.embedding as Record<string, unknown>)
        : {};
    setEmbedding(embeddingFromConfig(emb, embeddingModels));
  }, [open, edit, kind, embeddingModels]);

  function buildConfig(): Record<string, unknown> {
    const defaultUserId = String(edit?.config.defaultUserId ?? "default") || "default";
    if (kind === "builtin") {
      return {
        defaultUserId,
        embedding: embeddingToConfig(embedding),
      };
    }
    if (kind === "traditional") return { maxChars: Number(maxChars) || 32000 };
    const connection = { baseUrl, ...(apiKey.trim() ? { apiKey } : {}) };
    return kind === "mem0"
      ? { ...connection, defaultUserId }
      : { ...connection, headerName };
  }

  async function save() {
    if (!name.trim()) {
      setFormError("请填写名称");
      return;
    }
    if (kind === "builtin" && embedding.enabled) {
      const embErr = validateEmbeddingForm(embedding, embeddingModels);
      if (embErr) {
        setFormError(embErr);
        return;
      }
    }
    if ((kind === "mem0" || kind === "openviking") && !baseUrl.trim() && !edit) {
      setFormError(kind === "mem0" ? "Mem0 需要 Base URL" : "OpenViking 需要 Base URL");
      return;
    }
    if (kind === "mem0" && !baseUrl.trim() && edit) {
      setFormError("Mem0 需要 Base URL");
      return;
    }
    setFormError(null);
    setBusy(true);
    try {
      if (edit) {
        await api(`/api/memory-providers/${edit.id}`, {
          method: "PATCH",
          json: { name: name.trim(), config: buildConfig(), isDefault },
        });
      } else {
        await api("/api/memory-providers", {
          method: "POST",
          json: {
            name: name.trim(),
            kind,
            config: buildConfig(),
            isDefault,
          },
        });
      }
      setOpen(false);
      await load();
      onChanged?.();
    } catch (err) {
      setFormError(safeConnectionText(err, [apiKey]));
    } finally {
      setBusy(false);
    }
  }

  async function remove(id: string) {
    if (
      !(await confirm({
        title: "删除此记忆配置？",
        description: "已启用长期记忆的空间将自动使用团队默认配置。",
        confirmLabel: "删除",
      }))
    ) {
      return;
    }
    try {
      await api(`/api/memory-providers/${id}`, { method: "DELETE" });
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  async function health(id: string) {
    try {
      const res = await api<{ status: string; message?: string }>(
        `/api/memory-providers/${id}/health`,
        { method: "POST" },
      );
      toast.message(`连接测试：${safeConnectionText(res.status)}`, { description: res.message && safeConnectionText(res.message) });
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  async function makeDefault(id: string) {
    try {
      await api(`/api/memory-providers/${id}`, {
        method: "PATCH",
        json: { isDefault: true },
      });
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  const addButton = (
    <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={openCreate}>
      添加服务
    </Button>
  );
  const kindDescription = kindMeta.get(kind)?.description;

  return (
    <SettingsSection
      title="记忆服务"
      description="Agent 的长期记忆存在这里。没有单独设置的空间使用团队默认。"
      action={data && data.providers.length > 0 ? addButton : null}
      plain
    >
      {loadError ? (
        <SettingsLoadError label="记忆服务" error={loadError} onRetry={() => void load()} />
      ) : !data ? (
        <div aria-label="正在加载记忆服务" className="flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1">
          {[0, 1].map((i) => (
            <div key={i} className="flex min-h-11 items-center gap-3 px-3 py-2">
              <div className="flex flex-1 flex-col gap-1.5">
                <div className="h-4 w-32 rounded-[4px] bg-hover" />
                <div className="h-3 w-48 rounded-[4px] bg-hover" />
              </div>
              <div className="h-3 w-12 rounded-[4px] bg-hover" />
            </div>
          ))}
        </div>
      ) : data.providers.length === 0 ? (
        <div className="rounded-xl border border-border bg-card">
          <EmptyState
            title="还没有记忆服务"
            description="开启长期记忆的空间会用它保存记忆。"
            action={addButton}
          />
        </div>
      ) : (
        <ListGroup aria-label="记忆服务">
          {data.providers.map((p) => {
            const type = KIND_LABELS[p.kind] ?? kindMeta.get(p.kind)?.name ?? p.kind;
            const model = p.kind === "builtin" ? embeddingSummary(p.config, embeddingModels) : null;
            const status = p.status === "error" ? "连接异常" : p.status !== "active" ? p.status : null;
            return (
              <ListRow
                key={p.id}
                title={p.name}
                description={model ? `${type}，${model}` : type}
                meta={status ?? (p.isDefault ? "团队默认" : null)}
                aria-haspopup="dialog"
                onClick={() => openEdit(p)}
                actions={
                  <DropdownMenu size="compact">
                    <Tooltip content="更多操作">
                      <DropdownTrigger
                        render={
                          <Button variant="ghost" size="icon-compact" aria-label={`更多操作，${p.name}`}>
                            <MoreHorizontal />
                          </Button>
                        }
                      />
                    </Tooltip>
                    <DropdownContent align="end">
                      <MenuItem index={0} label="编辑" onSelect={() => openEdit(p)} />
                      <MenuItem index={1} label="测试连接" onSelect={() => void health(p.id)} />
                      {!p.isDefault ? (
                        <MenuItem index={2} label="设为团队默认" onSelect={() => void makeDefault(p.id)} />
                      ) : null}
                      <MenuItem
                        index={p.isDefault ? 2 : 3}
                        label="删除"
                        destructive
                        onSelect={() => void remove(p.id)}
                      />
                    </DropdownContent>
                  </DropdownMenu>
                }
              />
            );
          })}
        </ListGroup>
      )}

      <Dialog open={open} onOpenChange={(next) => !busy && setOpen(next)}>
        <DialogContent size="lg" className="max-h-[90dvh] overflow-y-auto overscroll-contain">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <DialogHeader>
              <DialogTitle className="pr-7">{edit ? "编辑记忆服务" : "添加记忆服务"}</DialogTitle>
              {edit ? (
                <DialogDescription>{KIND_LABELS[edit.kind] ?? kindMeta.get(edit.kind)?.name ?? edit.kind}</DialogDescription>
              ) : null}
            </DialogHeader>
            <div className="flex flex-col gap-4">
              {!edit && (
                <Field>
                  <FieldLabel htmlFor="memory-type">类型</FieldLabel>
                  <Select value={kind} onValueChange={setKind}>
                    <SelectTrigger id="memory-type" placeholder="选择类型" />
                    <SelectContent>
                      {KIND_ITEMS.map((item, i) => (
                        <SelectItem key={item.value} index={i} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {kindDescription ? <FieldDescription>{kindDescription}</FieldDescription> : null}
                </Field>
              )}
              <Field>
                <FieldLabel htmlFor="memory-name">名称</FieldLabel>
                <Input id="memory-name" value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
              {kind === "builtin" && (
                <EmbeddingConfigFields
                  value={embedding}
                  onChange={setEmbedding}
                  models={embeddingModels}
                  modelsLoading={modelsLoading}
                  onReloadModels={() => void reloadModels()}
                />
              )}
              {(kind === "mem0" || kind === "openviking") && (
                <>
                  <Field>
                    <FieldLabel htmlFor="memory-url">Base URL</FieldLabel>
                    <Input
                      id="memory-url"
                      autoComplete="off"
                      className="font-mono"
                      type={safeConnectionText(baseUrl) === baseUrl ? "text" : "password"}
                      value={baseUrl}
                      onChange={(e) => setBaseUrl(e.target.value)}
                      placeholder={kind === "mem0" ? "https://api.mem0.ai 或 http://127.0.0.1:8000" : "http://127.0.0.1:1933"}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="memory-key">API Key</FieldLabel>
                    <Input
                      id="memory-key"
                      autoComplete="new-password"
                      type="password"
                      placeholder={edit && edit.config.apiKey ? "留空保留原密钥" : undefined}
                      value={apiKey}
                      onChange={(e) => setApiKey(e.target.value)}
                    />
                  </Field>
                </>
              )}
              <div className="flex items-center justify-between gap-4">
                <div className="min-w-0">
                  <p className="text-body font-medium">设为团队默认</p>
                  <p className="text-caption text-muted-foreground">没有单独设置的空间使用这个服务。</p>
                </div>
                <Switch
                  label="设为团队默认"
                  className={switchLabelHidden}
                  checked={isDefault}
                  onToggle={() => setIsDefault(!isDefault)}
                />
              </div>
              {kind === "traditional" || kind === "openviking" ? (
                <AdvancedFields>
                  {kind === "traditional" ? (
                    <Field>
                      <FieldLabel htmlFor="memory-limit">最大字符数</FieldLabel>
                      <Input
                        id="memory-limit"
                        inputMode="numeric"
                        value={maxChars}
                        onChange={(e) => setMaxChars(e.target.value)}
                      />
                      <FieldDescription>记忆文本的长度上限，默认 32000。</FieldDescription>
                    </Field>
                  ) : (
                    <Field>
                      <FieldLabel htmlFor="memory-header">认证头</FieldLabel>
                      <Input
                        id="memory-header"
                        value={headerName}
                        onChange={(e) => setHeaderName(e.target.value)}
                      />
                      <FieldDescription>API Key 放在哪个请求头里，默认 Authorization。</FieldDescription>
                    </Field>
                  )}
                </AdvancedFields>
              ) : null}
            </div>
            {formError ? (
              <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
                {formError}
              </p>
            ) : null}
            <DialogFooter>
              <Button type="button" variant="secondary" disabled={busy} onClick={() => setOpen(false)}>
                取消
              </Button>
              <Button type="submit" variant="primary" loading={busy}>
                {edit ? "保存" : "添加服务"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </SettingsSection>
  );
}
