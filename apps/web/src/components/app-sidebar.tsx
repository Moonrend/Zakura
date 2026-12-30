"use client";

import { Fragment, useEffect, useMemo, useState, type ComponentType } from "react";
import { AnimatePresence, motion } from "motion/react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  ArrowLeft,
  BarChart3,
  Blocks,
  Bot,
  Building2,
  Cable,
  ChevronDown,
  ChevronRight,
  Container,
  Cpu,
  Fingerprint,
  Globe,
  HardDrive,
  KeyRound,
  LayoutDashboard,
  LockKeyhole,
  LogOut,
  MessageSquare,
  Monitor,
  Plug,
  Puzzle,
  ScrollText,
  Server,
  Settings2,
  ShieldCheck,
  UserRound,
  Users,
  Waypoints,
} from "lucide-react";
import { api, setSession } from "@/lib/api";
import { DEFAULT_CHAT_MODE_KEY, defaultChatHref } from "@/lib/default-chat-mode";
import { SPACE_SUBNAV } from "@/lib/space-subnav";
import { infrastructureNav, isSettingsPath, navLinkActive, settingsNav } from "@/lib/settings-nav";
import { usePermissions } from "@/hooks/use-permissions";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { cn } from "@/lib/utils";
import { spring } from "@/lib/springs";
import { ThemeToggle } from "@/components/theme-toggle";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  useSidebar,
} from "@/components/ui/sidebar";
import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/tooltip";
import { DropdownContent, DropdownMenu, DropdownSeparator, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { ImageUpdateIndicator } from "@/components/image-update-status";
import { useMeOptional } from "@/components/me-context";
import { UserAvatar } from "@/components/user-avatar";

type IconComp = ComponentType<{ className?: string; size?: number; strokeWidth?: number }>;

type SubNavItem = {
  href: string;
  label: string;
  icon?: IconComp;
  isActive?: (pathname: string) => boolean;
  /** Render the image-update count next to this item (see ImageUpdateIndicator). */
  showImageUpdates?: boolean;
};

type NavEntry = {
  id: string;
  href: string;
  label: string;
  icon: IconComp;
  isActive?: (pathname: string) => boolean;
  children?: SubNavItem[];
};

const SPACE_ICONS: Record<string, IconComp> = {
  agents: Bot,
  models: Blocks,
  plugins: Puzzle,
  mcp: Cable,
  skills: Blocks,
  approvals: ShieldCheck,
  computer: Monitor,
  connect: Plug,
};

const SETTINGS_ICONS: Record<string, IconComp> = {
  account: UserRound,
  security: LockKeyhole,
  team: Users,
  teams: Building2,
  identity: Fingerprint,
  keys: KeyRound,
  oauth: Plug,
  analytics: Waypoints,
  audit: ScrollText,
  usage: BarChart3,
};

const RESERVED_SPACE_SEGMENTS = new Set(["new"]);

/** Space 详情 / 配置页：/dashboard/spaces/<id> 或 /dashboard/spaces/<id>/settings/... */
function parseSpaceId(pathname: string): string | null {
  const m = pathname.match(/^\/dashboard\/spaces\/([^/]+)(?:\/|$)/);
  if (!m) return null;
  if (RESERVED_SPACE_SEGMENTS.has(m[1])) return null;
  return m[1];
}

function defaultActive(pathname: string, href: string) {
  return pathname === href || pathname.startsWith(`${href}/`);
}

function useCloseMobile() {
  const { isMobile, setOpenMobile } = useSidebar();
  return () => {
    if (isMobile) setOpenMobile(false);
  };
}

function NavLinkItem({
  href,
  label,
  icon,
  active,
  badge,
}: {
  href: string;
  label: string;
  icon?: IconComp;
  active: boolean;
  badge?: React.ReactNode;
}) {
  const closeMobile = useCloseMobile();
  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        icon={icon}
        isActive={active}
        render={<Link href={href} aria-current={active ? "page" : undefined} onClick={closeMobile} />}
      >
        {label}
        {badge}
      </SidebarMenuButton>
    </SidebarMenuItem>
  );
}

