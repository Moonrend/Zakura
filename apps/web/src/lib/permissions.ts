// Team permissions: what a member may manage. Owners and admins always have
// everything; members get the team's defaults plus per-member overrides, all
// decided by the server. The client only uses this to hide or disable
// controls the server would refuse.

export const PERMISSION_KEYS = [
  "agents.manage",
  "plugins.manage",
  "models.manage",
  "spaces.manage",
  "spaces.delete",
  "computers.manage",
  "automations.manage",
  "approvals.manage",
  "apikeys.manage",
  "devices.manage",
  "network.manage",
  "usage.view",
  "audit.view",
] as const;

export type PermissionKey = (typeof PERMISSION_KEYS)[number];

export type PermissionGroup = "Agent 与插件" | "空间与电脑" | "团队与设备";

export type PermissionCatalogItem = {
  key: string;
  label: string;
  description: string;
  group: string;
  defaultForMembers: boolean;
  /** For keys bound to an Agent. Missing on older servers: see agentDefault. */
  defaultForAgents?: boolean;
};

/**
 * Used until the server's catalog arrives (and for permission wording in
 * notices). The server's catalog wins wherever it is available.
 */
export const FALLBACK_CATALOG: PermissionCatalogItem[] = [
  { key: "agents.manage", label: "管理 Agent", description: "新建、编辑和删除 Agent 与 Bot，配置 ACP 代理，登录和退出空间的 ACP 账号。", group: "Agent 与插件", defaultForMembers: true },
  { key: "plugins.manage", label: "管理插件", description: "为空间和 Agent 配置技能、MCP、消息连接、联网搜索和记忆。", group: "Agent 与插件", defaultForMembers: true },
  { key: "models.manage", label: "管理模型", description: "添加和修改模型服务商、模型与路由。", group: "Agent 与插件", defaultForMembers: true },
  { key: "spaces.manage", label: "管理空间", description: "新建空间，修改空间设置和项目。", group: "空间与电脑", defaultForMembers: true },
  { key: "spaces.delete", label: "删除空间", description: "删除空间及其中的 Agent、对话和文件。", group: "空间与电脑", defaultForMembers: false },
  { key: "computers.manage", label: "管理电脑", description: "为空间添加和连接电脑，启动和停止工作区。", group: "空间与电脑", defaultForMembers: true },
  { key: "automations.manage", label: "管理自动化", description: "新建、修改和删除例行任务。", group: "空间与电脑", defaultForMembers: true },
  { key: "approvals.manage", label: "管理工具审批", description: "修改空间的工具审批规则和审批模型，允许例行任务跳过工具审批。", group: "空间与电脑", defaultForMembers: false },
  { key: "apikeys.manage", label: "管理 API 密钥", description: "新建和管理自己的 API 密钥。管理员可以管理所有人的密钥。", group: "团队与设备", defaultForMembers: true },
  { key: "devices.manage", label: "管理设备", description: "添加、更新和移除运行节点与设备。", group: "团队与设备", defaultForMembers: false },
  { key: "network.manage", label: "管理网络", description: "修改网络与对外暴露设置。", group: "团队与设备", defaultForMembers: false },
  { key: "usage.view", label: "查看用量", description: "查看团队的用量统计。", group: "团队与设备", defaultForMembers: false },
  { key: "audit.view", label: "查看审计日志", description: "查看团队的安全审计日志。", group: "团队与设备", defaultForMembers: false },
];

export const PERMISSION_GROUPS: PermissionGroup[] = ["Agent 与插件", "空间与电脑", "团队与设备"];

export type PermissionViewer = {
  role?: string | null;
  isPlatformAdmin?: boolean;
};

export type PermissionSet = {
  role: string;
  permissions: Record<string, boolean>;
};

export type PermissionOverride = "allow" | "deny";

export function isTeamAdminRole(role: string | null | undefined) {
  return role === "owner" || role === "admin";
}

export function permissionLabel(key: string, catalog: PermissionCatalogItem[] = FALLBACK_CATALOG) {
  return catalog.find((item) => item.key === key)?.label ?? FALLBACK_CATALOG.find((item) => item.key === key)?.label ?? key;
}

