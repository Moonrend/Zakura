"use client";

import { memo, useEffect, useMemo, useState } from "react";
import { AnimatePresence, LayoutGroup, motion } from "framer-motion";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  ArrowLeft,
  Blocks,
  Building2,
  Cable,
  ChevronRight,
  Container,
  Cpu,
  Globe,
  HardDrive,
  KeyRound,
  LayoutDashboard,
  LogOut,
  MessageSquare,
  Monitor,
  Plug,
  Puzzle,
  Server,
  Settings2,
  ShieldCheck,
  Users,
} from "lucide-react";
import { api, setSession } from "@/lib/api";
import {
  DEFAULT_CHAT_MODE_KEY,
  defaultChatHref,
} from "@/lib/default-chat-mode";
import { SPACE_SUBNAV } from "@/lib/space-subnav";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { ThemeToggle } from "@/components/theme-toggle";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  useSidebar,
} from "@/components/ui/sidebar";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import { ImageUpdateIndicator } from "@/components/image-update-status";
import { BrandMark } from "@/components/brand-mark";
import { ProgressLinear } from "@/components/ui/progress-linear";
import { useMeOptional } from "@/components/me-context";
import { UserAvatar } from "@/components/user-avatar";

type IconComp = React.ComponentType<{ className?: string }>;

type SubNavItem = {
  href: string;
  label: string;
  icon: IconComp;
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
  showImageUpdates?: boolean;
  children?: SubNavItem[];
};

