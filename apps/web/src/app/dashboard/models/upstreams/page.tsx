"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { HeartPulse, Plus, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { isSaaSEdition, validateSaaSEndpointUrl } from "@/lib/saas-policy";
import { SettingsHeader, TableActions } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { SearchableSelect } from "@/components/ui/searchable-select";
import { UpstreamModelSetup } from "@/components/models/upstream-model-setup";
import { UpstreamAuthPanel, type UpstreamAuthSnap } from "@/components/models/upstream-auth-panel";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import {
  BAILIAN_ENDPOINTS,
  MODEL_UPSTREAM_DEFAULT_BASE_URLS,
  MODEL_UPSTREAM_PROTOCOL_META,
  MODEL_UPSTREAM_PROTOCOLS,
  isAgentSubscriptionProtocol,
  type ModelUpstreamProtocol,
} from "@zakura/shared";

type FormField =
  | "apiKey"
  | "baseUrl"
  | "apiVersion"
  | "anthropicVersion"
  | "deploymentId"
  | "rerankBaseUrl"
  | "region";

type ProtocolMeta = {
  protocol: string;
  name: string;
  description: string;
  fields: FormField[];
  keywords?: string[];
  group?: "agent";
  authKind?: "device" | "pkce" | "sdk" | "paste";
};

type Upstream = {
  id: string;
  name: string;
  slug: string;
  protocol: string;
  config: Record<string, unknown>;
  resolvedConfig?: { baseUrl?: string };
  status: string;
  meta?: ProtocolMeta;
  auth?: UpstreamAuthSnap;
};

const FALLBACK_PROTOCOLS: ProtocolMeta[] = MODEL_UPSTREAM_PROTOCOLS.map((protocol) => ({
  protocol,
  ...MODEL_UPSTREAM_PROTOCOL_META[protocol],
  fields: [...MODEL_UPSTREAM_PROTOCOL_META[protocol].fields],
  keywords: MODEL_UPSTREAM_PROTOCOL_META[protocol].keywords
    ? [...MODEL_UPSTREAM_PROTOCOL_META[protocol].keywords]
    : undefined,
}));

const REGION_ITEMS: { value: string; label: string }[] = [
  { value: "cn", label: "国内" },
  { value: "intl", label: "国际" },
];

function fieldsFor(protocol: string, protocols: ProtocolMeta[]): FormField[] {
  return (
    protocols.find((p) => p.protocol === protocol)?.fields ?? ["baseUrl", "apiKey"]
  );
}

function defaultBaseUrlFor(protocol: string, region = "cn"): string {
  if (protocol === "bailian") {
    return BAILIAN_ENDPOINTS[region === "intl" ? "intl" : "cn"].baseUrl;
  }
  return MODEL_UPSTREAM_DEFAULT_BASE_URLS[protocol as ModelUpstreamProtocol] ?? "";
}

function toggleId(set: Set<string>, id: string, on: boolean): Set<string> {
  const next = new Set(set);
  if (on) next.add(id);
  else next.delete(id);
  return next;
}

