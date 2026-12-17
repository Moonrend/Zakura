"use client";

import {
  builtinAcpProfiles,
  type AcpPublicProfile,
} from "@zakura/shared";
import { ApiError, api } from "@/lib/api";
import { CURATED_OAUTH_MCPS, type UnifiedMcpConfig } from "@/lib/mcp-config";

export type PluginScopeKind = "tenant" | "space" | "agent";

export type PluginScope =
  | { kind: "tenant" }
  | { kind: "space"; spaceId: string }
  | { kind: "agent"; agentId: string };

export type PluginCategory =
  | "all"
  | "skills"
  | "mcp"
  | "acp"
  | "connectors"
  | "web"
  | "memory";

export const PLUGIN_CATEGORY_IDS: readonly PluginCategory[] = [
  "all",
  "skills",
  "mcp",
  "acp",
  "connectors",
  "web",
  "memory",
] as const;

export const CATEGORY_ALLOWED_SCOPES: Record<
  PluginCategory,
  readonly PluginScopeKind[]
> = {
  all: ["tenant", "space", "agent"],
  skills: ["tenant", "space", "agent"],
  mcp: ["tenant", "space", "agent"],
  acp: ["space"],
  connectors: ["space", "agent"],
  web: ["tenant", "space"],
  memory: ["tenant", "space", "agent"],
};

export function isPluginCategory(val: string | null | undefined): val is PluginCategory {
  return Boolean(val && (PLUGIN_CATEGORY_IDS as readonly string[]).includes(val));
}

export function pluginScopeKey(scope: PluginScope): string {
  if (scope.kind === "tenant") return "tenant";
  if (scope.kind === "space") return `space:${scope.spaceId}`;
  return `agent:${scope.agentId}`;
}

export function serializePluginScope(scope: PluginScope): string {
  return pluginScopeKey(scope);
}

export function parsePluginScope(raw: string | null | undefined): PluginScope {
  if (!raw || raw === "tenant") return { kind: "tenant" };
  if (raw.startsWith("space:")) {
    const spaceId = raw.slice("space:".length).trim();
    if (spaceId) return { kind: "space", spaceId };
  }
  if (raw.startsWith("agent:")) {
    const agentId = raw.slice("agent:".length).trim();
    if (agentId) return { kind: "agent", agentId };
  }
  return { kind: "tenant" };
}

export function coerceScopeForCategory(
  scope: PluginScope,
  category: PluginCategory,
  spaces: ReadonlyArray<{ id: string; isDefault?: boolean }>,
  agents: ReadonlyArray<{ id: string; spaceId?: string }>,
  fallbackSpaceId?: string,
): PluginScope {
  const allowed = CATEGORY_ALLOWED_SCOPES[category];

  const pickTargetSpaceId = (): string | undefined => {
    if (
      fallbackSpaceId &&
      (spaces.length === 0 || spaces.some((s) => s.id === fallbackSpaceId))
    ) {
      return fallbackSpaceId;
    }
    return (
      spaces.find((s) => s.isDefault)?.id ??
      spaces[0]?.id ??
      fallbackSpaceId
    );
  };

  if (allowed.includes(scope.kind)) {
    if (scope.kind === "tenant") return scope;
    if (scope.kind === "space") {
      if (
        scope.spaceId &&
        (spaces.length === 0 || spaces.some((s) => s.id === scope.spaceId))
      ) {
        return scope;
      }
    } else if (scope.kind === "agent") {
      if (
        scope.agentId &&
        (agents.length === 0 || agents.some((a) => a.id === scope.agentId))
      ) {
        return scope;
      }
    }
  }

  if (scope.kind === "agent" && !allowed.includes("agent")) {
    const agent = agents.find((a) => a.id === scope.agentId);
    if (allowed.includes("space") && agent?.spaceId) {
      return { kind: "space", spaceId: agent.spaceId };
    }
  }

  if (scope.kind === "tenant" && !allowed.includes("tenant")) {
    const targetSpaceId = pickTargetSpaceId();
    if (targetSpaceId && allowed.includes("space")) {
      return { kind: "space", spaceId: targetSpaceId };
    }
  }

  for (const kind of allowed) {
    if (kind === "tenant") return { kind: "tenant" };
    if (kind === "space") {
      const targetSpaceId = pickTargetSpaceId();
      if (targetSpaceId) return { kind: "space", spaceId: targetSpaceId };
    }
    if (kind === "agent") {
      const targetAgentId = agents[0]?.id;
      if (targetAgentId) return { kind: "agent", agentId: targetAgentId };
    }
  }

  if (allowed.includes("space")) {
    return { kind: "space", spaceId: pickTargetSpaceId() ?? "" };
  }
  if (allowed.includes("agent")) {
    return { kind: "agent", agentId: agents[0]?.id ?? "" };
  }
  return { kind: "tenant" };
}

export type PluginCategoryMeta = {
  id: PluginCategory;
  label: string;
  actionVerb: "安装" | "配置";
  actionNoun: string;
  tenantSubtitle: string;
  spaceSubtitle: string;
  agentSubtitle: string;
};

