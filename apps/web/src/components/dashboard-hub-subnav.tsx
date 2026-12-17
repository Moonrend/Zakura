"use client";

import Link from "next/link";
import { LayoutGroup, motion } from "framer-motion";
import { ImageUpdateIndicator } from "@/components/image-update-status";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { cn } from "@/lib/utils";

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
  opts: { multiTenant: boolean; isPlatformAdmin: boolean },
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
    const tabs: HubTab[] = [
      {
        id: "team",
        href: "/dashboard/settings/team",
        label: "团队与成员",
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
              label: "成员用量",
              matches: (p: string) =>
                matchesPrefix(p, "/dashboard/settings/usage"),
            },
          ]
        : []),
    ];
    const activeIndex = Math.max(
      0,
      tabs.findIndex((t) => t.matches(pathname)),
    );
    return { id: "settings", label: "系统设置导航", tabs, activeIndex };
  }

  return null;
}

const PILL_SPRING = {
  type: "spring" as const,
  stiffness: 520,
  damping: 38,
  mass: 0.7,
};

export function DashboardHubSubnav({ hub }: { hub: DashboardHub }) {
  return (
    <LayoutGroup id={`dashboard-hub:${hub.id}`}>
      <nav
        aria-label={hub.label}
        className="scrollbar-subtle scrollbar-x-compact mb-5 overflow-x-auto border-b border-border/80 pb-2"
      >
        <FluidList
          axis="x"
          gapClick={false}
          className="inline-flex min-w-max items-center gap-1"
        >
          {hub.tabs.map((tab, idx) => {
            const active = idx === hub.activeIndex;
            return (
              <FluidItem key={tab.id} className="shrink-0">
                <Link
                  href={tab.href}
                  aria-current={active ? "page" : undefined}
                  className={cn(
                    "weight-hover relative inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-sm whitespace-nowrap transition-colors duration-150 ease-fluid",
                    active
                      ? "font-medium text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId={`hub-active-pill:${hub.id}`}
                      transition={PILL_SPRING}
                      aria-hidden
                      className="pointer-events-none absolute inset-0 rounded-lg bg-selected/60"
                    />
                  ) : null}
                  <span className="relative z-[1]">{tab.label}</span>
                  {tab.showImageUpdates ? (
                    <span className="relative z-[1] inline-flex">
                      <ImageUpdateIndicator />
                    </span>
                  ) : null}
                </Link>
              </FluidItem>
            );
          })}
        </FluidList>
      </nav>
    </LayoutGroup>
  );
}
