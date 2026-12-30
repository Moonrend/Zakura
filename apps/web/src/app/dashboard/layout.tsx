"use client";

import styles from "./settings.module.css";
import { Suspense, useEffect, useRef, useState } from "react";
import { usePathname, useRouter } from "next/navigation";
import { api, setSession } from "@/lib/api";
import { MeProvider, type MeInfo } from "@/components/me-context";
import { AppSidebar } from "@/components/app-sidebar";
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
          permissions: res.permissions,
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

  const settingsView = /^\/dashboard\/(settings|people|keys|platform-services|admin)(?:\/|$)/.test(pathname)
    && !pathname.startsWith("/dashboard/admin/runners");

  if (!ready || !me) {
    return <PageLoading />;
  }

  return (
    <MeProvider value={me}>
      {/* 镜像更新状态由侧边栏「设备」旁的计数体现，不再用浮层提示条。 */}
      <ImageUpdateProvider>
        <SidebarProvider peek="hover" className="h-dvh min-h-0">
          <Suspense fallback={null}>
            <NavigationProgress />
          </Suspense>
          <AppSidebar
            tenant={me.tenant.name}
            multiTenant={!!me.multiTenant}
            isPlatformAdmin={!!me.isPlatformAdmin}
          />
          <SidebarInset>
            {/* 子页面导航都在侧栏里；顶栏只在手机上用来打开侧栏。 */}
            <header className="flex h-12 shrink-0 items-center px-2 md:hidden">
              <SidebarTrigger aria-label="打开侧栏" />
            </header>
            <div key={pathname} className="scrollbar-subtle min-h-0 flex-1 overflow-auto">
              <div className="mx-auto max-w-[var(--content-max)] px-5 pt-4 pb-16 md:px-10 md:pt-10">
                {settingsView ? <div className={styles.page}>{children}</div> : children}
              </div>
            </div>
          </SidebarInset>
        </SidebarProvider>
      </ImageUpdateProvider>
    </MeProvider>
  );
}