/** A section with sub-pages: the row opens and closes them, the sub-rows navigate. */
function NavGroupItem({ entry, pathname }: { entry: NavEntry; pathname: string }) {
  const closeMobile = useCloseMobile();
  const parentActive = entry.isActive ? entry.isActive(pathname) : defaultActive(pathname, entry.href);
  const [open, setOpen] = useState(parentActive);
  useEffect(() => {
    if (parentActive) setOpen(true);
  }, [parentActive]);

  return (
    <SidebarMenuItem>
      <SidebarMenuButton icon={entry.icon} aria-expanded={open} onClick={() => setOpen((value) => !value)}>
        {entry.label}
        <ChevronRight
          aria-hidden="true"
          className={cn("ml-auto size-3.5 shrink-0 text-muted-foreground", open && "rotate-90")}
        />
      </SidebarMenuButton>
      <SidebarMenuSub open={open}>
        {(entry.children ?? []).map((child) => {
          const active = child.isActive ? child.isActive(pathname) : defaultActive(pathname, child.href);
          return (
            <SidebarMenuSubItem key={child.href}>
              <SidebarMenuSubButton
                isActive={active}
                render={<Link href={child.href} aria-current={active ? "page" : undefined} onClick={closeMobile} />}
              >
                {child.label}
                {child.showImageUpdates ? <ImageUpdateIndicator /> : null}
              </SidebarMenuSubButton>
            </SidebarMenuSubItem>
          );
        })}
      </SidebarMenuSub>
    </SidebarMenuItem>
  );
}

function BackHeader({ href, label, title }: { href: string; label: string; title: React.ReactNode }) {
  return (
    <SidebarHeader className="gap-1 px-2 pt-3 pb-1">
      <SidebarMenu>
        <NavLinkItem href={href} label={label} icon={ArrowLeft} active={false} />
      </SidebarMenu>
      <div className="min-w-0 px-2 pt-2 text-body font-medium">{title}</div>
    </SidebarHeader>
  );
}

function SidebarUserFooter() {
  const router = useRouter();
  const me = useMeOptional();
  const closeMobile = useCloseMobile();
  const user = me?.user;
  const label = user?.name?.trim() || user?.email || "账户";

  return (
    <SidebarFooter className="px-2 pb-3">
      <div className="flex min-w-0 items-center gap-1">
        <SidebarMenu className="min-w-0 flex-1">
          <SidebarMenuItem>
            <SidebarMenuButton render={<Link href="/dashboard/settings/account" onClick={closeMobile} />}>
              {user?.id ? (
                <UserAvatar
                  userId={user.id}
                  name={user.name}
                  email={user.email}
                  avatarRev={user.avatarRev}
                  size="sm"
                  className="size-5 shrink-0"
                />
              ) : null}
              <span className="min-w-0 truncate">{label}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
        <ThemeToggle />
        <Tooltip content="退出登录">
          <Button
            variant="ghost"
            size="icon-compact"
            aria-label="退出登录"
            onClick={() => {
              setSession(null);
              router.replace("/login");
            }}
          >
            <LogOut />
          </Button>
        </Tooltip>
      </div>
    </SidebarFooter>
  );
}

/** Brand and the current team; with several teams, the row switches between them. */
function TenantHeader({ tenant, multiTenant }: { tenant: string; multiTenant: boolean }) {
  const router = useRouter();
  const [tenantList, setTenantList] = useState<Array<{ tenant: { id: string; name: string }; role: string }>>([]);
  const [currentTenantId, setCurrentTenantId] = useState("");

  useEffect(() => {
    if (!multiTenant) return;
    void (async () => {
      try {
        const res = await api<{
          currentTenantId: string;
          tenants: Array<{ tenant: { id: string; name: string }; role: string }>;
        }>("/api/tenants");
        setTenantList(res.tenants);
        setCurrentTenantId(res.currentTenantId);
      } catch {
        /* ignore */
      }
    })();
  }, [tenant, multiTenant]);

  async function switchTenant(tenantId: string) {
    if (tenantId === currentTenantId) return;
    try {
      const res = await api<{ session: string; tenant: { onboardingCompleted?: boolean } }>(
        "/api/auth/switch-tenant",
        { method: "POST", json: { tenantId } },
      );
      setSession(res.session);
      window.location.href =
        res.tenant?.onboardingCompleted === false ? "/onboarding" : "/dashboard/spaces";
    } catch (err) {
      console.error(err);
    }
  }

  const brand = (
    <>
      <img src="/icons/icon-192.png" alt="" aria-hidden="true" className="size-5 shrink-0 rounded-[5px]" />
      <span className="min-w-0 flex-1 truncate text-left text-body font-medium">{tenant || "Zakura"}</span>
    </>
  );
  const current = tenantList.findIndex((item) => item.tenant.id === currentTenantId);

  return (
    <SidebarHeader className="px-2 pt-3 pb-1">
      {multiTenant ? (
        <DropdownMenu size="compact">
          <DropdownTrigger
            render={
              <button
                type="button"
                className="flex h-8 w-full min-w-0 items-center gap-2 rounded-[4px] px-2 hover:bg-hover active:bg-active"
              >
                {brand}
                <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
              </button>
            }
          />
          <DropdownContent align="start" checkedIndex={current < 0 ? undefined : current}>
            {tenantList.map((item, index) => (
              <MenuItem
                key={item.tenant.id}
                index={index}
                label={item.tenant.name}
                checked={item.tenant.id === currentTenantId}
                onSelect={() => void switchTenant(item.tenant.id)}
              />
            ))}
            <DropdownSeparator />
            <MenuItem
              index={tenantList.length}
              icon={Settings2}
              label="管理团队"
              onSelect={() => router.push("/dashboard/settings/teams")}
            />
          </DropdownContent>
        </DropdownMenu>
      ) : (
        <div className="flex h-8 min-w-0 items-center gap-2 px-2">{brand}</div>
      )}
    </SidebarHeader>
  );
}

