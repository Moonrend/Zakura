"use client";

import { Card } from "@/components/ui/card";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { api, type PlatformInfo, setSession } from "@/lib/api";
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
      <main className="mx-auto flex min-h-svh max-w-md flex-col items-start justify-center gap-4 px-4">
        <Card className="w-full items-start px-5">
          <h1 className="text-[28px] font-normal sm:text-[34px]">无法连接服务器</h1>
          <p role="alert" className="wrap-anywhere text-sm text-muted-foreground">{error}</p>
          <Button className="h-10" onClick={() => window.location.reload()}>重试</Button>
        </Card>
      </main>
    );
  }

  return <div className="min-h-screen bg-background" />;
}
