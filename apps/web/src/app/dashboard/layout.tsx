"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import { usePathname, useRouter } from "next/navigation";
import { api, setSession } from "@/lib/api";
import { MeProvider, type MeInfo } from "@/components/me-context";
import { AppSidebar } from "@/components/app-sidebar";
import {
  DashboardHubSubnav,
  resolveDashboardHub,
} from "@/components/dashboard-hub-subnav";
import { NavigationProgress } from "@/components/navigation-progress";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar";
import { PageLoading } from "@/components/ui/progress-linear";
import { ImageUpdateProvider } from "@/components/image-update-status";

type MeResponse = MeInfo & {
  user?: { id: string; name?: string | null; email?: string; avatarRev?: number };
  tenant: MeInfo["tenant"] & { id?: string; onboardingCompleted?: boolean };
};

function shouldForceOnboarding(pathname: string) {
  return (
    !pathname.startsWith("/onboarding") &&
    !pathname.startsWith("/dashboard/settings")
  );
}

export default function DashboardLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const pathnameRef = useRef(pathname);
  pathnameRef.current = pathname;

  const [ready, setReady] = useState(false);
  const [me, setMe] = useState<MeInfo | null>(null);
  const [onboardingCompleted, setOnboardingCompleted] = useState(true);
  const prevHubStateRef = useRef<{ id: string; activeIndex: number } | null>(null);

  // 仅挂载时鉴权一次，通过 MeProvider 下发给子页，避免重复打 /api/me
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const res = await api<MeResponse>("/api/me");
        if (cancelled) return;
        const info: MeInfo = {
          user: res.user?.id
            ? { id: res.user.id, name: res.user.name, email: res.user.email, avatarRev: res.user.avatarRev }
            : undefined,
          tenant: res.tenant,
          isPlatformAdmin: !!res.isPlatformAdmin && !!res.multiTenant,
          multiTenant: !!res.multiTenant,
          role: res.role,
          edition: res.edition,
          canUseLocalRunner: res.canUseLocalRunner !== false,
        };
        setMe(info);
        const completed = res.tenant.onboardingCompleted !== false;
        setOnboardingCompleted(completed);
        if (completed || !shouldForceOnboarding(pathnameRef.current)) {
          setReady(true);
          return;
        }
        const skipped = sessionStorage.getItem("zakura_skip_onboarding");
        if (!skipped) {
          router.replace("/onboarding");
          return;
        }
        setReady(true);
      } catch {
        if (cancelled) return;
        setSession(null);
        router.replace("/login");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [router]);

  useEffect(() => {
    if (!ready || onboardingCompleted || !shouldForceOnboarding(pathname))
      return;
    const skipped = sessionStorage.getItem("zakura_skip_onboarding");
    if (!skipped) {
      router.replace("/onboarding");
    }
  }, [pathname, ready, onboardingCompleted, router]);

  const hub = me
    ? resolveDashboardHub(pathname, {
        multiTenant: !!me.multiTenant,
        isPlatformAdmin: !!me.isPlatformAdmin,
      })
    : null;

  let contentAnimClass = "animate-in-page";
  const prevHub = prevHubStateRef.current;
  if (
    hub &&
    prevHub &&
    prevHub.id === hub.id &&
    prevHub.activeIndex !== hub.activeIndex
  ) {
    contentAnimClass =
      hub.activeIndex > prevHub.activeIndex
        ? "animate-tab-from-right"
        : "animate-tab-from-left";
  }

  useEffect(() => {
    prevHubStateRef.current = hub
      ? { id: hub.id, activeIndex: hub.activeIndex }
      : null;
  }, [hub?.id, hub?.activeIndex]);

  if (!ready || !me) {
    return <PageLoading />;
  }

  return (
    <MeProvider value={me}>
      {/* 镜像更新状态由侧边栏「升级中心」的计数体现，不再用浮层提示条。 */}
      <ImageUpdateProvider>
        <SidebarProvider>
          <Suspense fallback={null}>
            <NavigationProgress />
          </Suspense>
          <AppSidebar
            tenant={me.tenant.name}
            multiTenant={!!me.multiTenant}
            isPlatformAdmin={!!me.isPlatformAdmin}
          />
          <SidebarInset>
            <header className="z-20 shrink-0 bg-background/80 shadow-surface-1 backdrop-blur-sm">
              <div className="mx-auto flex h-12 w-full max-w-[var(--content-max)] items-center gap-2 px-4 md:px-6">
                <SidebarTrigger className="-ml-0.5" />
                <div className="min-w-0 truncate text-xs text-muted-foreground">
                  {me.tenant.name}
                </div>
              </div>
            </header>
            <div className="scrollbar-subtle scrollbar-gutter-stable min-h-0 flex-1 overflow-auto">
              <div className="mx-auto w-full max-w-[var(--content-max)] px-4 py-5 md:px-6 md:py-6">
                {hub ? <DashboardHubSubnav hub={hub} /> : null}
                <div key={pathname} className={contentAnimClass}>
                  {children}
                </div>
              </div>
            </div>
          </SidebarInset>
        </SidebarProvider>
      </ImageUpdateProvider>
    </MeProvider>
  );
}
