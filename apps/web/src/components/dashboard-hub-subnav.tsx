"use client";

import Link from "next/link";
import { ChevronDown } from "lucide-react";
import { useIsMobile } from "@/hooks/use-mobile";
import { ImageUpdateIndicator } from "@/components/image-update-status";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";

export type HubTab = {
  id: string;
  href: string;
  label: string;
  showImageUpdates?: boolean;
  matches: (pathname: string) => boolean;
};

export type DashboardHub = {
  id: "models" | "infrastructure" | "settings";
  label: string;
  tabs: HubTab[];
  activeIndex: number;
};

function matchesPrefix(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

export function resolveDashboardHub(
  pathname: string,
  opts: { multiTenant: boolean; isPlatformAdmin: boolean; role?: string },
): DashboardHub | null {
  if (
    pathname.startsWith("/dashboard/spaces") ||
    pathname.startsWith("/dashboard/admin") ||
    pathname.startsWith("/dashboard/plugins") ||
    pathname.startsWith("/dashboard/mcp") ||
    pathname.startsWith("/dashboard/web") ||
    pathname.startsWith("/dashboard/memory")
  ) {
    return null;
  }

  if (matchesPrefix(pathname, "/dashboard/models")) {
    const tabs: HubTab[] = [
      {
        id: "routes",
        href: "/dashboard/models",
        label: "模型路由",
        matches: (p) => p === "/dashboard/models",
      },
      {
        id: "upstreams",
        href: "/dashboard/models/upstreams",
        label: "上游供应商",
        matches: (p) => matchesPrefix(p, "/dashboard/models/upstreams"),
      },
    ];
    const activeIndex = Math.max(
      0,
      tabs.findIndex((t) => t.matches(pathname)),
    );
    return { id: "models", label: "模型导航", tabs, activeIndex };
  }

  if (
    matchesPrefix(pathname, "/dashboard/runners") ||
    matchesPrefix(pathname, "/dashboard/network") ||
    matchesPrefix(pathname, "/dashboard/platform-services")
  ) {
    const showPlatformServices = !opts.multiTenant || opts.isPlatformAdmin;
    const tabs: HubTab[] = [
      {
        id: "runners",
        href: "/dashboard/runners",
        label: "节点",
        showImageUpdates: true,
        matches: (p) => matchesPrefix(p, "/dashboard/runners"),
      },
      {
        id: "mesh",
        href: "/dashboard/network/mesh",
        label: "组网",
        matches: (p) =>
          p === "/dashboard/network" ||
          matchesPrefix(p, "/dashboard/network/mesh"),
      },
      {
        id: "exposure",
        href: "/dashboard/network/exposure",
        label: "公网暴露",
        matches: (p) => matchesPrefix(p, "/dashboard/network/exposure"),
      },
      {
        id: "security",
        href: "/dashboard/network/security",
        label: "安全策略",
        matches: (p) => matchesPrefix(p, "/dashboard/network/security"),
      },
      ...(showPlatformServices
        ? [
            {
              id: "platform-services",
              href: "/dashboard/platform-services",
              label: "自托管服务",
              matches: (p: string) =>
                matchesPrefix(p, "/dashboard/platform-services"),
            },
          ]
        : []),
    ];
    const activeIndex = Math.max(
      0,
      tabs.findIndex((t) => t.matches(pathname)),
    );
    return { id: "infrastructure", label: "服务器与网络导航", tabs, activeIndex };
  }

  if (
    matchesPrefix(pathname, "/dashboard/settings") ||
    matchesPrefix(pathname, "/dashboard/people") ||
    matchesPrefix(pathname, "/dashboard/keys") ||
    matchesPrefix(pathname, "/dashboard/tool-calls")
  ) {
    const managesTeam = opts.role === "owner" || opts.role === "admin";
    const tabs: HubTab[] = [
      {
        id: "team",
        href: "/dashboard/settings/team",
        label: "团队",
        matches: (p) =>
          matchesPrefix(p, "/dashboard/settings/team") ||
          matchesPrefix(p, "/dashboard/settings/teams") ||
          matchesPrefix(p, "/dashboard/people"),
      },
      {
        id: "account",
        href: "/dashboard/settings/account",
        label: "账户",
        matches: (p) => matchesPrefix(p, "/dashboard/settings/account"),
      },
      {
        id: "identity",
        href: "/dashboard/settings/identity",
        label: "身份认证",
        matches: (p) => matchesPrefix(p, "/dashboard/settings/identity"),
      },
      {
        id: "keys",
        href: "/dashboard/keys",
        label: "API 密钥",
        matches: (p) => matchesPrefix(p, "/dashboard/keys"),
      },
      {
        id: "oauth",
        href: "/dashboard/settings/oauth-clients",
        label: "OAuth 客户端",
        matches: (p) => matchesPrefix(p, "/dashboard/settings/oauth-clients"),
      },
      {
        id: "analytics",
        href: "/dashboard/tool-calls",
        label: "调用分析",
        matches: (p) => matchesPrefix(p, "/dashboard/tool-calls"),
      },
      {
        id: "audit",
        href: "/dashboard/settings/audit",
        label: "审计日志",
        matches: (p) => matchesPrefix(p, "/dashboard/settings/audit"),
      },
      ...(opts.multiTenant
        ? [
            {
              id: "usage",
              href: "/dashboard/settings/usage",
              label: managesTeam || opts.isPlatformAdmin ? "成员用量" : "我的用量",
              matches: (p: string) =>
                matchesPrefix(p, "/dashboard/settings/usage"),
            },
          ]
        : []),
    ];
    const visible = tabs.filter((tab) => {
      if (tab.id === "identity") return managesTeam;
      if (tab.id === "audit") return managesTeam || opts.isPlatformAdmin;
      return true;
    });
    const activeIndex = visible.findIndex((tab) => tab.matches(pathname));
    return { id: "settings", label: "系统设置导航", tabs: visible, activeIndex };
  }

  return null;
}

export function DashboardHubSubnav({ hub }: { hub: DashboardHub }) {
  const mobile = useIsMobile();
  const label = (tab: HubTab) => (
    <>{tab.label}{tab.showImageUpdates ? <ImageUpdateIndicator /> : null}</>
  );
  return (
    <nav aria-label={hub.label} className="flex min-w-0 flex-wrap items-center gap-1">
      {mobile ? (
        <DropdownMenu>
          <DropdownMenuTrigger className="flex min-h-10 items-center gap-1 text-sm">
            {hub.label.replace(/导航$/, "")}<ChevronDown className="size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-48">
            {hub.tabs.map((tab, i) => (
              <DropdownMenuItem
                key={tab.id}
                render={<Link href={tab.href} aria-current={i === hub.activeIndex ? "page" : undefined} />}
                className="min-h-10 px-3 aria-[current=page]:bg-muted"
              >
                {label(tab)}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <FluidList axis="xy" gapClick={false} className="flex min-w-0 flex-wrap gap-1">
          {hub.tabs.map((tab, i) => (
            <FluidItem key={tab.id}>
              <Link
                href={tab.href}
                aria-current={i === hub.activeIndex ? "page" : undefined}
                className="inline-flex min-h-9 items-center gap-1 rounded-lg px-3 text-sm whitespace-nowrap text-muted-foreground transition-colors duration-150 ease-fluid hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring active:bg-selected aria-[current=page]:bg-selected aria-[current=page]:font-medium aria-[current=page]:text-foreground pointer-coarse:min-h-11"
              >
                {label(tab)}
              </Link>
            </FluidItem>
          ))}
        </FluidList>
      )}
    </nav>
  );
}
