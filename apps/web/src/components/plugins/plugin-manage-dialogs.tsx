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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { PluginIconTile } from "@/components/plugins/plugin-row-card";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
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
    if (!open || !instance) {
      setDetail(null);
      setContainerLogs(null);
      setLogsOpen(false);
      return;
    }
    setTab("settings");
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
      onOpenChange(false);
      onChanged();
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
  const tabs: Array<{ id: ManageTab; label: string }> = [
    { id: "settings", label: "连接" },
    { id: "tools", label: "工具" },
  ];
  if (resources.length || prompts.length) tabs.push({ id: "capabilities", label: "资源" });


  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex min-w-0 flex-col gap-0 overflow-y-auto p-0 sm:max-w-2xl [overflow-wrap:anywhere]">
        <DialogHeader className="max-h-[30dvh] shrink-0 flex-row flex-wrap items-center justify-between gap-3 overflow-y-auto px-4 pt-4 pr-12 sm:px-6 sm:pt-6 sm:pr-14">
          <DialogTitle className="flex min-w-0 items-center gap-3 text-xl leading-tight font-normal">
            <PluginIconTile category="mcp" title={inst.name} homepage={curated?.docsUrl ?? curated?.mcpUrl} />
            {inst.name}
          </DialogTitle>
          <label className="flex items-center gap-2">
            {enableLabel}
            <Switch aria-label={enableLabel} checked={effectiveEnabled} disabled={busy !== null || loadingDetail}
              onCheckedChange={(next) => void handleMasterToggle(next)} />
          </label>
        </DialogHeader>
        <div className="mx-4 mt-3 flex shrink-0 flex-wrap items-center gap-1 rounded-xl bg-muted/60 p-1 sm:mx-6">
          {tabs.map((item) => (
            <button key={item.id} type="button" aria-pressed={tab === item.id}
              onClick={() => setTab(item.id)}
              className={cn("rounded-lg px-3 py-2 transition-colors ease-fluid active:bg-active focus-visible:ring-2 focus-visible:ring-ring", tab === item.id
                ? "bg-popover font-medium text-foreground shadow-surface-1"
                : "text-muted-foreground hover:bg-hover hover:text-foreground")}>
              {item.label}
            </button>
          ))}
          {tab === "tools" && !loadError ? (
            <Button className="ml-auto" variant="ghost" disabled={loadingDetail || busy !== null}
              onClick={() => void loadDetail(false, false)}>{loadingDetail ? "刷新中…" : "刷新"}</Button>
          ) : null}
        </div>
        <div key={tab} className="min-h-20 space-y-4 overflow-y-auto motion-safe:animate-in motion-safe:fade-in motion-safe:duration-150 px-4 py-4 sm:px-6">
          {loadError ? (
            <div role="alert" className="flex flex-wrap items-center gap-2">
              <span className="min-w-0">{loadError}</span>
              <Button variant="outline" disabled={loadingDetail} onClick={() => void loadDetail(false, !detail)}>重试</Button>
            </div>
          ) : null}
          {tab === "settings" ? (
            <>
              {inst.lastError ? (
                <McpConnectionError error={inst.lastError} secrets={[apiKeyDraft, oauthClientSecretDraft]} />
              ) : hasMcpError(inst) ? (
                <p role="alert" className="text-destructive">连接失败，请检查{isRemote ? "服务地址和认证方式" : "启动命令和日志"}。</p>
              ) : null}
              {!ownedByCurrentScope ? (
                <>
                  <p className="text-muted-foreground">
                    {installScope === "tenant" ? "由团队管理" : installScope === "space" ? `由${resolvedSpaceLabel}管理` : "由所属 Agent 管理"}
                  </p>
                  {isRemote && endpoint ? <p>{safeConnectionText(endpoint)}</p> : null}
                  {descriptionDraft ? <p className="whitespace-pre-wrap">{descriptionDraft}</p> : null}
                </>
              ) : (
                <>
                  <fieldset className="min-w-0 space-y-4" disabled={!canEdit}>
                    <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
                      <label className="block min-w-0 space-y-1">服务名称
                        <Input value={nameDraft} onChange={(e) => setNameDraft(e.target.value)} />
                      </label>
                      {isRemote ? (
                        <label className="block min-w-0 space-y-1">服务地址
                          <Input value={urlDraft} autoComplete="off" type={safeConnectionText(urlDraft) !== urlDraft ? "password" : "text"}
                            placeholder={savedPrivateUrl ? `${safeConnectionText(savedPrivateUrl)}（留空不变）` : "https://mcp.example.com/mcp"}
                            onChange={(e) => setUrlDraft(e.target.value)} />
                        </label>
                      ) : (
                        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-3">
                          <label className="block min-w-0 space-y-1">启动命令
                            <Input value={commandDraft} onChange={(e) => setCommandDraft(e.target.value)} />
                          </label>
                          <div className="space-y-1">
                            <span>运行器</span>
                            <Select value={packageManagerDraft} items={STDIO_PKG_ITEMS} disabled={!canEdit}
                              onValueChange={(next) => { if (next) setPackageManagerDraft(next); }}>
                              <SelectTrigger className="w-full" aria-label="运行器"><SelectValue /></SelectTrigger>
                              <SelectContent>
                                {STDIO_PKG_ITEMS.map((item) => (
                                  <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          </div>
                        </div>
                      )}
                    </div>
                    {isRemote ? (
                      <>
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
                        {authModeDraft === "oauth" && !needsOauth ? (
                          <Button variant="outline" disabled={!canEdit} onClick={() => void handleStartOauth()}>
                            {busy === "oauth" ? "等待授权…" : "重新授权"}
                          </Button>
                        ) : null}
                        {curated?.docsUrl && (authModeDraft !== "apiKey" || providerHint.keyPortalUrl !== curated.docsUrl) ? (
                          <a className="inline-block underline underline-offset-4" target="_blank" rel="noreferrer" href={curated.docsUrl}>接入文档</a>
                        ) : null}
                      </>
                    ) : (
                      <>
                        <label className="block space-y-1">命令参数（每行一项）
                          <Textarea rows={2} value={argsDraft} spellCheck={false}
                            placeholder={savedPrivateArgs ? "已保存敏感参数，留空不变" : undefined}
                            onChange={(e) => setArgsDraft(e.target.value)} />
                        </label>
                        <label className="block space-y-1">环境变量（每行一项 KEY=VALUE）
                          {savedEnvKeys.length ? (
                            <span className="block text-muted-foreground">已保存：{savedEnvKeys.join("、")}</span>
                          ) : null}
                          <Textarea rows={2} value={envDraft} autoComplete="off" spellCheck={false}
                            placeholder={savedEnvKeys.length ? "留空不变" : undefined}
                            onChange={(e) => setEnvDraft(e.target.value)} />
                        </label>
                        <div className="grid gap-3 sm:grid-cols-2">
                          <label className="block min-w-0 space-y-1">工作目录
                            <Input value={workingDirDraft} placeholder="/data" onChange={(e) => setWorkingDirDraft(e.target.value)} />
                          </label>
                          <label className="block min-w-0 space-y-1">容器镜像（选填）
                            <Input value={bridgeImageDraft} onChange={(e) => setBridgeImageDraft(e.target.value)} />
                          </label>
                        </div>
                        <div className="flex flex-wrap gap-2">
                          {activeContainer ? (
                            <Button variant="outline" disabled={!canEdit} onClick={() => void handleLoadLogs(activeContainer.id)}>
                              {busy === "logs" ? "读取中…" : logsOpen ? "刷新日志" : "查看日志"}
                            </Button>
                          ) : null}
                          <Button variant="outline" disabled={!canEdit} onClick={() => void handleRebuildStdio()}>
                            {busy === "rebuild" ? "重建中…" : "重建容器"}
                          </Button>
                        </div>
                        {logsOpen && containerLogs !== null ? (
                          <pre className="max-h-48 overflow-auto whitespace-pre-wrap text-sm">{safeConnectionText(containerLogs)}</pre>
                        ) : null}
                      </>
                    )}
                    <div className="grid items-end gap-3 rounded-xl bg-muted/50 p-3 sm:grid-cols-[minmax(0,1fr)_auto]">
                      <label className="block min-w-0 space-y-1">服务简介
                        <Input value={descriptionDraft} onChange={(e) => setDescriptionDraft(e.target.value)} />
                      </label>
                      <div className="space-y-1">
                        <p>工具默认展示方式</p>
                        <ToolExposureSelect value={exposureDraft} disabled={!canEdit} label="工具默认展示方式" onChange={setExposureDraft} />
                      </div>
                    </div>
                  </fieldset>
                </>
              )}
            </>
          ) : tab === "tools" ? (
            <>
              {inst.toolPermissions?.length ? (
                <McpToolPermissionsPanel rules={inst.toolPermissions} disabled={!canEdit}
                  onChange={(ruleId, enabled) => void handleSetToolPermissionRule(ruleId, enabled)} />
              ) : null}
              {tools.length === 0 && loadError ? null : tools.length === 0 ? (
                <p role="status" className="text-muted-foreground">
                  {loadingDetail ? "正在加载工具…" : runtimeActive ? "暂无可用工具" : "启用服务后可查看工具。"}
                </p>
              ) : (
                <ul className="space-y-1">
                  {tools.map((tool) => {
                    const localName = tool.localName ?? tool.qualifiedName;
                    return (
                      <li key={tool.qualifiedName} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0">
                        <div className="min-w-0 flex-1 basis-52">
                          <p>{localName}</p>
                          {tool.description ? <p className="mt-1 text-muted-foreground">{tool.description}</p> : null}
                        </div>
                        <div className="flex items-center gap-3">
                          <ToolExposureSelect value={exposureOfTool(tool)} disabled={!canEdit}
                            label={`${localName} 展示方式`} onChange={(val) => {
                              const prev = (inst.config?.toolExposure as Record<string, unknown> | undefined) ?? {};
                              void handlePatchQuickConfig({ toolExposure: { ...prev, [localName]: val } });
                            }} />
                          <Switch checked={isToolPermitted(tool)} disabled={!canEdit} aria-label={`允许调用 ${localName}`}
                            onCheckedChange={(on) => void handleSetToolPermissionRule(localName, on)} />
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          ) : (
            <>
              {resources.length ? (
                <Card size="sm" className="gap-1 bg-muted/50 px-4 shadow-none">
                  <h3 className="text-base font-medium">资源</h3>
                  <ul className="space-y-1">
                    {resources.map((resource) => (
                      <li key={resource.uri} className="py-3">
                        <p>{resource.title || resource.name}</p>
                        {resource.description ? <p className="mt-1 text-muted-foreground">{resource.description}</p> : null}
                        <p className="mt-1 text-muted-foreground">{safeConnectionText(resource.uri)}</p>
                      </li>
                    ))}
                  </ul>
                </Card>
              ) : null}
              {prompts.length ? (
                <Card size="sm" className="gap-1 bg-muted/50 px-4 shadow-none">
                  <h3 className="text-base font-medium">提示词</h3>
                  <ul className="space-y-1">
                    {prompts.map((prompt) => (
                      <li key={prompt.name} className="py-3">
                        <p>{prompt.name}</p>
                        {prompt.description || prompt.title ? <p className="mt-1 text-muted-foreground">{prompt.description || prompt.title}</p> : null}
                      </li>
                    ))}
                  </ul>
                </Card>
              ) : null}
              {!resources.length && !prompts.length ? <p>暂无资源</p> : null}
            </>
          )}
        </div>
        {tab === "settings" && (ownedByCurrentScope || installScope === "tenant" || (installScope === "space" && resolvedOwnerSpaceId && onSwitchToSpace)) ? (
          <DialogFooter className="shrink-0 flex-row flex-wrap items-center justify-end bg-muted/40 px-4 py-3 sm:px-6">
            {ownedByCurrentScope ? (
              <>
                <Button className="mr-auto text-destructive" variant="ghost" disabled={!canEdit} onClick={() => void handleUninstall()}>
                  {busy === "delete" ? "卸载中…" : "卸载"}
                </Button>
                <Button variant="outline" disabled={!canSave} onClick={() => void handleSaveSettings(false)}>
                  {busy === "save" ? "保存中…" : "保存"}
                </Button>
                {needsOauth ? (
                  <Button disabled={!canSave} onClick={() => void handleStartOauth()}>
                    {busy === "oauth" ? "等待授权…" : "授权并启用"}
                  </Button>
                ) : (
                  <Button disabled={!canSave} onClick={() => void handleSaveSettings(true)}>
                    {busy === "save-start" ? "连接中…" : effectiveEnabled ? "保存并重连" : "保存并启用"}
                  </Button>
                )}
              </>
            ) : installScope === "tenant" ? (
              <Button variant="outline" onClick={() => { onOpenChange(false); onSwitchToTenant(); }}>前往团队设置</Button>
            ) : installScope === "space" && resolvedOwnerSpaceId && onSwitchToSpace ? (
              <Button variant="outline" onClick={() => { onOpenChange(false); onSwitchToSpace(resolvedOwnerSpaceId); }}>前往空间设置</Button>
            ) : null}
          </DialogFooter>
        ) : null}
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
  const owner = isBuiltin ? "内置技能" : ownedByCurrentScope ? "" : isTenantInstalled ? "团队" : resolvedSpaceLabel;
  const source = [owner, sourceLabel && safeConnectionText(sourceLabel)].filter(Boolean).join(" · ");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="min-w-0 grid-cols-1 overflow-y-auto p-4 sm:max-w-2xl sm:p-6 [overflow-wrap:anywhere]">
        <DialogHeader className="gap-1 pr-8">
          <DialogTitle className="flex items-center gap-3 text-xl leading-tight font-normal">
            <PluginIconTile category="skills" title={current.title || current.name} />
            {current.title || current.name}
          </DialogTitle>
          {source ? <DialogDescription>{source}</DialogDescription> : null}
        </DialogHeader>
        <Card size="sm" className="flex-row flex-wrap items-center gap-x-5 gap-y-3 bg-muted/50 px-4 shadow-none">
          <label className="flex items-center gap-2">
            <Switch aria-label={enableLabel} checked={enabledLocal} disabled={busy !== null}
              onCheckedChange={(next) => void toggleEnabled(next)} />
            {enableLabel}
          </label>
          {canRemoveInCurrentScope ? (
            <>
              <label className="flex items-center gap-2">
                <Switch aria-label="自动更新" checked={autoUpdateLocal} disabled={busy !== null}
                  onCheckedChange={(next) => void toggleAutoUpdate(next)} />
                自动更新
              </label>
              <Button variant="outline" disabled={busy !== null} onClick={() => void handleUpdateNow()}>
                {busy === "update" ? "更新中…" : "检查更新"}
              </Button>
              <Button className="ml-auto text-destructive" variant="ghost" disabled={busy !== null} onClick={() => void handleRemove()}>
                {busy === "delete" ? "移除中…" : "移除技能"}
              </Button>
            </>
          ) : isTenantInstalled && scope.kind !== "tenant" ? (
            <Button variant="outline" onClick={() => { onOpenChange(false); onSwitchToTenant(); }}>前往团队设置</Button>
          ) : isSpaceInstalled && scope.kind === "agent" && agentSpaceId && onSwitchToSpace ? (
            <Button variant="outline" onClick={() => { onOpenChange(false); onSwitchToSpace(agentSpaceId); }}>前往空间设置</Button>
          ) : null}
        </Card>
        {current.description ? <p className="whitespace-pre-wrap text-muted-foreground">{current.description}</p> : null}
        {loadingMd ? (
          <p role="status" className="text-muted-foreground">正在加载技能说明…</p>
        ) : mdFailed ? (
          <div role="alert" className="flex flex-wrap items-center gap-3">
            技能说明加载失败
            <Button variant="outline" onClick={() => void loadMarkdown()}>重试</Button>
          </div>
        ) : markdown ? (
          <div className="min-w-0 overflow-x-auto"><SkillMarkdown content={markdown} /></div>
        ) : !current.description ? <p className="text-muted-foreground">暂无技能说明</p> : null}
      </DialogContent>
    </Dialog>
  );
}
