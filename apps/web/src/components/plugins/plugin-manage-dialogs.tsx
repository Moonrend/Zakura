"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import {
  McpAuthFields,
  McpConnectionError,
  type HeaderPreset,
} from "@/components/mcp/connection-fields";
import { api } from "@/lib/api";
import {
  listenMcpOauthCallback,
  navigateOauthTab,
  prepareOauthTab,
  startUpstreamOauth,
  verifyUpstreamOauth,
} from "@/lib/mcp-oauth";
import type { McpAuthMode, McpToolPermissionState } from "@/lib/mcp-config";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { ListSkeleton } from "@/components/plugins/plugin-row-card";
import {
  EmptyState,
  ListGroup,
  PageHeader,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
  switchLabelHidden,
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
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import {
  McpToolIcon,
  ToolExposureSelect,
  mcpToolHintsText,
  mcpToolTitle,
  type McpPromptRow,
  type McpResourceRow,
  type McpToolRow,
  type ToolExposure,
} from "@/components/mcp/capability-explorers";
import { McpToolPermissionsPanel } from "@/components/mcp/tool-permissions-panel";
import { SkillMarkdown } from "@/components/skills/skill-markdown";
import {
  deleteMcpInstance,
  hasMcpError,
  isMcpAuthError,
  isMcpEffectiveEnabled,
  isMcpRuntimeActive,
  isStdioMcp,
  matchCuratedMcp,
  resolveMcpEndpoint,
  resolveMcpInstallScope,
  resolveMcpOwnerAgentId,
  resolveMcpOwnerSpaceId,
  resolveMcpProviderAuthHint,
  setAgentMcpEnabled,
  setSpaceMcpEnabled,
  startMcpInstance,
  stopMcpInstance,
  toggleMcpInstanceInScope,
  type McpInstanceRecord,
  type PluginScope,
} from "@/lib/plugins";
import {
  deleteAgentSkill,
  deleteSkill,
  parseSkillBody,
  patchAgentSkill,
  patchGlobalSkill,
  readAgentSkillFile,
  readGlobalSkillMarkdown,
  readSpaceSkillFile,
  setAgentSkillEnabled,
  setGlobalSkillEnabled,
  setSkillItemAutoUpdate,
  setSpaceSkillEnabled,
  updateAgentSkill,
  updateSkill,
  type SkillRecord,
} from "@/lib/skills";

type McpInstanceDetail = McpInstanceRecord & {
  containers?: Array<{
    id: string;
    name: string;
    image: string;
    status: string;
    dockerId?: string | null;
  }>;
  tools?: McpToolRow[];
  resources?: McpResourceRow[];
  prompts?: McpPromptRow[];
  toolPermissions?: McpToolPermissionState[];
};

const STDIO_PKG_ITEMS = [
  { value: "npm", label: "npm (npx)" },
  { value: "pypi", label: "PyPI (uvx)" },
  { value: "oci", label: "Docker / OCI" },
  { value: "binary", label: "Binary" },
];

function formatArgsDraft(raw: unknown): string {
  if (!Array.isArray(raw)) return "";
  return raw.filter((x): x is string => typeof x === "string").join("\n");
}

function parsePrivateJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    throw new Error("JSON 格式有误，请检查引号和逗号。");
  }
}

function parseArgsDraft(text: string): string[] {
  const trimmed = text.trim();
  if (!trimmed) return [];
  if (trimmed.startsWith("[")) {
    const parsed = parsePrivateJson(trimmed);
    if (!Array.isArray(parsed) || !parsed.every((x) => typeof x === "string")) {
      throw new Error("命令参数 JSON 须为字符串数组");
    }
    return parsed;
  }
  return trimmed
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

function parseEnvLines(text: string): Record<string, string> {
  const trimmed = text.trim();
  if (!trimmed) return {};
  if (trimmed.startsWith("{")) {
    const parsed = parsePrivateJson(trimmed);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      throw new Error("环境变量 JSON 须为键值对象");
    }
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (k.trim()) out[k.trim()] = v == null ? "" : String(v);
    }
    return out;
  }
  const out: Record<string, string> = {};
  for (const rawLine of trimmed.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const eqIdx = line.indexOf("=");
    if (eqIdx <= 0) {
      throw new Error("环境变量格式应为 KEY=VALUE");
    }
    const key = line.slice(0, eqIdx).trim();
    const val = line.slice(eqIdx + 1).trim();
    if (key) out[key] = val;
  }
  return out;
}