export const PLUGIN_CATEGORIES: PluginCategoryMeta[] = [
  {
    id: "all",
    label: "全部插件",
    actionVerb: "安装",
    actionNoun: "插件",
    tenantSubtitle: "在团队全局安装技能与远程 HTTP MCP 服务，并配置团队共享的网页检索与长期记忆。",
    spaceSubtitle: "管理该空间继承的团队插件，或为该空间的工作区与 Agent 安装扩展与 ACP 代理。",
    agentSubtitle: "管理该 Agent 继承的团队与空间插件，或单独为该 Agent 安装专属技能、MCP 与消息通道。",
  },
  {
    id: "skills",
    label: "技能",
    actionVerb: "安装",
    actionNoun: "技能",
    tenantSubtitle: "在团队全局安装技能包，所有 Space 与 Agent 默认启用并可按空间或 Agent 独立开关。",
    spaceSubtitle: "为该空间安装专有技能或登记工作区目录，也可按需停用团队全局技能。",
    agentSubtitle: "为该 Agent 安装专属技能包，或按需启用、停用从团队全局与所属空间继承的技能。",
  },
  {
    id: "mcp",
    label: "MCP 服务",
    actionVerb: "安装",
    actionNoun: "MCP 服务",
    tenantSubtitle: "在团队全局接入远程 HTTP MCP 服务，对所有 Space 与 Agent 生效；Stdio 服务请切换至具体 Space 或 Agent 安装。",
    spaceSubtitle: "挂载或停用团队远程 MCP 服务，并管理运行在该空间服务器上的 Stdio MCP。",
    agentSubtitle: "为该 Agent 安装专属 HTTP 或 Stdio MCP 服务，也可独立开关从团队与空间继承的 MCP。",
  },
  {
    id: "acp",
    label: "ACP 代理",
    actionVerb: "配置",
    actionNoun: "ACP 代理",
    tenantSubtitle: "ACP 编程代理运行在具体 Space 的工作区电脑中。",
    spaceSubtitle: "在该空间的服务器电脑上拉取、探测并登录 Claude Code、Codex、Gemini CLI 等代理。",
    agentSubtitle: "ACP 编程代理按所属 Space 的服务器电脑统一配置。",
  },
  {
    id: "connectors",
    label: "消息与连接",
    actionVerb: "配置",
    actionNoun: "消息连接",
    tenantSubtitle: "消息通道绑定在具体 Space 与负责响应的 Agent 上。",
    spaceSubtitle: "将该空间的 Agent 接入 Slack、Discord、Telegram、微信、GitHub 等消息渠道。",
    agentSubtitle: "将该 Agent 直接绑定至 Slack、Discord、Telegram、微信、GitHub 等消息机器人通道。",
  },
  {
    id: "web",
    label: "网页检索",
    actionVerb: "配置",
    actionNoun: "网页检索",
    tenantSubtitle: "配置团队共享的搜索引擎与网页正文抓取提供商，支持多凭据轮询。",
    spaceSubtitle: "控制该空间内 Agent 是否允许使用团队全局配置的网页搜索与抓取能力。",
    agentSubtitle: "网页检索按团队全局与所属空间级别统一控制。",
  },
  {
    id: "memory",
    label: "长期记忆",
    actionVerb: "配置",
    actionNoun: "长期记忆",
    tenantSubtitle: "管理团队全局长期记忆后端与向量检索配置，供各 Space 与 Agent 按需开启。",
    spaceSubtitle: "控制该空间内 Agent 是否允许启用团队全局配置的长期记忆服务。",
    agentSubtitle: "控制该 Agent 是否启用长期记忆，并可指定使用特定记忆后端或跟随团队默认。",
  },
];

/* ── MCP Instances ─────────────────────────────────────── */

export type McpInstanceRecord = {
  id: string;
  name: string;
  slug: string;
  providerId: string;
  provider?: { name?: string | null; category?: string | null } | null;
  type?: string | null;
  kind?: "http" | "stdio" | (string & {}) | null;
  status: string;
  healthStatus?: string | null;
  endpointUrl?: string | null;
  config?: Record<string, unknown>;
  lastError?: string | null;
  credentialStatus?: {
    hasToken?: boolean;
    hasHeaders?: boolean;
    headerNames?: string[];
    hasClientSecret?: boolean;
    envKeys?: string[];
  };
  installScope?: "tenant" | "space" | "agent";
  ownerSpaceId?: string | null;
  ownerAgentId?: string | null;
  boundSpaceIds?: string[];
  bound?: boolean;
  spaceBound?: boolean;
  enabled?: boolean;
  agentDisabled?: boolean;
};

export type SpaceMcpInstanceRecord = McpInstanceRecord & {
  bound?: boolean;
  enabled?: boolean;
  installScope?: "tenant" | "space";
  kind?: "http" | "stdio";
  type?: "mcp";
};

export type AgentMcpInstanceRecord = McpInstanceRecord & {
  enabled: boolean;
  agentDisabled?: boolean;
  ownerAgentId?: string | null;
};

export function isStdioMcp(inst: McpInstanceRecord): boolean {
  if (inst.kind === "stdio" || inst.providerId === "stdio-mcp") return true;
  const cmd = inst.config?.command;
  return typeof cmd === "string" && cmd.trim().length > 0;
}

export function isMcpInstance(inst: McpInstanceRecord): boolean {
  if (inst.type && inst.type !== "mcp") return false;
  if (inst.type === "mcp") return true;
  return Boolean(
    inst.provider?.category === "mcp" ||
      inst.providerId === "generic-mcp" ||
      inst.providerId === "stdio-mcp" ||
      inst.providerId === "openviking" ||
      inst.kind === "http" ||
      inst.kind === "stdio" ||
      inst.installScope ||
      inst.endpointUrl ||
      typeof inst.config?.url === "string" ||
      typeof inst.config?.mcpUrl === "string" ||
      typeof inst.config?.command === "string",
  );
}

