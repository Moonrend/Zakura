"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import {
  AlertCircle,
  Cable,
  Check,
  ChevronDown,
  Container,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  Hammer,
  KeyRound,
  Loader2,
  RefreshCw,
  Save,
  ScrollText,
  Trash2,
  Zap,
} from "lucide-react";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import {
  ToolExposureSelect,
  type McpPromptRow,
  type McpResourceRow,
  type McpToolRow,
  type ToolExposure,
} from "@/components/mcp/capability-explorers";
import { McpToolPermissionsPanel } from "@/components/mcp/tool-permissions-panel";
import { SkillMarkdown } from "@/components/skills/skill-markdown";
import { PluginIconTile } from "@/components/plugins/plugin-row-card";
import {
  deleteMcpInstance,
  diagnoseMcpError,
  hasMcpError,
  isMcpAuthError,
  isMcpEffectiveEnabled,
  isMcpRuntimeActive,
  isStdioMcp,
  matchCuratedMcp,
  mcpStatusLabel,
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
import { cn } from "@/lib/utils";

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

type ManageTab = "settings" | "tools" | "capabilities";
type HeaderPreset = "bearer" | "x-api-key" | "custom";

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

function parseArgsDraft(text: string): string[] {
  const trimmed = text.trim();
  if (!trimmed) return [];
  if (trimmed.startsWith("[")) {
    const parsed = JSON.parse(trimmed) as unknown;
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
    const parsed = JSON.parse(trimmed) as unknown;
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
      throw new Error(`环境变量格式应为 KEY=VALUE：${line}`);
    }
    const key = line.slice(0, eqIdx).trim();
    const val = line.slice(eqIdx + 1).trim();
    if (key) out[key] = val;
  }
  return out;
}

