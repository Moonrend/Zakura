// Who sees which settings and server pages. The sidebar renders these; the
// rules live here so they can be tested without a DOM.

import { hasPermission, isTeamAdminRole, type PermissionKey } from "@/lib/permissions";

export type NavViewer = {
  multiTenant: boolean;
  isPlatformAdmin: boolean;
  role?: string;
  /** The viewer's team permissions (usePermissions().can). Omitted, role defaults apply. */
  can?: (key: PermissionKey) => boolean;
};

export type NavLink = {
  id: string;
  href: string;
  label: string;
  /** Extra route prefixes that belong to this page (detail routes). */
  also?: string[];
};

export type NavGroup = { id: "personal" | "team"; label: string; items: NavLink[] };

const SETTINGS_PREFIXES = ["/dashboard/settings", "/dashboard/people", "/dashboard/keys", "/dashboard/tool-calls"];

function under(pathname: string, prefix: string) {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

export function isSettingsPath(pathname: string) {
  return SETTINGS_PREFIXES.some((prefix) => under(pathname, prefix));
}

export function navLinkActive(link: NavLink, pathname: string, exact = false) {
  if (exact ? pathname === link.href : under(pathname, link.href)) return true;
  return (link.also ?? []).some((prefix) => under(pathname, prefix));
}

export function settingsNav({ multiTenant, isPlatformAdmin, role, can }: NavViewer): NavGroup[] {
  const managesTeam = isTeamAdminRole(role);
  const allowed = (key: PermissionKey) => (can ? can(key) : hasPermission(null, key, { role }));
  const team: NavLink[] = [
    { id: "team", href: "/dashboard/settings/team", label: "成员", also: ["/dashboard/people"] },
    { id: "permissions", href: "/dashboard/settings/permissions", label: "权限" },
  ];
  if (multiTenant) team.push({ id: "teams", href: "/dashboard/settings/teams", label: "我的团队" });
  // Login and security policy stay with owners and admins.
  if (managesTeam) team.push({ id: "identity", href: "/dashboard/settings/identity", label: "身份认证" });
  team.push(
    { id: "keys", href: "/dashboard/keys", label: "API 密钥" },
    { id: "oauth", href: "/dashboard/settings/oauth-clients", label: "OAuth 客户端" },
    { id: "analytics", href: "/dashboard/tool-calls", label: "调用分析" },
  );
  if (allowed("audit.view") || isPlatformAdmin) {
    team.push({ id: "audit", href: "/dashboard/settings/audit", label: "审计日志" });
  }
  if (multiTenant) {
    team.push({
      id: "usage",
      href: "/dashboard/settings/usage",
      label: allowed("usage.view") || isPlatformAdmin ? "成员用量" : "我的用量",
    });
  }
  return [
    {
      id: "personal",
      label: "个人",
      items: [
        { id: "account", href: "/dashboard/settings/account", label: "账户" },
        { id: "security", href: "/dashboard/settings/security", label: "登录与安全" },
      ],
    },
    { id: "team", label: "团队", items: team },
  ];
}

/** The settings page a route belongs to, or undefined outside settings. */
export function activeSettingsLink(pathname: string, viewer: NavViewer) {
  for (const group of settingsNav(viewer)) {
    // "/dashboard/settings/teams" must not light "/dashboard/settings/team".
    const hit = group.items.find((item) => navLinkActive(item, pathname));
    if (hit) return hit;
  }
  return undefined;
}

export function infrastructureNav({ multiTenant, isPlatformAdmin }: NavViewer): NavLink[] {
  const items: NavLink[] = [
    { id: "runners", href: "/dashboard/runners", label: "设备" },
    { id: "mesh", href: "/dashboard/network/mesh", label: "组网", also: [] },
    { id: "exposure", href: "/dashboard/network/exposure", label: "公网暴露" },
    { id: "security", href: "/dashboard/network/security", label: "安全策略" },
  ];
  if (!multiTenant || isPlatformAdmin) {
    items.push({ id: "platform-services", href: "/dashboard/platform-services", label: "自托管服务" });
  }
  return items;
}