/** The MCP detail page body: header with the enable switch, then 连接, 工具, 资源 and 卸载. */
export function McpManagePanel({
  instance,
  back,
  autoStartOauth = false,
  onUninstalled,
  scope,
  spaceName,
  agentSpaceId,
  boundInSpace,
  enabledInAgent,
  onChanged,
  onSwitchToTenant,
  onSwitchToSpace,
}: {
  instance: McpInstanceRecord | null;
  back: { href: string; label: string };
  autoStartOauth?: boolean;
  onUninstalled: () => void;
  scope: PluginScope;
  spaceName?: string;
  agentSpaceId?: string;
  boundInSpace?: boolean;
  enabledInAgent?: boolean;
  onChanged: () => void;
  onSwitchToTenant: () => void;
  onSwitchToSpace?: (spaceId: string) => void;
}) {
  const { confirm } = useConfirmDialog();
  const [detail, setDetail] = useState<McpInstanceDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [oauthAutoTriedId, setOauthAutoTriedId] = useState<string | null>(null);

  /* ── Form Drafts ── */
  const [nameDraft, setNameDraft] = useState("");
  const [urlDraft, setUrlDraft] = useState("");
  const [savedPrivateUrl, setSavedPrivateUrl] = useState("");
  const [savedPrivateArgs, setSavedPrivateArgs] = useState<string[] | null>(null);
  const [authModeDraft, setAuthModeDraft] = useState<McpAuthMode>("apiKey");
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [headerPreset, setHeaderPreset] = useState<HeaderPreset>("bearer");
  const [customHeaderDraft, setCustomHeaderDraft] = useState("");

  const [oauthClientIdDraft, setOauthClientIdDraft] = useState("");
  const [oauthClientSecretDraft, setOauthClientSecretDraft] = useState("");
  const [showByoOauth, setShowByoOauth] = useState(false);
  const [redirectUri, setRedirectUri] = useState<string | null>(null);

  const [commandDraft, setCommandDraft] = useState("");
  const [packageManagerDraft, setPackageManagerDraft] = useState("npm");
  const [argsDraft, setArgsDraft] = useState("");
  const [envDraft, setEnvDraft] = useState("");
  const [workingDirDraft, setWorkingDirDraft] = useState("/data");
  const [bridgeImageDraft, setBridgeImageDraft] = useState("");

  const [exposureDraft, setExposureDraft] = useState<ToolExposure>("deferred");
  const [descriptionDraft, setDescriptionDraft] = useState("");

  /* ── Container Logs State (Stdio) ── */
  const [containerLogs, setContainerLogs] = useState<string | null>(null);
  const [logsOpen, setLogsOpen] = useState(false);

  const oauthUnsubRef = useRef<(() => void) | null>(null);
  const onChangedRef = useRef(onChanged);
  onChangedRef.current = onChanged;
  const instanceRef = useRef(instance);
  instanceRef.current = instance;

  useEffect(() => {
    return () => {
      oauthUnsubRef.current?.();
    };
  }, []);

  useEffect(() => {
    void api<{ redirectUri?: string }>("/api/mcp/oauth-redirect-uri")
      .then((res) => {
        if (res.redirectUri) setRedirectUri(res.redirectUri);
      })
      .catch(() => {
        /* ignore */
      });
  }, []);

  const hydrateDrafts = useCallback((src: McpInstanceRecord) => {
    const cfg = src.config ?? {};
    setNameDraft(src.name ?? "");
    const rawUrl =
      (typeof cfg.url === "string" && cfg.url) ||
      (typeof cfg.mcpUrl === "string" && cfg.mcpUrl) ||
      src.endpointUrl ||
      "";
    const maskUrl = safeConnectionText(rawUrl) !== rawUrl;
    setSavedPrivateUrl(maskUrl ? rawUrl : "");
    setUrlDraft(maskUrl ? "" : rawUrl);
    setApiKeyDraft("");

    const savedHeaderNames = src.credentialStatus?.headerNames ?? [];
    const resolvedHeader =
      (typeof cfg.headerName === "string" && cfg.headerName.trim()) ||
      savedHeaderNames.find((h) => h.toLowerCase() !== "authorization") ||
      "Authorization";

    if (resolvedHeader.toLowerCase() === "authorization") {
      setHeaderPreset("bearer");
      setCustomHeaderDraft("");
    } else if (resolvedHeader.toLowerCase() === "x-api-key") {
      setHeaderPreset("x-api-key");
      setCustomHeaderDraft("");
    } else {
      setHeaderPreset("custom");
      setCustomHeaderDraft(resolvedHeader);
    }

    const clientId =
      typeof cfg.oauthClientId === "string" ? cfg.oauthClientId : "";
    setOauthClientIdDraft(clientId);
    setOauthClientSecretDraft("");
    setShowByoOauth(
      Boolean(clientId || src.credentialStatus?.hasClientSecret),
    );

    const curatedMatch = matchCuratedMcp(src);
    const hint = resolveMcpProviderAuthHint({
      id: curatedMatch?.id ?? src.slug,
      name: src.name,
      url: rawUrl,
      docsUrl: curatedMatch?.docsUrl,
    });
    const hasSavedCred = Boolean(
      src.credentialStatus?.hasToken || src.credentialStatus?.hasHeaders,
    );

    if (
      /missing_api_key/i.test(src.lastError ?? "") ||
      resolvedHeader.toLowerCase() !== "authorization"
    ) {
      setAuthModeDraft("apiKey");
    } else if (clientId) {
      setAuthModeDraft("oauth");
    } else if (hasSavedCred) {
      setAuthModeDraft(
        curatedMatch?.auth === "oauth" && !hint.preferApiKeyDefault
          ? "oauth"
          : "apiKey",
      );
    } else if (curatedMatch?.auth === "none") {
      setAuthModeDraft("none");
    } else if (
      curatedMatch?.auth === "oauth" &&
      !hint.preferApiKeyDefault
    ) {
      setAuthModeDraft("oauth");
    } else if (isMcpRuntimeActive(src) && !hasSavedCred) {
      setAuthModeDraft("none");
    } else {
      setAuthModeDraft("apiKey");
    }

    setCommandDraft(typeof cfg.command === "string" ? cfg.command : "");
    setPackageManagerDraft(
      typeof cfg.packageManager === "string" && cfg.packageManager
        ? cfg.packageManager
        : "npm",
    );
    const args = formatArgsDraft(cfg.args);
    const maskArgs = safeConnectionText(args) !== args;
    setSavedPrivateArgs(maskArgs && Array.isArray(cfg.args) ? cfg.args : null);
    setArgsDraft(maskArgs ? "" : args);
    setEnvDraft("");
    setWorkingDirDraft(
      typeof cfg.workingDir === "string" && cfg.workingDir
        ? cfg.workingDir
        : "/data",
    );
    const img =
      (typeof cfg.bridgeImage === "string" && cfg.bridgeImage) ||
      (typeof cfg.image === "string" && cfg.image) ||
      "";
    setBridgeImageDraft(img);

    const exp = cfg.exposure;
    setExposureDraft(
      exp === "direct" || exp === "deferred" || exp === "hidden"
        ? exp
        : "deferred",
    );
    setDescriptionDraft(
      typeof cfg.description === "string" ? cfg.description : "",
    );
  }, []);

  const instId = instance?.id ?? null;

  const loadDetail = useCallback(
    async (silent = false, rehydrate = false) => {
      if (!instId) return null;
      if (!silent) {
        setLoadingDetail(true);
        setLoadError("");
      }
      try {
        const data = await api<McpInstanceDetail>(
          `/api/instances/${encodeURIComponent(instId)}`,
          { cacheTtlMs: false },
        );
        if (instanceRef.current?.id !== data.id) return null;
        setLoadError("");
        setDetail(data);
        if (rehydrate) hydrateDrafts(data);

        const outer = instanceRef.current;
        if (
          outer &&
          outer.id === data.id &&
          (outer.status !== data.status ||
            (outer.lastError ?? null) !== (data.lastError ?? null))
        ) {
          onChangedRef.current();
        }
        return data;
      } catch (err) {
        if (!silent && instanceRef.current?.id === instId) {
          setLoadError(safeConnectionText(err) || "无法加载服务设置");
        }
        return null;
      } finally {
        if (!silent) setLoadingDetail(false);
      }
    },
    [instId, hydrateDrafts],
  );

  useEffect(() => {
    if (!instance) {
      setDetail(null);
      setContainerLogs(null);
      setLogsOpen(false);
      return;
    }
    hydrateDrafts(instance);
    void loadDetail(false, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instId]);

  useEffect(() => {
    if (!instId) return;
    let last = 0;
    return subscribePlatformEvents((ev) => {
      if (
        (ev.type !== "mcp_instance" && ev.type !== "mcp_progress") ||
        ev.instanceId !== instId
      ) {
        return;
      }
      const now = Date.now();
      if (ev.type === "mcp_progress" && now - last < 2000) return;
      last = now;
      void loadDetail(true, false);
    });
  }, [instId, loadDetail]);

  const mergedInst: McpInstanceDetail | null = useMemo(() => {
    if (!instance) return null;
    if (!detail || detail.id !== instance.id) return instance;
    return {
      ...instance,
      ...detail,
      bound: detail.bound ?? instance.bound,
      enabled:
        typeof instance.enabled === "boolean" &&
        !hasMcpError(detail) &&
        isMcpRuntimeActive(detail)
          ? instance.enabled
          : isMcpRuntimeActive(detail)
            ? detail.enabled
            : false,
      agentDisabled: detail.agentDisabled ?? instance.agentDisabled,
    };
  }, [instance, detail]);

  const handleStartOauth = useCallback(async () => {
    if (!instId) return;
    const currentUrl =
      urlDraft.trim() || savedPrivateUrl ||
      (mergedInst ? resolveMcpEndpoint(mergedInst) : "");
    if (!currentUrl) {
      toast.error("请先填写有效的 MCP 服务地址（https://...）");
      return;
    }
    setBusy("oauth");
    const preparedTab = prepareOauthTab();
    try {
      // 如果用户在输入框修改了地址或 Client ID，先静默保存再发起 OAuth
      if (
        mergedInst &&
        (currentUrl !== resolveMcpEndpoint(mergedInst) ||
          oauthClientIdDraft.trim() ||
          oauthClientSecretDraft.trim())
      ) {
        await api(`/api/instances/${encodeURIComponent(instId)}`, {
          method: "PATCH",
          json: {
            config: {
              url: currentUrl,
              ...(oauthClientIdDraft.trim()
                ? { oauthClientId: oauthClientIdDraft.trim() }
                : {}),
              ...(oauthClientSecretDraft.trim()
                ? { clientSecret: oauthClientSecretDraft.trim() }
                : {}),
            },
          },
        }).catch(() => undefined);
      }

      const { authorizeUrl } = await startUpstreamOauth(instId, {
        mcpUrl: currentUrl,
        oauthClientId: oauthClientIdDraft.trim() || undefined,
        oauthClientSecret: oauthClientSecretDraft.trim() || undefined,
      });
      navigateOauthTab(preparedTab, authorizeUrl);
      toast.message("已打开官方授权窗口", {
        description: "完成账号授权后将自动验证并启用服务",
      });
      oauthUnsubRef.current?.();
      oauthUnsubRef.current = listenMcpOauthCallback((msg) => {
        if (msg.instanceId && msg.instanceId !== instId) return;
        if (!msg.ok) {
          toast.error(safeConnectionText(msg.error || "OAuth 授权未完成", [oauthClientSecretDraft]));
          setBusy(null);
          return;
        }
        void (async () => {
          try {
            await verifyUpstreamOauth(instId).catch(() => undefined);
            await startMcpInstance(instId);
            if (scope.kind === "space") {
              await setSpaceMcpEnabled(scope.spaceId, instId, true);
            } else if (scope.kind === "agent") {
              await setAgentMcpEnabled(scope.agentId, instId, true);
            }
            toast.success("OAuth 授权成功并已启用服务");
            await loadDetail(true, true);
            onChangedRef.current();
          } catch (err) {
            toast.error(safeConnectionText(err));
            await loadDetail(true, false);
            onChangedRef.current();
          } finally {
            setBusy(null);
          }
        })();
      });
    } catch (err) {
      if (preparedTab && !preparedTab.closed) preparedTab.close();
      const msg = err instanceof Error ? err.message : String(err);
      if (/Client ID|不支持自动/i.test(msg)) {
        setShowByoOauth(true);
      }
      toast.error(safeConnectionText(msg, [oauthClientSecretDraft]));
      setBusy(null);
    }
  }, [
    instId,
    urlDraft,
    savedPrivateUrl,
    mergedInst,
    oauthClientIdDraft,
    oauthClientSecretDraft,
    scope,
    loadDetail,
  ]);

  useEffect(() => {
    if (
      !autoStartOauth ||
      !instId ||
      loadingDetail ||
      oauthAutoTriedId === instId
    ) {
      return;
    }
    setOauthAutoTriedId(instId);
    void handleStartOauth();
  }, [
    autoStartOauth,
    instId,
    loadingDetail,
    oauthAutoTriedId,
    handleStartOauth,
  ]);

  if (!mergedInst) return null;

  const inst = mergedInst;
  const installScope = resolveMcpInstallScope(inst);
  const ownerSpaceId = resolveMcpOwnerSpaceId(inst);
  const ownerAgentId = resolveMcpOwnerAgentId(inst);
  const endpoint = resolveMcpEndpoint(inst);
  const curated = matchCuratedMcp(inst);
  const isRemote = !isStdioMcp(inst);
  const runtimeActive = isMcpRuntimeActive(inst);
  const authErr = isMcpAuthError(inst);

  const providerHint = resolveMcpProviderAuthHint({
    id: curated?.id ?? inst.slug,
    name: inst.name,
    url: urlDraft || endpoint,
    docsUrl: curated?.docsUrl,
  });

  const ownedByCurrentScope =
    scope.kind === "tenant"
      ? installScope === "tenant"
      : scope.kind === "space"
        ? installScope === "space" &&
          (!ownerSpaceId || ownerSpaceId === scope.spaceId)
        : installScope === "agent" &&
          (!ownerAgentId || ownerAgentId === scope.agentId);

  const resolvedOwnerSpaceId = ownerSpaceId || agentSpaceId || "";
  const resolvedSpaceLabel = spaceName || "所属空间";

  const effectiveEnabled = (() => {
    if (!runtimeActive) return false;
    if (scope.kind === "tenant") return true;
    if (scope.kind === "space") {
      return typeof boundInSpace === "boolean"
        ? boundInSpace
        : isMcpEffectiveEnabled(inst, scope);
    }
    return typeof enabledInAgent === "boolean"
      ? enabledInAgent
      : isMcpEffectiveEnabled(inst, scope);
  })();

  const hasSavedToken = Boolean(
    inst.credentialStatus?.hasToken || inst.credentialStatus?.hasHeaders,
  );
  const savedEnvKeys =
    inst.credentialStatus?.envKeys ??
    (Array.isArray(inst.config?.environmentVariables)
      ? (inst.config.environmentVariables as unknown[]).filter(
          (k): k is string => typeof k === "string",
        )
      : []);

  const tools = inst.tools ?? [];
  const resources = inst.resources ?? [];
  const prompts = inst.prompts ?? [];
  const containers = inst.containers ?? [];
  const activeContainer = containers[0] ?? null;

  function effectiveHeaderName(): string {
    if (headerPreset === "bearer") return "Authorization";
    if (headerPreset === "x-api-key") return "X-API-Key";
    return customHeaderDraft.trim() || "Authorization";
  }

  async function handleMasterToggle(next: boolean) {
    setBusy("toggle");
    try {
      await toggleMcpInstanceInScope(inst, scope, next);
      await loadDetail(true, false);
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err, [apiKeyDraft, oauthClientSecretDraft]));
      await loadDetail(true, false);
      onChanged();
    } finally {
      setBusy(null);
    }
  }

  function buildConfigPatch(): Record<string, unknown> {
    const cfg = inst.config ?? {};
    const patch: Record<string, unknown> = {
      exposure: exposureDraft,
      description: descriptionDraft.trim(),
    };

    if (isRemote) {
      const cleanUrl = urlDraft.trim() || savedPrivateUrl;
      if (!cleanUrl) {
        throw new Error("请填写 MCP 服务地址");
      }
      patch.url = cleanUrl;
      if ("mcpUrl" in cfg) {
        patch.mcpUrl = cleanUrl;
      }

      if (authModeDraft === "none") {
        patch.headerName = "Authorization";
        patch.token = "";
        patch.apiKey = "";
        patch.headers = {};
      } else if (authModeDraft === "apiKey") {
        const headerName = effectiveHeaderName();
        patch.headerName = headerName;
        const secretVal = apiKeyDraft.trim();
        if (secretVal) {
          if (headerName.toLowerCase() === "authorization") {
            const cleanToken = secretVal.replace(/^Bearer\s+/i, "").trim();
            patch.token = cleanToken;
            patch.apiKey = cleanToken;
            patch.headers = {};
          } else {
            patch.headers = { [headerName]: secretVal };
            patch.token = "";
            patch.apiKey = "";
          }
        }
      } else {
        if (oauthClientIdDraft.trim() || "oauthClientId" in cfg) {
          patch.oauthClientId = oauthClientIdDraft.trim();
        }
        if (oauthClientSecretDraft.trim()) {
          patch.clientSecret = oauthClientSecretDraft.trim();
        }
      }
    } else {
      const cmd = commandDraft.trim();
      if (!cmd) {
        throw new Error("请填写 Stdio 启动命令");
      }
      patch.command = cmd;
      patch.packageManager = packageManagerDraft;
      patch.args = !argsDraft.trim() && savedPrivateArgs ? savedPrivateArgs : parseArgsDraft(argsDraft);
      patch.workingDir = workingDirDraft.trim() || "/data";
      if (bridgeImageDraft.trim() || "bridgeImage" in cfg) {
        patch.bridgeImage = bridgeImageDraft.trim();
      }
      const parsedEnv = parseEnvLines(envDraft);
      if (Object.keys(parsedEnv).length > 0) {
        patch.env = parsedEnv;
      }
    }
    return patch;
  }

  async function handleSaveSettings(andActivate: boolean) {
    if (!nameDraft.trim()) {
      toast.error("请填写服务名称");
      return;
    }
    if (
      andActivate &&
      isRemote &&
      authModeDraft === "apiKey" &&
      !apiKeyDraft.trim() &&
      !hasSavedToken
    ) {
      toast.error("请填写 API Key 或访问令牌。");
      return;
    }

    setBusy(andActivate ? "save-start" : "save");
    try {
      const configPatch = buildConfigPatch();
      await api(`/api/instances/${encodeURIComponent(inst.id)}`, {
        method: "PATCH",
        json: {
          name: nameDraft.trim(),
          config: configPatch,
        },
      });

      if (andActivate) {
        if (runtimeActive) {
          await stopMcpInstance(inst.id).catch(() => undefined);
        }
        await startMcpInstance(inst.id);
        if (scope.kind === "space") {
          await setSpaceMcpEnabled(scope.spaceId, inst.id, true);
        } else if (scope.kind === "agent") {
          await setAgentMcpEnabled(scope.agentId, inst.id, true);
        }
        toast.success(
          runtimeActive
            ? "配置已保存并重新连接"
            : `已验证凭证并启用 ${nameDraft.trim()}`,
        );
      } else {
        toast.success("设置已保存");
      }

      await loadDetail(true, true);
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err, [apiKeyDraft, oauthClientSecretDraft]));
      await loadDetail(true, false);
      onChanged();
    } finally {
      setBusy(null);
    }
  }

  function exposureOfTool(tool: McpToolRow): ToolExposure {
    const cfg = inst.config ?? {};
    const overrides = (cfg.toolExposure ?? {}) as Record<string, ToolExposure>;
    const name = tool.localName ?? tool.qualifiedName;
    if (overrides[name]) return overrides[name];
    for (const pattern of Object.keys(overrides)
      .filter((k) => k.includes("*"))
      .sort()) {
      const regex = pattern
        .split("*")
        .map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))
        .join(".*");
      if (new RegExp(`^${regex}$`).test(name)) return overrides[pattern]!;
    }
    return exposureDraft || "deferred";
  }

  function isToolPermitted(tool: McpToolRow): boolean {
    const cfg = inst.config ?? {};
    const perms = cfg.toolPermissions;
    if (!perms || typeof perms !== "object" || Array.isArray(perms)) {
      return true;
    }
    const name = tool.localName ?? tool.qualifiedName;
    const val = (perms as Record<string, unknown>)[name];
    return typeof val === "boolean" ? val : true;
  }

  async function handlePatchQuickConfig(patch: Record<string, unknown>) {
    setBusy("quick-cfg");
    try {
      await api(`/api/instances/${encodeURIComponent(inst.id)}`, {
        method: "PATCH",
        json: { config: patch },
      });
      await loadDetail(true, false);
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleSetToolPermissionRule(ruleId: string, enabled: boolean) {
    const prev =
      inst.config?.toolPermissions &&
      typeof inst.config.toolPermissions === "object" &&
      !Array.isArray(inst.config.toolPermissions)
        ? { ...(inst.config.toolPermissions as Record<string, boolean>) }
        : {};
    await handlePatchQuickConfig({
      toolPermissions: { ...prev, [ruleId]: enabled },
    });
  }

  async function handleRebuildStdio() {
    setBusy("rebuild");
    try {
      await api(`/api/instances/${encodeURIComponent(inst.id)}/rebuild`, {
        method: "POST",
      });
      toast.success("已重建并启动容器");
      await loadDetail(true, false);
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err, [apiKeyDraft, oauthClientSecretDraft]));
      await loadDetail(true, false);
      onChanged();
    } finally {
      setBusy(null);
    }
  }

  async function handleLoadLogs(containerId: string) {
    setBusy("logs");
    setLogsOpen(true);
    try {
      const res = await api<{ logs: string }>(
        `/api/instances/${encodeURIComponent(inst.id)}/containers/${encodeURIComponent(containerId)}/logs`,
        { cacheTtlMs: false },
      );
      setContainerLogs(res.logs || "暂无日志输出");
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleUninstall() {
    const ok = await confirm({
      title: `卸载 ${inst.name}？`,
      description:
        installScope === "tenant"
          ? "将从团队及所有关联空间 与 Agent 中移除该 MCP 服务。"
          : installScope === "agent"
            ? "将从当前 Agent 移除该专属 MCP 服务及其运行实例。"
            : "将从当前空间移除该 MCP 服务及其运行实例。",
      confirmLabel: "卸载",
      destructive: true,
    });
    if (!ok) return;
    setBusy("delete");
    try {
      await deleteMcpInstance(inst.id);
      toast.success(`已卸载 ${inst.name}`);
      onUninstalled();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }


  const canEdit = ownedByCurrentScope && busy === null && !loadingDetail && (!!detail || !loadError);
  const canSave = canEdit && !!nameDraft.trim() && !(
    isRemote && authModeDraft === "apiKey" && headerPreset === "custom" && !customHeaderDraft.trim()
  );
  const needsOauth = isRemote && authModeDraft === "oauth" && (!hasSavedToken || authErr);
  const enableLabel = scope.kind === "tenant" ? "团队启用" : scope.kind === "space" ? "本空间启用" : "本 Agent 启用";
  const ownerText = installScope === "tenant" ? "由团队管理" : installScope === "space" ? `由${resolvedSpaceLabel}管理` : "由所属 Agent 管理";
  const kindText = isRemote ? "远程 MCP 服务" : "Stdio MCP 服务";
  const inputClass = "w-72 max-w-full";

  return (
    <>
      <PageHeader
        back={back}
        title={inst.name}
        description={ownedByCurrentScope ? kindText : `${kindText}，${ownerText}`}
        actions={
          <Switch
            label={enableLabel}
            checked={effectiveEnabled}
            disabled={busy !== null || loadingDetail}
            onToggle={() => void handleMasterToggle(!effectiveEnabled)}
          />
        }
      />

      {loadError ? (
        <SettingsLoadError label="服务设置" error={loadError} onRetry={() => void loadDetail(false, !detail)} />
      ) : inst.lastError ? (
        <McpConnectionError error={inst.lastError} secrets={[apiKeyDraft, oauthClientSecretDraft]} />
      ) : hasMcpError(inst) ? (
        <p role="alert" className="text-body text-destructive">连接失败，请检查{isRemote ? "服务地址和认证方式" : "启动命令和日志"}。</p>
      ) : null}

      {!ownedByCurrentScope ? (
        <SettingsSection title="连接">
          <SettingsRow label="管理方" description="连接设置只能在管理它的范围中修改。">
            {installScope === "tenant" ? (
              <Button variant="secondary" size="compact" onClick={onSwitchToTenant}>团队设置</Button>
            ) : installScope === "space" && resolvedOwnerSpaceId && onSwitchToSpace ? (
              <Button variant="secondary" size="compact" onClick={() => onSwitchToSpace(resolvedOwnerSpaceId)}>空间设置</Button>
            ) : (
              <span className="text-body text-muted-foreground">{ownerText}</span>
            )}
          </SettingsRow>
          {isRemote && endpoint ? (
            <SettingsRow label="服务地址">
              <span className="text-body text-muted-foreground wrap-anywhere">{safeConnectionText(endpoint)}</span>
            </SettingsRow>
          ) : null}
          {descriptionDraft ? (
            <SettingsRow label="服务简介" description={descriptionDraft} />
          ) : null}
        </SettingsSection>
      ) : (
        <form
          className="min-w-0"
          onSubmit={(event) => {
            event.preventDefault();
            if (!canSave) return;
            if (needsOauth) void handleStartOauth();
            else void handleSaveSettings(true);
          }}
        >
          <fieldset className="flex min-w-0 flex-col gap-3" disabled={!canEdit}>
            <SettingsSection title="连接">
              <SettingsRow label="服务名称" htmlFor="mcp-name" description="在插件列表中显示的名字。">
                <Input id="mcp-name" className={inputClass} value={nameDraft} onChange={(e) => setNameDraft(e.target.value)} />
              </SettingsRow>
              {isRemote ? (
                <SettingsRow label="服务地址" htmlFor="mcp-url" description="MCP 服务的 HTTP 地址。">
                  <Input
                    id="mcp-url"
                    className={inputClass}
                    value={urlDraft}
                    autoComplete="off"
                    spellCheck={false}
                    type={safeConnectionText(urlDraft) !== urlDraft ? "password" : "text"}
                    placeholder={savedPrivateUrl ? `${safeConnectionText(savedPrivateUrl)}（留空不变）` : "https://mcp.example.com/mcp"}
                    onChange={(e) => setUrlDraft(e.target.value)}
                  />
                </SettingsRow>
              ) : (
                <>
                  <SettingsRow label="启动命令" htmlFor="mcp-command" description="在空间服务器的容器中运行。">
                    <Input id="mcp-command" className={inputClass} value={commandDraft} spellCheck={false} onChange={(e) => setCommandDraft(e.target.value)} />
                  </SettingsRow>
                  <SettingsRow label="运行器" description="用哪种包管理器启动命令。">
                    <Select value={packageManagerDraft} disabled={!canEdit} onValueChange={setPackageManagerDraft}>
                      <SelectTrigger aria-label="运行器" className="w-56" placeholder="选择运行器" />
                      <SelectContent>
                        {STDIO_PKG_ITEMS.map((item, index) => (
                          <SelectItem key={item.value} index={index} value={item.value}>{item.label}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </SettingsRow>
                  <SettingsRow label="命令参数" htmlFor="mcp-args" description="每行一项。" stacked>
                    <Textarea
                      id="mcp-args"
                      rows={2}
                      className="font-mono"
                      value={argsDraft}
                      spellCheck={false}
                      placeholder={savedPrivateArgs ? "已保存敏感参数，留空不变" : undefined}
                      onChange={(e) => setArgsDraft(e.target.value)}
                    />
                  </SettingsRow>
                  <SettingsRow
                    label="环境变量"
                    htmlFor="mcp-env"
                    description={savedEnvKeys.length ? `每行一项 KEY=VALUE。已保存：${savedEnvKeys.join("、")}` : "每行一项 KEY=VALUE。"}
                    stacked
                  >
                    <Textarea
                      id="mcp-env"
                      rows={2}
                      className="font-mono"
                      value={envDraft}
                      autoComplete="off"
                      spellCheck={false}
                      placeholder={savedEnvKeys.length ? "留空不变" : undefined}
                      onChange={(e) => setEnvDraft(e.target.value)}
                    />
                  </SettingsRow>
                  <SettingsRow label="工作目录" htmlFor="mcp-workdir">
                    <Input id="mcp-workdir" className={inputClass} value={workingDirDraft} placeholder="/data" onChange={(e) => setWorkingDirDraft(e.target.value)} />
                  </SettingsRow>
                  <SettingsRow label="容器镜像" htmlFor="mcp-image" description="可选。留空使用默认镜像。">
                    <Input id="mcp-image" className={inputClass} value={bridgeImageDraft} spellCheck={false} onChange={(e) => setBridgeImageDraft(e.target.value)} />
                  </SettingsRow>
                </>
              )}
              {isRemote ? (
                <SettingsRow label="认证" description="服务要求的登录方式。" stacked>
                  <div className="flex w-full min-w-0 flex-col gap-3">
                    <McpAuthFields
                      modes={["apiKey", "oauth", "none"]}
                      mode={authModeDraft}
                      onModeChange={setAuthModeDraft}
                      disabled={!canEdit}
                      hint={providerHint}
                      apiKey={apiKeyDraft}
                      hasKey={hasSavedToken}
                      onKeyChange={setApiKeyDraft}
                      header={headerPreset}
                      onHeaderChange={setHeaderPreset}
                      customHeader={customHeaderDraft}
                      onCustomHeaderChange={setCustomHeaderDraft}
                      ownClient={showByoOauth}
                      onOwnClientChange={setShowByoOauth}
                      redirectUri={redirectUri}
                      clientId={oauthClientIdDraft}
                      onClientIdChange={setOauthClientIdDraft}
                      clientSecret={oauthClientSecretDraft}
                      onClientSecretChange={setOauthClientSecretDraft}
                      hasClientSecret={inst.credentialStatus?.hasClientSecret}
                    />
                    {(authModeDraft === "oauth" && !needsOauth) ||
                    (curated?.docsUrl && (authModeDraft !== "apiKey" || providerHint.keyPortalUrl !== curated.docsUrl)) ? (
                      <div className="flex flex-wrap items-center gap-3">
                        {authModeDraft === "oauth" && !needsOauth ? (
                          <Button type="button" variant="secondary" size="compact" loading={busy === "oauth"} disabled={!canEdit} onClick={() => void handleStartOauth()}>
                            重新授权
                          </Button>
                        ) : null}
                        {curated?.docsUrl && (authModeDraft !== "apiKey" || providerHint.keyPortalUrl !== curated.docsUrl) ? (
                          <a className="text-body underline underline-offset-4" target="_blank" rel="noreferrer" href={curated.docsUrl}>接入文档</a>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                </SettingsRow>
              ) : null}
              <SettingsRow label="服务简介" htmlFor="mcp-description" description="告诉 Agent 这个服务适合做什么。">
                <Input id="mcp-description" className={inputClass} value={descriptionDraft} onChange={(e) => setDescriptionDraft(e.target.value)} />
              </SettingsRow>
              <SettingsRow label="工具默认展示方式" description="单个工具可以在下方单独设置。">
                <ToolExposureSelect value={exposureDraft} disabled={!canEdit} label="工具默认展示方式" onChange={setExposureDraft} />
              </SettingsRow>
            </SettingsSection>
            <SettingsFooter>
              {needsOauth || !effectiveEnabled ? (
                <Button type="button" variant="secondary" disabled={!canSave} loading={busy === "save"} onClick={() => void handleSaveSettings(false)}>
                  保存
                </Button>
              ) : null}
              {needsOauth ? (
                <Button type="submit" disabled={!canSave} loading={busy === "oauth"}>授权并启用</Button>
              ) : (
                // While the service runs, saving always reconnects so the new settings take effect.
                <Button type="submit" disabled={!canSave} loading={busy === "save-start"}>
                  {effectiveEnabled ? "保存" : "保存并启用"}
                </Button>
              )}
            </SettingsFooter>
          </fieldset>
        </form>
      )}

      {!isRemote && ownedByCurrentScope ? (
        <SettingsSection title="容器">
          {activeContainer ? (
            <SettingsRow label="日志" description="容器最近的输出。">
              <Button variant="secondary" size="compact" loading={busy === "logs"} disabled={!canEdit && busy !== "logs"} onClick={() => void handleLoadLogs(activeContainer.id)}>
                {logsOpen ? "刷新日志" : "查看日志"}
              </Button>
            </SettingsRow>
          ) : null}
          {logsOpen && containerLogs !== null ? (
            <pre className="max-h-64 overflow-auto font-mono text-caption whitespace-pre-wrap wrap-anywhere">{safeConnectionText(containerLogs)}</pre>
          ) : null}
          <SettingsRow label="重建容器" description="拉取镜像并重新启动，用于修复卡住的服务。">
            <Button variant="secondary" size="compact" loading={busy === "rebuild"} disabled={!canEdit && busy !== "rebuild"} onClick={() => void handleRebuildStdio()}>
              重建容器
            </Button>
          </SettingsRow>
        </SettingsSection>
      ) : null}

      {inst.toolPermissions?.length ? (
        <McpToolPermissionsPanel
          rules={inst.toolPermissions}
          tools={tools}
          disabled={!canEdit}
          onChange={(ruleId, enabled) => void handleSetToolPermissionRule(ruleId, enabled)}
        />
      ) : null}

      <SettingsSection
        title="工具"
        description="每个工具的展示方式，以及是否允许调用。"
        action={!loadError ? (
          <Button variant="secondary" size="compact" loading={loadingDetail} disabled={busy !== null} onClick={() => void loadDetail(false, false)}>
            刷新
          </Button>
        ) : undefined}
        plain={tools.length === 0}
      >
        {tools.length === 0 ? (
          loadError ? null : loadingDetail ? (
            <ListSkeleton rows={3} label="正在加载工具" />
          ) : (
            <ListGroup>
              <EmptyState title={runtimeActive ? "这个服务没有提供工具" : "启用服务后可以查看工具"} />
            </ListGroup>
          )
        ) : (
          tools.map((tool) => {
            const localName = tool.localName ?? tool.qualifiedName;
            const permitted = isToolPermitted(tool);
            const title = mcpToolTitle(tool);
            const hints = mcpToolHintsText(tool.annotations);
            return (
              <SettingsRow
                key={tool.qualifiedName}
                label={
                  <span className="flex min-w-0 items-center gap-2">
                    <McpToolIcon tool={tool} />
                    {title ? <span className="truncate">{title}</span> : <span className="truncate font-mono">{localName}</span>}
                  </span>
                }
                description={title || tool.description || hints ? (
                  <>
                    {title ? <span className="block font-mono wrap-anywhere">{localName}</span> : null}
                    {tool.description ? <span className="block">{tool.description}</span> : null}
                    {hints ? <span className="block">{hints}</span> : null}
                  </>
                ) : undefined}
              >
                <ToolExposureSelect
                  value={exposureOfTool(tool)}
                  disabled={!canEdit}
                  label={`${localName} 展示方式`}
                  onChange={(val) => {
                    const prev = (inst.config?.toolExposure as Record<string, unknown> | undefined) ?? {};
                    void handlePatchQuickConfig({ toolExposure: { ...prev, [localName]: val } });
                  }}
                />
                <Switch
                  label={`允许调用 ${localName}`}
                  className={switchLabelHidden}
                  checked={permitted}
                  disabled={!canEdit}
                  onToggle={() => void handleSetToolPermissionRule(localName, !permitted)}
                />
              </SettingsRow>
            );
          })
        )}
      </SettingsSection>

      {resources.length ? (
        <SettingsSection title="资源">
          {resources.map((resource) => (
            <SettingsRow
              key={resource.uri}
              label={resource.title || resource.name}
              description={
                <>
                  {resource.description ? <span className="block">{resource.description}</span> : null}
                  <span className="block font-mono wrap-anywhere">{safeConnectionText(resource.uri)}</span>
                </>
              }
            />
          ))}
        </SettingsSection>
      ) : null}

      {prompts.length ? (
        <SettingsSection title="提示词">
          {prompts.map((prompt) => (
            <SettingsRow key={prompt.name} label={prompt.name} description={prompt.description || prompt.title} />
          ))}
        </SettingsSection>
      ) : null}

      {ownedByCurrentScope ? (
        <SettingsSection title="卸载">
          <SettingsRow
            label="卸载服务"
            description={installScope === "tenant" ? "从团队及所有空间和 Agent 中移除。" : "移除服务及其运行实例。"}
          >
            <Button variant="destructive" loading={busy === "delete"} disabled={!canEdit && busy !== "delete"} onClick={() => void handleUninstall()}>
              卸载服务
            </Button>
          </SettingsRow>
        </SettingsSection>
      ) : null}
    </>
  );
}

export function SkillManageDialog({
  skill,
  open,
  onOpenChange,
  scope,
  spaceName,
  agentSpaceId,
  onChanged,
  onSwitchToTenant,
  onSwitchToSpace,
}: {
  skill: SkillRecord | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  scope: PluginScope;
  spaceName?: string;
  agentSpaceId?: string;
  onChanged: () => void;
  onSwitchToTenant: () => void;
  onSwitchToSpace?: (spaceId: string) => void;
}) {
  const { confirm } = useConfirmDialog();
  const [markdown, setMarkdown] = useState<string>("");
  const [mdFailed, setMdFailed] = useState(false);
  const [loadingMd, setLoadingMd] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [enabledLocal, setEnabledLocal] = useState(true);
  const [autoUpdateLocal, setAutoUpdateLocal] = useState(false);

  useEffect(() => {
    if (!skill) return;
    setEnabledLocal(skill.enabled !== false);
    setAutoUpdateLocal(skill.autoUpdate !== false);
  }, [skill]);

  const loadMarkdown = useCallback(async () => {
    if (!skill || !open) return;
    setLoadingMd(true);
    setMdFailed(false);
    try {
      if (scope.kind === "agent") {
        try {
          const file = await readAgentSkillFile(
            scope.agentId,
            skill.id,
            "SKILL.md",
          );
          setMarkdown(parseSkillBody(file.content));
        } catch {
          if (agentSpaceId) {
            try {
              const file = await readSpaceSkillFile(
                agentSpaceId,
                skill.id,
                "SKILL.md",
              );
              setMarkdown(parseSkillBody(file.content));
            } catch {
              const raw = await readGlobalSkillMarkdown(skill.id);
              setMarkdown(parseSkillBody(raw));
            }
          } else {
            const raw = await readGlobalSkillMarkdown(skill.id);
            setMarkdown(parseSkillBody(raw));
          }
        }
      } else if (scope.kind === "space") {
        try {
          const file = await readSpaceSkillFile(
            scope.spaceId,
            skill.id,
            "SKILL.md",
          );
          setMarkdown(parseSkillBody(file.content));
        } catch {
          const raw = await readGlobalSkillMarkdown(skill.id);
          setMarkdown(parseSkillBody(raw));
        }
      } else {
        const raw = await readGlobalSkillMarkdown(skill.id);
        setMarkdown(parseSkillBody(raw));
      }
    } catch {
      setMarkdown("");
      setMdFailed(true);
    } finally {
      setLoadingMd(false);
    }
  }, [skill, open, scope, agentSpaceId]);

  useEffect(() => {
    void loadMarkdown();
  }, [loadMarkdown]);

  if (!skill) return null;
  const current = skill;
  const isAgentInstalled =
    current.installScope === "agent" || Boolean(current.ownerAgentId);
  const isTenantInstalled =
    !isAgentInstalled &&
    (current.installScope === "tenant" || Boolean(current.globalInstalled));
  const isBuiltin = Boolean(
    current.builtin && !isTenantInstalled && !isAgentInstalled,
  );
  const isSpaceInstalled =
    !isTenantInstalled && !isAgentInstalled && !isBuiltin;
  const resolvedSpaceLabel = spaceName || "所属空间";

  const ownedByCurrentScope =
    scope.kind === "tenant"
      ? !isSpaceInstalled && !isAgentInstalled
      : scope.kind === "space"
        ? isSpaceInstalled
        : isAgentInstalled;

  const canRemoveInCurrentScope = !current.builtin && ownedByCurrentScope;

  const sourceLabel = (() => {
    const src = current.source as
      | SkillRecord["source"]
      | string
      | null
      | undefined;
    if (!src) return null;
    if (typeof src === "string") return src;
    if (src.owner && src.repo) return `${src.owner}/${src.repo}`;
    return src.raw || src.url || null;
  })();

  async function toggleEnabled(next: boolean) {
    setEnabledLocal(next);
    setBusy("enabled");
    try {
      if (scope.kind === "tenant") {
        await setGlobalSkillEnabled(current.id, next);
      } else if (scope.kind === "space") {
        await setSpaceSkillEnabled(scope.spaceId, current.id, next);
      } else {
        await setAgentSkillEnabled(scope.agentId, current.id, next);
      }
      onChanged();
    } catch (err) {
      setEnabledLocal(!next);
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  async function toggleAutoUpdate(next: boolean) {
    setAutoUpdateLocal(next);
    setBusy("autoUpdate");
    try {
      if (scope.kind === "tenant") {
        await patchGlobalSkill(current.id, { autoUpdate: next });
      } else if (scope.kind === "space") {
        await setSkillItemAutoUpdate(current.id, next, scope.spaceId);
      } else {
        await patchAgentSkill(scope.agentId, current.id, { autoUpdate: next });
      }
      onChanged();
    } catch (err) {
      setAutoUpdateLocal(!next);
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleUpdateNow() {
    setBusy("update");
    try {
      if (scope.kind === "agent" && isAgentInstalled) {
        await updateAgentSkill(scope.agentId, current.id);
      } else {
        await updateSkill(
          current.id,
          scope.kind === "space" && !isTenantInstalled
            ? scope.spaceId
            : undefined,
        );
      }
      toast.success(`${current.name} 已检查并更新至最新`);
      void loadMarkdown();
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleRemove() {
    const ok = await confirm({
      title:
        scope.kind === "tenant"
          ? `从团队移除 ${current.name}？`
          : scope.kind === "agent"
            ? `从本 Agent 移除 ${current.name}？`
            : `从本空间移除 ${current.name}？`,
      description:
        scope.kind === "tenant"
          ? "移除后，团队与所有关联空间 和 Agent 都将卸载该技能。"
          : scope.kind === "agent"
            ? "将移除该 Agent 的专属技能，不影响团队或其他 Agent。"
            : "将移除本空间工作区中的技能文件，空间内 Agent 将不再使用该技能。",
      confirmLabel: "移除",
      destructive: true,
    });
    if (!ok) return;
    setBusy("delete");
    try {
      if (scope.kind === "agent") {
        await deleteAgentSkill(scope.agentId, current.id);
      } else {
        await deleteSkill(
          current.id,
          scope.kind === "space" ? scope.spaceId : undefined,
        );
      }
      toast.success(`已移除 ${current.name}`);
      onOpenChange(false);
      onChanged();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusy(null);
    }
  }

  const enableLabel = scope.kind === "tenant" ? "团队默认启用" : scope.kind === "space" ? "本空间启用" : "本 Agent 启用";
  const owner = isBuiltin ? "内置技能" : ownedByCurrentScope ? "" : isTenantInstalled ? "由团队管理" : `由${resolvedSpaceLabel}管理`;
  const sourceText = sourceLabel ? safeConnectionText(sourceLabel) : "";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="xl" className="flex max-h-[85dvh] min-w-0 flex-col wrap-anywhere">
        <DialogHeader>
          <DialogTitle>{current.title || current.name}</DialogTitle>
          {owner || sourceText ? (
            <DialogDescription>
              {owner}
              {owner && sourceText ? "，来源 " : sourceText ? "来源 " : ""}
              {sourceText ? <span className="font-mono">{sourceText}</span> : null}
            </DialogDescription>
          ) : null}
        </DialogHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto">
          <div className="flex flex-col [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border">
            <SettingsRow label={enableLabel} description="停用后 Agent 不再使用这个技能。">
              <Switch
                label={enableLabel}
                className={switchLabelHidden}
                checked={enabledLocal}
                disabled={busy !== null}
                onToggle={() => void toggleEnabled(!enabledLocal)}
              />
            </SettingsRow>
            {canRemoveInCurrentScope ? (
              <>
                <SettingsRow label="自动更新" description="来源有新版本时自动更新。">
                  <Switch
                    label="自动更新"
                    className={switchLabelHidden}
                    checked={autoUpdateLocal}
                    disabled={busy !== null}
                    onToggle={() => void toggleAutoUpdate(!autoUpdateLocal)}
                  />
                </SettingsRow>
                <SettingsRow label="检查更新" description="立即从来源拉取最新版本。">
                  <Button variant="secondary" size="compact" loading={busy === "update"} disabled={busy !== null && busy !== "update"} onClick={() => void handleUpdateNow()}>
                    检查更新
                  </Button>
                </SettingsRow>
              </>
            ) : isTenantInstalled && scope.kind !== "tenant" ? (
              <SettingsRow label="更新与移除" description="这个技能由团队安装，在团队设置中管理。">
                <Button variant="secondary" size="compact" onClick={() => { onOpenChange(false); onSwitchToTenant(); }}>团队设置</Button>
              </SettingsRow>
            ) : isSpaceInstalled && scope.kind === "agent" && agentSpaceId && onSwitchToSpace ? (
              <SettingsRow label="更新与移除" description="这个技能由空间安装，在空间设置中管理。">
                <Button variant="secondary" size="compact" onClick={() => { onOpenChange(false); onSwitchToSpace(agentSpaceId); }}>空间设置</Button>
              </SettingsRow>
            ) : null}
          </div>
          {current.description ? <p className="text-body whitespace-pre-wrap text-muted-foreground">{current.description}</p> : null}
          {loadingMd ? (
            <PageLoading rows={5} />
          ) : mdFailed ? (
            <div role="alert" className="flex flex-wrap items-center gap-3 text-body">
              <span className="text-destructive">技能说明加载失败。</span>
              <Button variant="secondary" size="compact" onClick={() => void loadMarkdown()}>重试</Button>
            </div>
          ) : markdown ? (
            <div className="min-w-0 overflow-x-auto"><SkillMarkdown content={markdown} /></div>
          ) : !current.description ? <p className="text-body text-muted-foreground">暂无技能说明。</p> : null}
        </div>
        <DialogFooter>
          {canRemoveInCurrentScope ? (
            <Button className="mr-auto" variant="destructive" loading={busy === "delete"} disabled={busy !== null && busy !== "delete"} onClick={() => void handleRemove()}>
              移除技能
            </Button>
          ) : null}
          <Button variant="secondary" onClick={() => onOpenChange(false)}>关闭</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
