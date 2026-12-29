"use client";

import { SettingsSection } from "@/components/settings-shell";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  ArrowRight,
  Check,
  ChevronDown,
  Eye,
  EyeOff,
  Loader2,
  Pencil,
} from "lucide-react";
import { toast } from "sonner";
import {
  AGENT_SUBSCRIPTION_PROTOCOLS,
  BAILIAN_ENDPOINTS,
  MODEL_UPSTREAM_DEFAULT_BASE_URLS,
  MODEL_UPSTREAM_PROTOCOL_META,
  MODEL_UPSTREAM_PROTOCOLS,
  isAgentSubscriptionProtocol,
  type ModelUpstreamProtocol,
} from "@zakura/shared";
import { BrandIcon } from "@/components/brand-icon";
import {
  UpstreamAuthPanel,
  type UpstreamAuthSnap,
} from "@/components/models/upstream-auth-panel";
import {
  UpstreamModelSetup,
  type UpstreamModelItem,
} from "@/components/models/upstream-model-setup";
import { Button } from "@/components/ui/button";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { SearchableSelect } from "@/components/ui/searchable-select";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import { validateSaaSEndpointUrl } from "@/lib/saas-policy";
import { cn } from "@/lib/utils";

export type ProviderProtocolOption = {
  protocol: string;
  name: string;
  description?: string;
  fields?: string[];
  keywords?: string[];
  group?: "agent";
  authKind?: "device" | "pkce" | "sdk" | "paste";
};

export type OnboardingUpstream = {
  id: string;
  name: string;
  protocol: string;
  config?: Record<string, unknown>;
  resolvedConfig?: { baseUrl?: string };
  meta?: {
    name?: string;
    authKind?: "device" | "pkce" | "sdk" | "paste";
  };
  auth?: UpstreamAuthSnap;
};

type Props = {
  spaceId?: string;
  protocols: ProviderProtocolOption[];
  upstreams: OnboardingUpstream[];
  alreadyConfigured: boolean;
  initialUpstream?: OnboardingUpstream | null;
  initialModelLabel?: string | null;
  isSaaS?: boolean;
  busy?: boolean;
  onUpstreamChange?: (upstream: OnboardingUpstream) => void;
  onConfigured: (info: {
    upstream: OnboardingUpstream | null;
    modelLabel?: string | null;
  }) => void;
  onSkipProvider: () => void;
};

type AiTab = "cloud" | "local" | "subscription";

const SUBSCRIPTION_BRANDS: Record<
  string,
  { homepage?: string; accent: string; method: string }
> = {
  codex: {
    homepage: "https://chatgpt.com",
    accent: "#10a37f",
    method: "设备码授权",
  },
  "claude-code": {
    homepage: "https://claude.ai",
    accent: "#d97757",
    method: "PKCE / Token",
  },
  "gemini-cli": {
    homepage: "https://gemini.google.com",
    accent: "#4f46e5",
    method: "OAuth 凭证",
  },
  cursor: {
    homepage: "https://cursor.com",
    accent: "#1e293b",
    method: "SDK 登录",
  },
  "grok-build": {
    homepage: "https://x.ai",
    accent: "#0f172a",
    method: "设备码授权",
  },
};

const REGION_ITEMS = [
  { value: "cn", label: "国内（北京）" },
  { value: "intl", label: "国际（新加坡）" },
];

function defaultBaseUrlFor(protocol: string, region = "cn"): string {
  if (protocol === "bailian") {
    return BAILIAN_ENDPOINTS[region === "intl" ? "intl" : "cn"].baseUrl;
  }
  return MODEL_UPSTREAM_DEFAULT_BASE_URLS[protocol as ModelUpstreamProtocol] ?? "";
}

function initialTabFor(
  upstream?: OnboardingUpstream | null,
  isSaaS = false,
): AiTab {
  if (!upstream) return "cloud";
  if (upstream.protocol === "ollama") return isSaaS ? "cloud" : "local";
  if (isAgentSubscriptionProtocol(upstream.protocol)) return "subscription";
  return "cloud";
}

function resolveUpstreamBaseUrl(
  upstream?: OnboardingUpstream | null,
  fallbackProtocol = "deepseek",
) {
  const fromUpstream = String(
    upstream?.config?.baseUrl ?? upstream?.resolvedConfig?.baseUrl ?? "",
  ).trim();
  if (fromUpstream) return fromUpstream;
  return defaultBaseUrlFor(upstream?.protocol ?? fallbackProtocol);
}

