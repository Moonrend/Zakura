"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import {
  AlertCircle,
  Check,
  ChevronDown,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  Package,
  ShieldCheck,
} from "lucide-react";
import { api } from "@/lib/api";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import {
  kindLabel,
  packageManagerLabel,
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
  diagnoseMcpError,
  resolveMcpProviderAuthHint,
} from "@/lib/plugins";
import {
  SpaceTargetPicker,
  resolveSpaceIds,
  type SpaceTargetValue,
} from "@/components/space-target-picker";
import { ProgressLinear } from "@/components/ui/progress-linear";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import { subscribePlatformEvents } from "@/lib/platform-events";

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

type HeaderPreset = "bearer" | "x-api-key" | "custom";

type McpInstallFlowProps = {
  config: UnifiedMcpConfig;
  onComplete?: (result: InstallResult) => void;
  onPhaseChange?: (phase: McpInstallPhase) => void;
  className?: string;
  hideProgress?: boolean;
  spaces?: SpaceItem[];
  defaultSpaceIds?: string[];
  targetScope?: McpTargetScope;
};

export function McpInstallFlow({
  config: initial,
  onComplete,
  onPhaseChange,
  className,
  hideProgress = false,
  spaces: spacesProp,
  defaultSpaceIds,
  targetScope,
}: McpInstallFlowProps) {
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
  const [showKeyPlain, setShowKeyPlain] = useState(false);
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
  const [showHeaderOptions, setShowHeaderOptions] = useState(false);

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
  const [showRawError, setShowRawError] = useState(false);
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
  const [copiedRedirect, setCopiedRedirect] = useState(false);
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
    if (config.kind !== "http" || config.auth !== "oauth") return;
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
        if (peek.ready) setShowByo(false);
      })
      .catch(() => {
        /* ignore */
      });
    return () => {
      cancelled = true;
    };
  }, [config.kind, config.auth, config.mcpUrl, config.oauth?.providerId]);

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
          throw new Error("Stdio 本地容器服务需切换至具体 Space 或 Agent 安装");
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
      throw new Error("Stdio MCP 必须只属于一个空间，运行在该空间的服务器电脑上");
    }
    if (ids.length !== 1) {
      throw new Error("请选择一个所属空间，远程 MCP 可在安装后显式绑定其他空间");
    }
    return { all: false as const, spaceId: ids[0], spaceIds: ids };
  }

  async function finishInstall(result: InstallResult) {
    await bindSpaces(result.instanceId);
    setPhase("done");
    onComplete?.(result);
  }

  const busy = phase !== "idle" && phase !== "done" && phase !== "error";
  const [progressLines, setProgressLines] = useState<
    Array<{ message: string; level: string }>
  >([]);

  useEffect(() => {
    if (phase === "creating") setProgressLines([]);
  }, [phase]);

  useEffect(() => {
    if (!busy) return;
    return subscribePlatformEvents((ev) => {
      if (ev.type !== "mcp_progress") return;
      if (instanceId && ev.instanceId !== instanceId) return;
      setProgressLines((prev) => [
        ...prev.slice(-6),
        { message: ev.message, level: ev.level },
      ]);
    });
  }, [busy, instanceId]);

  const isStdio = config.kind === "stdio";

  const pct = useMemo(() => {
    switch (phase) {
      case "creating":
        return 35;
      case "awaiting_oauth":
        return null;
      case "verifying":
        return 80;
      case "done":
        return 100;
      case "error":
        return 100;
      default:
        return 0;
    }
  }, [phase]);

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
          toast.error(msg.error || "OAuth 授权未完成");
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
    if (!meta) throw new Error("缺少商店安装元数据");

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
      toast.error("请先填写 API Key 或访问令牌");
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
    setShowRawError(false);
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

  function copyRedirectUri() {
    if (!redirectUri) return;
    void navigator.clipboard?.writeText(redirectUri);
    setCopiedRedirect(true);
    setTimeout(() => setCopiedRedirect(false), 1800);
  }

  const envHints = config.envHints ?? [];
  const diagnosis = useMemo(
    () => diagnoseMcpError(error, config.docsUrl),
    [error, config.docsUrl],
  );

  const authTabs: Array<{ id: McpAuthMode; label: string }> = useMemo(() => {
    if (isStdio) return [];
    if (config.auth === "none" && config.source === "curated") {
      return [
        { id: "none", label: "免鉴权直连" },
        { id: "apiKey", label: "API Key / 令牌（可选）" },
      ];
    }
    return [
      { id: "apiKey", label: "API Key / 令牌" },
      { id: "oauth", label: "OAuth 账号授权" },
      ...(config.source === "custom"
        ? ([{ id: "none", label: "无需鉴权" }] as const)
        : []),
    ];
  }, [isStdio, config.auth, config.source]);

  return (
    <div className={cn("relative", className)}>
      {!hideProgress && (busy || phase === "done" || phase === "error") ? (
        <div className="absolute inset-x-0 -top-1 z-10">
          <ProgressLinear
            flush
            value={pct}
            indeterminate={
              phase === "awaiting_oauth" || (phase === "creating" && isStdio)
            }
            barClassName={cn(phase === "error" && "bg-destructive")}
          />
        </div>
      ) : null}

      <div className="space-y-4 pt-0.5">
        {/* Endpoint / Command Summary */}
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-2/70 px-3 py-2 ring-1 ring-border/55 dark:bg-surface-3/60">
          <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted-foreground">
            {isStdio
              ? `${config.command ?? ""} ${(config.args ?? []).join(" ")}`.trim()
              : config.mcpUrl}
          </code>
          <div className="flex shrink-0 items-center gap-1.5">
            <Badge variant="secondary" className="text-[10px]">
              {isStdio
                ? packageManagerLabel(config.packageManager)
                : kindLabel(config.kind)}
            </Badge>
            {config.docsUrl ? (
              <a
                href={config.docsUrl}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-0.5 text-[11px] text-muted-foreground transition-colors hover:text-foreground"
              >
                文档
                <ExternalLink className="size-3" />
              </a>
            ) : null}
          </div>
        </div>

        {/* Stdio Environment Hints */}
        {isStdio && envHints.length > 0 && (phase === "idle" || phase === "error") ? (
          <div className="space-y-2.5 rounded-xl bg-surface-2/55 p-3.5 ring-1 ring-border/55 dark:bg-surface-3/45">
            {envHints.map((h) => (
              <div key={h.name} className="space-y-1">
                <Label className="text-xs">
                  {h.name}
                  {h.isRequired ? (
                    <span className="ml-0.5 text-destructive">*</span>
                  ) : null}
                </Label>
                {h.description ? (
                  <p className="text-[11px] text-muted-foreground">
                    {h.description}
                  </p>
                ) : null}
                <Input
                  type={h.isSecret ? "password" : "text"}
                  value={envValues[h.name] ?? ""}
                  onChange={(e) =>
                    setEnvValues((prev) => ({
                      ...prev,
                      [h.name]: e.target.value,
                    }))
                  }
                />
              </div>
            ))}
          </div>
        ) : null}

        {/* Human-Friendly HTTP Authentication Selector */}
        {!isStdio && authTabs.length > 0 && (phase === "idle" || phase === "error") ? (
          <div className="space-y-3 rounded-xl bg-surface-2/55 p-3.5 ring-1 ring-border/55 dark:bg-surface-3/45">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-foreground">
                认证方式
              </span>
              {authTabs.length > 1 ? (
                <div className="inline-flex items-center gap-0.5 rounded-lg bg-surface-2 p-0.5 ring-1 ring-border/60 dark:bg-surface-3">
                  {authTabs.map((t) => (
                    <button
                      key={t.id}
                      type="button"
                      onClick={() => {
                        setAuthMode(t.id);
                        setError(null);
                      }}
                      className={cn(
                        "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                        authMode === t.id
                          ? "bg-card text-foreground shadow-surface-1"
                          : "text-muted-foreground hover:text-foreground",
                      )}
                    >
                      {t.label}
                    </button>
                  ))}
                </div>
              ) : null}
            </div>

            {authMode === "apiKey" ? (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Label className="text-xs text-muted-foreground">
                    API Key / 访问令牌
                  </Label>
                  {providerHint.keyPortalUrl ? (
                    <a
                      href={providerHint.keyPortalUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 text-[11px] font-medium text-[#2563eb] hover:underline dark:text-[#6b97ff]"
                    >
                      {providerHint.keyPortalLabel || "获取密钥"}
                      <ExternalLink className="size-3" />
                    </a>
                  ) : null}
                </div>

                <div className="relative">
                  <Input
                    type={showKeyPlain ? "text" : "password"}
                    autoComplete="off"
                    value={apiKeyValue}
                    placeholder={providerHint.keyPlaceholder}
                    onChange={(e) => setApiKeyValue(e.target.value)}
                    className="pr-9 font-mono text-xs"
                  />
                  <button
                    type="button"
                    tabIndex={-1}
                    aria-label={showKeyPlain ? "隐藏密钥" : "显示密钥"}
                    onClick={() => setShowKeyPlain((v) => !v)}
                    className="absolute top-1/2 right-2.5 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                  >
                    {showKeyPlain ? (
                      <EyeOff className="size-3.5" />
                    ) : (
                      <Eye className="size-3.5" />
                    )}
                  </button>
                </div>

                <p className="text-[11px] leading-4 text-muted-foreground">
                  {providerHint.keyTip}
                </p>

                <div>
                  <button
                    type="button"
                    onClick={() => setShowHeaderOptions((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
                  >
                    <ChevronDown
                      className={cn(
                        "size-3 transition-transform",
                        showHeaderOptions && "rotate-180",
                      )}
                    />
                    请求头格式：
                    <span className="font-mono">
                      {headerPreset === "bearer"
                        ? "Authorization: Bearer"
                        : headerPreset === "x-api-key"
                          ? "X-API-Key"
                          : customHeaderName || "自定义"}
                    </span>
                  </button>

                  {showHeaderOptions ? (
                    <div className="mt-2 space-y-2">
                      <div className="flex flex-wrap gap-1.5">
                        {(
                          [
                            { id: "bearer", label: "Bearer 令牌（默认）" },
                            { id: "x-api-key", label: "X-API-Key" },
                            { id: "custom", label: "自定义 Header" },
                          ] as const
                        ).map((opt) => (
                          <button
                            key={opt.id}
                            type="button"
                            onClick={() => setHeaderPreset(opt.id)}
                            className={cn(
                              "rounded-lg px-2.5 py-1 text-[11px] transition-colors",
                              headerPreset === opt.id
                                ? "bg-selected font-medium text-foreground"
                                : "bg-card/80 text-muted-foreground ring-1 ring-border/50 hover:text-foreground",
                            )}
                          >
                            {opt.label}
                          </button>
                        ))}
                      </div>
                      {headerPreset === "custom" ? (
                        <Input
                          value={customHeaderName}
                          onChange={(e) => setCustomHeaderName(e.target.value)}
                          placeholder="例如：Api-Key 或 X-Auth-Token"
                          className="h-8 font-mono text-xs"
                        />
                      ) : null}
                    </div>
                  ) : null}
                </div>
              </div>
            ) : authMode === "oauth" ? (
              <div className="space-y-2.5">
                {sharedOauth?.ready ? (
                  <p className="flex items-start gap-2 text-xs text-muted-foreground">
                    <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-success" />
                    <span>
                      已就绪平台预配的「
                      {sharedOauth.connectorName || sharedOauth.connectorRef}
                      」OAuth 客户端，点击下方按钮在新窗口登录账号即可。
                    </span>
                  </p>
                ) : (
                  <p className="text-xs leading-5 text-muted-foreground">
                    点击下方按钮将在弹窗中打开 {config.name} 官方授权页；系统会自动尝试动态注册客户端（DCR），无需手动配置。
                  </p>
                )}

                <div>
                  <button
                    type="button"
                    onClick={() => setShowByo((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
                  >
                    <ChevronDown
                      className={cn(
                        "size-3 transition-transform",
                        showByo && "rotate-180",
                      )}
                    />
                    高级：使用自备 OAuth 应用（Client ID / Secret）
                  </button>

                  {showByo ? (
                    <div className="mt-2.5 space-y-2.5 border-t border-border/50 pt-2.5">
                      {redirectUri ? (
                        <div className="space-y-1">
                          <Label className="text-[11px] text-muted-foreground">
                            OAuth 回调地址（Redirect URI）
                          </Label>
                          <div className="flex items-center gap-1.5">
                            <code className="min-w-0 flex-1 truncate rounded-lg bg-card px-2.5 py-1.5 font-mono text-[11px] ring-1 ring-border/55">
                              {redirectUri}
                            </code>
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              onClick={copyRedirectUri}
                            >
                              {copiedRedirect ? (
                                <Check className="size-3 text-success" />
                              ) : (
                                <Copy className="size-3" />
                              )}
                              {copiedRedirect ? "已复制" : "复制"}
                            </Button>
                          </div>
                        </div>
                      ) : null}
                      <div className="grid gap-2 sm:grid-cols-2">
                        <div className="space-y-1">
                          <Label className="text-[11px] text-muted-foreground">
                            Client ID
                          </Label>
                          <Input
                            value={byoClientId}
                            placeholder="选填"
                            onChange={(e) => setByoClientId(e.target.value)}
                            autoComplete="off"
                            className="font-mono text-xs"
                          />
                        </div>
                        <div className="space-y-1">
                          <Label className="text-[11px] text-muted-foreground">
                            Client Secret
                          </Label>
                          <Input
                            type="password"
                            value={byoClientSecret}
                            placeholder="选填"
                            onChange={(e) => setByoClientSecret(e.target.value)}
                            autoComplete="off"
                          />
                        </div>
                      </div>
                    </div>
                  ) : null}
                </div>
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                该服务支持公开免鉴权访问，安装后直接连接并拉取可用工具。
              </p>
            )}
          </div>
        ) : null}

        {/* Live Progress Lines */}
        {(busy || phase === "error") && progressLines.length > 0 ? (
          <div className="space-y-0.5 rounded-xl bg-surface-2/70 px-3 py-2 text-[11px] leading-relaxed text-muted-foreground">
            {progressLines.map((l, i) => (
              <div
                key={i}
                className={cn(l.level === "error" && "text-destructive")}
              >
                {l.message}
              </div>
            ))}
          </div>
        ) : null}

        {phase === "awaiting_oauth" ? (
          <div className="rounded-xl bg-surface-2/70 px-3.5 py-3 text-xs text-muted-foreground ring-1 ring-border/55">
            正在等待你在弹出的官方页面中完成账号授权，授权完成后将自动验证并启用服务…
          </div>
        ) : null}

        {phase === "done" ? (
          <p className="flex items-center gap-1.5 text-sm text-success">
            <Check className="size-4" />
            已接入并启用 {config.name}
          </p>
        ) : null}

        {/* Human-Readable Error Card */}
        {diagnosis ? (
          <div className="space-y-1.5 rounded-lg border border-border bg-card px-3.5 py-2.5 text-xs">
            <div className="flex items-start gap-2">
              <AlertCircle className="mt-0.5 size-3.5 shrink-0 text-destructive" />
              <div className="min-w-0 flex-1 space-y-1">
                <p className="font-medium text-destructive">{diagnosis.title}</p>
                <p className="text-[11px] leading-4 text-muted-foreground">
                  {diagnosis.suggestion}
                </p>
                <div className="flex flex-wrap items-center gap-3 pt-0.5">
                  {diagnosis.preferTab === "apiKey" && authMode !== "apiKey" ? (
                    <button
                      type="button"
                      onClick={() => {
                        setAuthMode("apiKey");
                        setError(null);
                      }}
                      className="text-[11px] font-medium underline underline-offset-2"
                    >
                      切换至 API Key / 令牌方式 →
                    </button>
                  ) : null}
                  <button
                    type="button"
                    onClick={() => setShowRawError((v) => !v)}
                    className="text-[11px] opacity-75 hover:opacity-100"
                  >
                    {showRawError ? "收起原始报错" : "查看原始报错"}
                  </button>
                </div>
                {showRawError ? (
                  <pre className="mt-1 max-h-28 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-background/60 p-2 font-mono text-[10px]">
                    {diagnosis.rawDetail}
                  </pre>
                ) : null}
              </div>
            </div>
          </div>
        ) : null}

        {/* Scope Banner */}
        {phase === "idle" || phase === "error" ? (
          targetScope ? (
            targetScope.kind === "tenant" ? (
              isStdio ? (
                <div className="rounded-lg border border-border bg-card px-3 py-2 text-xs text-destructive">
                  Stdio 本地容器服务需切换至具体 Space 或 Agent 安装，无法安装到团队全局。
                </div>
              ) : (
                <div className="rounded-xl bg-surface-2/70 px-3 py-2 text-xs text-muted-foreground">
                  安装范围：
                  <span className="font-medium text-foreground">
                    团队全局（对所有 Space 与 Agent 生效）
                  </span>
                </div>
              )
            ) : targetScope.kind === "agent" ? (
              <div className="rounded-xl bg-surface-2/70 px-3 py-2 text-xs text-muted-foreground">
                安装范围：
                <span className="font-medium text-foreground">
                  Agent「{targetScope.label || "当前 Agent"}」
                </span>
              </div>
            ) : (
              <div className="rounded-xl bg-surface-2/70 px-3 py-2 text-xs text-muted-foreground">
                安装范围：
                <span className="font-medium text-foreground">
                  {targetScope.label || "当前空间"}
                </span>
              </div>
            )
          ) : (
            <SpaceTargetPicker
              spaces={spaces}
              value={spaceTarget}
              onChange={setSpaceTarget}
              disabled={busy}
            />
          )
        ) : null}

        {/* Primary Action Buttons */}
        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          {phase === "awaiting_oauth" ? (
            <>
              {!isStdio ? (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    unsubRef.current?.();
                    setPhase("idle");
                    setAuthMode("apiKey");
                  }}
                >
                  改用 API Key / 令牌
                </Button>
              ) : null}
              <Button
                size="sm"
                variant="outline"
                onClick={() => void installOauth()}
              >
                重新打开授权窗口
              </Button>
            </>
          ) : null}

          {phase === "idle" || phase === "error" ? (
            <Button
              disabled={
                busy ||
                (!isStdio && authMode === "apiKey" && !apiKeyValue.trim()) ||
                (targetScope
                  ? targetScope.kind === "tenant"
                    ? isStdio
                    : targetScope.kind === "agent"
                      ? !targetScope.agentId || !targetScope.spaceId
                      : !targetScope.spaceId
                  : spaces.length > 0 &&
                    resolveSpaceIds(spaceTarget, spaces).length === 0)
              }
              onClick={() => void startInstall()}
            >
              {busy ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : !isStdio && authMode === "oauth" ? (
                <KeyRound className="size-3.5" />
              ) : (
                <Package className="size-3.5" />
              )}
              {!isStdio && authMode === "oauth"
                ? instanceId
                  ? "前往官方页面授权"
                  : "安装并前往授权"
                : !isStdio && authMode === "apiKey"
                  ? instanceId
                    ? "保存密钥并启用"
                    : "安装并启用"
                  : phase === "error"
                    ? "重试安装"
                    : "安装并启用"}
            </Button>
          ) : null}
        </div>
      </div>
    </div>
  );
}
