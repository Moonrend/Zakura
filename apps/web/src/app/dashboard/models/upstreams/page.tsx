"use client";

import { SettingsSection } from "@/components/settings-shell";
import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { isSaaSEdition, validateSaaSEndpointUrl } from "@/lib/saas-policy";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Sheet,
  SheetContent,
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

function endpointHost(address: string) {
  try {
    return new URL(address).host;
  } catch {
    return "";
  }
}

function privateEndpoint(address: string) {
  return /[?#@]|\bsk-[\w-]{8,}/i.test(address);
}

function connectionMessage(error: unknown, apiKey = "") {
  return safeConnectionText(error, [apiKey]).replace(
    /https?:\/\/[^\s"'<>]+/gi, (address) => endpointHost(address) || "API 地址",
  );
}

export default function ModelUpstreamsPage() {
  const me = useMe();
  const isSaaS = isSaaSEdition(me);
  const { confirm } = useConfirmDialog();
  const [upstreams, setUpstreams] = useState<Upstream[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [testing, setTesting] = useState<Set<string>>(new Set());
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
    setLoading(true);
    setLoadError("");
    try {
      const res = await api<{ upstreams: Upstream[]; protocols: ProtocolMeta[] }>(
        "/api/model-upstreams",
      );
      setUpstreams(res.upstreams ?? []);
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
      setLoadError(connectionMessage(err));
    } finally {
      setLoading(false);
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

  function providerType(u: Upstream) {
    return protocolItems.find((item) => item.value === u.protocol)?.label ?? u.meta?.name;
  }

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
      toast.error("请填写 API 密钥");
      return;
    }
    if (isSaaS && protocol === "ollama") {
      toast.error("云端无法连接本地 Ollama");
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
        setSyncKey((value) => value + 1);
        const modelCheck = result.modelCheck;
        if (modelCheck?.status === "unhealthy") {
          toast.error(`已保存，但连接失败。${connectionMessage(modelCheck.message || "请检查 API 地址和密钥", apiKey)}`);
        } else if (modelCheck?.status === "empty") {
          toast.warning("已保存，供应商没有返回可用模型");
        } else if (modelCheck && modelCheck.removed > 0) {
          toast.message(connectionMessage(modelCheck.message ?? "已保留供应商不再提供的模型，可手动删除", apiKey));
        } else {
          toast.success("连接设置已保存");
        }
        await load();
        const refreshed = await api<Upstream>(`/api/model-upstreams/${edit.id}`);
        resetForm(refreshed);
      } else {
        const created = await api<Upstream>("/api/model-upstreams", {
          method: "POST",
          json: { name: name.trim(), protocol, config },
        });
        toast.success("已添加供应商");
        resetForm(created);
        setPanel(isAgentSubscriptionProtocol(created.protocol) ? "connection" : "models");
        await load();
      }
    } catch (err) {
      toast.error(connectionMessage(err, apiKey));
    } finally {
      setBusy(false);
    }
  }

  async function removeSelectedUpstreams() {
    const ids = [...selectedUpstreams];
    if (ids.length === 0) return;
    if (!(await confirm({
      title: `删除选中的 ${ids.length} 个供应商？`,
      description: "这些供应商下的所有模型也会删除，此操作不可恢复。",
      confirmLabel: "删除供应商",
    }))) return;
    try {
      await api("/api/model-upstreams/batch-delete", {
        method: "POST",
        json: { ids },
      });
      toast.success(`已删除 ${ids.length} 个供应商`);
      if (edit && ids.includes(edit.id)) setOpen(false);
      await load();
    } catch (err) {
      toast.error(connectionMessage(err, apiKey));
    }
  }

  async function removeOneUpstream({ id, name }: Upstream) {
    if (!(await confirm({
      title: "删除供应商？",
      description: `「${name}」下的所有模型也会删除，此操作不可恢复。`.replace(/[!-~]{18}/g, "$&\u200b"),
      confirmLabel: "删除供应商",
    }))) return;
    try {
      await api(`/api/model-upstreams/${id}`, { method: "DELETE" });
      toast.success("已删除");
      if (edit?.id === id) setOpen(false);
      await load();
    } catch (err) {
      toast.error(connectionMessage(err, apiKey));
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

  async function health(u: Upstream) {
    setTesting((prev) => toggleId(prev, u.id, true));
    try {
      const result = await api<{ status: string; message?: string }>(
        `/api/model-upstreams/${u.id}/health`,
        { method: "POST" },
      );
      if (result.status === "healthy") {
        toast.success(`${u.name} 连接正常`);
      } else if (result.status === "empty") {
        toast.warning(`${u.name} 连接正常，但没有返回模型`);
      } else {
        toast.error(`${u.name} 连接失败`, {
          description: connectionMessage(result.message || "请检查 API 地址和密钥"),
        });
      }
    } catch (err) {
      toast.error(`${u.name} 连接失败`, { description: connectionMessage(err) });
    } finally {
      setTesting((prev) => toggleId(prev, u.id, false));
    }
  }

  const savedBaseUrl = String(edit?.config.baseUrl ?? edit?.resolvedConfig?.baseUrl ?? "");
  const savedRerankUrl = String(edit?.config.rerankBaseUrl ?? "");
  const hideBaseUrl = privateEndpoint(savedBaseUrl) && baseUrl === savedBaseUrl;
  const hideRerankUrl = privateEndpoint(savedRerankUrl) && rerankBaseUrl === savedRerankUrl;

  return (
    <div className="settings-page min-w-0">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">模型供应商</h1>
        <Button className="h-9 px-3" onClick={openCreate}>添加供应商</Button>
      </header>

      {loadError && (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-sm">
          <span className="[overflow-wrap:anywhere]">供应商加载失败，{loadError}</span>
          <Button variant="outline" onClick={() => void load()}>重试</Button>
        </div>
      )}
      {upstreams.length > 0 ? (
        <SettingsSection aria-label="已添加的供应商">
          <div className="flex min-h-11 flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3">
              <Checkbox
                id="select-all-providers"
                checked={allUpstreamSelected}
                onCheckedChange={(checked) => setSelectedUpstreams(new Set(checked ? upstreams.map((u) => u.id) : []))}
              />
              <Label htmlFor="select-all-providers" className="font-normal">全选</Label>
            </div>
            {selectedUpstreams.size > 0 && (
              <Button variant="outline" onClick={() => void removeSelectedUpstreams()}>
                删除已选（{selectedUpstreams.size}）
              </Button>
            )}
          </div>
          <ul className="-mx-2 space-y-1">
            {upstreams.map((u) => {
              const type = providerType(u);
              const host = endpointHost(String(u.resolvedConfig?.baseUrl || u.config.baseUrl || ""));
              const needsLogin = isAgentSubscriptionProtocol(u.protocol) && u.auth?.loggedIn === false;
              const details = [
                type !== u.name ? type : null,
                host !== u.name ? host : null,
                u.status === "disabled" ? "已停用" : u.status && u.status !== "ready" && !needsLogin ? "连接异常" : null,
              ].filter(Boolean).join(" · ");
              return (
                <li key={u.id} className="flex items-start gap-3 rounded-xl px-2 py-3 transition-colors hover:bg-hover has-[[data-slot=checkbox][data-checked]]:bg-selected">
                  <Checkbox
                    className="mt-1"
                    id={`upstream-${u.id}`}
                    checked={selectedUpstreams.has(u.id)}
                    onCheckedChange={(checked) => setSelectedUpstreams((prev) => toggleId(prev, u.id, checked))}
                    aria-label={`选择 ${u.name}`}
                  />
                  <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-2">
                    <div className="min-w-0 flex-[1_1_12rem] space-y-1 [overflow-wrap:anywhere]">
                      <Label htmlFor={`upstream-${u.id}`} className="block cursor-pointer leading-5">{u.name}</Label>
                      {details && <p className="text-sm text-muted-foreground">{details}</p>}
                    </div>
                    <div className="flex max-w-full flex-wrap items-center gap-1">
                      <Button
                        variant="ghost"
                        className="h-9 px-1 sm:px-2"
                        aria-label={`管理模型 · ${u.name}`}
                        onClick={() => openEdit(u)}
                      >
                        管理模型
                      </Button>
                      <Button
                        variant="ghost"
                        className="h-9 px-1 sm:px-2"
                        aria-label={`${u.name} ${needsLogin ? "登录订阅" : "连接设置"}`}
                        onClick={() => openEdit(u, "connection")}
                      >
                        {needsLogin ? "登录订阅" : "连接设置"}
                      </Button>
                      <Button
                        variant="ghost"
                        className="h-9 px-1 sm:px-2"
                        disabled={testing.has(u.id)}
                        aria-label={`测试 ${u.name} 的连接`}
                        onClick={() => void health(u)}
                      >
                        {testing.has(u.id) ? "测试中…" : "测试"}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-9 text-muted-foreground"
                        aria-label={`删除 ${u.name}`}
                        title="删除供应商"
                        onClick={() => void removeOneUpstream(u)}
                      >
                        <Trash2 />
                      </Button>
                    </div>
                  </div>
                </li>
              );
            })}
          </ul>
        </SettingsSection>
      ) : loading ? (
        <p role="status" className="text-sm text-muted-foreground">正在加载供应商…</p>
      ) : !loadError ? (
        <p className="py-6 text-sm text-muted-foreground">尚未添加供应商</p>
      ) : null}

      <Sheet
        open={open}
        onOpenChange={(next) => {
          setOpen(next);
          if (!next) setApiKey("");
        }}
      >
        <SheetContent
          side="right"
          className="gap-0 overflow-hidden border-l p-0 data-[side=right]:w-full sm:max-w-2xl"
        >
          <SheetHeader className="pr-12">
            <SheetTitle className="text-xl font-normal [overflow-wrap:anywhere]">
              {edit ? edit.name : "添加供应商"}
            </SheetTitle>
          </SheetHeader>

          <Tabs
            value={edit ? panel : "connection"}
            onValueChange={(value) => setPanel(String(value))}
            className="min-h-0 flex-1 gap-4 overflow-y-auto p-4"
          >
            {edit && (
              <TabsList variant="line" aria-label="供应商设置" className="shrink-0 gap-3 p-0">
                <TabsTrigger value="models">管理模型</TabsTrigger>
                <TabsTrigger value="connection">连接设置</TabsTrigger>
              </TabsList>
            )}
            <TabsContent value="connection" className="min-w-0 space-y-4 rounded-xl bg-surface-2 p-4">
              {!edit ? (
                <div role="group" aria-labelledby="provider-type" className="space-y-2">
                  <p id="provider-type">服务类型</p>
                  <SearchableSelect
                    items={protocolItems}
                    value={protocol}
                    onValueChange={(value) => {
                      if (!value) return;
                      setProtocol(value);
                      if (value === "typesafe" && !name.trim()) setName("Jev");
                      setBaseUrl(defaultBaseUrlFor(value, region));
                    }}
                    triggerClassName="h-9"
                    placeholder="选择供应商"
                    searchPlaceholder="搜索供应商…"
                  />
                </div>
              ) : providerType(edit) && providerType(edit) !== edit.name ? (
                <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">{providerType(edit)}</p>
              ) : null}
              <div>
                <Label htmlFor="provider-name">名称</Label>
                <Input
                  id="provider-name"
                  className="mt-2 h-9"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                />
              </div>
              {visibleFields.has("region") ? (
                <div>
                  <Label htmlFor="provider-region">区域</Label>
                  <Select
                    value={region}
                    onValueChange={(v) => {
                      if (v == null) return;
                      setRegion(v);
                      setBaseUrl(defaultBaseUrlFor(protocol, v));
                    }}
                    items={REGION_ITEMS}
                  >
                    <SelectTrigger id="provider-region" className="mt-2 w-full">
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
                <Label htmlFor="provider-url">API 地址</Label>
                <Input
                  id="provider-url"
                  className="mt-2 h-9"
                  type={privateEndpoint(baseUrl) ? "password" : "text"}
                  autoComplete="off"
                  spellCheck={false}
                  value={hideBaseUrl ? "" : baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value || (privateEndpoint(savedBaseUrl) ? savedBaseUrl : ""))}
                  placeholder={hideBaseUrl ? "已配置，留空不变" : defaultBaseUrlFor(protocol, region)}
                  required={!hideBaseUrl}
                />
              </div>

              {visibleFields.has("apiKey") ? (
                <div>
                  <Label htmlFor="provider-key">API 密钥</Label>
                  <Input
                    id="provider-key"
                    className="mt-2 h-9"
                    type="password"
                    autoComplete="new-password"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                    placeholder={edit?.config.hasApiKey ? "已配置，留空不变" : undefined}
                  />
                </div>
              ) : null}

              {visibleFields.has("apiVersion") ? (
                <div>
                  <Label htmlFor="provider-azure-version">Azure API 版本</Label>
                  <Input
                    id="provider-azure-version"
                    className="mt-2 h-9"
                    value={apiVersion}
                    onChange={(e) => setApiVersion(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("deploymentId") ? (
                <div>
                  <Label htmlFor="provider-deployment">默认部署名称（可选）</Label>
                  <Input
                    id="provider-deployment"
                    className="mt-2 h-9"
                    value={deploymentId}
                    onChange={(e) => setDeploymentId(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("anthropicVersion") ? (
                <div>
                  <Label htmlFor="provider-anthropic-version">Anthropic API 版本</Label>
                  <Input
                    id="provider-anthropic-version"
                    className="mt-2 h-9"
                    value={anthropicVersion}
                    onChange={(e) => setAnthropicVersion(e.target.value)}
                  />
                </div>
              ) : null}

              {visibleFields.has("rerankBaseUrl") ? (
                <div>
                  <Label htmlFor="provider-rerank-url">重排序 API 地址（可选）</Label>
                  <Input
                    id="provider-rerank-url"
                    className="mt-2 h-9"
                    type={privateEndpoint(rerankBaseUrl) ? "password" : "text"}
                    autoComplete="off"
                    spellCheck={false}
                    placeholder={hideRerankUrl ? "已配置，留空不变" : undefined}
                    value={hideRerankUrl ? "" : rerankBaseUrl}
                    onChange={(e) => setRerankBaseUrl(e.target.value || (privateEndpoint(savedRerankUrl) ? savedRerankUrl : ""))}
                  />
                </div>
              ) : null}

              {isAgentSubscriptionProtocol(protocol) && edit ? (
                <UpstreamAuthPanel
                  protocol={edit.protocol}
                  upstreamId={edit.id}
                  authKind={
                    edit.meta?.authKind ??
                    protocols.find((p) => p.protocol === protocol)?.authKind
                  }
                  auth={edit.auth}
                  onChanged={() => void refreshEdit()}
                />
              ) : null}

              <div className="flex justify-end pt-2">
                <Button
                  className="h-9 px-3"
                  disabled={busy || !name.trim()}
                  onClick={() => void save()}
                >
                  {busy ? "保存中…" : edit ? "保存连接" : isAgentSubscriptionProtocol(protocol) ? "添加并继续登录" : "添加供应商"}
                </Button>
              </div>
            </TabsContent>

            {edit ? (
              <TabsContent value="models" className="min-w-0 [overflow-wrap:anywhere]">
                <UpstreamModelSetup key={edit.id} upstreamId={edit.id} protocol={edit.protocol} syncKey={syncKey} />
              </TabsContent>
            ) : null}
          </Tabs>
        </SheetContent>
      </Sheet>
    </div>
  );
}