/** Space 配置独立侧边栏：返回 + 当前 Space（可切换）+ Space 子导航 */
function SpaceConfigSidebar({ spaceId, pathname }: { spaceId: string; pathname: string }) {
  const router = useRouter();
  const closeMobile = useCloseMobile();
  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    void (async () => {
      try {
        const rows = await fetchSpaces();
        if (!cancelled) setSpaces(rows);
      } catch {
        if (!cancelled) setSpaces([]);
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [spaceId]);

  const current = spaces.find((s) => s.id === spaceId);
  const overviewHref = `/dashboard/spaces/${spaceId}`;
  const currentIndex = spaces.findIndex((s) => s.id === spaceId);

  const title = loading && !current ? (
    <div className="h-4 w-24 rounded-[4px] bg-hover" />
  ) : spaces.length > 1 ? (
    <DropdownMenu size="compact">
      <DropdownTrigger
        render={
          <button
            type="button"
            className="-mx-2 flex h-8 w-[calc(100%+1rem)] min-w-0 items-center gap-1 rounded-[4px] px-2 text-left hover:bg-hover active:bg-active"
          >
            <span className="min-w-0 flex-1 truncate">{current?.name ?? "Space"}</span>
            <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
          </button>
        }
      />
      <DropdownContent align="start" checkedIndex={currentIndex < 0 ? undefined : currentIndex}>
        {spaces.map((s, index) => (
          <MenuItem
            key={s.id}
            index={index}
            label={s.name}
            checked={s.id === spaceId}
            onSelect={() => {
              router.push(`/dashboard/spaces/${s.id}`);
              closeMobile();
            }}
          />
        ))}
        <DropdownSeparator />
        <MenuItem
          index={spaces.length}
          label="全部 Spaces"
          onSelect={() => {
            router.push("/dashboard/spaces");
            closeMobile();
          }}
        />
      </DropdownContent>
    </DropdownMenu>
  ) : (
    <span className="block truncate">{current?.name ?? "Space"}</span>
  );

  return (
    <>
      <BackHeader href="/dashboard/spaces" label="返回" title={title} />
      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            <NavLinkItem href={overviewHref} label="概况" icon={LayoutDashboard} active={pathname === overviewHref} />
            {SPACE_SUBNAV.map((item) => {
              const href = `/dashboard/spaces/${spaceId}/settings/${item.href}`;
              const active = pathname === href || pathname.startsWith(`${href}/`);
              return (
                <NavLinkItem
                  key={item.href}
                  href={href}
                  label={item.label}
                  icon={SPACE_ICONS[item.href] ?? Settings2}
                  active={active}
                />
              );
            })}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>
      <SidebarUserFooter />
    </>
  );
}

/** 超管后台独立侧边栏 */
function AdminSidebar({ pathname }: { pathname: string }) {
  const items: Array<SubNavItem & { icon: IconComp }> = [
    { href: "/dashboard/admin", label: "概览", icon: LayoutDashboard, isActive: (path) => path === "/dashboard/admin" },
    { href: "/dashboard/admin/users", label: "用户", icon: Users },
    { href: "/dashboard/admin/tenants", label: "团队", icon: Building2 },
    { href: "/dashboard/admin/runners", label: "共享 Runner", icon: HardDrive },
    { href: "/dashboard/admin/platform", label: "平台服务", icon: Container },
    { href: "/dashboard/admin/agent-defaults", label: "默认网页服务", icon: Globe },
    { href: "/dashboard/admin/auth", label: "登录与认证", icon: KeyRound },
  ];

  return (
    <>
      <BackHeader href="/dashboard/spaces" label="返回控制台" title="平台后台" />
      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            {items.map((item) => (
              <NavLinkItem
                key={item.href}
                href={item.href}
                label={item.label}
                icon={item.icon}
                active={item.isActive?.(pathname) ?? defaultActive(pathname, item.href)}
              />
            ))}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>
      <SidebarUserFooter />
    </>
  );
}

/** 设置独立侧边栏：所有个人与团队设置集中在这里，按「个人 / 团队」分组 */
function SettingsSidebar({
  pathname,
  multiTenant,
  isPlatformAdmin,
}: {
  pathname: string;
  multiTenant: boolean;
  isPlatformAdmin: boolean;
}) {
  const me = useMeOptional();
  const { can } = usePermissions();
  const groups = settingsNav({ multiTenant, isPlatformAdmin, role: me?.role, can });

  return (
    <>
      <BackHeader href="/dashboard/spaces" label="返回" title="设置" />
      <SidebarContent>
        {/* One menu for every settings page, so the current-page background
            glides from 个人 to 团队 too instead of jumping between two lists.
            The group names are plain rows; arrow keys skip them. */}
        <SidebarGroup>
          <SidebarMenu aria-label="设置">
            {groups.map((group, index) => (
              <Fragment key={group.id}>
                <li
                  role="presentation"
                  className={cn("flex h-8 items-center px-2 text-caption text-muted-foreground", index > 0 && "mt-2")}
                >
                  {group.label}
                </li>
                {group.items.map((item) => (
                  <NavLinkItem
                    key={item.href}
                    href={item.href}
                    label={item.label}
                    icon={SETTINGS_ICONS[item.id] ?? Settings2}
                    active={navLinkActive(item, pathname)}
                  />
                ))}
              </Fragment>
            ))}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>
      <SidebarUserFooter />
    </>
  );
}

function PlatformSidebar({
  tenant,
  multiTenant,
  isPlatformAdmin,
  pathname,
}: {
  tenant: string;
  multiTenant: boolean;
  isPlatformAdmin: boolean;
  pathname: string;
}) {
  const me = useMeOptional();
  const [modeTick, setModeTick] = useState(0);
  useEffect(() => {
    const sync = () => setModeTick((n) => n + 1);
    window.addEventListener("storage", sync);
    window.addEventListener(DEFAULT_CHAT_MODE_KEY, sync);
    return () => {
      window.removeEventListener("storage", sync);
      window.removeEventListener(DEFAULT_CHAT_MODE_KEY, sync);
    };
  }, []);
  const chatHref = useMemo(
    () => defaultChatHref(me?.tenant?.onboardingSteps),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [me?.tenant?.onboardingSteps, modeTick],
  );

  const platformNav = useMemo<NavEntry[]>(() => {
    const nav: NavEntry[] = [
      {
        id: "spaces",
        href: "/dashboard/spaces",
        label: "Spaces",
        icon: Monitor,
        isActive: (path) => path === "/dashboard/spaces" || path.startsWith("/dashboard/spaces/"),
      },
      {
        id: "chat",
        href: chatHref,
        label: "聊天",
        icon: MessageSquare,
        isActive: (path) => path === "/chat" || path.startsWith("/chat/"),
      },
      {
        id: "models",
        href: "/dashboard/models",
        label: "模型",
        icon: Cpu,
        isActive: (path) => path === "/dashboard/models" || path.startsWith("/dashboard/models/"),
        children: [
          { href: "/dashboard/models", label: "模型路由", isActive: (path) => path === "/dashboard/models" },
          { href: "/dashboard/models/upstreams", label: "上游供应商" },
        ],
      },
      {
        id: "plugins",
        href: "/dashboard/plugins",
        label: "插件",
        icon: Puzzle,
        isActive: (path) =>
          defaultActive(path, "/dashboard/plugins") ||
          defaultActive(path, "/dashboard/mcp") ||
          defaultActive(path, "/dashboard/web") ||
          defaultActive(path, "/dashboard/memory"),
      },
      {
        id: "infrastructure",
        href: "/dashboard/runners",
        label: "服务器",
        icon: Server,
        isActive: (path) =>
          defaultActive(path, "/dashboard/runners") ||
          defaultActive(path, "/dashboard/network") ||
          defaultActive(path, "/dashboard/platform-services"),
        children: infrastructureNav({ multiTenant, isPlatformAdmin }).map((item) => ({
          href: item.href,
          label: item.label,
          showImageUpdates: item.id === "runners",
          isActive: item.id === "mesh"
            ? (path: string) => path === "/dashboard/network" || defaultActive(path, item.href)
            : undefined,
        })),
      },
      {
        id: "settings",
        href: "/dashboard/settings/team",
        label: "设置",
        icon: Settings2,
        isActive: isSettingsPath,
      },
    ];
    if (multiTenant && isPlatformAdmin) {
      nav.push({ id: "admin", href: "/dashboard/admin", label: "平台后台", icon: ShieldCheck });
    }
    return nav;
  }, [multiTenant, isPlatformAdmin, chatHref]);

  return (
    <>
      <TenantHeader tenant={tenant} multiTenant={multiTenant} />
      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            {platformNav.map((entry) =>
              entry.children?.length ? (
                <NavGroupItem key={entry.id} entry={entry} pathname={pathname} />
              ) : (
                <NavLinkItem
                  key={entry.id}
                  href={entry.href}
                  label={entry.label}
                  icon={entry.icon}
                  active={entry.isActive ? entry.isActive(pathname) : defaultActive(pathname, entry.href)}
                />
              ),
            )}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>
      <SidebarUserFooter />
    </>
  );
}

const MODE_SLIDE_PX = 16;

/** The main list is the top level; settings, a Space and the admin console sit one level in. */
function modeDepth(key: string) {
  return key === "platform" ? 0 : 1;
}

const modeVariants = {
  enter: (direction: number) => ({ x: direction * MODE_SLIDE_PX, opacity: 0 }),
  shown: { x: 0, opacity: 1, transition: spring.moderate },
  exit: (direction: number) => ({ x: direction * -MODE_SLIDE_PX, opacity: 0, transition: spring.moderate.exit }),
};

export function AppSidebar({
  tenant,
  multiTenant = false,
  isPlatformAdmin = false,
}: {
  tenant: string;
  multiTenant?: boolean;
  isPlatformAdmin?: boolean;
}) {
  const pathname = usePathname();
  const spaceId = parseSpaceId(pathname);
  const inAdmin = multiTenant && isPlatformAdmin && pathname.startsWith("/dashboard/admin");
  const inSettings = !spaceId && !inAdmin && isSettingsPath(pathname);
  const modeKey = spaceId ? `space:${spaceId}` : inAdmin ? "admin" : inSettings ? "settings" : "platform";

  // Going into settings, a Space or the admin console pushes its list in from
  // the right, and 返回 slides back: one short move that shows where you went.
  // Switching between two Spaces only crossfades.
  const [mode, setMode] = useState({ key: modeKey, direction: 0 });
  const direction = mode.key === modeKey ? mode.direction : Math.sign(modeDepth(modeKey) - modeDepth(mode.key));
  if (mode.key !== modeKey) setMode({ key: modeKey, direction });

  return (
    <Sidebar variant="sidebar" collapsible="offcanvas">
      <div className="relative flex h-full min-h-0 flex-1 flex-col overflow-hidden">
        <AnimatePresence initial={false} mode="popLayout" custom={direction}>
          <motion.div
            key={modeKey}
            custom={direction}
            variants={modeVariants}
            initial="enter"
            animate="shown"
            exit="exit"
            className="flex h-full min-h-0 w-full flex-1 flex-col"
          >
            {spaceId ? (
              <SpaceConfigSidebar spaceId={spaceId} pathname={pathname} />
            ) : inAdmin ? (
              <AdminSidebar pathname={pathname} />
            ) : inSettings ? (
              <SettingsSidebar pathname={pathname} multiTenant={multiTenant} isPlatformAdmin={isPlatformAdmin} />
            ) : (
              <PlatformSidebar
                tenant={tenant}
                multiTenant={multiTenant}
                isPlatformAdmin={isPlatformAdmin}
                pathname={pathname}
              />
            )}
          </motion.div>
        </AnimatePresence>
      </div>
    </Sidebar>
  );
}