export function resolveMcpOwnerSpaceId(inst: McpInstanceRecord): string | null {
  if (typeof inst.ownerSpaceId === "string" && inst.ownerSpaceId.trim()) {
    return inst.ownerSpaceId.trim();
  }
  const cfgOwner = inst.config?.ownerSpaceId;
  if (typeof cfgOwner === "string" && cfgOwner.trim()) {
    return cfgOwner.trim();
  }
  const cfgSpace = inst.config?.spaceId;
  if (typeof cfgSpace === "string" && cfgSpace.trim()) {
    return cfgSpace.trim();
  }
  return null;
}

export function resolveMcpOwnerAgentId(inst: McpInstanceRecord): string | null {
  if (typeof inst.ownerAgentId === "string" && inst.ownerAgentId.trim()) {
    return inst.ownerAgentId.trim();
  }
  const cfgOwner = inst.config?.ownerAgentId;
  if (typeof cfgOwner === "string" && cfgOwner.trim()) {
    return cfgOwner.trim();
  }
  const cfgAgent = inst.config?.agentId;
  if (typeof cfgAgent === "string" && cfgAgent.trim()) {
    return cfgAgent.trim();
  }
  return null;
}

export function resolveMcpInstallScope(
  inst: McpInstanceRecord,
): "tenant" | "space" | "agent" {
  if (
    inst.installScope === "agent" ||
    inst.config?.installScope === "agent" ||
    Boolean(resolveMcpOwnerAgentId(inst))
  ) {
    return "agent";
  }
  if (inst.installScope === "tenant" || inst.config?.installScope === "tenant") {
    return "tenant";
  }
  if (inst.installScope === "space" || inst.config?.installScope === "space") {
    return "space";
  }
  if (isStdioMcp(inst)) {
    return "space";
  }
  if ((inst.boundSpaceIds?.length ?? 0) > 1) {
    return "tenant";
  }
  if (!resolveMcpOwnerSpaceId(inst)) {
    return "tenant";
  }
  return "space";
}

export function resolveMcpEndpoint(inst: McpInstanceRecord): string {
  if (
    isStdioMcp(inst) &&
    typeof inst.config?.command === "string" &&
    inst.config.command
  ) {
    const args = Array.isArray(inst.config.args)
      ? inst.config.args.filter((x): x is string => typeof x === "string").join(" ")
      : "";
    return args ? `${inst.config.command} ${args}` : inst.config.command;
  }
  if (typeof inst.config?.mcpUrl === "string" && inst.config.mcpUrl) {
    return inst.config.mcpUrl;
  }
  if (inst.endpointUrl) return inst.endpointUrl;
  if (typeof inst.config?.url === "string" && inst.config.url) {
    return inst.config.url;
  }
  if (typeof inst.config?.command === "string" && inst.config.command) {
    const args = Array.isArray(inst.config.args)
      ? inst.config.args.filter((x): x is string => typeof x === "string").join(" ")
      : "";
    return args ? `${inst.config.command} ${args}` : inst.config.command;
  }
  return "";
}

export function hasMcpError(inst: Pick<McpInstanceRecord, "status" | "healthStatus" | "lastError">): boolean {
  if (inst.status === "error" || inst.status === "unhealthy" || inst.healthStatus === "unhealthy") {
    return true;
  }
  return Boolean(inst.lastError && inst.lastError.trim().length > 0);
}

export function isMcpAuthError(inst: Pick<McpInstanceRecord, "lastError" | "config">): boolean {
  if (inst.config?.authRequired === true) return true;
  const err = inst.lastError ?? "";
  return /AUTH_REQUIRED|missing_api_key|missing required Authorization|\b401\b|\b403\b|unauthorized|invalid_token/i.test(
    err,
  );
}

export function isMcpRuntimeActive(
  inst: Pick<McpInstanceRecord, "status" | "healthStatus" | "lastError">,
): boolean {
  return (inst.status === "running" || inst.status === "ready") && !hasMcpError(inst);
}

export function isMcpScopeBound(
  inst: McpInstanceRecord,
  scope: PluginScope,
  boundSpaceIds?: Set<string>,
): boolean {
  if (scope.kind === "tenant") return true;
  if (scope.kind === "space") {
    if (typeof inst.bound === "boolean") return inst.bound;
    if (typeof inst.enabled === "boolean") return inst.enabled;
    return Boolean(
      boundSpaceIds?.has(inst.id) || inst.boundSpaceIds?.includes(scope.spaceId),
    );
  }
  return !inst.agentDisabled && (isMcpRuntimeActive(inst) ? inst.enabled !== false : true);
}

export function isMcpEffectiveEnabled(
  inst: McpInstanceRecord,
  scope: PluginScope,
  boundSpaceIds?: Set<string>,
): boolean {
  if (!isMcpRuntimeActive(inst)) return false;
  if (scope.kind === "tenant") return true;
  if (scope.kind === "space") {
    if (typeof inst.enabled === "boolean") return inst.enabled;
    return isMcpScopeBound(inst, scope, boundSpaceIds);
  }
  return inst.enabled !== false && !inst.agentDisabled;
}

export function mcpStatusLabel(inst: McpInstanceRecord): string {
  const remote = !isStdioMcp(inst);
  if (hasMcpError(inst)) {
    return isMcpAuthError(inst) ? "待配置鉴权" : "异常";
  }
  if (inst.status === "running" || inst.status === "ready") return remote ? "已启用" : "运行中";
  if (inst.status === "starting") return remote ? "启用中" : "启动中";
  if (inst.status === "stopping") return remote ? "停用中" : "停止中";
  if (inst.status === "stopped") return remote ? "未启用" : "已停止";
  return inst.status;
}

