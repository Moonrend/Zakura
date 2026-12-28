"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Plus, Star, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  EmbeddingConfigFields,
  embeddingFromConfig,
  embeddingSummary,
  embeddingToConfig,
  useEmbeddingModels,
  validateEmbeddingForm,
  type EmbeddingFormValue,
} from "@/components/embedding-config-fields";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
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
      toast.error("请填写名称");
      return;
    }
    if (kind === "builtin" && embedding.enabled) {
      const embErr = validateEmbeddingForm(embedding, embeddingModels);
      if (embErr) {
        toast.error(embErr);
        return;
      }
    }
    if ((kind === "mem0" || kind === "openviking") && !baseUrl.trim() && !edit) {
      toast.error(kind === "mem0" ? "Mem0 需要 Base URL" : "OpenViking 需要 Base URL");
      return;
    }
    if (kind === "mem0" && !baseUrl.trim() && edit) {
      toast.error("Mem0 需要 Base URL");
      return;
    }
    setBusy(true);
    try {
      if (edit) {
        await api(`/api/memory-providers/${edit.id}`, {
          method: "PATCH",
          json: { name: name.trim(), config: buildConfig(), isDefault },
        });
        toast.success("已更新");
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
        toast.success("已创建");
      }
      setOpen(false);
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err, [apiKey]));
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
      toast.success("已删除");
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
      toast.success("已设为默认");
      await load();
      onChanged?.();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  if (loadError) return (
    <div role="alert" className="flex flex-wrap items-center gap-3 text-sm">
      {loadError}
      <Button variant="outline" size="sm" onClick={() => void load()}>重试</Button>
    </div>
  );
  if (!data) return <PageLoading />;

  return (
    <Card className="gap-4 px-5">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-base font-medium">记忆服务</h2>
        <Button size="sm" onClick={openCreate}><Plus />添加服务</Button>
      </div>
      {data.providers.length === 0 ? (
        <p className="text-sm text-muted-foreground">尚未添加记忆服务</p>
      ) : (
        <ul className="space-y-1">
          {data.providers.map((p) => {
            const type = KIND_LABELS[p.kind] ?? kindMeta.get(p.kind)?.name ?? p.kind;
            const model = p.kind === "builtin" ? embeddingSummary(p.config, embeddingModels) : null;
            return (
              <li key={p.id} className="-mx-2 flex flex-wrap items-center gap-2 rounded-xl p-2 transition-colors hover:bg-hover">
                <button type="button" className="min-w-0 flex-1 basis-36 text-left text-sm hover:underline"
                  aria-label={`编辑记忆服务 ${p.name}`} onClick={() => openEdit(p)}>
                  <span className="font-medium">{p.name}</span>
                  <span className="mt-1 block text-[13px] text-muted-foreground">
                    {[type, model, p.isDefault && "团队默认", p.status === "error" ? "连接异常" : p.status !== "active" && p.status].filter(Boolean).join(" · ")}
                  </span>
                </button>
                <div className="flex gap-1">
                  {!p.isDefault && (
                    <Button variant="ghost" size="icon" title="设为默认" aria-label={`设为默认 ${p.name}`} onClick={() => void makeDefault(p.id)}>
                      <Star />
                    </Button>
                  )}
                  <Button variant="ghost" size="sm" aria-label={`测试连接 ${p.name}`} onClick={() => void health(p.id)}>
                    测试连接
                  </Button>
                  <Button variant="ghost" size="icon" title="删除" aria-label={`删除 ${p.name}`} onClick={() => void remove(p.id)}>
                    <Trash2 />
                  </Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg overflow-y-auto overscroll-contain">
          <DialogHeader>
            <DialogTitle>{edit ? "编辑记忆服务" : "添加记忆服务"}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-2">
              <Label htmlFor="memory-name">名称</Label>
              <Input id="memory-name" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            {!edit && (
              <div className="space-y-2">
                <Label htmlFor="memory-type">类型</Label>
                <Select
                  value={kind}
                  onValueChange={(v) => {
                    if (v != null) setKind(v);
                  }}
                  items={KIND_ITEMS}
                >
                  <SelectTrigger id="memory-type">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {KIND_ITEMS.map((i) => (
                      <SelectItem key={i.value} value={i.value}>
                        {i.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            {kind === "builtin" && (
              <EmbeddingConfigFields
                value={embedding}
                onChange={setEmbedding}
                models={embeddingModels}
                modelsLoading={modelsLoading}
                onReloadModels={() => void reloadModels()}
              />
            )}
            {kind === "traditional" && (
              <div className="space-y-2">
                <Label htmlFor="memory-limit">最大字符数</Label>
                <Input id="memory-limit"
                  value={maxChars}
                  onChange={(e) => setMaxChars(e.target.value)}
                />
              </div>
            )}
            {kind === "mem0" && (
              <>
                <div className="space-y-2">
                  <Label htmlFor="memory-url">Base URL</Label>
                  <Input
                    id="memory-url"
                    autoComplete="off"
                    type={safeConnectionText(baseUrl) === baseUrl ? "text" : "password"}
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="https://api.mem0.ai 或 http://127.0.0.1:8000"
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="memory-key">API Key</Label>
                  <Input
                    id="memory-key"
                    autoComplete="new-password"
                    type="password"
                    placeholder={edit && edit.config.apiKey ? "留空保留原密钥" : undefined}
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                  />
                </div>
              </>
            )}
            {kind === "openviking" && (
              <>
                <div className="space-y-2">
                  <Label htmlFor="memory-url">Base URL</Label>
                  <Input
                    id="memory-url"
                    autoComplete="off"
                    type={safeConnectionText(baseUrl) === baseUrl ? "text" : "password"}
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="http://127.0.0.1:1933"
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="memory-key">API Key</Label>
                  <Input
                    id="memory-key"
                    autoComplete="new-password"
                    type="password"
                    placeholder={edit && edit.config.apiKey ? "留空保留原密钥" : undefined}
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="memory-header">认证头</Label>
                  <Input id="memory-header"
                    value={headerName}
                    onChange={(e) => setHeaderName(e.target.value)}
                  />
                </div>
              </>
            )}
            <div className="flex items-center justify-between">
              <Label htmlFor="memory-default">设为团队默认</Label>
              <Switch id="memory-default" aria-label="设为团队默认" checked={isDefault} onCheckedChange={setIsDefault} />
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setOpen(false)}>
                取消
              </Button>
              <Button disabled={busy} onClick={() => void save()}>
                保存
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>
    </Card>
  );
}
