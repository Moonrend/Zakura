"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { Plus } from "lucide-react";
import { api } from "@/lib/api";
import { safeConnectionText } from "@/lib/connection-text";
import { isSaaSEdition, validateSaaSEndpointUrl } from "@/lib/saas-policy";
import { useMe } from "@/components/me-context";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { UpstreamModelSetup } from "@/components/models/upstream-model-setup";
import { UpstreamAuthPanel, type UpstreamAuthSnap } from "@/components/models/upstream-auth-panel";
import { ListSkeleton, RowMenu } from "@/components/plugins/plugin-row-card";
import {
  EmptyState,
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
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
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchableSelect } from "@/components/ui/searchable-select";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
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

const BASE_PATH = "/dashboard/models/upstreams";

const FIELD_IDS: Record<FormField, string> = {
  region: "provider-region",
  baseUrl: "provider-url",
  apiKey: "provider-key",
  apiVersion: "provider-azure-version",
  deploymentId: "provider-deployment",
  anthropicVersion: "provider-anthropic-version",
  rerankBaseUrl: "provider-rerank-url",
};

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
  return (
    <Suspense fallback={<PageLoading />}>
      <ModelUpstreamsPageInner />
    </Suspense>
  );
}

function ModelUpstreamsPageInner() {
  const canManage = usePermissions().can("models.manage");
  const me = useMe();
  const isSaaS = isSaaSEdition(me);
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const detailId = searchParams.get("id");
  const { confirm } = useConfirmDialog();
  const [upstreams, setUpstreams] = useState<Upstream[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [testing, setTesting] = useState<Set<string>>(new Set());
  const [protocols, setProtocols] = useState<ProtocolMeta[]>(FALLBACK_PROTOCOLS);
  const [createOpen, setCreateOpen] = useState(false);
  const [edit, setEdit] = useState<Upstream | null>(null);
  const [justCreatedId, setJustCreatedId] = useState<string | null>(null);
  const [syncKey, setSyncKey] = useState(0);
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");
  const [baseline, setBaseline] = useState("");

  const [name, setName] = useState("");
  const [protocol, setProtocol] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [apiVersion, setApiVersion] = useState("2024-08-01-preview");
  const [anthropicVersion, setAnthropicVersion] = useState("2023-06-01");
  const [deploymentId, setDeploymentId] = useState("");
  const [rerankBaseUrl, setRerankBaseUrl] = useState("");
  const [region, setRegion] = useState("cn");
  const autoNameRef = useRef("");

  const protocolItems = useMemo(() => {
    const filtered = isSaaS
      ? protocols.filter((p) => p.protocol !== "ollama")
      : protocols;
    const items = filtered.map((p) => ({
      value: p.protocol,
      label: p.protocol === "typesafe" ? "Jev" : p.group === "agent" ? `${p.name}（订阅）` : p.name,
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

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const res = await api<{ upstreams: Upstream[]; protocols: ProtocolMeta[] }>(
        "/api/model-upstreams",
      );
      setUpstreams(res.upstreams ?? []);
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

  function providerType(u: Upstream) {
    return protocolItems.find((item) => item.value === u.protocol)?.label ?? u.meta?.name;
  }

  function snapshot(values: Record<string, string>) {
    return JSON.stringify(values);
  }

  function resetForm(u?: Upstream | null) {
    setEdit(u ?? null);
    setFormError("");
    const nextName = u?.name ?? "";
    const nextProtocol = u?.protocol ?? "";
    const nextRegion = String(u?.config.region ?? "cn");
    const nextBaseUrl =
      String(u?.config.baseUrl ?? u?.resolvedConfig?.baseUrl ?? "") ||
      (nextProtocol ? defaultBaseUrlFor(nextProtocol, nextRegion) : "");
    const next = {
      name: nextName,
      baseUrl: nextBaseUrl,
      apiVersion: String(u?.config.apiVersion ?? "2024-08-01-preview"),
      anthropicVersion: String(u?.config.anthropicVersion ?? "2023-06-01"),
      deploymentId: String(u?.config.deploymentId ?? ""),
      rerankBaseUrl: String(u?.config.rerankBaseUrl ?? ""),
      region: nextRegion,
    };
    autoNameRef.current = "";
    setName(next.name);
    setProtocol(nextProtocol);
    setBaseUrl(next.baseUrl);
    setApiKey("");
    setApiVersion(next.apiVersion);
    setAnthropicVersion(next.anthropicVersion);
    setDeploymentId(next.deploymentId);
    setRerankBaseUrl(next.rerankBaseUrl);
    setRegion(next.region);
    setBaseline(snapshot(next));
  }

  function chooseProtocol(value: string) {
    setProtocol(value);
    // Follow the chosen provider's name until the user types their own.
    const label = value === "typesafe" ? "Jev" : protocols.find((p) => p.protocol === value)?.name ?? "";
    if (!name.trim() || name === autoNameRef.current) {
      setName(label);
      autoNameRef.current = label;
    }
    setBaseUrl(defaultBaseUrlFor(value, region));
  }

  useEffect(() => {
    void load();
    if (new URLSearchParams(window.location.search).get("provider") === "typesafe") {
      resetForm(null);
      chooseProtocol("typesafe");
      setCreateOpen(true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [load]);

  // The detail view loads its own fresh copy, so login state and saved config are current.
  useEffect(() => {
    if (!detailId) {
      setEdit(null);
      return;
    }
    let cancelled = false;
    const known = upstreams.find((u) => u.id === detailId);
    if (known && edit?.id !== detailId) resetForm(known);
    void api<Upstream>(`/api/model-upstreams/${encodeURIComponent(detailId)}`, { cacheTtlMs: false })
      .then((fresh) => {
        if (!cancelled) resetForm(fresh);
      })
      .catch(() => {
        /* list fallback above */
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailId]);

  function openDetail(id: string) {
    router.push(`${pathname}?id=${encodeURIComponent(id)}`);
  }

  function closeDetail() {
    router.push(pathname);
  }

  function openCreate() {
    resetForm(null);
    if (new URLSearchParams(window.location.search).get("provider") === "typesafe") {
      chooseProtocol("typesafe");
    }
    setCreateOpen(true);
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

  function validate(): string | null {
    if (!protocol) return "请选择供应商";
    if (!name.trim()) return "请填写名称";
    const fields = fieldsFor(protocol, protocols);
    const agent = isAgentSubscriptionProtocol(protocol);
    if (!edit && fields.includes("apiKey") && !apiKey.trim() && protocol !== "custom" && !agent) {
      return "请填写 API 密钥";
    }
    if (isSaaS && protocol === "ollama") return "云端无法连接本地 Ollama";
    const resolvedBaseUrl = baseUrl.trim() || defaultBaseUrlFor(protocol, region);
    if (!resolvedBaseUrl) return "请填写 API 地址";
    const saasBaseErr = validateSaaSEndpointUrl(resolvedBaseUrl, isSaaS);
    if (saasBaseErr) return saasBaseErr;
    if (rerankBaseUrl.trim()) {
      const saasRerankErr = validateSaaSEndpointUrl(rerankBaseUrl.trim(), isSaaS);
      if (saasRerankErr) return saasRerankErr;
    }
    return null;
  }

  async function save() {
    const invalid = validate();
    if (invalid) {
      setFormError(invalid);
      return;
    }
    setFormError("");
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
        setCreateOpen(false);
        setApiKey("");
        setJustCreatedId(created.id);
        await load();
        openDetail(created.id);
      }
    } catch (err) {
      setFormError(connectionMessage(err, apiKey));
    } finally {
      setBusy(false);
    }
  }

  async function removeOneUpstream({ id, name }: Upstream) {
    if (!(await confirm({
      title: "删除供应商？",
      description: `「${name}」下的所有模型也会删除，此操作不可恢复。`.replace(/[!-~]{18}/g, "$&\u200b"),
      confirmLabel: "删除供应商",
      destructive: true,
    }))) return;
    try {
      await api(`/api/model-upstreams/${id}`, { method: "DELETE" });
      toast.success("已删除");
      if (detailId === id) closeDetail();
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

  function statusText(u: Upstream) {
    if (isAgentSubscriptionProtocol(u.protocol) && u.auth?.loggedIn === false) return "需要登录";
    if (u.status === "disabled") return "已停用";
    if (u.status && u.status !== "ready") return "连接异常";
    return undefined;
  }

  const savedBaseUrl = String(edit?.config.baseUrl ?? edit?.resolvedConfig?.baseUrl ?? "");
  const savedRerankUrl = String(edit?.config.rerankBaseUrl ?? "");
  const hideBaseUrl = privateEndpoint(savedBaseUrl) && baseUrl === savedBaseUrl;
  const hideRerankUrl = privateEndpoint(savedRerankUrl) && rerankBaseUrl === savedRerankUrl;
  const dirty =
    Boolean(apiKey.trim()) ||
    snapshot({ name, baseUrl, apiVersion, anthropicVersion, deploymentId, rerankBaseUrl, region }) !== baseline;

  const fieldControls = {
    region: (
      <Select
        value={region}
        onValueChange={(v) => {
          setRegion(v);
          setBaseUrl(defaultBaseUrlFor(protocol, v));
        }}
      >
        <SelectTrigger id="provider-region" className="w-full" placeholder="选择区域" />
        <SelectContent>
          {REGION_ITEMS.map((r, index) => (
            <SelectItem key={r.value} index={index} value={r.value}>{r.label}</SelectItem>
          ))}
        </SelectContent>
      </Select>
    ),
    baseUrl: (
      <Input
        id="provider-url"
        type={privateEndpoint(baseUrl) ? "password" : "text"}
        autoComplete="off"
        spellCheck={false}
        value={hideBaseUrl ? "" : baseUrl}
        onChange={(e) => setBaseUrl(e.target.value || (privateEndpoint(savedBaseUrl) ? savedBaseUrl : ""))}
        placeholder={hideBaseUrl ? "已配置，留空不变" : defaultBaseUrlFor(protocol, region)}
      />
    ),
    apiKey: (
      <Input
        id="provider-key"
        type="password"
        autoComplete="new-password"
        value={apiKey}
        onChange={(e) => setApiKey(e.target.value)}
        placeholder={edit?.config.hasApiKey ? "已配置，留空不变" : undefined}
      />
    ),
    apiVersion: (
      <Input id="provider-azure-version" value={apiVersion} onChange={(e) => setApiVersion(e.target.value)} />
    ),
    deploymentId: (
      <Input id="provider-deployment" value={deploymentId} onChange={(e) => setDeploymentId(e.target.value)} />
    ),
    anthropicVersion: (
      <Input id="provider-anthropic-version" value={anthropicVersion} onChange={(e) => setAnthropicVersion(e.target.value)} />
    ),
    rerankBaseUrl: (
      <Input
        id="provider-rerank-url"
        type={privateEndpoint(rerankBaseUrl) ? "password" : "text"}
        autoComplete="off"
        spellCheck={false}
        placeholder={hideRerankUrl ? "已配置，留空不变" : undefined}
        value={hideRerankUrl ? "" : rerankBaseUrl}
        onChange={(e) => setRerankBaseUrl(e.target.value || (privateEndpoint(savedRerankUrl) ? savedRerankUrl : ""))}
      />
    ),
  };

  const FIELD_TEXT: Record<Exclude<FormField, "region">, { label: string; description: string }> = {
    baseUrl: { label: "API 地址", description: "供应商的接口地址，一般保持默认。" },
    apiKey: { label: "API 密钥", description: "在供应商控制台创建的密钥。" },
    apiVersion: { label: "Azure API 版本", description: "Azure OpenAI 的 api-version 参数。" },
    deploymentId: { label: "默认部署名称", description: "可选。未指定部署的请求使用它。" },
    anthropicVersion: { label: "Anthropic API 版本", description: "anthropic-version 请求头。" },
    rerankBaseUrl: { label: "重排序 API 地址", description: "可选。重排序接口不在主地址下时填写。" },
  };

  // The dialog asks for the address only when the provider has no default one.
  const baseUrlEssential = Boolean(protocol) && !defaultBaseUrlFor(protocol, region);

  if (detailId) {
    const current = edit?.id === detailId ? edit : null;
    if (!current) {
      return (
        <PageShell width="narrow">
          <PageHeader back={{ href: BASE_PATH, label: "上游供应商" }} title="供应商" />
          {!loading && !upstreams.some((u) => u.id === detailId) ? (
            loadError ? (
              <SettingsLoadError label="供应商" error={`供应商加载失败，${loadError}`} onRetry={() => void load()} />
            ) : (
              <ListGroup>
                <EmptyState title="找不到这个供应商" description="它可能已被删除。" />
              </ListGroup>
            )
          ) : (
            <PageLoading rows={4} />
          )}
        </PageShell>
      );
    }
    const type = providerType(current);
    const host = endpointHost(String(current.resolvedConfig?.baseUrl || current.config.baseUrl || ""));
    const agent = isAgentSubscriptionProtocol(current.protocol);
    const needsLogin = agent && current.auth?.loggedIn === false;
    const connectionFields = (["region", "baseUrl", "apiKey", "apiVersion", "deploymentId", "anthropicVersion", "rerankBaseUrl"] as const)
      .filter((field) => visibleFields.has(field));
    return (
      <PageShell width="narrow">
        <PageHeader
          back={{ href: BASE_PATH, label: "上游供应商" }}
          title={current.name}
          description={[type !== current.name ? type : null, host].filter(Boolean).join("，") || undefined}
          actions={
            <Button variant="secondary" loading={testing.has(current.id)} onClick={() => void health(current)}>
              测试连接
            </Button>
          }
        />

        {agent ? (
          <SettingsSection title="订阅账号" description={needsLogin ? "登录后才能使用这个供应商的模型。" : undefined}>
            <UpstreamAuthPanel
              protocol={current.protocol}
              upstreamId={current.id}
              authKind={
                current.meta?.authKind ??
                protocols.find((p) => p.protocol === current.protocol)?.authKind
              }
              auth={current.auth}
              onChanged={() => void refreshEdit()}
            />
          </SettingsSection>
        ) : null}

        <SettingsSection plain>
          <UpstreamModelSetup
            key={current.id}
            upstreamId={current.id}
            protocol={current.protocol}
            syncKey={syncKey}
            autoSync={justCreatedId === current.id && !agent}
          />
        </SettingsSection>

        <SettingsSection title="连接">
          <SettingsRow label="名称" description="在模型列表中显示的名字。" htmlFor="provider-name">
            <Input id="provider-name" className="w-64 max-w-full" value={name} onChange={(e) => setName(e.target.value)} />
          </SettingsRow>
          {connectionFields.map((field) => (
            <SettingsRow
              key={field}
              label={field === "region" ? "区域" : FIELD_TEXT[field].label}
              description={field === "region" ? "选择离服务器较近的接入点。" : FIELD_TEXT[field].description}
              htmlFor={FIELD_IDS[field]}
            >
              <div className="w-64 max-w-full">{fieldControls[field]}</div>
            </SettingsRow>
          ))}
          <div className="flex flex-col gap-2">
            {formError ? <p role="alert" className="text-body text-destructive wrap-anywhere">{formError}</p> : null}
            <SettingsFooter>
              <Button disabled={!dirty || !name.trim() || !canManage} loading={busy} onClick={() => void save()}>保存</Button>
            </SettingsFooter>
          </div>
        </SettingsSection>

        <SettingsSection title="删除供应商" description="这个供应商下的所有模型也会删除。">
          <SettingsRow label="删除供应商" description={canManage ? "此操作不可恢复。" : permissionNeededText("models.manage")}>
            <Button variant="destructive" disabled={!canManage} onClick={() => void removeOneUpstream(current)}>删除供应商</Button>
          </SettingsRow>
        </SettingsSection>
      </PageShell>
    );
  }

  const advancedFields = (["apiVersion", "deploymentId", "anthropicVersion", "rerankBaseUrl"] as const)
    .filter((field) => visibleFields.has(field));
  const showBaseUrlInAdvanced = visibleFields.has("baseUrl") && !baseUrlEssential;
  const agentProtocol = isAgentSubscriptionProtocol(protocol);

  return (
    <PageShell width="narrow">
      <PageHeader
        title="上游供应商"
        description={canManage ? "连接模型供应商，再从中导入要使用的模型。" : permissionNeededText("models.manage")}
        actions={canManage ? <Button leadingIcon={Plus} onClick={openCreate}>添加供应商</Button> : null}
      />

      {loadError ? (
        <SettingsLoadError label="供应商" error={`供应商加载失败，${loadError}`} onRetry={() => void load()} />
      ) : null}

      {loading && upstreams.length === 0 ? (
        <ListSkeleton rows={3} label="正在加载供应商" />
      ) : upstreams.length > 0 ? (
        <ListGroup aria-label="已添加的供应商">
          {upstreams.map((u) => {
            const type = providerType(u);
            const host = endpointHost(String(u.resolvedConfig?.baseUrl || u.config.baseUrl || ""));
            const description = type && type !== u.name ? type : host !== u.name ? host : undefined;
            return (
              <ListRow
                key={u.id}
                title={u.name}
                description={description}
                meta={statusText(u)}
                href={`${BASE_PATH}?id=${encodeURIComponent(u.id)}`}
                actions={
                  <RowMenu
                    label={`${u.name} 的更多操作`}
                    items={[
                      { label: testing.has(u.id) ? "正在测试…" : "测试连接", disabled: testing.has(u.id), onSelect: () => void health(u) },
                      ...(canManage ? [{ label: "删除", destructive: true, onSelect: () => void removeOneUpstream(u) }] : []),
                    ]}
                  />
                }
              />
            );
          })}
        </ListGroup>
      ) : !loadError ? (
        <ListGroup>
          <EmptyState
            title="还没有供应商"
            description="连接 OpenAI、Anthropic 等供应商，或使用订阅账号登录。"
            action={canManage ? <Button leadingIcon={Plus} onClick={openCreate}>添加供应商</Button> : undefined}
          />
        </ListGroup>
      ) : null}

      <Dialog
        open={createOpen}
        onOpenChange={(next) => {
          setCreateOpen(next);
          if (!next) setApiKey("");
        }}
      >
        <DialogContent size="lg">
          <form
            className="flex min-w-0 flex-col gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              void save();
            }}
          >
            <DialogHeader>
              <DialogTitle>添加供应商</DialogTitle>
              <DialogDescription>先选择供应商，再填写它需要的信息。</DialogDescription>
            </DialogHeader>

            <div className="flex min-w-0 flex-col gap-4">
              <Field>
                <FieldLabel>供应商</FieldLabel>
                <SearchableSelect
                  items={protocolItems}
                  value={protocol || null}
                  onValueChange={(value) => {
                    if (value) chooseProtocol(value);
                  }}
                  placeholder="选择供应商"
                  searchPlaceholder="搜索供应商…"
                />
                {protocol ? (
                  <FieldDescription>
                    {protocols.find((p) => p.protocol === protocol)?.description}
                  </FieldDescription>
                ) : null}
              </Field>

              {protocol ? (
                <>
                  <Field>
                    <FieldLabel htmlFor="provider-name">名称</FieldLabel>
                    <Input
                      id="provider-name"
                      value={name}
                      onChange={(e) => {
                        setName(e.target.value);
                        autoNameRef.current = "";
                      }}
                      required
                    />
                  </Field>
                  {visibleFields.has("region") ? (
                    <Field>
                      <FieldLabel htmlFor="provider-region">区域</FieldLabel>
                      {fieldControls.region}
                    </Field>
                  ) : null}
                  {visibleFields.has("baseUrl") && baseUrlEssential ? (
                    <Field>
                      <FieldLabel htmlFor="provider-url">API 地址</FieldLabel>
                      {fieldControls.baseUrl}
                    </Field>
                  ) : null}
                  {visibleFields.has("apiKey") ? (
                    <Field>
                      <FieldLabel htmlFor="provider-key">
                        {protocol === "custom" || agentProtocol ? "API 密钥（可选）" : "API 密钥"}
                      </FieldLabel>
                      {fieldControls.apiKey}
                    </Field>
                  ) : null}
                  {agentProtocol ? (
                    <p className="text-caption text-muted-foreground">添加后在供应商页面登录订阅账号。</p>
                  ) : null}
                  {showBaseUrlInAdvanced || advancedFields.length > 0 ? (
                    <AdvancedFields>
                      {showBaseUrlInAdvanced ? (
                        <Field>
                          <FieldLabel htmlFor="provider-url">API 地址</FieldLabel>
                          {fieldControls.baseUrl}
                        </Field>
                      ) : null}
                      {advancedFields.map((field) => (
                        <Field key={field}>
                          <FieldLabel htmlFor={FIELD_IDS[field]}>{FIELD_TEXT[field].label}</FieldLabel>
                          {fieldControls[field]}
                          <FieldDescription>{FIELD_TEXT[field].description}</FieldDescription>
                        </Field>
                      ))}
                    </AdvancedFields>
                  ) : null}
                </>
              ) : null}
            </div>

            {formError ? <p role="alert" className="text-body text-destructive wrap-anywhere">{formError}</p> : null}

            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setCreateOpen(false)}>取消</Button>
              <Button type="submit" disabled={!protocol || !name.trim()} loading={busy}>
                {agentProtocol ? "添加并登录" : "添加供应商"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}