export function McpManageDialog({
  instance,
  open,
  autoStartOauth = false,
  onOpenChange,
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
  open: boolean;
  autoStartOauth?: boolean;
  onOpenChange: (open: boolean) => void;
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
  const [tab, setTab] = useState<ManageTab>("settings");
  const [detail, setDetail] = useState<McpInstanceDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [oauthAutoTriedId, setOauthAutoTriedId] = useState<string | null>(null);
  const [showRawError, setShowRawError] = useState(false);

  /* ── Form Drafts ── */
  const [nameDraft, setNameDraft] = useState("");
  const [urlDraft, setUrlDraft] = useState("");
  const [authModeDraft, setAuthModeDraft] = useState<McpAuthMode>("apiKey");
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [showKeyPlain, setShowKeyPlain] = useState(false);
  const [headerPreset, setHeaderPreset] = useState<HeaderPreset>("bearer");
  const [customHeaderDraft, setCustomHeaderDraft] = useState("");
  const [showHeaderOptions, setShowHeaderOptions] = useState(false);

  const [oauthClientIdDraft, setOauthClientIdDraft] = useState("");
  const [oauthClientSecretDraft, setOauthClientSecretDraft] = useState("");
  const [showByoOauth, setShowByoOauth] = useState(false);
  const [redirectUri, setRedirectUri] = useState<string | null>(null);
  const [copiedRedirect, setCopiedRedirect] = useState(false);

  const [commandDraft, setCommandDraft] = useState("");
  const [packageManagerDraft, setPackageManagerDraft] = useState("npm");
  const [argsDraft, setArgsDraft] = useState("");
  const [envDraft, setEnvDraft] = useState("");
  const [workingDirDraft, setWorkingDirDraft] = useState("/data");
  const [bridgeImageDraft, setBridgeImageDraft] = useState("");
  const [showAdvancedStdio, setShowAdvancedStdio] = useState(false);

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
    if (!open) return;
    void api<{ redirectUri?: string }>("/api/mcp/oauth-redirect-uri")
      .then((res) => {
        if (res.redirectUri) setRedirectUri(res.redirectUri);
      })
      .catch(() => {
        /* ignore */
      });
  }, [open]);

  const hydrateDrafts = useCallback((src: McpInstanceRecord) => {
    const cfg = src.config ?? {};
    setNameDraft(src.name ?? "");
    const rawUrl =
      (typeof cfg.url === "string" && cfg.url) ||
      (typeof cfg.mcpUrl === "string" && cfg.mcpUrl) ||
      src.endpointUrl ||
      "";
    setUrlDraft(rawUrl);
    setApiKeyDraft("");
    setShowKeyPlain(false);

    const savedHeaderNames = src.credentialStatus?.headerNames ?? [];
    const resolvedHeader =
      (typeof cfg.headerName === "string" && cfg.headerName.trim()) ||
      savedHeaderNames.find((h) => h.toLowerCase() !== "authorization") ||
      "Authorization";

    if (resolvedHeader.toLowerCase() === "authorization") {
      setHeaderPreset("bearer");
      setCustomHeaderDraft("");
      setShowHeaderOptions(false);
    } else if (resolvedHeader.toLowerCase() === "x-api-key") {
      setHeaderPreset("x-api-key");
      setCustomHeaderDraft("");
      setShowHeaderOptions(true);
    } else {
      setHeaderPreset("custom");
      setCustomHeaderDraft(resolvedHeader);
      setShowHeaderOptions(true);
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
    setArgsDraft(formatArgsDraft(cfg.args));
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
      if (!silent) setLoadingDetail(true);
      try {
        const data = await api<McpInstanceDetail>(
          `/api/instances/${encodeURIComponent(instId)}`,
          { cacheTtlMs: false },
        );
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
        if (!silent) {
          toast.error(err instanceof Error ? err.message : String(err));
        }
        return null;
      } finally {
        if (!silent) setLoadingDetail(false);
      }
    },
    [instId, hydrateDrafts],
  );

  useEffect(() => {
    if (!open || !instance) {
      setDetail(null);
      setContainerLogs(null);
      setLogsOpen(false);
      setShowRawError(false);
      return;
    }
    setTab("settings");
    setShowAdvancedStdio(false);
    setShowRawError(false);
    hydrateDrafts(instance);
    void loadDetail(false, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, instId]);

  useEffect(() => {
    if (!open || !instId) return;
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
  }, [open, instId, loadDetail]);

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
      urlDraft.trim() ||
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
        (urlDraft.trim() !== resolveMcpEndpoint(mergedInst) ||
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
          toast.error(msg.error || "OAuth 授权未完成");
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
            toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(msg);
      setBusy(null);
    }
  }, [
    instId,
    urlDraft,
    mergedInst,
    oauthClientIdDraft,
    oauthClientSecretDraft,
    scope,
    loadDetail,
  ]);

  useEffect(() => {
    if (
      !open ||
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
    open,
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
  const isErr = hasMcpError(inst);
  const authErr = isMcpAuthError(inst);

  const providerHint = resolveMcpProviderAuthHint({
    id: curated?.id ?? inst.slug,
    name: inst.name,
    url: urlDraft || endpoint,
    docsUrl: curated?.docsUrl,
  });

  const diagnosis = diagnoseMcpError(inst.lastError, curated?.docsUrl);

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

  function copyRedirectUri() {
    if (!redirectUri) return;
    void navigator.clipboard?.writeText(redirectUri);
    setCopiedRedirect(true);
    setTimeout(() => setCopiedRedirect(false), 1800);
  }

  async function handleMasterToggle(next: boolean) {
    setBusy("toggle");
    try {
      await toggleMcpInstanceInScope(inst, scope, next);
      toast.success(
        scope.kind === "tenant"
          ? next
            ? `已启用 ${inst.name}`
            : `已停用 ${inst.name}`
          : scope.kind === "space"
            ? next
              ? `已在本空间启用 ${inst.name}`
              : `已在本空间停用 ${inst.name}`
            : next
              ? `已在本 Agent 启用 ${inst.name}`
              : `已在本 Agent 停用 ${inst.name}`,
      );
      await loadDetail(true, false);
      onChanged();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
      const cleanUrl = urlDraft.trim();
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
      patch.args = parseArgsDraft(argsDraft);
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
      toast.error("请先粘贴 API Key 或访问令牌，再点击保存并启用");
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleUninstall() {
    const ok = await confirm({
      title: `卸载 ${inst.name}？`,
      description:
        installScope === "tenant"
          ? "将从团队全局及所有关联 Space 与 Agent 中移除该 MCP 服务。"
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
      onOpenChange(false);
      onChanged();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  const extraCapCount = resources.length + prompts.length;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[86vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        {/* ── Header ── */}
        <DialogHeader className="shrink-0 border-b border-border/60 px-5 py-4 pr-12">
          <div className="flex items-center gap-3">
            <PluginIconTile
              brandId={curated?.oauth?.providerId ?? curated?.id}
              name={inst.name}
              homepage={curated?.docsUrl}
              mcpUrl={isRemote ? endpoint : undefined}
              fallbackIcon={Cable}
            />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <DialogTitle className="truncate">{inst.name}</DialogTitle>
                <Badge
                  variant={
                    effectiveEnabled
                      ? "success"
                      : isErr
                        ? "danger"
                        : "secondary"
                  }
                  className="text-[11px]"
                >
                  {effectiveEnabled
                    ? isRemote
                      ? "已启用"
                      : "运行中"
                    : mcpStatusLabel(inst)}
                </Badge>
              </div>
              <DialogDescription className="mt-0.5 truncate text-xs">
                {installScope === "tenant" ? (
                  <span className="text-success">已在团队全局安装</span>
                ) : installScope === "space" && scope.kind === "agent" ? (
                  <span className="text-success">
                    已在空间「{resolvedSpaceLabel}」安装
                  </span>
                ) : installScope === "agent" ? (
                  <span>Agent 专属服务</span>
                ) : (
                  <span>空间专属服务</span>
                )}
                <span> · {isRemote ? "远程 HTTP" : "容器 Stdio"}</span>
                {runtimeActive && tools.length > 0 ? (
                  <span> · {tools.length} 个工具</span>
                ) : null}
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>

        {/* ── Unified Master Enable & View Switcher Bar ── */}
        <div className="shrink-0 border-b border-border/60 bg-surface-2/50 px-5 py-2.5 dark:bg-surface-3/40">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex items-center gap-2.5">
              <Switch
                size="sm"
                checked={effectiveEnabled}
                disabled={busy !== null}
                onCheckedChange={(next) => void handleMasterToggle(next)}
              />
              <span className="text-xs font-medium">
                {scope.kind === "tenant"
                  ? "团队全局启用"
                  : scope.kind === "space"
                    ? "在本空间启用"
                    : "在本 Agent 启用"}
              </span>
              {busy === "toggle" || loadingDetail ? (
                <Loader2 className="size-3.5 animate-spin text-muted-foreground" />
              ) : null}
            </div>

            <div className="inline-flex items-center gap-0.5 rounded-lg bg-surface-2 p-0.5 ring-1 ring-border/55 dark:bg-surface-3">
              <button
                type="button"
                onClick={() => setTab("settings")}
                className={cn(
                  "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                  tab === "settings"
                    ? "bg-card text-foreground shadow-surface-1"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                设置
              </button>
              <button
                type="button"
                onClick={() => setTab("tools")}
                className={cn(
                  "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                  tab === "tools"
                    ? "bg-card text-foreground shadow-surface-1"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                工具{tools.length > 0 ? ` · ${tools.length}` : ""}
              </button>
              {extraCapCount > 0 ? (
                <button
                  type="button"
                  onClick={() => setTab("capabilities")}
                  className={cn(
                    "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                    tab === "capabilities"
                      ? "bg-card text-foreground shadow-surface-1"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  资源 · {extraCapCount}
                </button>
              ) : null}
            </div>
          </div>
        </div>

        {/* ── Scrollable Body ── */}
        <ScrollArea className="min-h-0 flex-auto">
          <div className="space-y-4 px-5 py-4">
            {/* Human-Friendly Error Diagnosis Banner */}
            {diagnosis ? (
              <div className="space-y-1.5 rounded-xl border border-destructive/25 bg-destructive/10 px-3.5 py-2.5 text-xs text-destructive">
                <div className="flex items-start gap-2">
                  <AlertCircle className="mt-0.5 size-3.5 shrink-0" />
                  <div className="min-w-0 flex-1 space-y-1">
                    <p className="font-medium">{diagnosis.title}</p>
                    <p className="text-[11px] leading-4 text-destructive/90">
                      {diagnosis.suggestion}
                    </p>
                    <div className="flex flex-wrap items-center gap-3 pt-0.5">
                      {providerHint.keyPortalUrl ? (
                        <a
                          href={providerHint.keyPortalUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-0.5 text-[11px] font-medium underline underline-offset-2"
                        >
                          {providerHint.keyPortalLabel || "前往获取密钥"}
                          <ExternalLink className="size-3" />
                        </a>
                      ) : diagnosis.docsUrl ? (
                        <a
                          href={diagnosis.docsUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-0.5 text-[11px] font-medium underline underline-offset-2"
                        >
                          查看接入文档
                          <ExternalLink className="size-3" />
                        </a>
                      ) : null}
                      <button
                        type="button"
                        onClick={() => setShowRawError((v) => !v)}
                        className="text-[11px] opacity-75 hover:opacity-100"
                      >
                        {showRawError ? "收起原始响应" : "查看原始响应"}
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

            {tab === "settings" ? (
              <div className="space-y-4">
                {/* ── Section 1: Connection & Human-Friendly Auth ── */}
                <section className="space-y-3.5 rounded-xl bg-surface-2/55 p-3.5 ring-1 ring-border/55 dark:bg-surface-3/45">
                  <div className="flex items-center justify-between gap-2">
                    <h3 className="text-xs font-semibold text-foreground">
                      {isRemote ? "连接与鉴权" : "启动命令与环境"}
                    </h3>
                    {!ownedByCurrentScope ? (
                      <span className="text-[11px] text-muted-foreground">
                        只读（继承自上级范围）
                      </span>
                    ) : null}
                  </div>

                  {isRemote ? (
                    <div className="space-y-3.5">
                      <div className="grid gap-2.5 sm:grid-cols-[11rem_minmax(0,1fr)]">
                        <div className="space-y-1">
                          <Label className="text-xs text-muted-foreground">
                            服务名称
                          </Label>
                          <Input
                            value={nameDraft}
                            disabled={!ownedByCurrentScope || busy !== null}
                            onChange={(e) => setNameDraft(e.target.value)}
                            placeholder="服务显示名称"
                          />
                        </div>
                        <div className="space-y-1">
                          <Label className="text-xs text-muted-foreground">
                            MCP 服务地址
                          </Label>
                          <Input
                            value={urlDraft}
                            disabled={!ownedByCurrentScope || busy !== null}
                            onChange={(e) => setUrlDraft(e.target.value)}
                            placeholder="https://mcp.example.com/mcp"
                            className="font-mono text-xs"
                          />
                        </div>
                      </div>

                      {ownedByCurrentScope ? (
                        <div className="space-y-3 border-t border-border/55 pt-3">
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex items-center gap-2">
                              <Label className="text-xs text-foreground">
                                认证方式
                              </Label>
                              {hasSavedToken ? (
                                <span className="text-[11px] text-success">
                                  · 已保存凭证
                                </span>
                              ) : null}
                            </div>

                            <div className="inline-flex items-center gap-0.5 rounded-lg bg-surface-2 p-0.5 ring-1 ring-border/60 dark:bg-surface-3">
                              {(
                                [
                                  { id: "apiKey", label: "API Key / 令牌" },
                                  { id: "oauth", label: "OAuth 账号授权" },
                                  { id: "none", label: "无需鉴权" },
                                ] as const
                              ).map((m) => (
                                <button
                                  key={m.id}
                                  type="button"
                                  disabled={busy !== null}
                                  onClick={() => setAuthModeDraft(m.id)}
                                  className={cn(
                                    "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                                    authModeDraft === m.id
                                      ? "bg-card text-foreground shadow-surface-1"
                                      : "text-muted-foreground hover:text-foreground",
                                  )}
                                >
                                  {m.label}
                                </button>
                              ))}
                            </div>
                          </div>

                          {authModeDraft === "apiKey" ? (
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
                                  value={apiKeyDraft}
                                  disabled={busy !== null}
                                  onChange={(e) =>
                                    setApiKeyDraft(e.target.value)
                                  }
                                  placeholder={
                                    hasSavedToken
                                      ? "已保存凭证（留空保持不变，粘贴新密钥可替换）"
                                      : providerHint.keyPlaceholder
                                  }
                                  className="pr-9 font-mono text-xs"
                                />
                                <button
                                  type="button"
                                  tabIndex={-1}
                                  aria-label={
                                    showKeyPlain ? "隐藏密钥" : "显示密钥"
                                  }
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
                                  onClick={() =>
                                    setShowHeaderOptions((v) => !v)
                                  }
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
                                        : customHeaderDraft || "自定义"}
                                  </span>
                                </button>

                                {showHeaderOptions ? (
                                  <div className="mt-2 space-y-2">
                                    <div className="flex flex-wrap gap-1.5">
                                      {(
                                        [
                                          {
                                            id: "bearer",
                                            label: "Bearer 令牌（默认）",
                                          },
                                          {
                                            id: "x-api-key",
                                            label: "X-API-Key",
                                          },
                                          {
                                            id: "custom",
                                            label: "自定义 Header",
                                          },
                                        ] as const
                                      ).map((opt) => (
                                        <button
                                          key={opt.id}
                                          type="button"
                                          onClick={() =>
                                            setHeaderPreset(opt.id)
                                          }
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
                                        value={customHeaderDraft}
                                        disabled={busy !== null}
                                        onChange={(e) =>
                                          setCustomHeaderDraft(e.target.value)
                                        }
                                        placeholder="例如：Api-Key 或 X-Auth-Token"
                                        className="h-8 font-mono text-xs"
                                      />
                                    ) : null}
                                  </div>
                                ) : null}
                              </div>
                            </div>
                          ) : authModeDraft === "oauth" ? (
                            <div className="space-y-3">
                              <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-card/80 px-3 py-2.5 ring-1 ring-border/50">
                                <div className="min-w-0 flex-1">
                                  <p className="text-xs font-medium text-foreground">
                                    {hasSavedToken && !authErr
                                      ? "已完成 OAuth 授权"
                                      : `登录 ${inst.name} 官方账号完成授权`}
                                  </p>
                                  <p className="mt-0.5 text-[11px] text-muted-foreground">
                                    自动尝试 OAuth 2.1 动态客户端注册（DCR），授权完成后将自动启用服务。
                                  </p>
                                </div>
                                <Button
                                  size="sm"
                                  variant={
                                    authErr || !hasSavedToken
                                      ? "default"
                                      : "outline"
                                  }
                                  disabled={busy !== null}
                                  onClick={() => void handleStartOauth()}
                                >
                                  {busy === "oauth" ? (
                                    <Loader2 className="size-3.5 animate-spin" />
                                  ) : (
                                    <KeyRound className="size-3.5" />
                                  )}
                                  {hasSavedToken && !authErr
                                    ? "重新授权"
                                    : "前往官方页面授权"}
                                </Button>
                              </div>

                              <div>
                                <button
                                  type="button"
                                  aria-expanded={showByoOauth}
                                  onClick={() => setShowByoOauth((v) => !v)}
                                  className="inline-flex items-center gap-1 text-[11px] text-muted-foreground transition-colors hover:text-foreground"
                                >
                                  <ChevronDown
                                    className={cn(
                                      "size-3 transition-transform duration-150",
                                      showByoOauth && "rotate-180",
                                    )}
                                  />
                                  高级：自备 OAuth 应用（Client ID / Secret）
                                </button>

                                {showByoOauth ? (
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

                                    <div className="grid gap-2.5 sm:grid-cols-2">
                                      <div className="space-y-1">
                                        <Label className="text-[11px] text-muted-foreground">
                                          Client ID
                                        </Label>
                                        <Input
                                          value={oauthClientIdDraft}
                                          disabled={busy !== null}
                                          onChange={(e) =>
                                            setOauthClientIdDraft(
                                              e.target.value,
                                            )
                                          }
                                          placeholder="选填"
                                          className="font-mono text-xs"
                                        />
                                      </div>
                                      <div className="space-y-1">
                                        <Label className="text-[11px] text-muted-foreground">
                                          Client Secret
                                        </Label>
                                        <Input
                                          type="password"
                                          autoComplete="off"
                                          value={oauthClientSecretDraft}
                                          disabled={busy !== null}
                                          onChange={(e) =>
                                            setOauthClientSecretDraft(
                                              e.target.value,
                                            )
                                          }
                                          placeholder={
                                            inst.credentialStatus
                                              ?.hasClientSecret
                                              ? "已保存（留空不变）"
                                              : "选填"
                                          }
                                        />
                                      </div>
                                    </div>
                                  </div>
                                ) : null}
                              </div>
                            </div>
                          ) : (
                            <p className="text-[11px] leading-4 text-muted-foreground">
                              不携带任何鉴权令牌直接请求 MCP 服务地址（适用于公开免鉴权服务）；保存后将清除已存的旧 API Key。
                            </p>
                          )}
                        </div>
                      ) : null}
                    </div>
                  ) : (
                    <div className="space-y-3">
                      <div className="grid gap-2.5 sm:grid-cols-[minmax(0,1fr)_8.5rem_9.5rem]">
                        <div className="space-y-1">
                          <Label className="text-xs text-muted-foreground">
                            服务名称
                          </Label>
                          <Input
                            value={nameDraft}
                            disabled={!ownedByCurrentScope || busy !== null}
                            onChange={(e) => setNameDraft(e.target.value)}
                          />
                        </div>
                        <div className="space-y-1">
                          <Label className="text-xs text-muted-foreground">
                            启动命令
                          </Label>
                          <Input
                            value={commandDraft}
                            disabled={!ownedByCurrentScope || busy !== null}
                            onChange={(e) => setCommandDraft(e.target.value)}
                            placeholder="npx"
                            className="font-mono text-xs"
                          />
                        </div>
                        <div className="space-y-1">
                          <Label className="text-xs text-muted-foreground">
                            运行器类型
                          </Label>
                          <Select
                            value={packageManagerDraft}
                            items={STDIO_PKG_ITEMS}
                            disabled={!ownedByCurrentScope || busy !== null}
                            onValueChange={(v) => {
                              if (v) setPackageManagerDraft(v);
                            }}
                          >
                            <SelectTrigger className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {STDIO_PKG_ITEMS.map((item) => (
                                <SelectItem key={item.value} value={item.value}>
                                  {item.label}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                      </div>

                      <div className="space-y-1">
                        <Label className="text-xs text-muted-foreground">
                          命令参数（每行一个参数）
                        </Label>
                        <Textarea
                          rows={2}
                          value={argsDraft}
                          disabled={!ownedByCurrentScope || busy !== null}
                          onChange={(e) => setArgsDraft(e.target.value)}
                          placeholder={
                            "-y\n@modelcontextprotocol/server-filesystem\n/data"
                          }
                          className="font-mono text-xs"
                        />
                      </div>

                      {ownedByCurrentScope ? (
                        <div className="space-y-1">
                          <div className="flex flex-wrap items-center justify-between gap-1">
                            <Label className="text-xs text-muted-foreground">
                              环境变量（KEY=VALUE，每行一项）
                            </Label>
                            {savedEnvKeys.length > 0 ? (
                              <span className="font-mono text-[11px] text-muted-foreground">
                                已存：{savedEnvKeys.join(", ")}
                              </span>
                            ) : null}
                          </div>
                          <Textarea
                            rows={2}
                            value={envDraft}
                            disabled={busy !== null}
                            onChange={(e) => setEnvDraft(e.target.value)}
                            placeholder={
                              savedEnvKeys.length > 0
                                ? "已保存的环境变量留空保持不变；输入 KEY=VALUE 可新增或覆盖"
                                : "API_KEY=your_secret_value"
                            }
                            className="font-mono text-xs"
                          />
                        </div>
                      ) : null}

                      <div>
                        <button
                          type="button"
                          aria-expanded={showAdvancedStdio}
                          onClick={() => setShowAdvancedStdio((v) => !v)}
                          className="inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
                        >
                          <ChevronDown
                            className={cn(
                              "size-3.5 transition-transform duration-150",
                              showAdvancedStdio && "rotate-180",
                            )}
                          />
                          容器目录与运行环境
                        </button>

                        {showAdvancedStdio ? (
                          <div className="mt-2.5 space-y-2.5 border-t border-border/50 pt-2.5">
                            <div className="grid gap-2.5 sm:grid-cols-2">
                              <div className="space-y-1">
                                <Label className="text-[11px] text-muted-foreground">
                                  工作目录
                                </Label>
                                <Input
                                  value={workingDirDraft}
                                  disabled={
                                    !ownedByCurrentScope || busy !== null
                                  }
                                  onChange={(e) =>
                                    setWorkingDirDraft(e.target.value)
                                  }
                                  placeholder="/data"
                                  className="font-mono text-xs"
                                />
                              </div>
                              <div className="space-y-1">
                                <Label className="text-[11px] text-muted-foreground">
                                  自定义容器镜像（可选）
                                </Label>
                                <Input
                                  value={bridgeImageDraft}
                                  disabled={
                                    !ownedByCurrentScope || busy !== null
                                  }
                                  onChange={(e) =>
                                    setBridgeImageDraft(e.target.value)
                                  }
                                  placeholder="默认自动选择桥接镜像"
                                  className="font-mono text-xs"
                                />
                              </div>
                            </div>

                            {ownedByCurrentScope ? (
                              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-card/80 px-3 py-2 ring-1 ring-border/50">
                                <div className="flex min-w-0 items-center gap-2 text-xs">
                                  <Container className="size-3.5 shrink-0 text-muted-foreground" />
                                  <span className="truncate font-mono text-[11px] text-muted-foreground">
                                    {activeContainer
                                      ? `${activeContainer.name} (${activeContainer.status})`
                                      : "暂无运行中容器"}
                                  </span>
                                </div>
                                <div className="flex items-center gap-1.5">
                                  {activeContainer ? (
                                    <Button
                                      size="xs"
                                      variant="ghost"
                                      disabled={busy !== null}
                                      onClick={() =>
                                        void handleLoadLogs(activeContainer.id)
                                      }
                                    >
                                      {busy === "logs" ? (
                                        <Loader2 className="size-3 animate-spin" />
                                      ) : (
                                        <ScrollText className="size-3" />
                                      )}
                                      日志
                                    </Button>
                                  ) : null}
                                  <Button
                                    size="xs"
                                    variant="outline"
                                    disabled={busy !== null}
                                    onClick={() => void handleRebuildStdio()}
                                  >
                                    {busy === "rebuild" ? (
                                      <Loader2 className="size-3 animate-spin" />
                                    ) : (
                                      <Hammer className="size-3" />
                                    )}
                                    重建容器
                                  </Button>
                                </div>
                              </div>
                            ) : null}

                            {logsOpen && containerLogs !== null ? (
                              <pre className="max-h-44 overflow-auto whitespace-pre-wrap rounded-lg bg-card p-2.5 font-mono text-[11px] text-muted-foreground ring-1 ring-border/50">
                                {containerLogs}
                              </pre>
                            ) : null}
                          </div>
                        ) : null}
                      </div>
                    </div>
                  )}
                </section>

                {/* ── Section 2: Tool Discovery, Exposure & Description Settings ── */}
                <section className="space-y-3 rounded-xl bg-surface-2/55 p-3.5 ring-1 ring-border/55 dark:bg-surface-3/45">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h3 className="text-xs font-semibold text-foreground">
                        工具暴露与发现策略
                      </h3>
                      <p className="mt-0.5 text-[11px] text-muted-foreground">
                        常用工具可设为「始终列出」，工具较多时推荐「按需发现」以节省上下文。
                      </p>
                    </div>
                    <ToolExposureSelect
                      value={exposureDraft}
                      disabled={!ownedByCurrentScope || busy !== null}
                      label="服务器默认展示方式"
                      onChange={(val) => setExposureDraft(val)}
                    />
                  </div>

                  <div className="space-y-1">
                    <Label className="text-xs text-muted-foreground">
                      能力简介（供 Agent 按需检索工具时参考）
                    </Label>
                    <Input
                      value={descriptionDraft}
                      disabled={!ownedByCurrentScope || busy !== null}
                      onChange={(e) => setDescriptionDraft(e.target.value)}
                      placeholder="例如：查询 Stripe 客户、账单、订阅与收款记录"
                    />
                  </div>
                </section>

                {/* ── Section 3: Provider Tool Permission Rules (if declared) ── */}
                {inst.toolPermissions && inst.toolPermissions.length > 0 ? (
                  <McpToolPermissionsPanel
                    rules={inst.toolPermissions}
                    disabled={!ownedByCurrentScope || busy !== null}
                    onChange={(ruleId, enabled) =>
                      void handleSetToolPermissionRule(ruleId, enabled)
                    }
                  />
                ) : null}
              </div>
            ) : tab === "tools" ? (
              <div className="space-y-2.5">
                <div className="flex items-center justify-between">
                  <p className="text-xs text-muted-foreground">
                    {runtimeActive
                      ? `共发现 ${tools.length} 个工具，可单独调整展示方式或启用权限`
                      : "服务尚未运行，启用服务后可加载并配置每个工具的权限"}
                  </p>
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={loadingDetail || busy !== null}
                    onClick={() => void loadDetail(false, false)}
                  >
                    <RefreshCw
                      className={cn("size-3", loadingDetail && "animate-spin")}
                    />
                    刷新
                  </Button>
                </div>

                {tools.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-border/75 py-10 text-center text-xs text-muted-foreground">
                    {loadingDetail
                      ? "正在拉取工具列表…"
                      : runtimeActive
                        ? "该服务暂未返回可用工具"
                        : "请先完成鉴权配置并启用服务"}
                  </div>
                ) : (
                  <div className="divide-y divide-border/60 rounded-xl bg-surface-2/50 ring-1 ring-border/55 dark:bg-surface-3/40">
                    {tools.map((tool) => {
                      const localName = tool.localName ?? tool.qualifiedName;
                      const permitted = isToolPermitted(tool);
                      return (
                        <div
                          key={tool.qualifiedName}
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5"
                        >
                          <div className="min-w-0 flex-1">
                            <code className="block truncate text-xs font-medium text-foreground">
                              {localName}
                            </code>
                            {tool.description ? (
                              <p className="mt-0.5 line-clamp-2 text-[11px] leading-4 text-muted-foreground">
                                {tool.description}
                              </p>
                            ) : null}
                          </div>
                          <div className="flex shrink-0 items-center gap-2.5">
                            <ToolExposureSelect
                              value={exposureOfTool(tool)}
                              disabled={!ownedByCurrentScope || busy !== null}
                              label={`${localName} 展示方式`}
                              onChange={(val) => {
                                const prev =
                                  (inst.config?.toolExposure as
                                    | Record<string, unknown>
                                    | undefined) ?? {};
                                void handlePatchQuickConfig({
                                  toolExposure: { ...prev, [localName]: val },
                                });
                              }}
                            />
                            <Switch
                              size="sm"
                              checked={permitted}
                              disabled={!ownedByCurrentScope || busy !== null}
                              aria-label={`允许调用 ${localName}`}
                              onCheckedChange={(on) =>
                                void handleSetToolPermissionRule(localName, on)
                              }
                            />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            ) : (
              <div className="space-y-3">
                {resources.length > 0 ? (
                  <section className="space-y-1.5">
                    <h3 className="text-xs font-medium text-muted-foreground">
                      Resources · {resources.length}
                    </h3>
                    <div className="divide-y divide-border/60 rounded-xl bg-surface-2/50 ring-1 ring-border/55 dark:bg-surface-3/40">
                      {resources.map((r) => (
                        <div key={r.uri} className="px-3.5 py-2">
                          <div className="text-xs font-medium">
                            {r.title || r.name}
                          </div>
                          <code className="block truncate text-[11px] text-muted-foreground">
                            {r.uri}
                          </code>
                        </div>
                      ))}
                    </div>
                  </section>
                ) : null}

                {prompts.length > 0 ? (
                  <section className="space-y-1.5">
                    <h3 className="text-xs font-medium text-muted-foreground">
                      Prompts · {prompts.length}
                    </h3>
                    <div className="divide-y divide-border/60 rounded-xl bg-surface-2/50 ring-1 ring-border/55 dark:bg-surface-3/40">
                      {prompts.map((p) => (
                        <div key={p.name} className="px-3.5 py-2">
                          <code className="text-xs font-medium">{p.name}</code>
                          {p.description || p.title ? (
                            <p className="mt-0.5 text-[11px] text-muted-foreground">
                              {p.description || p.title}
                            </p>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  </section>
                ) : null}
              </div>
            )}
          </div>
        </ScrollArea>

        {/* ── Footer ── */}
        <DialogFooter className="shrink-0 items-center border-t border-border/60 bg-surface-2/40 px-5 py-3 sm:justify-between">
          {ownedByCurrentScope ? (
            <Button
              size="sm"
              variant="destructive"
              disabled={busy !== null}
              onClick={() => void handleUninstall()}
            >
              {busy === "delete" ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Trash2 className="size-3.5" />
              )}
              卸载服务
            </Button>
          ) : installScope === "tenant" ? (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <span>该项在团队全局安装</span>
              <Button
                size="xs"
                variant="outline"
                onClick={() => {
                  onOpenChange(false);
                  onSwitchToTenant();
                }}
              >
                切换至团队全局修改配置
              </Button>
            </div>
          ) : installScope === "space" ? (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <span>该项在空间「{resolvedSpaceLabel}」安装</span>
              {resolvedOwnerSpaceId && onSwitchToSpace ? (
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => {
                    onOpenChange(false);
                    onSwitchToSpace(resolvedOwnerSpaceId);
                  }}
                >
                  切换至该空间修改配置
                </Button>
              ) : null}
            </div>
          ) : (
            <span />
          )}

          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => onOpenChange(false)}
            >
              关闭
            </Button>
            {ownedByCurrentScope && tab === "settings" ? (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy !== null || !nameDraft.trim()}
                  onClick={() => void handleSaveSettings(false)}
                >
                  {busy === "save" ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <Save className="size-3.5" />
                  )}
                  保存
                </Button>
                {isRemote && authModeDraft === "oauth" && !hasSavedToken ? (
                  <Button
                    size="sm"
                    disabled={busy !== null || !nameDraft.trim()}
                    onClick={() => void handleStartOauth()}
                  >
                    {busy === "oauth" ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <KeyRound className="size-3.5" />
                    )}
                    保存并前往授权
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    disabled={busy !== null || !nameDraft.trim()}
                    onClick={() => void handleSaveSettings(true)}
                  >
                    {busy === "save-start" ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <RefreshCw className="size-3.5" />
                    )}
                    {effectiveEnabled ? "保存并重连" : "保存并启用"}
                  </Button>
                )}
              </>
            ) : null}
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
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
    return src.raw || src.url || src.builtinId || null;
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleRemove() {
    const ok = await confirm({
      title:
        scope.kind === "tenant"
          ? `从团队全局移除 ${current.name}？`
          : scope.kind === "agent"
            ? `从本 Agent 移除 ${current.name}？`
            : `从本空间移除 ${current.name}？`,
      description:
        scope.kind === "tenant"
          ? "移除后，团队全局与所有关联 Space 和 Agent 都将卸载该技能。"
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <DialogHeader className="shrink-0 border-b border-border/60 px-5 py-4 pr-12">
          <div className="flex items-center gap-3">
            <PluginIconTile name={current.name} fallbackIcon={Zap} />
            <div className="min-w-0 flex-1">
              <DialogTitle className="truncate">
                {current.title || current.name}
              </DialogTitle>
              <DialogDescription className="mt-0.5 truncate text-xs">
                {isTenantInstalled ? (
                  <span className="text-success">已在团队全局安装</span>
                ) : isSpaceInstalled && scope.kind === "agent" ? (
                  <span className="text-success">
                    已在空间「{resolvedSpaceLabel}」安装
                  </span>
                ) : isBuiltin ? (
                  <span className="text-success">内置系统技能</span>
                ) : isAgentInstalled ? (
                  <span>已安装 · 专属技能</span>
                ) : (
                  <span>已安装 · 技能</span>
                )}
                {sourceLabel ? (
                  <span className="font-mono"> · {sourceLabel}</span>
                ) : null}
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>

        <div className="shrink-0 space-y-2 border-b border-border/60 bg-surface-2/50 px-5 py-3 dark:bg-surface-3/40">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <Switch
                size="sm"
                checked={enabledLocal}
                disabled={busy !== null}
                onCheckedChange={(next) => void toggleEnabled(next)}
              />
              <span className="text-xs font-medium">
                {scope.kind === "tenant"
                  ? "团队全局默认启用"
                  : scope.kind === "space"
                    ? "在本空间启用"
                    : "在本 Agent 启用"}
              </span>
            </div>

            {!current.builtin && ownedByCurrentScope ? (
              <div className="flex flex-wrap items-center gap-3">
                <label className="flex items-center gap-2 text-xs text-muted-foreground">
                  <span>自动更新</span>
                  <Switch
                    size="sm"
                    checked={autoUpdateLocal}
                    disabled={busy !== null}
                    onCheckedChange={(next) => void toggleAutoUpdate(next)}
                  />
                </label>
                <Button
                  size="xs"
                  variant="outline"
                  disabled={busy !== null}
                  onClick={() => void handleUpdateNow()}
                >
                  {busy === "update" ? (
                    <Loader2 className="size-3 animate-spin" />
                  ) : (
                    <RefreshCw className="size-3" />
                  )}
                  检查更新
                </Button>
              </div>
            ) : null}
          </div>
        </div>

        <ScrollArea className="min-h-0 flex-auto">
          <div className="px-5 py-4">
            {current.description ? (
              <p className="mb-3 rounded-xl bg-surface-2/70 px-3.5 py-2.5 text-xs leading-5 text-muted-foreground dark:bg-surface-3/60">
                {current.description}
              </p>
            ) : null}

            {loadingMd ? (
              <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground">
                <Loader2 className="size-4 animate-spin" />
                加载技能说明…
              </div>
            ) : markdown ? (
              <SkillMarkdown content={markdown} />
            ) : (
              <p className="py-8 text-center text-xs text-muted-foreground">
                暂无 SKILL.md 正文说明
              </p>
            )}
          </div>
        </ScrollArea>

        <DialogFooter className="shrink-0 items-center border-t border-border/60 bg-surface-2/40 px-5 py-3 sm:justify-between">
          {canRemoveInCurrentScope ? (
            <Button
              size="sm"
              variant="destructive"
              disabled={busy !== null}
              onClick={() => void handleRemove()}
            >
              {busy === "delete" ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Trash2 className="size-3.5" />
              )}
              移除技能
            </Button>
          ) : isTenantInstalled ? (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <span>该项在团队全局安装</span>
              <Button
                size="xs"
                variant="outline"
                onClick={() => {
                  onOpenChange(false);
                  onSwitchToTenant();
                }}
              >
                切换至团队全局管理
              </Button>
            </div>
          ) : isSpaceInstalled && scope.kind === "agent" ? (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <span>该项在空间「{resolvedSpaceLabel}」安装</span>
              {agentSpaceId && onSwitchToSpace ? (
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => {
                    onOpenChange(false);
                    onSwitchToSpace(agentSpaceId);
                  }}
                >
                  切换至该空间管理
                </Button>
              ) : null}
            </div>
          ) : (
            <span className="text-xs text-muted-foreground">
              系统内置技能，可通过上方开关控制是否启用
            </span>
          )}

          <Button size="sm" variant="ghost" onClick={() => onOpenChange(false)}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
