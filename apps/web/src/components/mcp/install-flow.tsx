"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { McpAuthFields, McpConnectionError, type HeaderPreset } from "./connection-fields";
import { api } from "@/lib/api";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import {
  type McpAuthMode,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import {
  humanizeMcpAuthError,
  listenMcpOauthCallback,
  navigateOauthTab,
  openOauthAuthorizeTab,
  prepareOauthTab,
  startUpstreamOauth,
  verifyUpstreamOauth,
} from "@/lib/mcp-oauth";
import {
  resolveMcpProviderAuthHint,
} from "@/lib/plugins";
import {
  SpaceTargetPicker,
  resolveSpaceIds,
  type SpaceTargetValue,
} from "@/components/space-target-picker";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { cn } from "@/lib/utils";

export type McpTargetScope =
  | { kind: "tenant"; label?: string }
  | { kind: "space"; spaceId: string; label?: string }
  | { kind: "agent"; agentId: string; spaceId: string; label?: string };

export type McpInstallPhase =
  | "idle"
  | "creating"
  | "awaiting_oauth"
  | "verifying"
  | "done"
  | "error";

type InstallResult = {
  instanceId: string;
  slug: string;
  authRequired?: boolean;
};

type McpInstallFlowProps = {
  config: UnifiedMcpConfig;
  onComplete?: (result: InstallResult) => void;
  onPhaseChange?: (phase: McpInstallPhase) => void;
  className?: string;
  hasPreviewPicker?: boolean;
  spaces?: SpaceItem[];
  defaultSpaceIds?: string[];
  targetScope?: McpTargetScope;
  /** Shows 取消 before the primary action. */
  onCancel?: () => void;
};

export function McpInstallFlow({
  config: initial,
  onComplete,
  onPhaseChange,
  className,
  hasPreviewPicker,
  spaces: spacesProp,
  defaultSpaceIds,
  targetScope,
  onCancel,
}: McpInstallFlowProps) {
  const idPrefix = useId();
  const [config] = useState(initial);
  const providerHint = useMemo(
    () =>
      resolveMcpProviderAuthHint({
        id: initial.id,
        name: initial.name,
        url: initial.mcpUrl,
        docsUrl: initial.docsUrl,
      }),
    [initial.id, initial.name, initial.mcpUrl, initial.docsUrl],
  );

  const [authMode, setAuthMode] = useState<McpAuthMode>(() => {
    if (initial.kind !== "http") return "none";
    if (initial.auth === "none") return "none";
    if (initial.auth === "apiKey") return "apiKey";
    if (providerHint.preferApiKeyDefault && initial.oauth?.allowPatFallback) {
      return "apiKey";
    }
    return "oauth";
  });

  const [apiKeyValue, setApiKeyValue] = useState(initial.apiKey ?? "");
  const [headerPreset, setHeaderPreset] = useState<HeaderPreset>(() => {
    const h = (initial.headerName ?? "Authorization").trim();
    if (!h || h.toLowerCase() === "authorization") return "bearer";
    if (h.toLowerCase() === "x-api-key") return "x-api-key";
    return "custom";
  });
  const [customHeaderName, setCustomHeaderName] = useState(
    initial.headerName &&
      initial.headerName.toLowerCase() !== "authorization" &&
      initial.headerName.toLowerCase() !== "x-api-key"
      ? initial.headerName
      : "",
  );

  const [envValues, setEnvValues] = useState<Record<string, string>>(() => {
    const env: Record<string, string> = { ...(initial.env ?? {}) };
    for (const h of initial.envHints ?? []) {
      if (env[h.name] == null) env[h.name] = h.default ?? "";
    }
    return env;
  });

  const [phase, setPhaseState] = useState<McpInstallPhase>("idle");
  const setPhase = useCallback(
    (next: McpInstallPhase) => {
      setPhaseState(next);
      onPhaseChange?.(next);
    },
    [onPhaseChange],
  );

  const [error, setError] = useState<string | null>(null);
  const [instanceId, setInstanceId] = useState<string | null>(null);
  const [instanceSlug, setInstanceSlug] = useState<string>(initial.name);
  const [spaces, setSpaces] = useState<SpaceItem[]>(spacesProp ?? []);
  const [spaceTarget, setSpaceTarget] = useState<SpaceTargetValue>(() => ({
    all: false,
    spaceIds: defaultSpaceIds ?? [],
  }));
  const spaceTargetRef = useRef(spaceTarget);
  spaceTargetRef.current = spaceTarget;
  const spacesRef = useRef(spaces);
  spacesRef.current = spaces;
  const targetScopeRef = useRef(targetScope);
  targetScopeRef.current = targetScope;

  const [sharedOauth, setSharedOauth] = useState<{
    ready: boolean;
    connectorRef?: string | null;
    connectorName?: string;
    source?: string;
  } | null>(null);
  const [showByo, setShowByo] = useState(
    () =>
      initial.oauth?.tier === "B" && !initial.oauth?.allowPatFallback,
  );
  const [byoClientId, setByoClientId] = useState("");
  const [byoClientSecret, setByoClientSecret] = useState("");
  const [redirectUri, setRedirectUri] = useState<string | null>(null);
  const unsubRef = useRef<(() => void) | null>(null);

  const oauthConnectorRef =
    sharedOauth?.connectorRef || config.oauth?.providerId || undefined;

  function effectiveHeaderName(): string {
    if (headerPreset === "bearer") return "Authorization";
    if (headerPreset === "x-api-key") return "X-API-Key";
    return customHeaderName.trim() || "Authorization";
  }

  function oauthClientPayload() {
    return {
      mcpUrl: config.mcpUrl?.trim() || undefined,
      oauthClientId: byoClientId.trim() || undefined,
      oauthClientSecret: byoClientSecret.trim() || undefined,
      oauthConnectorRef,
    };
  }

  useEffect(() => () => unsubRef.current?.(), []);

  useEffect(() => {
    if (spacesProp) {
      setSpaces(spacesProp);
      return;
    }
    let cancelled = false;
    void fetchSpaces()
      .then((list) => {
        if (!cancelled) setSpaces(list);
      })
      .catch(() => {
        /* ignore */
      });
    return () => {
      cancelled = true;
    };
  }, [spacesProp]);

  useEffect(() => {
    if (config.kind !== "http") return;
    void api<{ redirectUri?: string }>("/api/mcp/oauth-redirect-uri")
      .then((res) => {
        if (res.redirectUri) setRedirectUri(res.redirectUri);
      })
      .catch(() => {
        /* ignore */
      });
  }, [config.kind]);

  useEffect(() => {
    if (config.kind !== "http" || authMode !== "oauth") return;
    const mcpUrl = config.mcpUrl?.trim() ?? "";
    const connectorRef = config.oauth?.providerId?.trim() ?? "";
    if (!mcpUrl && !connectorRef) return;
    const qs = new URLSearchParams();
    if (mcpUrl) qs.set("mcpUrl", mcpUrl);
    if (connectorRef) qs.set("connectorRef", connectorRef);
    let cancelled = false;
    void api<{
      ready: boolean;
      connectorRef?: string | null;
      connectorName?: string;
      source?: string;
    }>(`/api/connectors/shared-oauth?${qs.toString()}`)
      .then((peek) => {
        if (cancelled) return;
        setSharedOauth(peek);
        if (peek.ready && config.oauth?.tier === "B") setShowByo(false);
      })
      .catch(() => {
        /* ignore */
      });
    return () => {
      cancelled = true;
    };
  }, [config.kind, authMode, config.mcpUrl, config.oauth?.providerId, config.oauth?.tier]);

  async function bindSpaces(id: string) {
    const scoped = targetScopeRef.current;
    if (scoped) {
      if (scoped.kind === "tenant" || scoped.kind === "agent") {
        return;
      }
      if (scoped.spaceId) {
        await api(`/api/spaces/${scoped.spaceId}/bindings`, {
          method: "POST",
          json: { instanceId: id },
        }).catch(() => undefined);
      }
      return;
    }

    let list = spacesRef.current;
    if (spaceTargetRef.current.all && !list.length) {
      try {
        list = await fetchSpaces();
        setSpaces(list);
        spacesRef.current = list;
      } catch {
        /* ignore */
      }
    }
    const ids = resolveSpaceIds(spaceTargetRef.current, list);
    if (!ids.length) return;
    await Promise.all(
      ids.map((spaceId) =>
        api(`/api/spaces/${spaceId}/bindings`, {
          method: "POST",
          json: { instanceId: id },
        }).catch(() => undefined),
      ),
    );
  }

  function installSpacePayload() {
    const scoped = targetScopeRef.current;
    if (scoped) {
      if (scoped.kind === "tenant") {
        if (config.kind === "stdio") {
          throw new Error("请切换到空间或 Agent 安装本地服务。");
        }
        return { all: false as const, installScope: "tenant" as const };
      }
      if (scoped.kind === "agent") {
        if (!scoped.agentId || !scoped.spaceId) {
          throw new Error("请选择目标 Agent 与所属空间");
        }
        return {
          all: false as const,
          installScope: "agent" as const,
          agentId: scoped.agentId,
          spaceId: scoped.spaceId,
        };
      }
      if (!scoped.spaceId) throw new Error("请选择所属空间");
      return {
        all: false as const,
        installScope: "space" as const,
        spaceId: scoped.spaceId,
        spaceIds: [scoped.spaceId],
      };
    }

    const ids = resolveSpaceIds(spaceTargetRef.current, spacesRef.current);
    if (!ids.length) throw new Error("请选择所属空间");
    if (config.kind === "stdio" && ids.length !== 1) {
      throw new Error("本地服务只能安装到一个空间。");
    }
    if (ids.length !== 1) {
      throw new Error("请选择一个空间，安装后可再关联其他空间。");
    }
    return { all: false as const, spaceId: ids[0], spaceIds: ids };
  }

  async function finishInstall(result: InstallResult) {
    await bindSpaces(result.instanceId);
    setPhase("done");
    onComplete?.(result);
  }

  const busy = phase !== "idle" && phase !== "done" && phase !== "error";
  const isStdio = config.kind === "stdio";

  const finishOauth = useCallback(
    async (id: string) => {
      setPhase("verifying");
      try {
        await verifyUpstreamOauth(id).catch(() => undefined);
        await api(`/api/instances/${encodeURIComponent(id)}/start`, {
          method: "POST",
        });
        await bindSpaces(id);
        setPhase("done");
        toast.success(`已授权并启用 ${config.name}`);
        onComplete?.({ instanceId: id, slug: instanceSlug || config.name });
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
        setPhase("error");
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [config.name, instanceSlug, onComplete, setPhase],
  );

  const beginOauthWait = useCallback(
    (id: string, authorizeUrl: string, preparedTab?: Window | null) => {
      setPhase("awaiting_oauth");
      setInstanceId(id);
      unsubRef.current?.();
      unsubRef.current = listenMcpOauthCallback((msg) => {
        if (msg.instanceId && msg.instanceId !== id) return;
        if (!msg.ok) {
          setError(msg.error || "OAuth 授权未完成");
          setPhase("error");
          return;
        }
        void finishOauth(msg.instanceId || id);
      });
      if (preparedTab) navigateOauthTab(preparedTab, authorizeUrl);
      else openOauthAuthorizeTab(authorizeUrl);
    },
    [finishOauth],
  );

  async function installFromStore() {
    const meta = config.storeMeta;
    if (!meta) throw new Error("安装信息不完整，请重新选择服务。");

    if (meta.prefer === "http" && authMode === "apiKey") {
      await installHttpWithMode("apiKey");
      return;
    }

    setPhase("creating");
    const res = await api<{
      instance: { id: string; slug: string };
      started: boolean;
      startError?: string;
      authRequired?: boolean;
    }>("/api/mcp/store/install", {
      method: "POST",
      json: {
        name: meta.registryName,
        store: meta.storeId,
        prefer: meta.prefer,
        remoteUrl: meta.remoteUrl,
        packageIndex: meta.packageIndex,
        env: envValues,
        displayName: config.name,
        start: meta.prefer !== "http" || authMode === "none",
        ...installSpacePayload(),
      },
    });
    setInstanceId(res.instance.id);
    setInstanceSlug(res.instance.slug);

    if ((res.authRequired || authMode === "oauth") && meta.prefer === "http") {
      const preparedTab = prepareOauthTab();
      try {
        const { authorizeUrl } = await startUpstreamOauth(
          res.instance.id,
          oauthClientPayload(),
        );
        beginOauthWait(res.instance.id, authorizeUrl, preparedTab);
        return;
      } catch (err) {
        if (preparedTab && !preparedTab.closed) preparedTab.close();
        throw err;
      }
    }

    if (!res.started && res.startError) {
      throw new Error(res.startError);
    }
    toast.success(`已安装并启用 ${config.name}`);
    await finishInstall({ instanceId: res.instance.id, slug: res.instance.slug });
  }

  async function installStdioDirect() {
    if (!config.command?.trim()) throw new Error("缺少启动命令");
    setPhase("creating");
    if (instanceId) {
      await api(`/api/instances/${encodeURIComponent(instanceId)}`, {
        method: "PATCH",
        json: {
          config: {
            command: config.command,
            args: config.args ?? [],
            env: envValues,
            workingDir: config.workingDir ?? "/data",
            packageManager: config.packageManager ?? "npm",
          },
        },
      });
      await api(`/api/instances/${encodeURIComponent(instanceId)}/start`, {
        method: "POST",
      });
      toast.success(`已启动 ${config.name}`);
      await finishInstall({ instanceId, slug: instanceSlug });
      return;
    }

    const res = await api<{
      instance: { id: string; slug: string };
      started?: boolean;
      startError?: string;
    }>("/api/mcp/import-stdio", {
      method: "POST",
      json: {
        name: config.name,
        command: config.command,
        args: config.args ?? [],
        env: envValues,
        image: config.image,
        workingDir: config.workingDir ?? "/data",
        packageManager: config.packageManager ?? "npm",
        start: true,
        ...installSpacePayload(),
      },
    });
    setInstanceId(res.instance.id);
    setInstanceSlug(res.instance.slug);
    if (!res.started && res.startError) {
      throw new Error(res.startError);
    }
    toast.success(`已安装并启动 ${config.name}`);
    await finishInstall({ instanceId: res.instance.id, slug: res.instance.slug });
  }

  async function installOauth() {
    setError(null);
    const preparedTab = prepareOauthTab();
    setPhase("creating");
    try {
      // 若当前会话已创建过实例（例如刚重试或从密钥页切回），直接复用该实例发起授权，绝不产生重复残留项
      if (instanceId) {
        const { authorizeUrl } = await startUpstreamOauth(
          instanceId,
          oauthClientPayload(),
        );
        beginOauthWait(instanceId, authorizeUrl, preparedTab);
        return;
      }

      const res = await api<{
        instance: { id: string; slug: string };
        oauth?: {
          ok: boolean;
          authorizeUrl?: string;
          error?: string;
          needsPatFallback?: boolean;
          needsByoClient?: boolean;
          redirectUri?: string;
        };
      }>("/api/mcp/import", {
        method: "POST",
        json: {
          ...oauthClientPayload(),
          mcpUrl: config.mcpUrl!.trim(),
          name: config.name,
          authMode: "oauth",
          start: false,
          ...installSpacePayload(),
        },
      });
      setInstanceId(res.instance.id);
      setInstanceSlug(res.instance.slug);
      if (res.oauth?.redirectUri) setRedirectUri(res.oauth.redirectUri);

      if (res.oauth?.ok && res.oauth.authorizeUrl) {
        beginOauthWait(res.instance.id, res.oauth.authorizeUrl, preparedTab);
        return;
      }

      // 兼容旧版服务端未在 /api/mcp/import 内直接返回 authorizeUrl 的情况：立即二次调用 /api/mcp/upstream-oauth/start
      try {
        const { authorizeUrl } = await startUpstreamOauth(
          res.instance.id,
          oauthClientPayload(),
        );
        beginOauthWait(res.instance.id, authorizeUrl, preparedTab);
        return;
      } catch (startErr) {
        if (preparedTab && !preparedTab.closed) preparedTab.close();
        const rawMsg =
          startErr instanceof Error ? startErr.message : String(startErr);
        setError(humanizeMcpAuthError(rawMsg));
        setPhase("error");
        if (/Client ID|不支持自动/i.test(rawMsg)) {
          setShowByo(true);
        }
      }
    } catch (err) {
      if (preparedTab && !preparedTab.closed) preparedTab.close();
      const msg = err instanceof Error ? err.message : String(err);
      setError(humanizeMcpAuthError(msg));
      setPhase("error");
    }
  }

  async function installHttpWithMode(mode: "apiKey" | "none") {
    const cleanKey = apiKeyValue.trim();
    if (mode === "apiKey" && !cleanKey) {
      setError("请先填写 API Key 或访问令牌");
      return;
    }
    const headerName = effectiveHeaderName();
    setPhase("creating");

    // 若本弹窗已创建过实例（例如 OAuth 未完成改填 API Key），直接更新并启动现有实例
    if (instanceId) {
      const patchConfig: Record<string, unknown> = {
        url: config.mcpUrl!.trim(),
        headerName,
      };
      if (mode === "apiKey") {
        if (headerName.toLowerCase() === "authorization") {
          const stripped = cleanKey.replace(/^Bearer\s+/i, "").trim();
          patchConfig.token = stripped;
          patchConfig.apiKey = stripped;
        } else {
          patchConfig.headers = { [headerName]: cleanKey };
        }
      }
      await api(`/api/instances/${encodeURIComponent(instanceId)}`, {
        method: "PATCH",
        json: { config: patchConfig },
      });
      await api(`/api/instances/${encodeURIComponent(instanceId)}/start`, {
        method: "POST",
      });
      toast.success(`已配置并启用 ${config.name}`);
      await finishInstall({ instanceId, slug: instanceSlug });
      return;
    }

    const res = await api<{
      instance: { id: string; slug: string };
      started?: boolean;
      startError?: string;
    }>("/api/mcp/import", {
      method: "POST",
      json: {
        mcpUrl: config.mcpUrl!.trim(),
        name: config.name,
        authMode: mode,
        apiKey: mode === "apiKey" ? cleanKey : "",
        headerName,
        start: true,
        ...installSpacePayload(),
      },
    });
    setInstanceId(res.instance.id);
    setInstanceSlug(res.instance.slug);

    if (!res.started && res.startError) {
      throw new Error(res.startError);
    }
    toast.success(`已安装并启用 ${config.name}`);
    await finishInstall({ instanceId: res.instance.id, slug: res.instance.slug });
  }

  async function startInstall() {
    setError(null);
    try {
      if (isStdio) {
        if (config.source === "store" && config.storeMeta && !instanceId) {
          await installFromStore();
        } else {
          await installStdioDirect();
        }
        return;
      }
      if (config.source === "store" && config.storeMeta && !instanceId && authMode !== "apiKey") {
        await installFromStore();
        return;
      }
      if (authMode === "oauth") {
        await installOauth();
        return;
      }
      await installHttpWithMode(authMode === "apiKey" ? "apiKey" : "none");
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      setPhase("error");
    }
  }

  const envHints = config.envHints ?? [];
  const editable = phase === "idle" || phase === "error";
  const showForm = editable || phase === "creating";
  const modes: McpAuthMode[] = config.auth === "none" && config.source === "curated"
    ? ["none", "apiKey"]
    : config.source === "custom" ? ["none", "apiKey", "oauth"] : ["apiKey", "oauth"];
  const invalidTarget = targetScope
    ? targetScope.kind === "tenant"
      ? isStdio
      : targetScope.kind === "agent"
        ? !targetScope.agentId || !targetScope.spaceId
        : !targetScope.spaceId
    : spaces.length > 0 && resolveSpaceIds(spaceTarget, spaces).length === 0;
  const endpoint = isStdio
    ? [config.command, ...(config.args ?? [])].join(" ").trim()
    : config.mcpUrl;
  const primaryLabel = authMode === "oauth"
    ? instanceId ? "重新授权" : "安装并授权"
    : instanceId ? "重试连接" : "安装并启用";
  const missingInput = isStdio
    ? envHints.some((hint) => hint.isRequired && !envValues[hint.name]?.trim())
    : authMode === "apiKey" && (!apiKeyValue.trim() || (headerPreset === "custom" && !customHeaderName.trim()));

  function envField(hint: (typeof envHints)[number]) {
    const fieldId = `${idPrefix}-env-${hint.name}`;
    return (
      <Field key={hint.name}>
        <FieldLabel htmlFor={fieldId}>{hint.name}{hint.isRequired ? "（必填）" : ""}</FieldLabel>
        <Input
          id={fieldId}
          type={hint.isSecret || /key|secret|token|password|credential/i.test(hint.name) ? "password" : "text"}
          autoComplete="off"
          required={hint.isRequired}
          value={envValues[hint.name] ?? ""}
          onChange={(e) => setEnvValues((prev) => ({ ...prev, [hint.name]: e.target.value }))}
        />
        {hint.description ? <FieldDescription>{hint.description}</FieldDescription> : null}
      </Field>
    );
  }
  const requiredEnv = envHints.filter((hint) => hint.isRequired);
  const optionalEnv = envHints.filter((hint) => !hint.isRequired);

  const cancelButton = onCancel ? (
    <Button variant="secondary" onClick={onCancel}>取消</Button>
  ) : null;

  return (
    <div className={cn("flex min-w-0 flex-col gap-6 wrap-anywhere", className)}>
      {showForm ? (
        <fieldset disabled={busy} className="m-0 flex min-w-0 flex-col gap-4 border-0 p-0">
          {!hasPreviewPicker && endpoint ? (
            <p className="font-mono text-caption text-muted-foreground">{safeConnectionText(endpoint)}</p>
          ) : null}
          {targetScope ? (
            <p className="text-body">
              {targetScope.kind === "tenant"
                ? isStdio ? "请切换到空间或 Agent 安装本地服务。" : "安装到团队，所有空间和 Agent 均可使用。"
                : targetScope.kind === "agent"
                  ? `安装到 Agent「${targetScope.label || "当前 Agent"}」`
                  : `安装到空间「${targetScope.label || "当前空间"}」`}
            </p>
          ) : (
            <SpaceTargetPicker spaces={spaces} value={spaceTarget} onChange={setSpaceTarget} disabled={busy} />
          )}
          {invalidTarget && targetScope && targetScope.kind !== "tenant" ? (
            <p role="alert" className="text-body text-destructive">请先选择{targetScope.kind === "agent" ? "有所属空间的 Agent" : "空间"}。</p>
          ) : null}
          {isStdio ? (
            <>
              {requiredEnv.map(envField)}
              {optionalEnv.length ? (
                <Accordion type="single" collapsible className="-mx-3 w-auto max-w-none">
                  <AccordionItem value="advanced" highlight="trigger">
                    <AccordionTrigger>高级</AccordionTrigger>
                    <AccordionContent>
                      <div className="flex flex-col gap-4 pt-2 text-foreground">{optionalEnv.map(envField)}</div>
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              ) : null}
            </>
          ) : (
            <McpAuthFields
              modes={modes}
              mode={authMode}
              onModeChange={(next) => { setAuthMode(next); setError(null); }}
              disabled={busy}
              hint={providerHint}
              apiKey={apiKeyValue}
              onKeyChange={setApiKeyValue}
              header={headerPreset}
              onHeaderChange={setHeaderPreset}
              customHeader={customHeaderName}
              onCustomHeaderChange={setCustomHeaderName}
              ownClient={showByo}
              onOwnClientChange={setShowByo}
              redirectUri={redirectUri}
              clientId={byoClientId}
              onClientIdChange={setByoClientId}
              clientSecret={byoClientSecret}
              onClientSecretChange={setByoClientSecret}
            />
          )}
        </fieldset>
      ) : (
        <p role="status" className="text-body">
          {phase === "awaiting_oauth" ? "请在新打开的页面完成授权，完成后这里会自动继续。"
            : phase === "verifying" ? "正在验证授权…"
              : "已启用。"}
        </p>
      )}

      <div className="flex flex-col gap-2">
        {phase === "awaiting_oauth" ? (
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button variant="ghost" className="mr-auto" onClick={() => {
              unsubRef.current?.();
              setPhase("idle");
              setAuthMode("apiKey");
            }}>改用 API Key</Button>
            {cancelButton}
            <Button onClick={() => void installOauth()}>重新打开授权页</Button>
          </div>
        ) : phase !== "done" ? (
          <div className="flex flex-wrap items-center justify-end gap-2">
            {config.docsUrl && (authMode !== "apiKey" || config.docsUrl !== providerHint.keyPortalUrl) ? (
              <a className="mr-auto text-caption text-muted-foreground underline underline-offset-4 hover:text-foreground" href={config.docsUrl} target="_blank" rel="noreferrer">接入文档</a>
            ) : null}
            {cancelButton}
            <Button
              loading={busy}
              disabled={invalidTarget || missingInput}
              onClick={() => void startInstall()}
            >
              {primaryLabel}
            </Button>
          </div>
        ) : null}
        {error && editable ? (
          <div className="text-right">
            <McpConnectionError error={error} secrets={[apiKeyValue, byoClientSecret, ...Object.values(envValues)]} />
          </div>
        ) : null}
      </div>
    </div>
  );
}