export type McpProviderAuthHint = {
  keyPlaceholder: string;
  keyTip: string;
  keyPortalUrl?: string;
  keyPortalLabel?: string;
  preferApiKeyDefault?: boolean;
};

export function resolveMcpProviderAuthHint(opts: {
  id?: string | null;
  name?: string | null;
  url?: string | null;
  docsUrl?: string | null;
}): McpProviderAuthHint {
  const hay = `${opts.id ?? ""} ${opts.name ?? ""} ${opts.url ?? ""}`.toLowerCase();

  if (hay.includes("stripe")) {
    return {
      keyPlaceholder: "rk_live_... 或 sk_test_...",
      keyTip: "推荐使用 Stripe 受限密钥（Restricted API Key，以 rk_ 开头），按需勾选账单/客户读取权限即可。",
      keyPortalUrl: "https://dashboard.stripe.com/apikeys",
      keyPortalLabel: "前往 Stripe 获取 API Key",
      preferApiKeyDefault: true,
    };
  }
  if (hay.includes("github")) {
    return {
      keyPlaceholder: "ghp_... 或 github_pat_...",
      keyTip: "填写 GitHub Personal Access Token（Fine-grained 或 Classic PAT），无需注册 OAuth 应用。",
      keyPortalUrl: "https://github.com/settings/personal-access-tokens/new",
      keyPortalLabel: "创建 GitHub 访问令牌",
      preferApiKeyDefault: true,
    };
  }
  if (hay.includes("sentry")) {
    return {
      keyPlaceholder: "sntryu_...",
      keyTip: "可使用 OAuth 一键登录，或粘贴 Sentry User Auth Token。",
      keyPortalUrl: "https://sentry.io/settings/account/api/auth-tokens/",
      keyPortalLabel: "创建 Sentry Auth Token",
    };
  }
  if (hay.includes("context7")) {
    return {
      keyPlaceholder: "ctx7sk-...",
      keyTip: "支持免密钥基础调用，填写 Context7 API Key 可获得更高调用配额。",
      keyPortalUrl: "https://context7.com/dashboard",
      keyPortalLabel: "获取 Context7 API Key",
    };
  }
  if (hay.includes("notion")) {
    return {
      keyPlaceholder: "ntn_... 或 secret_...",
      keyTip: "推荐通过 OAuth 一键授权选择页面，或填入 Notion 内部集成密钥。",
      keyPortalUrl: "https://www.notion.so/profile/integrations",
      keyPortalLabel: "管理 Notion 集成密钥",
    };
  }
  if (hay.includes("linear")) {
    return {
      keyPlaceholder: "lin_api_...",
      keyTip: "推荐通过 OAuth 一键登录 Linear，或使用个人 API Key。",
      keyPortalUrl: "https://linear.app/settings/api",
      keyPortalLabel: "获取 Linear API Key",
    };
  }
  if (hay.includes("supabase")) {
    return {
      keyPlaceholder: "sbp_...",
      keyTip: "可使用 OAuth 登录，或填入 Supabase Personal Access Token。",
      keyPortalUrl: "https://supabase.com/dashboard/account/tokens",
      keyPortalLabel: "创建 Supabase Token",
    };
  }
  return {
    keyPlaceholder: "粘贴 API Key 或访问令牌",
    keyTip: "默认作为 Authorization: Bearer 令牌发送；若服务要求 X-API-Key 等请求头可在下方切换。",
    keyPortalUrl: opts.docsUrl || undefined,
    keyPortalLabel: opts.docsUrl ? "查看官方接入文档" : undefined,
  };
}

export type ParsedMcpErrorDiagnosis = {
  title: string;
  suggestion: string;
  docsUrl?: string;
  rawDetail: string;
  preferTab?: "apiKey" | "oauth";
};