/** The member default for a key, from the catalog or the planned defaults. */
export function memberDefault(key: string, catalog: PermissionCatalogItem[] = FALLBACK_CATALOG) {
  return (catalog.find((item) => item.key === key) ?? FALLBACK_CATALOG.find((item) => item.key === key))?.defaultForMembers ?? false;
}

/**
 * Whether the viewer may do `key`. Owners, admins and platform admins may do
 * everything; members get the server's answer, or the catalog defaults when
 * the server sent none.
 */
export function hasPermission(
  set: PermissionSet | null | undefined,
  key: PermissionKey | string,
  viewer: PermissionViewer = {},
) {
  const role = set?.role ?? viewer.role;
  if (isTeamAdminRole(role) || viewer.isPlatformAdmin) return true;
  const value = set?.permissions[key];
  if (typeof value === "boolean") return value;
  return memberDefault(key);
}

/**
 * The default for an Agent's own API keys: the catalog's, or the member
 * default with API key management off (an Agent's key can't mint more keys).
 */
export function agentDefault(key: string, catalog: PermissionCatalogItem[] = FALLBACK_CATALOG) {
  const item = catalog.find((entry) => entry.key === key) ?? FALLBACK_CATALOG.find((entry) => entry.key === key);
  if (typeof item?.defaultForAgents === "boolean") return item.defaultForAgents;
  return key === "apikeys.manage" ? false : (item?.defaultForMembers ?? false);
}

/** The result of a member's override against the team default. */
export function effectivePermission(defaultValue: boolean, override: PermissionOverride | null | undefined) {
  if (override === "allow") return true;
  if (override === "deny") return false;
  return defaultValue;
}

export function groupCatalog(catalog: PermissionCatalogItem[]) {
  const order = new Map<string, number>(PERMISSION_GROUPS.map((group, index) => [group, index]));
  const groups = new Map<string, PermissionCatalogItem[]>();
  for (const item of catalog) {
    const list = groups.get(item.group) ?? [];
    list.push(item);
    groups.set(item.group, list);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => (order.get(a) ?? 99) - (order.get(b) ?? 99))
    .map(([group, items]) => ({ group, items }));
}

/** The notice for a control the viewer may not use. */
export function permissionNeededText(key: string, catalog?: PermissionCatalogItem[]) {
  return `需要「${permissionLabel(key, catalog)}」权限，请联系团队管理员。`;
}

type ErrorBody = { code?: unknown; permission?: unknown; error?: unknown };

/** The sentence to show for a 403 permission_denied body, or null for other errors. */
export function permissionDeniedText(body: ErrorBody | null | undefined) {
  if (!body || body.code !== "permission_denied") return null;
  if (typeof body.error === "string" && body.error.trim()) return body.error;
  return typeof body.permission === "string" ? permissionNeededText(body.permission) : "你没有执行这个操作的权限，请联系团队管理员。";
}

export function isPermissionDenied(err: unknown): err is Error & { body: ErrorBody } {
  return Boolean(
    err && typeof err === "object" && "body" in err && (err as { body?: ErrorBody }).body?.code === "permission_denied",
  );
}

/** Any error as the sentence to show; permission errors read the server's sentence. */
export function errorText(err: unknown) {
  if (isPermissionDenied(err)) return permissionDeniedText(err.body) ?? err.message;
  return err instanceof Error ? err.message : String(err);
}

/** How long a fetched permission set is trusted before a focus refreshes it. */
export const PERMISSIONS_STALE_MS = 5 * 60_000;

export function isStale(fetchedAt: number | null, now: number, staleMs = PERMISSIONS_STALE_MS) {
  return fetchedAt === null || now - fetchedAt >= staleMs;
}

/** Reads a permission set from /api/me/permissions or a payload that carries one. */
export function parsePermissionSet(raw: unknown): PermissionSet | null {
  if (!raw || typeof raw !== "object") return null;
  const value = raw as { role?: unknown; permissions?: unknown };
  if (!value.permissions || typeof value.permissions !== "object") return null;
  const permissions: Record<string, boolean> = {};
  for (const [key, allowed] of Object.entries(value.permissions as Record<string, unknown>)) {
    if (typeof allowed === "boolean") permissions[key] = allowed;
  }
  return { role: typeof value.role === "string" ? value.role : "member", permissions };
}

export const PERMISSION_DENIED_EVENT = "zakura_permission_denied";
export const PERMISSIONS_CHANGED_EVENT = "zakura_permissions_changed";