export default function ModelUpstreamsPage() {
  const me = useMe();
  const isSaaS = isSaaSEdition(me);
  const { confirm } = useConfirmDialog();
  const [upstreams, setUpstreams] = useState<Upstream[]>([]);
  const [protocols, setProtocols] = useState<ProtocolMeta[]>(FALLBACK_PROTOCOLS);
  const [open, setOpen] = useState(false);
  const [edit, setEdit] = useState<Upstream | null>(null);
  const [panel, setPanel] = useState("models");
  const [syncKey, setSyncKey] = useState(0);
  const [busy, setBusy] = useState(false);
  const [selectedUpstreams, setSelectedUpstreams] = useState<Set<string>>(new Set());

  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState("openai");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [apiVersion, setApiVersion] = useState("2024-08-01-preview");
  const [anthropicVersion, setAnthropicVersion] = useState("2023-06-01");
  const [deploymentId, setDeploymentId] = useState("");
  const [rerankBaseUrl, setRerankBaseUrl] = useState("");
  const [region, setRegion] = useState("cn");

  const protocolItems = useMemo(() => {
    const filtered = isSaaS
      ? protocols.filter((p) => p.protocol !== "ollama")
      : protocols;
    const items = filtered.map((p) => ({
      value: p.protocol,
      label: p.protocol === "typesafe" ? "Jev" : p.group === "agent" ? `订阅 · ${p.name}` : p.name,
      keywords: [...(p.keywords ?? []), ...(p.group === "agent" ? ["agent", "订阅"] : [])],
      group: p.group,
    }));
    return [
      ...items.filter((item) => item.group !== "agent"),
      ...items.filter((item) => item.group === "agent"),
    ];
  }, [isSaaS, protocols]);

  const visibleFields = useMemo(
    () => new Set(fieldsFor(protocol, protocols)),
    [protocol, protocols],
  );

  const allUpstreamSelected =
    upstreams.length > 0 && upstreams.every((u) => selectedUpstreams.has(u.id));

  const load = useCallback(async () => {
    try {
      const res = await api<{ upstreams: Upstream[]; protocols: ProtocolMeta[] }>(
        "/api/model-upstreams",
      );
      setUpstreams(res.upstreams);
      setSelectedUpstreams(new Set());
      if (res.protocols?.length) {
        setProtocols(
          res.protocols.map((p) => {
            const isAgent = p.group === "agent";
            const rawFields = Array.isArray(p.fields) ? p.fields : undefined;
            const fields = new Set<FormField>(
              rawFields && (rawFields.length > 0 || isAgent)
                ? (rawFields as FormField[])
                : ["baseUrl", "apiKey"],
            );
            fields.add("baseUrl");
            return {
              ...p,
              fields: [...fields],
              keywords: p.keywords,
            };
          }),
        );
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void load();
    if (new URLSearchParams(window.location.search).get("provider") === "typesafe") {
      setProtocol("typesafe");
      setName("Jev");
      setBaseUrl(defaultBaseUrlFor("typesafe"));
      setOpen(true);
    }
  }, [load]);

  function resetForm(u?: Upstream | null) {
    setEdit(u ?? null);
    setName(u?.name ?? "");
    const nextProtocol = u?.protocol ?? "openai";
    const nextRegion = String(u?.config.region ?? "cn");
    setProtocol(nextProtocol);
    setBaseUrl(
      String(u?.config.baseUrl ?? u?.resolvedConfig?.baseUrl ?? "") ||
        defaultBaseUrlFor(nextProtocol, nextRegion),
    );
    setApiKey("");
    setApiVersion(String(u?.config.apiVersion ?? "2024-08-01-preview"));
    setAnthropicVersion(String(u?.config.anthropicVersion ?? "2023-06-01"));
    setDeploymentId(String(u?.config.deploymentId ?? ""));
    setRerankBaseUrl(String(u?.config.rerankBaseUrl ?? ""));
    setRegion(nextRegion);
  }

  function openEdit(u: Upstream, section = "models") {
    setPanel(section);
    resetForm(u);
    setOpen(true);
  }

  function openCreate() {
    setPanel("connection");
    resetForm(null);
    if (new URLSearchParams(window.location.search).get("provider") === "typesafe") {
      setProtocol("typesafe"); setName("Jev"); setBaseUrl(defaultBaseUrlFor("typesafe"));
    }
    setOpen(true);
  }

  function buildConfig(): Record<string, unknown> {
    const fields = fieldsFor(protocol, protocols);
    const config: Record<string, unknown> = {};
    if (fields.includes("apiKey") && apiKey.trim()) config.apiKey = apiKey.trim();
    config.baseUrl = baseUrl.trim() || defaultBaseUrlFor(protocol, region);
    if (fields.includes("apiVersion")) config.apiVersion = apiVersion.trim();
    if (fields.includes("anthropicVersion")) {
      config.anthropicVersion = anthropicVersion.trim() || "2023-06-01";
    }
    if (fields.includes("deploymentId") && deploymentId.trim()) {
      config.deploymentId = deploymentId.trim();
    }
    if (fields.includes("rerankBaseUrl") && rerankBaseUrl.trim()) {
      config.rerankBaseUrl = rerankBaseUrl.trim();
    }
    if (fields.includes("region")) config.region = region;
    return config;
  }

  async function save() {
    if (!name.trim()) {
      toast.error("请填写名称");
      return;
    }
    const fields = fieldsFor(protocol, protocols);
    const agent = isAgentSubscriptionProtocol(protocol);
    if (!edit && fields.includes("apiKey") && !apiKey.trim() && protocol !== "custom" && !agent) {
      toast.error("请填写 API Key");
      return;
    }
    if (isSaaS && protocol === "ollama") {
      toast.error("SaaS 模式不支持接入本地 Ollama 模型");
      return;
    }
    const resolvedBaseUrl = baseUrl.trim() || defaultBaseUrlFor(protocol, region);
    if (!resolvedBaseUrl) {
      toast.error("请填写 API 地址");
      return;
    }
    const saasBaseErr = validateSaaSEndpointUrl(resolvedBaseUrl, isSaaS);
    if (saasBaseErr) {
      toast.error(saasBaseErr);
      return;
    }
    if (rerankBaseUrl.trim()) {
      const saasRerankErr = validateSaaSEndpointUrl(rerankBaseUrl.trim(), isSaaS);
      if (saasRerankErr) {
        toast.error(saasRerankErr);
        return;
      }
    }
    setBusy(true);
    try {
      const config = buildConfig();
      if (edit) {
        const result = await api<
          Upstream & {
            modelCheck?: {
              status: "healthy" | "empty" | "unhealthy" | "skipped";
              liveModels: number;
              removed: number;
              message?: string;
            };
          }
        >(`/api/model-upstreams/${edit.id}`, {
          method: "PATCH",
          json: { name: name.trim(), config },
        });
        toast.success("上游已更新");
        setSyncKey((value) => value + 1);
        const modelCheck = result.modelCheck;
        if (modelCheck?.status === "unhealthy") {
          toast.error(`上游检查失败：${modelCheck.message ?? "无法获取模型列表"}`);
        } else if (modelCheck?.status === "empty") {
          toast.warning("上游连接正常，但没有返回可用模型");
        } else if (modelCheck && modelCheck.removed > 0) {
          toast.message(modelCheck.message ?? "上游不再提供的模型已保留，可手动删除");
        }
        await load();
        const refreshed = await api<Upstream>(`/api/model-upstreams/${edit.id}`);
        resetForm(refreshed);
      } else {
        const created = await api<Upstream>("/api/model-upstreams", {
          method: "POST",
          json: { name: name.trim(), protocol, config },
        });
        toast.success("上游已创建，可继续添加模型");
        resetForm(created);
        setPanel(isAgentSubscriptionProtocol(created.protocol) ? "connection" : "models");
        await load();
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function removeSelectedUpstreams() {
    const ids = [...selectedUpstreams];
    if (ids.length === 0) return;
    if (!(await confirm({ title: `删除选中的 ${ids.length} 个上游？`, description: "其下模型也会删除。", confirmLabel: "删除上游" }))) return;
    try {
      await api("/api/model-upstreams/batch-delete", {
        method: "POST",
        json: { ids },
      });
      toast.success(`已删除 ${ids.length} 个上游`);
      if (edit && ids.includes(edit.id)) setOpen(false);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function removeOneUpstream(id: string) {
    if (!(await confirm({ title: "删除上游？", description: "将级联删除其下所有模型。", confirmLabel: "删除上游" }))) return;
    try {
      await api(`/api/model-upstreams/${id}`, { method: "DELETE" });
      toast.success("已删除");
      if (edit?.id === id) setOpen(false);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function refreshEdit() {
    if (!edit) {
      await load();
      return;
    }
    const id = edit.id;
    await load();
    try {
      const refreshed = await api<Upstream>(`/api/model-upstreams/${id}`, { cacheTtlMs: false });
      resetForm(refreshed);
    } catch {
      // 列表已刷新
    }
  }

  async function health(id: string) {
    try {
      const res = await api<{ status: string; message?: string }>(
        `/api/model-upstreams/${id}/health`,
        { method: "POST" },
      );
      toast[res.status === "healthy" ? "success" : "error"](
        res.message ?? res.status,
      );
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="模型供应商"
        actions={
          <div className="flex flex-wrap gap-2">
            {selectedUpstreams.size > 0 ? (
              <Button
                size="sm"
                variant="destructive"
                onClick={() => void removeSelectedUpstreams()}
              >
                <Trash2 className="size-3.5" />
                删除供应商（{selectedUpstreams.size}）
              </Button>
            ) : null}
            <Button size="sm" onClick={openCreate}>
              <Plus />
              新建上游
            </Button>
          </div>
        }
      />


      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">
              <Checkbox
                checked={allUpstreamSelected}
                onCheckedChange={(v) => {
                  if (v) setSelectedUpstreams(new Set(upstreams.map((u) => u.id)));
                  else setSelectedUpstreams(new Set());
                }}
                aria-label="全选上游"
              />
            </TableHead>
            <TableHead>名称</TableHead>
            <TableHead>类型</TableHead>
            <TableHead>端点</TableHead>
            <TableHead>状态</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {upstreams.map((u) => (
            <TableRow key={u.id} data-state={selectedUpstreams.has(u.id) ? "selected" : undefined}>
              <TableCell>
                <Checkbox
                  checked={selectedUpstreams.has(u.id)}
                  onCheckedChange={(v) =>
                    setSelectedUpstreams((prev) => toggleId(prev, u.id, Boolean(v)))
                  }
                  aria-label={`选择 ${u.name}`}
                />
              </TableCell>
              <TableCell>
                <button
                  type="button"
                  className="text-left font-medium underline-offset-2 hover:underline"
                  onClick={() => openEdit(u)}
                >
                  {u.name}
                </button>
                <div className="text-[11px] text-muted-foreground">{u.slug}</div>
              </TableCell>
              <TableCell>
                <Badge variant="outline">{u.protocol === "typesafe" ? "Jev" : u.meta?.name ?? u.protocol}</Badge>
              </TableCell>
              <TableCell className="max-w-xs truncate text-sm">
                {String(u.resolvedConfig?.baseUrl ?? u.config.baseUrl ?? "—")}
              </TableCell>
              <TableCell>
                <Badge variant={u.status === "ready" ? "secondary" : "destructive"}>
                  {u.status}
                </Badge>
                {u.auth?.loggedIn ? (
                  <span className="ml-1 text-[11px] text-muted-foreground">已登录</span>
                ) : null}
              </TableCell>
              <TableCell>
                <TableActions>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => openEdit(u)}
                  >
                    管理模型
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    title="健康检查"
                    onClick={() => void health(u.id)}
                  >
                    <HeartPulse className="size-3.5" />
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => openEdit(u, "connection")}>
                    连接设置
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    title="删除"
                    onClick={() => void removeOneUpstream(u.id)}
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                </TableActions>
              </TableCell>
            </TableRow>
          ))}
          {upstreams.length === 0 ? (
            <TableRow>
              <TableCell colSpan={6} className="text-center text-muted-foreground">
                暂无上游。选择提供商并填写 API Key / 地址后，可从上游同步模型。
              </TableCell>
            </TableRow>
          ) : null}
        </TableBody>
      </Table>

      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="right"
          className="w-full gap-0 overflow-hidden p-0 sm:max-w-3xl lg:max-w-4xl"
        >
          <SheetHeader className="border-b border-border">
            <SheetTitle>{edit ? edit.name : "新建供应商"}</SheetTitle>
            <SheetDescription>
              {edit
                ? edit.protocol
                : "选择提供商类型并填写连接信息。"}
            </SheetDescription>
          </SheetHeader>

          <Tabs value={edit ? panel : "connection"} onValueChange={(value) => setPanel(String(value))} className="min-h-0 flex-1 overflow-y-auto p-4">
            {edit && <TabsList><TabsTrigger value="models">模型管理</TabsTrigger><TabsTrigger value="connection">连接设置</TabsTrigger></TabsList>}
            <TabsContent value="connection" className="space-y-3">
              <div>
                <Label>名称</Label>
                <Input
                  className="mt-1"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              {!edit ? (
                <div>
                  <Label>类型</Label>
                  <div className="mt-1">
                    <SearchableSelect
                      items={protocolItems}
                      value={protocol}
                      onValueChange={(v) => {
                        if (!v) return;
                        setProtocol(v);
                        if (v === "typesafe" && !name.trim()) setName("Jev");
                        setBaseUrl(defaultBaseUrlFor(v, region));
                      }}
                      placeholder="选择提供商"
                      searchPlaceholder="搜索提供商…"
                    />
                  </div>
                </div>
              ) : (
                <div>
                  <Label>类型</Label>
                  <p className="mt-1 text-sm text-muted-foreground">
                    {edit.protocol === "typesafe" ? "Jev" : edit.meta?.name ?? edit.protocol}
                  </p>
                </div>
              )}

              {visibleFields.has("region") ? (
                <div>
                  <Label>区域</Label>
                  <Select
                    value={region}
                    onValueChange={(v) => {
                      if (v == null) return;
                      setRegion(v);
                      setBaseUrl(defaultBaseUrlFor(protocol, v));
                    }}
                    items={REGION_ITEMS}
                  >
                    <SelectTrigger className="mt-1 w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {REGION_ITEMS.map((r) => (
                        <SelectItem key={r.value} value={r.value}>
                          {r.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              ) : null}

              <div>
                <Label>API 地址</Label>
                <Input
                  className="mt-1"
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                  placeholder={
                    defaultBaseUrlFor(protocol, region) || "https://api.example.com/v1"
                  }
                  required
                />
              </div>

              {visibleFields.has("apiKey") ? (
                <div>
                  <Label>API Key</Label>
                  <Input
                    className="mt-1"
                    type="password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                    placeholder={edit?.config.hasApiKey ? "已配置；留空保持不变" : edit ? "留空则保持原值" : undefined}
                  />
                </div>
              ) : null}

              {visibleFields.has("apiVersion") ? (
                <div>
                  <Label>Azure API Version</Label>
                  <Input
                    className="mt-1"
                    value={apiVersion}
                    onChange={(e) => setApiVersion(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("deploymentId") ? (
                <div>
                  <Label>默认 Deployment（可选）</Label>
                  <Input
                    className="mt-1"
                    value={deploymentId}
                    onChange={(e) => setDeploymentId(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("anthropicVersion") ? (
                <div>
                  <Label>Anthropic Version</Label>
                  <Input
                    className="mt-1"
                    value={anthropicVersion}
                    onChange={(e) => setAnthropicVersion(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("rerankBaseUrl") ? (
                <div>
                  <Label>Rerank Base URL（可选）</Label>
                  <Input
                    className="mt-1"
                    value={rerankBaseUrl}
                    onChange={(e) => setRerankBaseUrl(e.target.value)}
                  />
                </div>
              ) : null}

              {isAgentSubscriptionProtocol(protocol) && edit ? (
                <UpstreamAuthPanel
                  upstreamId={edit.id}
                  authKind={
                    edit.meta?.authKind ??
                    protocols.find((p) => p.protocol === protocol)?.authKind
                  }
                  auth={edit.auth}
                  onChanged={() => void refreshEdit()}
                />
              ) : isAgentSubscriptionProtocol(protocol) ? (
                <p className="text-xs text-muted-foreground">创建上游后即可在此登录订阅。</p>
              ) : null}

              <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={() => setOpen(false)}>
                  关闭
                </Button>
                <Button disabled={busy || !name.trim()} onClick={() => void save()}>
                  {edit ? "保存连接" : "创建"}
                </Button>
              </div>
            </TabsContent>

            {edit ? (
              <TabsContent value="models">
                <UpstreamModelSetup key={edit.id} upstreamId={edit.id} protocol={edit.protocol} syncKey={syncKey} />
              </TabsContent>
            ) : null}
          </Tabs>
        </SheetContent>
      </Sheet>
    </div>
  );
}
