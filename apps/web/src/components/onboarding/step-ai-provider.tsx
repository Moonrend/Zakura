"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import {
  AGENT_SUBSCRIPTION_PROTOCOLS,
  BAILIAN_ENDPOINTS,
  MODEL_UPSTREAM_DEFAULT_BASE_URLS,
  MODEL_UPSTREAM_PROTOCOL_META,
  MODEL_UPSTREAM_PROTOCOLS,
  isAgentSubscriptionProtocol,
  type ModelUpstreamProtocol,
} from "@zakura/shared";
import { AuthField, authQuietLinkClass } from "@/components/auth-screen";
import {
  UpstreamAuthPanel,
  type UpstreamAuthSnap,
} from "@/components/models/upstream-auth-panel";
import {
  UpstreamModelSetup,
  type UpstreamModelItem,
} from "@/components/models/upstream-model-setup";
import {
  ChoiceList,
  OnboardingAdvanced,
  OnboardingNav,
  SecretInput,
  StepMessage,
} from "@/components/onboarding/onboarding-stepper";
import { SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import { SearchableSelect } from "@/components/ui/searchable-select";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { api } from "@/lib/api";
import { validateSaaSEndpointUrl } from "@/lib/saas-policy";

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

const SUBSCRIPTION_METHODS: Record<string, string> = {
  codex: "设备码授权",
  "claude-code": "PKCE 或 Token",
  "gemini-cli": "OAuth 凭证",
  cursor: "SDK 登录",
  "grok-build": "设备码授权",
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
  const [apiVersion, setApiVersion] = useState(
    String(initialUpstream?.config?.apiVersion ?? "2024-08-01-preview"),
  );
  const [deploymentId, setDeploymentId] = useState(
    String(initialUpstream?.config?.deploymentId ?? ""),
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
  const [formError, setFormError] = useState<string | null>(null);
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
    setFormError(null);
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
    setFormError(null);
    if (isSaaS && mode === "local") {
      setFormError("SaaS 模式不支持接入本地模型");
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
      setFormError("请填写服务接口地址");
      return;
    }
    const saasUrlError = validateSaaSEndpointUrl(targetUrl, isSaaS);
    if (saasUrlError) {
      setFormError(saasUrlError);
      return;
    }
    const keyOptional =
      mode === "local" ||
      targetProtocol === "custom" ||
      targetProtocol === "ollama" ||
      Boolean(currentTargetUpstream);
    if (!keyOptional && !targetKey) {
      setFormError("请填写 API Key");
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
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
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
    setFormError(null);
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
      setFormError(err instanceof Error ? err.message : String(err));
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

  function changeTab(next: AiTab) {
    setTab(next);
    setFormError(null);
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
  }

  const tabs: Array<{ value: AiTab; label: string }> = [
    { value: "cloud", label: "云端 API" },
    ...(!isSaaS ? [{ value: "local" as const, label: "本地模型" }] : []),
    ...(subscriptionProtocols.length > 0
      ? [{ value: "subscription" as const, label: "订阅账号" }]
      : []),
  ];

  const savedCloud = Boolean(upstream && upstream.protocol === protocol);
  const disabled = saving || busy;
  const actionRow = (label: string, onClick?: () => void) => (
    <div className="flex flex-col items-start gap-2">
      <Button
        type={onClick ? "button" : "submit"}
        variant="secondary"
        loading={saving}
        disabled={busy}
        onClick={onClick}
      >
        {label}
      </Button>
      {formError ? <StepMessage>{formError}</StepMessage> : null}
    </div>
  );

  return (
    <div className="flex flex-1 flex-col gap-8">
      {configured && upstream && !editing ? (
        <>
          <SettingsSection title="当前连接">
            <SettingsRow
              label={displayProviderName}
              description={
                modelLabel
                  ? `默认模型：${modelLabel}`
                  : resolveUpstreamBaseUrl(upstream, upstream.protocol)
              }
            >
              <Button
                type="button"
                variant="secondary"
                size="compact"
                disabled={busy}
                onClick={() => {
                  setTab(initialTabFor(upstream, isSaaS));
                  setEditing(true);
                }}
              >
                更改连接
              </Button>
            </SettingsRow>
          </SettingsSection>
          <UpstreamModelSetup
            upstreamId={upstream.id}
            protocol={upstream.protocol}
            autoSync={false}
            syncKey={syncKey}
            variant="onboarding"
            confirmLabel="更新默认模型并继续"
            onReady={(model) => handleModelReady(model, upstream)}
          />
        </>
      ) : (
        <>
          {tabs.length > 1 ? (
            <RadioGroup
              aria-label="连接方式"
              value={tab}
              onValueChange={(value) => changeTab(value as AiTab)}
              className="-mx-3 w-auto flex-row flex-wrap"
            >
              {tabs.map((item, index) => (
                <RadioItem key={item.value} index={index} value={item.value} label={item.label} />
              ))}
            </RadioGroup>
          ) : null}

          {tab === "cloud" ? (
            <>
              <form
                className="flex max-w-[28rem] flex-col gap-4"
                onSubmit={(event) => {
                  event.preventDefault();
                  void saveCloudOrLocal("cloud");
                }}
              >
                <AuthField label="模型提供商">
                  <SearchableSelect
                    items={searchableCloudItems}
                    value={protocol}
                    onValueChange={(value) => {
                      if (value && value !== protocol) selectCloudProtocol(value);
                    }}
                    placeholder={activeProtocolMeta?.name ?? "选择模型提供商"}
                    searchPlaceholder="搜索提供商"
                  />
                </AuthField>

                {protocol === "bailian" ? (
                  <AuthField label="区域" htmlFor="onboarding-bailian-region">
                    <Select
                      value={region}
                      onValueChange={(val) => {
                        if (!val) return;
                        setRegion(val);
                        setBaseUrl(defaultBaseUrlFor("bailian", val));
                      }}
                    >
                      <SelectTrigger id="onboarding-bailian-region" className="w-full" placeholder="选择区域" />
                      <SelectContent>
                        {REGION_ITEMS.map((r, index) => (
                          <SelectItem key={r.value} index={index} value={r.value}>
                            {r.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </AuthField>
                ) : null}

                <AuthField
                  label="API Key"
                  htmlFor="onboarding-api-key"
                  action={protocol === "custom" ? <span className="text-muted-foreground">选填</span> : undefined}
                >
                  <SecretInput
                    id="onboarding-api-key"
                    value={apiKey}
                    onChange={(value) => {
                      setApiKey(value);
                      setFormError(null);
                    }}
                    placeholder={
                      savedCloud
                        ? "已保存密钥；留空则保持不变"
                        : protocol === "custom"
                          ? "免鉴权端点可留空"
                          : undefined
                    }
                  />
                </AuthField>

                {protocol === "azure-openai" ? (
                  <>
                    <AuthField label="API Version" htmlFor="onboarding-azure-version">
                      <Input
                        id="onboarding-azure-version"
                        value={apiVersion}
                        onChange={(e) => setApiVersion(e.target.value)}
                        placeholder="2024-08-01-preview"
                      />
                    </AuthField>
                    <AuthField
                      label="Deployment"
                      htmlFor="onboarding-azure-deployment"
                      action={<span className="text-muted-foreground">选填</span>}
                    >
                      <Input
                        id="onboarding-azure-deployment"
                        value={deploymentId}
                        onChange={(e) => setDeploymentId(e.target.value)}
                        placeholder="gpt-4o"
                      />
                    </AuthField>
                  </>
                ) : null}

                {protocol === "custom" || protocol === "azure-openai" ? (
                  <AuthField label="Base URL" htmlFor="onboarding-base-url">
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
                  </AuthField>
                ) : (
                  <OnboardingAdvanced>
                    <AuthField label="Base URL" htmlFor="onboarding-base-url" hint="只有使用代理或私有部署时需要修改。">
                      <Input
                        id="onboarding-base-url"
                        value={baseUrl}
                        onChange={(event) => setBaseUrl(event.target.value)}
                        placeholder={defaultBaseUrlFor(protocol, region)}
                        autoComplete="url"
                      />
                    </AuthField>
                  </OnboardingAdvanced>
                )}

                {actionRow(savedCloud ? "更新并读取模型" : "连接并读取模型")}
              </form>

              {upstream && savedCloud ? (
                <UpstreamModelSetup
                  upstreamId={upstream.id}
                  protocol={upstream.protocol}
                  autoSync={syncKey > 0}
                  syncKey={syncKey}
                  variant="onboarding"
                  confirmLabel="设为默认模型并继续"
                  onReady={(model) => handleModelReady(model, upstream)}
                />
              ) : null}
            </>
          ) : null}

          {tab === "local" ? (
            <>
              <form
                className="flex max-w-[28rem] flex-col gap-4"
                onSubmit={(event) => {
                  event.preventDefault();
                  void saveCloudOrLocal("local");
                }}
              >
                <AuthField
                  label="Ollama 兼容地址"
                  htmlFor="onboarding-local-url"
                  action={
                    <button
                      type="button"
                      onClick={() => setLocalUrl("http://host.docker.internal:11434/v1")}
                      className={authQuietLinkClass}
                    >
                      填入 Docker 宿主机地址
                    </button>
                  }
                >
                  <Input
                    id="onboarding-local-url"
                    value={localUrl}
                    onChange={(e) => {
                      setLocalUrl(e.target.value);
                      setFormError(null);
                    }}
                    placeholder="http://127.0.0.1:11434/v1"
                  />
                </AuthField>

                <AuthField
                  label="访问令牌"
                  htmlFor="onboarding-local-key"
                  action={<span className="text-muted-foreground">选填</span>}
                >
                  <Input
                    id="onboarding-local-key"
                    type="password"
                    value={localApiKey}
                    onChange={(e) => setLocalApiKey(e.target.value)}
                    autoComplete="new-password"
                  />
                </AuthField>

                {actionRow("连接并读取模型")}
              </form>

              {upstream && upstream.protocol === "ollama" ? (
                <UpstreamModelSetup
                  upstreamId={upstream.id}
                  protocol="ollama"
                  autoSync={syncKey > 0}
                  syncKey={syncKey}
                  variant="onboarding"
                  confirmLabel="设为默认模型并继续"
                  onReady={(model) => handleModelReady(model, upstream)}
                />
              ) : null}
            </>
          ) : null}

          {tab === "subscription" ? (
            <>
              <ChoiceList
                label="订阅登录渠道"
                value={selectedSubProtocol}
                onChange={(value) => {
                  setSelectedSubProtocol(value);
                  setFormError(null);
                }}
                options={subscriptionProtocols.map((item) => ({
                  value: item.protocol,
                  title: item.name,
                  meta: SUBSCRIPTION_METHODS[item.protocol] ?? "账号授权",
                }))}
              />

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
                actionRow("开始授权", () => void ensureSubscriptionUpstream(selectedSubProtocol))
              )}

              {subUpstream &&
              subUpstream.protocol === selectedSubProtocol &&
              subUpstream.auth?.loggedIn ? (
                <UpstreamModelSetup
                  upstreamId={subUpstream.id}
                  protocol={subUpstream.protocol}
                  autoSync={syncKey > 0}
                  syncKey={syncKey}
                  variant="onboarding"
                  confirmLabel="设为默认模型并继续"
                  onReady={(model) => handleModelReady(model, subUpstream)}
                />
              ) : null}
            </>
          ) : null}
        </>
      )}

      <OnboardingNav
        disabled={disabled}
        onSkip={!configured ? onSkipProvider : undefined}
        next={{
          label: "下一步",
          disabled: !configured,
          onClick: () => onConfigured({ upstream, modelLabel }),
        }}
      />
    </div>
  );
}