export function StepAiProvider({
  protocols,
  upstreams,
  alreadyConfigured,
  initialUpstream,
  initialModelLabel,
  spaceId,
  isSaaS = false,
  busy,
  onUpstreamChange,
  onConfigured,
  onSkipProvider,
}: Props) {
  const normalizedProtocols = useMemo<ProviderProtocolOption[]>(() => {
    if (protocols.length > 0) {
      return protocols.map((p) => {
        const fallback =
          MODEL_UPSTREAM_PROTOCOL_META[p.protocol as ModelUpstreamProtocol];
        return {
          ...fallback,
          ...p,
          name: p.name || fallback?.name || p.protocol,
          fields: p.fields?.length ? p.fields : fallback?.fields,
          keywords: p.keywords?.length ? p.keywords : fallback?.keywords,
          group: p.group ?? fallback?.group,
          authKind: p.authKind ?? fallback?.authKind,
        };
      });
    }
    return MODEL_UPSTREAM_PROTOCOLS.map((protocol) => ({
      protocol,
      ...MODEL_UPSTREAM_PROTOCOL_META[protocol],
    }));
  }, [protocols]);

  const cloudProtocols = useMemo(
    () =>
      normalizedProtocols.filter(
        (item) =>
          !isAgentSubscriptionProtocol(item.protocol) &&
          item.protocol !== "ollama" &&
          item.protocol !== "typesafe",
      ),
    [normalizedProtocols],
  );

  const subscriptionProtocols = useMemo(
    () =>
      normalizedProtocols.filter((item) =>
        isAgentSubscriptionProtocol(item.protocol),
      ),
    [normalizedProtocols],
  );

  const [tab, setTab] = useState<AiTab>(() =>
    initialTabFor(initialUpstream, isSaaS),
  );
  const [upstream, setUpstream] = useState<OnboardingUpstream | null>(
    initialUpstream ?? null,
  );
  const [protocol, setProtocol] = useState<string>(() => {
    if (
      initialUpstream &&
      !isAgentSubscriptionProtocol(initialUpstream.protocol) &&
      initialUpstream.protocol !== "ollama"
    ) {
      return initialUpstream.protocol;
    }
    return cloudProtocols.some((item) => item.protocol === "deepseek")
      ? "deepseek"
      : cloudProtocols[0]?.protocol ?? "deepseek";
  });
  const [region, setRegion] = useState<string>(
    String(initialUpstream?.config?.region ?? "cn") || "cn",
  );
  const [baseUrl, setBaseUrl] = useState<string>(() =>
    resolveUpstreamBaseUrl(initialUpstream?.protocol === protocol ? initialUpstream : null, protocol),
  );
  const [apiKey, setApiKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [apiVersion, setApiVersion] = useState(
    String(initialUpstream?.config?.apiVersion ?? "2024-08-01-preview"),
  );
  const [deploymentId, setDeploymentId] = useState(
    String(initialUpstream?.config?.deploymentId ?? ""),
  );
  const [showAdvancedUrl, setShowAdvancedUrl] = useState(
    () => initialUpstream?.protocol === "custom",
  );

  const [localUrl, setLocalUrl] = useState<string>(() =>
    initialUpstream?.protocol === "ollama"
      ? resolveUpstreamBaseUrl(initialUpstream, "ollama")
      : defaultBaseUrlFor("ollama"),
  );
  const [localApiKey, setLocalApiKey] = useState("");

  const [selectedSubProtocol, setSelectedSubProtocol] = useState<string>(() =>
    initialUpstream && isAgentSubscriptionProtocol(initialUpstream.protocol)
      ? initialUpstream.protocol
      : subscriptionProtocols[0]?.protocol ?? AGENT_SUBSCRIPTION_PROTOCOLS[0],
  );
  const [subUpstream, setSubUpstream] = useState<OnboardingUpstream | null>(() =>
    initialUpstream && isAgentSubscriptionProtocol(initialUpstream.protocol)
      ? initialUpstream
      : null,
  );

  const [editing, setEditing] = useState(!initialUpstream || !alreadyConfigured);
  const [configured, setConfigured] = useState(alreadyConfigured);
  const [modelLabel, setModelLabel] = useState<string | null>(
    initialModelLabel ?? null,
  );
  const [saving, setSaving] = useState(false);
  const [syncKey, setSyncKey] = useState(initialUpstream ? 0 : -1);

  const activeProtocolMeta = useMemo(
    () => normalizedProtocols.find((p) => p.protocol === protocol),
    [normalizedProtocols, protocol],
  );

  const searchableCloudItems = useMemo(
    () =>
      cloudProtocols.map((item) => ({
        value: item.protocol,
        label: item.name,
        keywords: item.keywords,
      })),
    [cloudProtocols],
  );

  function selectCloudProtocol(nextProtocol: string) {
    if (!nextProtocol) return;
    const matchedExisting =
      upstreams.find((u) => u.protocol === nextProtocol) ?? null;
    setProtocol(nextProtocol);
    setUpstream(matchedExisting);
    const nextRegion = String(matchedExisting?.config?.region ?? "cn");
    setRegion(nextRegion);
    setBaseUrl(
      matchedExisting
        ? resolveUpstreamBaseUrl(matchedExisting, nextProtocol)
        : defaultBaseUrlFor(nextProtocol, nextRegion),
    );
    setApiKey("");
    setShowAdvancedUrl(
      nextProtocol === "custom" || nextProtocol === "azure-openai",
    );
    setSyncKey(matchedExisting ? 0 : -1);
  }

  useEffect(() => {
    const existing =
      upstreams.find((u) => u.protocol === selectedSubProtocol) ?? null;
    if (existing && subUpstream?.protocol !== selectedSubProtocol) {
      setSubUpstream(existing);
    } else if (!existing && subUpstream?.protocol !== selectedSubProtocol) {
      setSubUpstream(null);
    }
  }, [selectedSubProtocol, subUpstream?.protocol, upstreams]);

  useEffect(() => {
    if (isSaaS && tab === "local") {
      setTab("cloud");
    }
  }, [isSaaS, tab]);

  async function saveCloudOrLocal(mode: "cloud" | "local") {
    if (isSaaS && mode === "local") {
      toast.error("SaaS 模式不支持接入本地模型");
      return;
    }
    const targetProtocol = mode === "local" ? "ollama" : protocol;
    const targetUrl = (mode === "local" ? localUrl : baseUrl).trim();
    const targetKey = (mode === "local" ? localApiKey : apiKey).trim();
    const currentTargetUpstream =
      upstream && upstream.protocol === targetProtocol
        ? upstream
        : (upstreams.find((u) => u.protocol === targetProtocol) ?? null);

    if (!targetUrl) {
      toast.error("请填写服务接口地址");
      return;
    }
    const saasUrlError = validateSaaSEndpointUrl(targetUrl, isSaaS);
    if (saasUrlError) {
      toast.error(saasUrlError);
      return;
    }
    const keyOptional =
      mode === "local" ||
      targetProtocol === "custom" ||
      targetProtocol === "ollama" ||
      Boolean(currentTargetUpstream);
    if (!keyOptional && !targetKey) {
      toast.error("请填写 API Key");
      return;
    }

    const label =
      mode === "local"
        ? "Ollama"
        : (activeProtocolMeta?.name ??
          currentTargetUpstream?.meta?.name ??
          currentTargetUpstream?.name ??
          targetProtocol);

    const config: Record<string, unknown> = {
      baseUrl: targetUrl,
      ...(targetKey ? { apiKey: targetKey } : {}),
    };
    if (targetProtocol === "bailian") {
      config.region = region;
    }
    if (targetProtocol === "azure-openai") {
      if (apiVersion.trim()) config.apiVersion = apiVersion.trim();
      if (deploymentId.trim()) config.deploymentId = deploymentId.trim();
    }

    setSaving(true);
    try {
      const saved = currentTargetUpstream
        ? await api<OnboardingUpstream>(
            `/api/model-upstreams/${currentTargetUpstream.id}`,
            {
              method: "PATCH",
              json: { name: currentTargetUpstream.name || label, config },
            },
          )
        : await api<OnboardingUpstream>("/api/model-upstreams", {
            method: "POST",
            json: { name: label, protocol: targetProtocol, config },
          });

      setUpstream(saved);
      if (mode === "local") {
        setLocalUrl(resolveUpstreamBaseUrl(saved, "ollama"));
        setLocalApiKey("");
      } else {
        setProtocol(saved.protocol);
        setBaseUrl(resolveUpstreamBaseUrl(saved, saved.protocol));
        setApiKey("");
      }
      setEditing(false);
      setSyncKey((v) => (v < 0 ? 1 : v + 1));
      onUpstreamChange?.(saved);
      toast.success(
        currentTargetUpstream
          ? "连接已更新，请选择默认模型"
          : "已连接，请选择默认模型",
      );
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function ensureSubscriptionUpstream(subProto: string) {
    const existing =
      (subUpstream?.protocol === subProto ? subUpstream : null) ??
      upstreams.find((u) => u.protocol === subProto) ??
      null;
    if (existing) {
      const refreshed = await api<OnboardingUpstream>(
        `/api/model-upstreams/${existing.id}`,
        { cacheTtlMs: false },
      ).catch(() => existing);
      setSubUpstream(refreshed);
      setUpstream(refreshed);
      onUpstreamChange?.(refreshed);
      return;
    }

    const meta = normalizedProtocols.find((p) => p.protocol === subProto);
    setSaving(true);
    try {
      const created = await api<OnboardingUpstream>("/api/model-upstreams", {
        method: "POST",
        json: {
          name: meta?.name ?? subProto,
          protocol: subProto,
          config: { baseUrl: defaultBaseUrlFor(subProto) },
        },
      });
      setSubUpstream(created);
      setUpstream(created);
      onUpstreamChange?.(created);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  const refreshSubscriptionUpstream = useCallback(async () => {
    if (!subUpstream) return;
    try {
      const refreshed = await api<OnboardingUpstream>(
        `/api/model-upstreams/${subUpstream.id}`,
        { cacheTtlMs: false },
      );
      setSubUpstream(refreshed);
      setUpstream(refreshed);
      onUpstreamChange?.(refreshed);
      if (refreshed.auth?.loggedIn) {
        setSyncKey((v) => (v < 0 ? 1 : v + 1));
      }
    } catch {
      /* ignore transient refresh failure */
    }
  }, [onUpstreamChange, subUpstream]);

  async function handleModelReady(model: UpstreamModelItem, activeUp: OnboardingUpstream) {
    if (!spaceId) throw new Error("当前 Space 不可用");
    const { routes } = await api<{ routes: Array<{ id: string; model: string; upstreamId: string; status: string }> }>("/api/model-routes?capability=chat", { cacheTtlMs: false });
    const route = routes.find((r) => r.upstreamId === activeUp.id && r.model === model.nativeModel && r.status === "ready");
    if (!route) throw new Error("找不到所选模型的可用路由");
    await api(`/api/spaces/${encodeURIComponent(spaceId)}/gateway/config`, { method: "PUT", json: { modelRouteId: route.id } });
    const label = model.displayName || model.nativeModel;
    setConfigured(true);
    setModelLabel(label);
    setEditing(false);
    onConfigured({ upstream: activeUp, modelLabel: label });
  }

  const displayProviderName =
    upstream?.meta?.name ??
    normalizedProtocols.find((p) => p.protocol === upstream?.protocol)?.name ??
    upstream?.name ??
    "模型服务";

  return (
    <div className="space-y-6">
      {configured && upstream && !editing ? (
        <SettingsSection>
          <div className="flex flex-wrap items-center justify-between gap-3 py-4">
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <Check className="size-4 shrink-0 text-success" />
                <p className="truncate text-sm font-medium text-foreground">
                  {displayProviderName}
                </p>
              </div>
              <p className="mt-0.5 truncate text-xs text-muted-foreground">
                {modelLabel
                  ? `默认模型：${modelLabel}`
                  : resolveUpstreamBaseUrl(upstream, upstream.protocol)}
              </p>
            </div>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={busy}
              onClick={() => {
                setTab(initialTabFor(upstream, isSaaS));
                setEditing(true);
              }}
            >
              <Pencil className="size-3.5" />
              更改连接
            </Button>
          </div>

          <div className="rounded-xl bg-surface-2 p-4">
            <UpstreamModelSetup
              upstreamId={upstream.id}
              protocol={upstream.protocol}
              autoSync={false}
              syncKey={syncKey}
              variant="onboarding"
              confirmLabel="更新默认模型并继续"
              onReady={(model) => handleModelReady(model, upstream)}
            />
          </div>
        </SettingsSection>
      ) : (
        <Tabs
          value={tab}
          onValueChange={(value) => {
            const next = value as AiTab;
            setTab(next);
            if (next === "local") {
              const existingOllama =
                upstreams.find((u) => u.protocol === "ollama") ?? null;
              setUpstream(existingOllama);
              setEditing(!existingOllama);
            } else if (next === "subscription") {
              const existingSub =
                upstreams.find((u) => u.protocol === selectedSubProtocol) ?? null;
              setSubUpstream(existingSub);
              setUpstream(existingSub);
            } else {
              const existingCloud =
                upstreams.find((u) => u.protocol === protocol) ?? null;
              setUpstream(existingCloud);
              setEditing(true);
            }
          }}
          className="space-y-4"
        >
          <TabsList variant="line" className="max-w-full gap-1 p-0 group-data-horizontal/tabs:h-10">
            <TabsTrigger value="cloud">云端 API</TabsTrigger>
            {!isSaaS && <TabsTrigger value="local">本地模型</TabsTrigger>}
            {subscriptionProtocols.length > 0 && <TabsTrigger value="subscription">订阅账号</TabsTrigger>}
          </TabsList>

          <TabsContent value="cloud" className="mt-0">
            <SettingsSection>
              <div className="space-y-4">
                <div className="space-y-2" role="group" aria-label="模型提供商">
                  <p className="text-sm font-medium">模型提供商</p>
                  <SearchableSelect
                    items={searchableCloudItems}
                    value={protocol}
                    onValueChange={(value) => {
                      if (value && value !== protocol) selectCloudProtocol(value);
                    }}
                    placeholder={activeProtocolMeta?.name ?? "选择模型提供商"}
                    searchPlaceholder="搜索提供商"
                    triggerClassName="h-10"
                  />
                </div>

                {protocol === "bailian" ? (
                  <div className="space-y-2">
                    <Label htmlFor="onboarding-bailian-region">区域</Label>
                    <Select
                      value={region}
                      onValueChange={(val) => {
                        if (!val) return;
                        setRegion(val);
                        setBaseUrl(defaultBaseUrlFor("bailian", val));
                      }}
                      items={REGION_ITEMS}
                    >
                      <SelectTrigger
                        id="onboarding-bailian-region"
                        className="w-full sm:max-w-xs"
                      >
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

                <div className="space-y-2">
                  <div className="flex items-center justify-between">
                    <Label htmlFor="onboarding-api-key">
                      API Key
                      {protocol === "custom" ? (
                        <span className="ml-1 text-xs font-normal text-muted-foreground">
                          （选填）
                        </span>
                      ) : null}
                    </Label>
                    {protocol !== "custom" && protocol !== "azure-openai" ? (
                      <button
                        type="button"
                        aria-expanded={showAdvancedUrl}
                        onClick={() => setShowAdvancedUrl((v) => !v)}
                        className="inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
                      >
                        <span>自定义接口地址</span>
                        <ChevronDown
                          className={cn(
                            "size-3.5 transition-transform duration-200 ease-fluid",
                            showAdvancedUrl && "rotate-180",
                          )}
                        />
                      </button>
                    ) : null}
                  </div>

                  <div className="relative">
                    <Input
                      id="onboarding-api-key"
                      type={showKey ? "text" : "password"}
                      value={apiKey}
                      onChange={(event) => setApiKey(event.target.value)}
                      placeholder={
                        upstream && upstream.protocol === protocol
                          ? "已保存密钥；留空则保持不变"
                          : protocol === "custom"
                            ? "免鉴权端点可留空"
                            : undefined
                      }
                      autoComplete="new-password"
                      className="pr-10"
                    />
                    <button
                      type="button"
                      aria-label={showKey ? "隐藏密钥" : "显示密钥"}
                      onClick={() => setShowKey((v) => !v)}
                      className="absolute inset-y-0 right-0 grid size-10 place-items-center rounded text-muted-foreground hover:text-foreground"
                    >
                      {showKey ? (
                        <EyeOff className="size-3.5" />
                      ) : (
                        <Eye className="size-3.5" />
                      )}
                    </button>
                  </div>
                </div>

                {protocol === "azure-openai" ? (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-2">
                      <Label htmlFor="onboarding-azure-version">API Version</Label>
                      <Input
                        id="onboarding-azure-version"
                        value={apiVersion}
                        onChange={(e) => setApiVersion(e.target.value)}
                        placeholder="2024-08-01-preview"
                      />
                    </div>
                    <div className="space-y-2">
                      <Label htmlFor="onboarding-azure-deployment">
                        Deployment（选填）
                      </Label>
                      <Input
                        id="onboarding-azure-deployment"
                        value={deploymentId}
                        onChange={(e) => setDeploymentId(e.target.value)}
                        placeholder="gpt-4o"
                      />
                    </div>
                  </div>
                ) : null}

                {protocol === "custom" || protocol === "azure-openai" ? (
                  <div className="space-y-2">
                    <Label htmlFor="onboarding-base-url">Base URL</Label>
                    <Input
                      id="onboarding-base-url"
                      value={baseUrl}
                      onChange={(event) => setBaseUrl(event.target.value)}
                      placeholder={
                        protocol === "azure-openai"
                          ? "https://your-resource.openai.azure.com"
                          : "https://api.example.com/v1"
                      }
                      autoComplete="url"
                    />
                  </div>
                ) : (
                  <div
                    className="disclosure"
                    inert={!showAdvancedUrl}
                    data-open={showAdvancedUrl ? "" : undefined}
                  >
                    <div className="disclosure-inner">
                      <div className="space-y-2 pt-0.5">
                        <Label htmlFor="onboarding-base-url">Base URL</Label>
                        <Input
                          id="onboarding-base-url"
                          value={baseUrl}
                          onChange={(event) => setBaseUrl(event.target.value)}
                          placeholder={defaultBaseUrlFor(protocol, region)}
                          autoComplete="url"
                        />
                      </div>
                    </div>
                  </div>
                )}

                <div className="flex justify-end">
                  <Button
                    type="button"
                    disabled={saving || busy}
                    onClick={() => void saveCloudOrLocal("cloud")}
                  >
                    {saving ? <Loader2 className="animate-spin" /> : null}
                    {saving
                      ? "正在连接…"
                      : upstream && upstream.protocol === protocol
                        ? "更新并读取模型"
                        : "连接并读取模型"}
                  </Button>
                </div>
              </div>

              {upstream && upstream.protocol === protocol ? (
                <div className="rounded-xl bg-surface-2 p-4">
                  <UpstreamModelSetup
                    upstreamId={upstream.id}
                    protocol={upstream.protocol}
                    autoSync={syncKey > 0}
                    syncKey={syncKey}
                    variant="onboarding"
                    confirmLabel="设为默认模型并继续"
                    onReady={(model) => handleModelReady(model, upstream)}
                  />
                </div>
              ) : null}
            </SettingsSection>
          </TabsContent>

          {/* 本地模型 */}
          <TabsContent value="local" className="mt-0">
            <SettingsSection>
              <div className="space-y-4">
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Label htmlFor="onboarding-local-url">Ollama 兼容地址</Label>
                    <button
                      type="button"
                      onClick={() =>
                        setLocalUrl("http://host.docker.internal:11434/v1")
                      }
                      className="text-xs text-muted-foreground transition-colors hover:text-foreground"
                    >
                      填入 Docker 宿主机地址
                    </button>
                  </div>
                  <Input
                    id="onboarding-local-url"
                    value={localUrl}
                    onChange={(e) => setLocalUrl(e.target.value)}
                    placeholder="http://127.0.0.1:11434/v1"
                  />
                </div>

                <div className="space-y-2">
                  <Label htmlFor="onboarding-local-key">
                    访问令牌
                    <span className="ml-1 text-xs font-normal text-muted-foreground">
                      （选填）
                    </span>
                  </Label>
                  <Input
                    id="onboarding-local-key"
                    type="password"
                    value={localApiKey}
                    onChange={(e) => setLocalApiKey(e.target.value)}
                    autoComplete="new-password"
                  />
                </div>

                <div className="flex justify-end">
                  <Button
                    type="button"
                    disabled={saving || busy}
                    onClick={() => void saveCloudOrLocal("local")}
                  >
                    {saving ? <Loader2 className="animate-spin" /> : null}
                    {saving ? "正在连接…" : "连接并读取模型"}
                  </Button>
                </div>
              </div>

              {upstream && upstream.protocol === "ollama" ? (
                <div className="rounded-xl bg-surface-2 p-4">
                  <UpstreamModelSetup
                    upstreamId={upstream.id}
                    protocol="ollama"
                    autoSync={syncKey > 0}
                    syncKey={syncKey}
                    variant="onboarding"
                    confirmLabel="设为默认模型并继续"
                    onReady={(model) => handleModelReady(model, upstream)}
                  />
                </div>
              ) : null}
            </SettingsSection>
          </TabsContent>

          {/* 订阅账号 */}
          <TabsContent value="subscription" className="mt-0">
            <SettingsSection>
              <div className="pb-4">
                <FluidList
                  axis="xy"
                  gapClick={{ maxDistance: 10 }}
                  highlightClassName="rounded-[6px]"
                  role="radiogroup"
                  aria-label="订阅登录渠道"
                  className="grid gap-1 sm:grid-cols-2"
                >
                  {subscriptionProtocols.map((item) => {
                    const active = selectedSubProtocol === item.protocol;
                    const brand = SUBSCRIPTION_BRANDS[item.protocol] ?? {
                      accent: "#334155",
                      method: "账号授权",
                    };
                    return (
                      <FluidItem key={item.protocol}>
                        <button
                          type="button"
                          role="radio"
                          aria-checked={active}
                          onClick={() => setSelectedSubProtocol(item.protocol)}
                          className={cn(
                            "flex w-full items-center gap-3 rounded-[6px] p-3 text-left transition-colors duration-150 ease-fluid",
                            active
                              ? "bg-surface-2 ring-1 ring-inset ring-foreground/40 dark:bg-muted/75"
                              : "text-foreground/85 hover:text-foreground",
                          )}
                        >
                          <BrandIcon
                            brandId={item.protocol}
                            name={item.name}
                            homepage={brand.homepage}
                            accent={brand.accent}
                            size="sm"
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-sm font-medium text-foreground">
                                {item.name}
                              </span>
                              <span className="shrink-0 text-xs text-muted-foreground">
                                {brand.method}
                              </span>
                            </div>
                          </div>
                        </button>
                      </FluidItem>
                    );
                  })}
                </FluidList>
              </div>

              <div className="rounded-xl bg-surface-2 p-4">
                {subUpstream && subUpstream.protocol === selectedSubProtocol ? (
                  <UpstreamAuthPanel
                    protocol={subUpstream.protocol}
                    upstreamId={subUpstream.id}
                    authKind={
                      subUpstream.meta?.authKind ??
                      subscriptionProtocols.find(
                        (p) => p.protocol === selectedSubProtocol,
                      )?.authKind
                    }
                    auth={subUpstream.auth}
                    onChanged={() => void refreshSubscriptionUpstream()}
                  />
                ) : (
                  <div className="flex justify-end">
                    <Button
                      type="button"
                      disabled={saving || busy}
                      onClick={() =>
                        void ensureSubscriptionUpstream(selectedSubProtocol)
                      }
                    >
                      {saving ? <Loader2 className="animate-spin" /> : null}
                      开始授权
                    </Button>
                  </div>
                )}
              </div>

              {subUpstream &&
              subUpstream.protocol === selectedSubProtocol &&
              subUpstream.auth?.loggedIn ? (
                <div className="rounded-xl bg-surface-2 p-4">
                  <UpstreamModelSetup
                    upstreamId={subUpstream.id}
                    protocol={subUpstream.protocol}
                    autoSync={syncKey > 0}
                    syncKey={syncKey}
                    variant="onboarding"
                    confirmLabel="设为默认模型并继续"
                    onReady={(model) => handleModelReady(model, subUpstream)}
                  />
                </div>
              ) : null}
            </SettingsSection>
          </TabsContent>
        </Tabs>
      )}

      <div className="flex justify-end pt-1">
        {!configured ? (
          <Button
            type="button"
            variant="ghost"
            disabled={saving || busy}
            onClick={onSkipProvider}
          >
            跳过此步
            <ArrowRight className="size-4" />
          </Button>
        ) : (
          <Button
            type="button"
            disabled={saving || busy}
            onClick={() => onConfigured({ upstream, modelLabel })}
          >
            下一步
            <ArrowRight className="size-4" />
          </Button>
        )}
      </div>
    </div>
  );
}
