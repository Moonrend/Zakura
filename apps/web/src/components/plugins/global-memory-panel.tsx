"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { HeartPulse, Plus, Star, Trash2 } from "lucide-react";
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
import { SettingsHeader, TableActions } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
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
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { cn } from "@/lib/utils";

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
  embedded = false,
  onChanged,
}: {
  embedded?: boolean;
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

  const load = useCallback(async () => {
    try {
      const res = await api<Payload & { kinds?: KindMeta[] }>("/api/memory-providers");
      setData(res);
      if (res.kinds) setKinds(res.kinds);
      else {
        const meta = await api<{ kinds: KindMeta[] }>("/api/memory-providers/meta");
        setKinds(meta.kinds);
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
    setApiKey(String(p?.config.apiKey ?? ""));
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
    if (kind === "mem0") {
      return {
        baseUrl,
        apiKey,
        defaultUserId,
      };
    }
    return { baseUrl, apiKey, headerName };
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove(id: string) {
    if (
      !(await confirm({
        title: "删除此记忆配置？",
        description: "已启用长期记忆的 Space 将自动使用团队默认配置。",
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
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function health(id: string) {
    try {
      const res = await api<{ status: string; message?: string }>(
        `/api/memory-providers/${id}/health`,
        { method: "POST" },
      );
      toast.message(`健康检查：${res.status}`, { description: res.message });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  if (!data) return <PageLoading />;

  return (
    <div className={cn("settings-page memory-providers", embedded && "space-y-4")}>
      {embedded ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-xs text-muted-foreground">
            团队管理记忆后端，各空间可单独开启或关闭长期记忆。
          </p>
          <Button size="sm" variant="outline" onClick={openCreate}>
            <Plus className="size-3.5" />
            新建后端
          </Button>
        </div>
      ) : (
        <SettingsHeader
          title="记忆"
          description="配置团队记忆后端。各空间可在「工具」中单独开关长期记忆。"
          actions={
            <Button size="sm" onClick={openCreate}>
              <Plus />
              新建
            </Button>
          }
        />
      )}

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>名称</TableHead>
            <TableHead>类型</TableHead>
            <TableHead>向量</TableHead>
            <TableHead>默认</TableHead>
            <TableHead>状态</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {data.providers.length === 0 ? (
            <TableRow>
              <TableCell colSpan={6} className="py-10 text-center text-muted-foreground">
                还没有记忆后端，请点击上方新建按钮添加。
              </TableCell>
            </TableRow>
          ) : (
            data.providers.map((p) => {
              const meta = kindMeta.get(p.kind);
              const embLabel =
                p.kind === "builtin" ? embeddingSummary(p.config, embeddingModels) : null;
              return (
                <TableRow key={p.id}>
                  <TableCell>
                    <button
                      type="button"
                      className="text-left font-semibold underline-offset-2 hover:underline"
                      aria-label={`编辑记忆后端 ${p.name}`}
                      onClick={() => openEdit(p)}
                    >
                      {p.name}
                    </button>
                    <div className="text-xs text-muted-foreground">{p.slug}</div>
                  </TableCell>
                  <TableCell data-label="类型">
                    {KIND_LABELS[p.kind] ?? meta?.name ?? p.kind}
                  </TableCell>
                  <TableCell data-label="向量" className="text-sm text-muted-foreground">
                    {embLabel ?? (p.kind === "builtin" ? "未启用" : "—")}
                  </TableCell>
                  <TableCell data-label="团队默认">{p.isDefault ? "是" : "否"}</TableCell>
                  <TableCell data-label="状态" className="text-sm text-muted-foreground">
                    {p.status === "active" ? "已启用" : p.status === "error" ? "异常" : p.status || "未知"}
                  </TableCell>
                  <TableCell>
                    <TableActions>
                      {!p.isDefault && (
                        <Button
                          variant="ghost"
                          size="icon"
                          title="设为默认"
                          aria-label={`设为默认 ${p.name}`}
                          onClick={() => void makeDefault(p.id)}
                        >
                          <Star className="size-3.5" />
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="icon"
                        title="健康检查"
                        aria-label={`健康检查 ${p.name}`}
                        onClick={() => void health(p.id)}
                      >
                        <HeartPulse className="size-3.5" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        title="删除"
                        aria-label={`删除 ${p.name}`}
                        onClick={() => void remove(p.id)}
                      >
                        <Trash2 className="size-3.5" />
                      </Button>
                    </TableActions>
                  </TableCell>
                </TableRow>
              );
            })
          )}
        </TableBody>
      </Table>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-lg overflow-y-auto overscroll-contain">
          <DialogHeader>
            <DialogTitle>{edit ? "编辑记忆配置" : "新建记忆"}</DialogTitle>
            <DialogDescription className="sr-only">
              配置全局长期记忆后端与连接参数
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label>名称</Label>
              <Input value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            {!edit && (
              <div className="space-y-1.5">
                <Label>类型</Label>
                <Select
                  value={kind}
                  onValueChange={(v) => {
                    if (v != null) setKind(v);
                  }}
                  items={KIND_ITEMS}
                >
                  <SelectTrigger>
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
              <div className="space-y-1.5">
                <Label>最大字符数</Label>
                <Input
                  value={maxChars}
                  onChange={(e) => setMaxChars(e.target.value)}
                />
              </div>
            )}
            {kind === "mem0" && (
              <>
                <div className="space-y-1.5">
                  <Label>Base URL</Label>
                  <Input
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="https://api.mem0.ai 或 http://127.0.0.1:8000"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>API Key</Label>
                  <Input
                    type="password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                  />
                </div>
              </>
            )}
            {kind === "openviking" && (
              <>
                <div className="space-y-1.5">
                  <Label>Base URL</Label>
                  <Input
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="http://127.0.0.1:1933"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>API Key</Label>
                  <Input
                    type="password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>认证头</Label>
                  <Input
                    value={headerName}
                    onChange={(e) => setHeaderName(e.target.value)}
                  />
                </div>
              </>
            )}
            <div className="flex items-center justify-between">
              <Label>设为团队默认</Label>
              <Switch checked={isDefault} onCheckedChange={setIsDefault} />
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
    </div>
  );
}
