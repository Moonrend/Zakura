"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { api, type PlatformInfo, setSession } from "@/lib/api";
import { AuthScreen } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { defaultChatHref } from "@/lib/default-chat-mode";

export default function HomePage() {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const platform = await api<PlatformInfo>("/api/platform");
        if (!platform.setupCompleted) {
          router.replace("/setup");
          return;
        }
        const session = localStorage.getItem("zakura_session");
        if (!session) {
          router.replace("/login");
          return;
        }
        try {
          await api("/api/me");
          const current = await api<{
            onboardingCompleted?: boolean;
            onboardingSteps?: Record<string, unknown> | string;
          }>("/api/tenant/current");
          if (current.onboardingCompleted === false) {
            router.replace("/onboarding");
          } else {
            router.replace(defaultChatHref(current.onboardingSteps));
          }
        } catch {
          setSession(null);
          router.replace("/login");
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      }
    })();
  }, [router]);

  if (error) {
    return (
      <AuthScreen title="无法连接服务器" description={<span role="alert">{error}</span>}>
        <Button className="w-full" onClick={() => window.location.reload()}>
          重试
        </Button>
      </AuthScreen>
    );
  }

  return <div className="min-h-screen bg-background" />;
}