export function diagnoseMcpError(
  rawError: string | null | undefined,
  fallbackDocsUrl?: string | null,
): ParsedMcpErrorDiagnosis | null {
  const raw = (rawError ?? "").trim();
  if (!raw) return null;

  const urlMatch = raw.match(/https?:\/\/[^\s"'<>}\\)]+/);
  const docsUrl = urlMatch?.[0] || fallbackDocsUrl || undefined;

  if (/missing_api_key|no valid api key/i.test(raw)) {
    return {
      title: "尚未配置 API Key（401 未授权）",
      suggestion:
        "该服务需要有效密钥才能连接。在下方「API Key / 令牌」中粘贴密钥并点击「保存并启用」，或切换至「OAuth 账号授权」登录。",
      docsUrl,
      rawDetail: raw,
      preferTab: "apiKey",
    };
  }
  if (/\b401\b|unauthorized|invalid_token|AUTH_REQUIRED|missing required Authorization/i.test(raw)) {
    return {
      title: "身份凭证未通过验证（401 未授权）",
      suggestion:
        "当前未提供凭证或令牌已失效。请在下方粘贴有效 API Key / 令牌，或使用「OAuth 账号授权」完成登录。",
      docsUrl,
      rawDetail: raw,
    };
  }
  if (/\b403\b|forbidden|insufficient_scope/i.test(raw)) {
    return {
      title: "权限不足（403 拒绝访问）",
      suggestion:
        "当前密钥或授权账号缺少访问该 MCP 服务的权限范围（Scope），请检查密钥权限后替换。",
      docsUrl,
      rawDetail: raw,
    };
  }
  if (/clientId required/i.test(raw)) {
    return {
      title: "该服务不支持自动 OAuth 客户端注册",
      suggestion:
        "建议直接切换至「API Key / 令牌」粘贴密钥即可启用；若必须走 OAuth，请展开高级选项填写自备 Client ID。",
      docsUrl,
      rawDetail: raw,
      preferTab: "apiKey",
    };
  }
  if (/mcpUrl required|no HTTP URL/i.test(raw)) {
    return {
      title: "缺少有效的 MCP 服务地址",
      suggestion: "请检查并填写完整的 https:// 服务地址后保存。",
      docsUrl,
      rawDetail: raw,
    };
  }
  return {
    title: "服务连接或启动异常",
    suggestion: "请检查服务地址、网络连通性或启动参数配置后重试。",
    docsUrl,
    rawDetail: raw,
  };
}

export function matchCuratedMcp(inst: McpInstanceRecord): UnifiedMcpConfig | null {
  const endpoint = resolveMcpEndpoint(inst).replace(/\/$/, "").toLowerCase();
  const lowerName = inst.name.toLowerCase();
  const lowerSlug = inst.slug.toLowerCase();
  return (
    CURATED_OAUTH_MCPS.find((m) => {
      const mUrl = (m.mcpUrl ?? "").replace(/\/$/, "").toLowerCase();
      if (mUrl && endpoint && mUrl === endpoint) return true;
      if (m.name.toLowerCase() === lowerName) return true;
      return lowerSlug === m.id.toLowerCase() || lowerSlug.startsWith(`${m.id.toLowerCase()}-`);
    }) ?? null
  );
}

export function isCuratedMcpInstalled(
  mcp: UnifiedMcpConfig,
  instances: McpInstanceRecord[],
  scope: PluginScope,
  boundIds?: Set<string>,
): boolean {
  const url = mcp.mcpUrl?.replace(/\/$/, "").toLowerCase();
  return instances.some((inst) => {
    const instScope = resolveMcpInstallScope(inst);
    const ownerId = resolveMcpOwnerSpaceId(inst);
    const ownerAgentId = resolveMcpOwnerAgentId(inst);
    const inScope =
      scope.kind === "tenant"
        ? instScope === "tenant"
        : scope.kind === "space"
          ? instScope === "space" &&
            (ownerId === scope.spaceId ||
              typeof inst.bound === "boolean" ||
              Boolean(boundIds?.has(inst.id)) ||
              Boolean(inst.boundSpaceIds?.includes(scope.spaceId)))
          : instScope === "agent" &&
            (!ownerAgentId || ownerAgentId === scope.agentId);
    if (!inScope) return false;
    if (inst.name.toLowerCase() === mcp.name.toLowerCase()) return true;
    if (inst.slug.toLowerCase().includes(mcp.id.toLowerCase())) return true;
    const instUrl = resolveMcpEndpoint(inst).replace(/\/$/, "").toLowerCase();
    return Boolean(url && instUrl === url);
  });
}

export async function listMcpInstances(): Promise<McpInstanceRecord[]> {
  const list = await api<McpInstanceRecord[]>("/api/instances", { cacheTtlMs: false });
  return list.filter(
    (inst) => isMcpInstance(inst) && resolveMcpInstallScope(inst) !== "agent",
  );
}

export async function listTenantMcpInstances(): Promise<McpInstanceRecord[]> {
  try {
    const res = await api<{ instances?: McpInstanceRecord[] } | McpInstanceRecord[]>(
      "/api/mcp/instances",
      { cacheTtlMs: false },
    );
    const list = Array.isArray(res) ? res : (res.instances ?? []);
    return list.filter(
      (inst) => isMcpInstance(inst) && resolveMcpInstallScope(inst) === "tenant",
    );
  } catch {
    const list = await listMcpInstances();
    return list.filter((inst) => resolveMcpInstallScope(inst) === "tenant");
  }
}

export async function listSpaceMcpInstances(
  spaceId: string,
): Promise<SpaceMcpInstanceRecord[]> {
  try {
    const res = await api<
      | { spaceId?: string; instances?: SpaceMcpInstanceRecord[] }
      | SpaceMcpInstanceRecord[]
    >(`/api/spaces/${encodeURIComponent(spaceId)}/mcp`, { cacheTtlMs: false });
    const list = Array.isArray(res) ? res : (res.instances ?? []);
    return list.filter(
      (inst) => isMcpInstance(inst) && resolveMcpInstallScope(inst) === "space",
    );
  } catch (err) {
    if (err instanceof ApiError && (err.status === 404 || err.status === 405)) {
      const all = await listMcpInstances();
      return all
        .filter((inst) => {
          const instScope = resolveMcpInstallScope(inst);
          const ownerId = resolveMcpOwnerSpaceId(inst);
          const bound = Boolean(inst.boundSpaceIds?.includes(spaceId));
          return instScope === "space" && (ownerId === spaceId || bound);
        })
        .map((inst): SpaceMcpInstanceRecord => {
          const bound = Boolean(inst.boundSpaceIds?.includes(spaceId));
          return {
            ...inst,
            type: "mcp",
            kind: isStdioMcp(inst) ? "stdio" : "http",
            installScope: "space",
            bound,
            enabled: bound && isMcpRuntimeActive(inst),
          };
        });
    }
    throw err;
  }
}

export async function setSpaceMcpEnabled(
  spaceId: string,
  instanceId: string,
  enabled: boolean,
): Promise<void> {
  try {
    await api(
      `/api/spaces/${encodeURIComponent(spaceId)}/mcp/${encodeURIComponent(instanceId)}`,
      {
        method: "PATCH",
        json: { enabled },
      },
    );
  } catch (err) {
    if (err instanceof ApiError && (err.status === 404 || err.status === 405)) {
      if (enabled) {
        await bindSpaceMcp(spaceId, instanceId);
      } else {
        await unbindSpaceMcp(spaceId, instanceId);
      }
      return;
    }
    throw err;
  }
}

export async function listAgentMcpInstances(agentId: string): Promise<{
  agentId: string;
  spaceId: string;
  instances: AgentMcpInstanceRecord[];
}> {
  const res = await api<{
    agentId?: string;
    spaceId?: string;
    instances?: AgentMcpInstanceRecord[];
  }>(`/api/agents/${encodeURIComponent(agentId)}/mcp`, { cacheTtlMs: false });
  return {
    agentId: res.agentId ?? agentId,
    spaceId: res.spaceId ?? "",
    instances: (res.instances ?? []).filter(
      (inst) => isMcpInstance(inst) && resolveMcpInstallScope(inst) === "agent",
    ),
  };
}

export async function setAgentMcpEnabled(
  agentId: string,
  instanceId: string,
  enabled: boolean,
): Promise<void> {
  await api(
    `/api/agents/${encodeURIComponent(agentId)}/mcp/${encodeURIComponent(instanceId)}`,
    {
      method: "PATCH",
      json: { enabled },
    },
  );
}

export async function bindSpaceMcp(spaceId: string, instanceId: string): Promise<void> {
  await api(`/api/spaces/${encodeURIComponent(spaceId)}/bindings`, {
    method: "POST",
    json: { instanceId },
  });
}

export async function unbindSpaceMcp(spaceId: string, instanceId: string): Promise<void> {
  await api(
    `/api/spaces/${encodeURIComponent(spaceId)}/bindings/${encodeURIComponent(instanceId)}`,
    { method: "DELETE" },
  );
}

export async function startMcpInstance(instanceId: string): Promise<void> {
  await api(`/api/instances/${encodeURIComponent(instanceId)}/start`, {
    method: "POST",
  });
}

export async function stopMcpInstance(instanceId: string): Promise<void> {
  await api(`/api/instances/${encodeURIComponent(instanceId)}/stop`, {
    method: "POST",
  });
}

export async function toggleMcpInstanceInScope(
  inst: McpInstanceRecord,
  scope: PluginScope,
  next: boolean,
): Promise<void> {
  const installScope = resolveMcpInstallScope(inst);
  const ownerSpaceId = resolveMcpOwnerSpaceId(inst);
  const ownerAgentId = resolveMcpOwnerAgentId(inst);
  const ownedByCurrentScope =
    scope.kind === "tenant"
      ? installScope === "tenant"
      : scope.kind === "space"
        ? installScope === "space" && (!ownerSpaceId || ownerSpaceId === scope.spaceId)
        : installScope === "agent" && (!ownerAgentId || ownerAgentId === scope.agentId);

  if (scope.kind === "tenant") {
    if (next) {
      await startMcpInstance(inst.id);
    } else {
      await stopMcpInstance(inst.id);
    }
    return;
  }

  if (scope.kind === "space") {
    if (next) {
      await setSpaceMcpEnabled(scope.spaceId, inst.id, true);
      if (!isMcpRuntimeActive(inst)) {
        await startMcpInstance(inst.id);
      }
    } else {
      await setSpaceMcpEnabled(scope.spaceId, inst.id, false);
      if (ownedByCurrentScope && (inst.status === "running" || inst.status === "ready" || inst.status === "starting")) {
        await stopMcpInstance(inst.id).catch(() => undefined);
      }
    }
    return;
  }

  if (next) {
    await setAgentMcpEnabled(scope.agentId, inst.id, true);
    if (ownedByCurrentScope && !isMcpRuntimeActive(inst)) {
      await startMcpInstance(inst.id);
    }
  } else {
    await setAgentMcpEnabled(scope.agentId, inst.id, false);
    if (ownedByCurrentScope && (inst.status === "running" || inst.status === "ready" || inst.status === "starting")) {
      await stopMcpInstance(inst.id).catch(() => undefined);
    }
  }
}

export async function deleteMcpInstance(instanceId: string): Promise<void> {
  await api(`/api/instances/${encodeURIComponent(instanceId)}`, {
    method: "DELETE",
  });
}

/* ── ACP Catalog ───────────────────────────────────────── */

export type AcpCatalogItem = {
  id: string;
  name: string;
  description: string;
  homepage?: string;
  iconUrl?: string;
  repository?: string;
  command?: string;
};

const ACP_BRAND_HOMEPAGES: Record<string, string> = {
  "claude-code": "https://claude.ai",
  claude: "https://claude.ai",
  codex: "https://openai.com",
  "openai-codex": "https://openai.com",
  "gemini-cli": "https://gemini.google.com",
  gemini: "https://gemini.google.com",
  opencode: "https://opencode.ai",
  goose: "https://block.xyz",
  aider: "https://aider.chat",
  cline: "https://cline.bot",
  "roo-code": "https://roocode.com",
  amp: "https://ampcode.com",
  "qwen-code": "https://qwenlm.ai",
  cursor: "https://cursor.com",
  augment: "https://augmentcode.com",
  "kilo-code": "https://kilocode.ai",
  droid: "https://factory.ai",
  openhands: "https://all-hands.dev",
};

const PRIORITY_ACP_IDS = [
  "claude-code",
  "codex",
  "gemini-cli",
  "opencode",
  "goose",
  "cline",
  "aider",
  "qwen-code",
  "amp",
  "roo-code",
];

export function acpHomepageForId(id: string, fallbackWebsite?: string): string | undefined {
  if (fallbackWebsite) return fallbackWebsite;
  const normalized = id.toLowerCase();
  if (ACP_BRAND_HOMEPAGES[normalized]) return ACP_BRAND_HOMEPAGES[normalized];
  for (const [key, url] of Object.entries(ACP_BRAND_HOMEPAGES)) {
    if (normalized.includes(key)) return url;
  }
  return undefined;
}

type RawRegistryAgent = {
  id: string;
  name?: string;
  displayName?: string;
  description?: string;
  website?: string;
  repository?: string;
  icon?: string;
  command?: string;
};

export async function fetchAcpCatalog(): Promise<AcpCatalogItem[]> {
  const builtin = builtinAcpProfiles();
  const byId = new Map<string, AcpCatalogItem>();

  for (const p of builtin) {
    byId.set(p.id, {
      id: p.id,
      name: p.displayName || p.id,
      description: p.description || `${p.displayName} ACP 编程代理适配器`,
      homepage: acpHomepageForId(p.id),
      command: p.command,
    });
  }

  try {
    const res = await api<{
      adapters?: RawRegistryAgent[];
      agents?: RawRegistryAgent[];
    }>("/api/acp/registry", { cacheTtlMs: 60_000 });
    const list = res.adapters ?? res.agents ?? [];
    for (const item of list) {
      if (!item?.id) continue;
      const prev = byId.get(item.id);
      byId.set(item.id, {
        id: item.id,
        name: prev?.name || item.displayName || item.name || item.id,
        description:
          prev?.description ||
          item.description ||
          "通过 Agent Client Protocol 接入的编程代理",
        homepage: acpHomepageForId(item.id, item.website) ?? prev?.homepage,
        iconUrl: item.icon ?? prev?.iconUrl,
        repository: item.repository ?? prev?.repository,
        command: item.command ?? prev?.command,
      });
    }
  } catch {
    /* builtinAcpProfiles provides immediate complete fallback */
  }

  const all = Array.from(byId.values());
  all.sort((a, b) => {
    const ia = PRIORITY_ACP_IDS.indexOf(a.id);
    const ib = PRIORITY_ACP_IDS.indexOf(b.id);
    if (ia !== -1 && ib !== -1) return ia - ib;
    if (ia !== -1) return -1;
    if (ib !== -1) return 1;
    return a.name.localeCompare(b.name, "zh");
  });
  return all;
}

export function profileToCatalogItem(p: AcpPublicProfile): AcpCatalogItem {
  return {
    id: p.id,
    name: p.displayName || p.id,
    description: p.description || `${p.displayName} ACP 编程代理`,
    homepage: acpHomepageForId(p.id),
    command: p.command,
  };
}

/* ── Messaging Platforms & Channel Bindings ────────────── */

export type MessagingPlatformCatalogItem = {
  id: string;
  name: string;
  description: string;
  homepage: string;
};

export const MESSAGING_PLATFORM_CATALOG: MessagingPlatformCatalogItem[] = [
  {
    id: "slack",
    name: "Slack",
    description: "在 Slack 频道或私聊中直接 @ 空间内的 Agent 协同工作",
    homepage: "https://slack.com",
  },
  {
    id: "discord",
    name: "Discord",
    description: "接入 Discord 服务器频道与子区消息对话",
    homepage: "https://discord.com",
  },
  {
    id: "telegram",
    name: "Telegram",
    description: "通过 Telegram Bot 随时随地发起会话与任务审批",
    homepage: "https://telegram.org",
  },
  {
    id: "weixin",
    name: "微信 Weixin",
    description: "接入微信消息通路，在移动端与空间 Agent 实时沟通",
    homepage: "https://weixin.qq.com",
  },
  {
    id: "github",
    name: "GitHub",
    description: "在 Issue 与 Pull Request 评论中触发 Agent 协作与代码审查",
    homepage: "https://github.com",
  },
  {
    id: "linear",
    name: "Linear",
    description: "在 Linear 工单动态中指派与响应研发任务",
    homepage: "https://linear.app",
  },
  {
    id: "teams",
    name: "Microsoft Teams",
    description: "接入企业 Teams 团队频道与私信机器人",
    homepage: "https://teams.microsoft.com",
  },
  {
    id: "gchat",
    name: "Google Chat",
    description: "接入 Google Workspace 聊天室与直连会话",
    homepage: "https://chat.google.com",
  },
  {
    id: "whatsapp",
    name: "WhatsApp",
    description: "通过 WhatsApp Business 消息接口响应对话",
    homepage: "https://whatsapp.com",
  },
  {
    id: "mattermost",
    name: "Mattermost",
    description: "接入自托管 Mattermost 团队协作频道",
    homepage: "https://mattermost.com",
  },
];

export const MESSAGING_PLATFORM_LABELS: Record<string, string> = {
  zakurabot: "Zakura Bot",
  resend: "Resend Email",
  webex: "Webex",
  mattermost: "Mattermost",
  weixin: "微信 Weixin",
  slack: "Slack",
  teams: "Microsoft Teams",
  gchat: "Google Chat",
  discord: "Discord",
  telegram: "Telegram",
  github: "GitHub",
  linear: "Linear",
  whatsapp: "WhatsApp",
  twilio: "Twilio",
  messenger: "Messenger",
};

export const MESSAGING_PLATFORM_HOMEPAGES: Record<string, string> = {
  zakurabot: "https://github.com/Moonrend/zakura-bot",
  slack: "https://slack.com",
  discord: "https://discord.com",
  telegram: "https://telegram.org",
  teams: "https://teams.microsoft.com",
  gchat: "https://chat.google.com",
  whatsapp: "https://whatsapp.com",
  messenger: "https://messenger.com",
  github: "https://github.com",
  linear: "https://linear.app",
  webex: "https://webex.com",
  mattermost: "https://mattermost.com",
  twilio: "https://twilio.com",
  resend: "https://resend.com",
  weixin: "https://weixin.qq.com",
};

export type RemoteChannelBinding = {
  id: string;
  spaceId: string;
  agentId: string;
  platform: string;
  profileKey: string;
  label: string;
  enabled: boolean;
  credentialsEnabled: boolean;
};

export async function fetchSpaceRemoteChannels(
  spaceId: string,
): Promise<RemoteChannelBinding[]> {
  try {
    const res = await api<{ bindings?: RemoteChannelBinding[] }>(
      `/api/remote-channels?spaceId=${encodeURIComponent(spaceId)}`,
      { cacheTtlMs: false },
    );
    return (res.bindings ?? []).filter(
      (b) => b.platform !== "email" && b.platform !== "zakurabot",
    );
  } catch {
    return [];
  }
}

export async function fetchAgentRemoteChannels(
  agentId: string,
  spaceId?: string,
): Promise<RemoteChannelBinding[]> {
  try {
    const qs = spaceId
      ? `?spaceId=${encodeURIComponent(spaceId)}`
      : `?agentId=${encodeURIComponent(agentId)}`;
    const res = await api<{ bindings?: RemoteChannelBinding[] }>(
      `/api/remote-channels${qs}`,
      { cacheTtlMs: false },
    );
    return (res.bindings ?? []).filter(
      (b) =>
        b.agentId === agentId &&
        b.platform !== "email" &&
        b.platform !== "zakurabot",
    );
  } catch {
    return [];
  }
}

export async function setRemoteChannelEnabled(
  bindingId: string,
  enabled: boolean,
): Promise<void> {
  await api(`/api/remote-channels/${encodeURIComponent(bindingId)}`, {
    method: "PATCH",
    json: { enabled },
  });
}

/* ── Global Web & Memory Summaries ─────────────────────── */

export type GlobalWebSummary = {
  configured: boolean;
  searchConfigured: boolean;
  fetchConfigured: boolean;
  summary: string;
};

export async function fetchGlobalWebSummary(): Promise<GlobalWebSummary> {
  try {
    const res = await api<{
      webSearch?: {
        engines?: Array<{ id: string; name: string }>;
        config?: {
          defaultEngine?: string;
          engines?: Record<
            string,
            { enabled?: boolean; slots?: Array<{ usePlatform?: boolean }> }
          >;
        };
      };
      webFetch?: {
        backends?: Array<{ id: string; name: string }>;
        config?: {
          defaultBackend?: string;
          backends?: Record<
            string,
            { enabled?: boolean; slots?: Array<{ usePlatform?: boolean }> }
          >;
        };
      };
    }>("/api/capabilities");

    const sEngines = res.webSearch?.config?.engines ?? {};
    const sEnabled = Object.entries(sEngines).filter(
      ([, v]) => v?.enabled && (v.slots?.length ?? 0) > 0,
    );
    const fBackends = res.webFetch?.config?.backends ?? {};
    const fEnabled = Object.entries(fBackends).filter(
      ([, v]) => v?.enabled && (v.slots?.length ?? 0) > 0,
    );

    const resolveName = (
      entries: Array<[string, { slots?: Array<{ usePlatform?: boolean }> }]>,
      preferredId: string | undefined,
      metas: Array<{ id: string; name: string }>,
    ) => {
      if (!entries.length) return null;
      const picked =
        entries.find(([k]) => k === preferredId) ?? entries[0]!;
      const slots = picked[1].slots ?? [];
      if (slots.length > 0 && slots.every((s) => s.usePlatform)) {
        return "Zakura 自动";
      }
      return metas.find((m) => m.id === picked[0])?.name ?? picked[0];
    };

    const searchName = resolveName(
      sEnabled,
      res.webSearch?.config?.defaultEngine,
      res.webSearch?.engines ?? [],
    );
    const fetchName = resolveName(
      fEnabled,
      res.webFetch?.config?.defaultBackend,
      res.webFetch?.backends ?? [],
    );

    const searchConfigured = sEnabled.length > 0;
    const fetchConfigured = fEnabled.length > 0;
    const configured = searchConfigured || fetchConfigured;
    const summary = `${searchName ? `搜索：${searchName}` : "搜索：未配置"} · ${
      fetchName ? `抓取：${fetchName}` : "抓取：未配置"
    }`;

    return {
      configured,
      searchConfigured,
      fetchConfigured,
      summary,
    };
  } catch {
    return {
      configured: false,
      searchConfigured: false,
      fetchConfigured: false,
      summary: "网页搜索与正文抓取",
    };
  }
}

export type GlobalMemorySummary = {
  configured: boolean;
  defaultName: string | null;
  count: number;
  summary: string;
};

export async function fetchGlobalMemorySummary(): Promise<GlobalMemorySummary> {
  try {
    const res = await api<{
      providers?: Array<{
        id: string;
        name: string;
        kind: string;
        isDefault: boolean;
      }>;
    }>("/api/memory-providers");
    const list = res.providers ?? [];
    const def = list.find((p) => p.isDefault) ?? list[0] ?? null;
    return {
      configured: list.length > 0,
      defaultName: def?.name ?? null,
      count: list.length,
      summary: def
        ? `默认后端：${def.name}${list.length > 1 ? `（共 ${list.length} 个）` : ""}`
        : "尚未配置长期记忆后端",
    };
  } catch {
    return {
      configured: false,
      defaultName: null,
      count: 0,
      summary: "长期记忆后端配置",
    };
  }
}