const SPACE_ICONS: Record<string, IconComp> = {
  plugins: Puzzle,
  mcp: Cable,
  skills: Blocks,
  approvals: ShieldCheck,
  computer: Monitor,
  connect: Plug,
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

function NavFlyout({
  entry,
  pathname,
  parentActive,
}: {
  entry: NavEntry;
  pathname: string;
  parentActive: boolean;
}) {
  const Icon = entry.icon;
  const children = entry.children ?? [];

  return (
    <DropdownMenu modal={false}>
      <SidebarMenuButton
        isActive={parentActive}
        className="data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground"
        render={
          <DropdownMenuTrigger openOnHover delay={80} closeDelay={180} />
        }
      >
        <Icon />
        <span>{entry.label}</span>
      </SidebarMenuButton>
      <DropdownMenuContent
        side="right"
        align="start"
        sideOffset={10}
        className="min-w-44 w-auto"
      >
        <DropdownMenuGroup>
          <DropdownMenuLabel>{entry.label}</DropdownMenuLabel>
          {children.map((child) => {
            const ChildIcon = child.icon;
            const active = child.isActive
              ? child.isActive(pathname)
              : defaultActive(pathname, child.href);
            return (
              <DropdownMenuItem
                key={child.href}
                render={<Link href={child.href} />}
                className={cn(active && "bg-accent")}
              >
                <ChildIcon />
                <span>{child.label}</span>
                {child.showImageUpdates ? <ImageUpdateIndicator /> : null}
              </DropdownMenuItem>
            );
          })}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

const ExpandableNavItem = memo(function ExpandableNavItem({
  entry,
  pathname,
}: {
  entry: NavEntry;
  pathname: string;
}) {
  const { state, isMobile, setOpenMobile } = useSidebar();
  const collapsed = state === "collapsed" && !isMobile;
  const Icon = entry.icon;
  const children = entry.children ?? [];
  const hasChildren = children.length > 0;
  const parentActive = entry.isActive
    ? entry.isActive(pathname)
    : defaultActive(pathname, entry.href);

  const [open, setOpen] = useState(parentActive);
  useEffect(() => {
    if (parentActive) setOpen(true);
  }, [parentActive]);

  function closeMobile() {
    if (isMobile) setOpenMobile(false);
  }

  if (!hasChildren) {
    return (
      <SidebarMenuItem>
        <SidebarMenuButton
          isActive={parentActive}
          tooltip={entry.label}
          render={<Link href={entry.href} onClick={closeMobile} />}
        >
          <Icon />
          <span>{entry.label}</span>
          {entry.showImageUpdates ? <ImageUpdateIndicator /> : null}
        </SidebarMenuButton>
      </SidebarMenuItem>
    );
  }

  if (collapsed) {
    return (
      <SidebarMenuItem>
        <NavFlyout
          entry={entry}
          pathname={pathname}
          parentActive={parentActive}
        />
      </SidebarMenuItem>
    );
  }

  return (
    <SidebarMenuItem>
      <Collapsible
        open={open}
        onOpenChange={setOpen}
        className="group/collapsible w-full"
      >
        <CollapsibleTrigger
          render={
            <SidebarMenuButton
              isActive={parentActive}
              tooltip={entry.label}
            />
          }
        >
          <Icon />
          <span>{entry.label}</span>
          <ChevronRight
            className={cn(
              "ml-auto transition-transform duration-200 ease-out-soft",
              "group-data-[open]/collapsible:rotate-90",
            )}
          />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <SidebarMenuSub>
            {children.map((child) => {
              const ChildIcon = child.icon;
              const active = child.isActive
                ? child.isActive(pathname)
                : defaultActive(pathname, child.href);
              return (
                <SidebarMenuSubItem key={child.href}>
                  <SidebarMenuSubButton
                    isActive={active}
                    render={<Link href={child.href} onClick={closeMobile} />}
                  >
                    <ChildIcon />
                    <span>{child.label}</span>
                    {child.showImageUpdates ? <ImageUpdateIndicator /> : null}
                  </SidebarMenuSubButton>
                </SidebarMenuSubItem>
              );
            })}
          </SidebarMenuSub>
        </CollapsibleContent>
      </Collapsible>
    </SidebarMenuItem>
  );
});

function SidebarUserFooter() {
  const router = useRouter();
  const me = useMeOptional();
  const user = me?.user;
  const label = user?.name?.trim() || user?.email || "账户";

  return (
    <SidebarFooter className="border-t border-sidebar-border">
      <div className="flex items-center gap-1 group-data-[collapsible=icon]:flex-col">
        {user?.id ? (
          <SidebarMenuButton
            tooltip={label}
            className="min-w-0 flex-1 group-data-[collapsible=icon]:size-7 group-data-[collapsible=icon]:flex-none group-data-[collapsible=icon]:p-0"
            render={<Link href="/dashboard/settings/account" />}
          >
            <UserAvatar
              userId={user.id}
              name={user.name}
              email={user.email}
              avatarRev={user.avatarRev}
              size="sm"
              className="size-5"
            />
            <span className="min-w-0 truncate group-data-[collapsible=icon]:hidden">{label}</span>
          </SidebarMenuButton>
        ) : null}
        <ThemeToggle />
        <Button
          variant="ghost"
          size="sm"
          className="press justify-start group-data-[collapsible=icon]:size-7 group-data-[collapsible=icon]:flex-none group-data-[collapsible=icon]:px-0"
          onClick={() => {
            setSession(null);
            router.replace("/login");
          }}
        >
          <LogOut />
          <span className="group-data-[collapsible=icon]:hidden">退出</span>
        </Button>
      </div>
    </SidebarFooter>
  );
}

function TenantHeader({
  tenant,
  multiTenant,
}: {
  tenant: string;
  multiTenant: boolean;
}) {
  const [tenantList, setTenantList] = useState<
    Array<{ tenant: { id: string; name: string }; role: string }>
  >([]);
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

  return (
    <div className="min-w-0 px-1 group-data-[collapsible=icon]:px-0">
      <BrandMark
        className="group-data-[collapsible=icon]:justify-center"
        iconClassName="size-6"
      />
      {multiTenant ? (
        <DropdownMenu>
          <DropdownMenuTrigger className="mt-0.5 flex w-full min-w-0 items-center gap-1 truncate text-left text-[11px] text-muted-foreground hover:text-foreground group-data-[collapsible=icon]:hidden">
            <span className="truncate">{tenant || "—"}</span>
            <ChevronRight className="size-3 shrink-0 rotate-90 opacity-60" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-56">
            <DropdownMenuGroup>
              <DropdownMenuLabel>切换团队</DropdownMenuLabel>
              {tenantList.map((item) => (
                <DropdownMenuItem
                  key={item.tenant.id}
                  onClick={() => void switchTenant(item.tenant.id)}
                >
                  <span className="truncate">{item.tenant.name}</span>
                  {item.tenant.id === currentTenantId ? (
                    <span className="ml-auto text-[10px] text-muted-foreground">当前</span>
                  ) : null}
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem render={<Link href="/dashboard/settings/teams" />}>
              管理团队…
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <div className="truncate text-[11px] text-muted-foreground group-data-[collapsible=icon]:hidden">
          {tenant || "—"}
        </div>
      )}
    </div>
  );
}

/** Space 配置独立侧边栏：顶栏返回 + Space 子导航 */
function SpaceConfigSidebar({
  spaceId,
  pathname,
}: {
  spaceId: string;
  pathname: string;
}) {
  const router = useRouter();
  const { isMobile, setOpenMobile } = useSidebar();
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

  const navItems = useMemo(
    () =>
      SPACE_SUBNAV.map((item) => ({
        href: `/dashboard/spaces/${spaceId}/settings/${item.href}`,
        label: item.label,
        icon: SPACE_ICONS[item.href] ?? Settings2,
        seg: item.href,
      })),
    [spaceId],
  );

  function closeMobile() {
    if (isMobile) setOpenMobile(false);
  }

  return (
    <>
      <SidebarHeader className="gap-2 border-b border-sidebar-border px-3 py-3">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              tooltip="返回 Spaces"
              render={<Link href="/dashboard/spaces" onClick={closeMobile} />}
            >
              <ArrowLeft />
              <span>返回</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>

        <div className="min-w-0 px-1 group-data-[collapsible=icon]:hidden">
          <div className="text-[11px] font-medium text-muted-foreground">
            Space 配置
          </div>
          {loading && !current ? (
            <ProgressLinear indeterminate className="mt-2 max-w-24" />
          ) : spaces.length > 1 ? (
            <DropdownMenu>
              <DropdownMenuTrigger className="mt-0.5 flex w-full min-w-0 items-center gap-1 truncate text-left text-sm font-medium hover:text-foreground">
                <Monitor className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="truncate">{current?.name ?? "Space"}</span>
                <ChevronRight className="size-3 shrink-0 rotate-90 opacity-60" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="w-56">
                <DropdownMenuGroup>
                  <DropdownMenuLabel>切换 Space</DropdownMenuLabel>
                  {spaces.map((s) => (
                    <DropdownMenuItem
                      key={s.id}
                      onClick={() => {
                        router.push(`/dashboard/spaces/${s.id}`);
                        closeMobile();
                      }}
                    >
                      <span className="truncate">{s.name}</span>
                      {s.id === spaceId ? (
                        <span className="ml-auto text-[10px] text-muted-foreground">当前</span>
                      ) : null}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  render={<Link href="/dashboard/spaces" onClick={closeMobile} />}
                >
                  全部 Spaces…
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          ) : (
            <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-sm font-medium">
              <Monitor className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="truncate">{current?.name ?? "Space"}</span>
            </div>
          )}
        </div>
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>配置</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={pathname === overviewHref}
                  tooltip="概况"
                  render={<Link href={overviewHref} onClick={closeMobile} />}
                >
                  <LayoutDashboard />
                  <span>概况</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
              {navItems.map((item) => {
                const Icon = item.icon;
                const active =
                  pathname === item.href || pathname.endsWith(`/${item.seg}`);
                return (
                  <SidebarMenuItem key={item.seg}>
                    <SidebarMenuButton
                      isActive={active}
                      tooltip={item.label}
                      render={<Link href={item.href} onClick={closeMobile} />}
                    >
                      <Icon />
                      <span>{item.label}</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                );
              })}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarUserFooter />
    </>
  );
}

/** 超管后台独立侧边栏：顶栏返回 + 分组导航 */
function AdminSidebar({ pathname }: { pathname: string }) {
  const { isMobile, setOpenMobile } = useSidebar();

  const groups: Array<{ label: string; items: SubNavItem[] }> = [
    {
      label: "总览",
      items: [
        {
          href: "/dashboard/admin",
          label: "概览",
          icon: LayoutDashboard,
          isActive: (path) => path === "/dashboard/admin",
        },
      ],
    },
    {
      label: "账号",
      items: [
        { href: "/dashboard/admin/users", label: "用户", icon: Users },
        { href: "/dashboard/admin/tenants", label: "团队", icon: Building2 },
      ],
    },
    {
      label: "资源",
      items: [
        { href: "/dashboard/admin/runners", label: "共享 Runner", icon: HardDrive },
        { href: "/dashboard/admin/platform", label: "平台服务", icon: Container },
      ],
    },
    {
      label: "配置",
      items: [
        { href: "/dashboard/admin/agent-defaults", label: "默认网页服务", icon: Globe },
        { href: "/dashboard/admin/auth", label: "登录与认证", icon: KeyRound },
      ],
    },
  ];

  function closeMobile() {
    if (isMobile) setOpenMobile(false);
  }

  return (
    <>
      <SidebarHeader className="gap-2 border-b border-sidebar-border px-3 py-3">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              tooltip="返回控制台"
              render={<Link href="/dashboard/spaces" onClick={closeMobile} />}
            >
              <ArrowLeft />
              <span>返回</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>

        <div className="min-w-0 px-1 group-data-[collapsible=icon]:hidden">
          <div className="text-[11px] font-medium text-muted-foreground">
            超级管理员
          </div>
          <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-sm font-medium">
            <ShieldCheck className="size-3.5 shrink-0 text-muted-foreground" />
            <span className="truncate">平台后台</span>
          </div>
        </div>
      </SidebarHeader>

      <SidebarContent>
        {groups.map((group) => (
          <SidebarGroup key={group.label}>
            <SidebarGroupLabel>{group.label}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                {group.items.map((item) => {
                  const Icon = item.icon;
                  const active = item.isActive
                    ? item.isActive(pathname)
                    : defaultActive(pathname, item.href);
                  return (
                    <SidebarMenuItem key={item.href}>
                      <SidebarMenuButton
                        isActive={active}
                        tooltip={item.label}
                        render={<Link href={item.href} onClick={closeMobile} />}
                      >
                        <Icon />
                        <span>{item.label}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  );
                })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ))}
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
        isActive: (path) =>
          path === "/dashboard/spaces" || path.startsWith("/dashboard/spaces/"),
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
        isActive: (path) =>
          path === "/dashboard/models" || path.startsWith("/dashboard/models/"),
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
        showImageUpdates: true,
        isActive: (path) =>
          defaultActive(path, "/dashboard/runners") ||
          defaultActive(path, "/dashboard/network") ||
          defaultActive(path, "/dashboard/platform-services"),
      },
      {
        id: "settings",
        href: "/dashboard/settings/team",
        label: "设置",
        icon: Settings2,
        isActive: (path) =>
          path.startsWith("/dashboard/settings/") ||
          path.startsWith("/dashboard/people/") ||
          defaultActive(path, "/dashboard/keys") ||
          defaultActive(path, "/dashboard/tool-calls"),
      },
    ];

    if (multiTenant && isPlatformAdmin) {
      nav.push({
        id: "admin",
        href: "/dashboard/admin",
        label: "平台后台",
        icon: ShieldCheck,
      });
    }

    return nav;
  }, [multiTenant, isPlatformAdmin, chatHref]);

  return (
    <>
      <SidebarHeader className="gap-1 border-b border-sidebar-border px-3 py-3">
        <TenantHeader tenant={tenant} multiTenant={multiTenant} />
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>平台</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              {platformNav.map((entry) => (
                <ExpandableNavItem
                  key={entry.id}
                  entry={entry}
                  pathname={pathname}
                />
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarUserFooter />
    </>
  );
}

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
  const inAdmin =
    multiTenant && isPlatformAdmin && pathname.startsWith("/dashboard/admin");
  const modeKey = spaceId ? `space:${spaceId}` : inAdmin ? "admin" : "platform";
  const isSubLevel = Boolean(spaceId || inAdmin);

  return (
    <Sidebar collapsible="icon" variant="inset">
      <AnimatePresence mode="wait" initial={false}>
        <motion.div
          key={modeKey}
          initial={{ opacity: 0, x: isSubLevel ? 14 : -14 }}
          animate={{ opacity: 1, x: 0 }}
          exit={{ opacity: 0, x: isSubLevel ? 14 : -14 }}
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          className="flex h-full min-h-0 flex-1 flex-col"
        >
          <LayoutGroup id={`app-sidebar:${modeKey}`}>
            {spaceId ? (
              <SpaceConfigSidebar spaceId={spaceId} pathname={pathname} />
            ) : inAdmin ? (
              <AdminSidebar pathname={pathname} />
            ) : (
              <PlatformSidebar
                tenant={tenant}
                multiTenant={multiTenant}
                isPlatformAdmin={isPlatformAdmin}
                pathname={pathname}
              />
            )}
          </LayoutGroup>
        </motion.div>
      </AnimatePresence>
    </Sidebar>
  );
}
