"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { AuthScreen, secondFactorHref, takeLoginNext } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function Inner() {
  const router = useRouter();
  const params = useSearchParams();
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const code = params.get("code");
    const state = params.get("state");
    void (async () => {
      if (!code || !state) {
        setError("缺少授权码");
        return;
      }
      try {
        const res = await api<{
          session?: string;
          mfaRequired?: boolean;
          mfaTicket?: string;
          methods?: string[];
          mfaEnrollmentRequired?: boolean;
          mfaEnrollmentTicket?: string;
          tenant?: {
            onboardingCompleted?: boolean;
            onboardingSteps?: Record<string, unknown> | string;
          };
        }>(
          "/api/auth/sso/oidc/callback",
          { method: "POST", json: { code, state } },
        );
        const handoff = secondFactorHref(res);
        if (handoff) {
          router.replace(handoff);
          return;
        }
        if (!res.session) {
          setError("登录失败");
          return;
        }
        setSession(res.session);
        router.replace(
          takeLoginNext() ??
            (res.tenant?.onboardingCompleted === false
              ? "/onboarding"
              : defaultChatHref(res.tenant?.onboardingSteps)),
        );
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    })();
  }, [params, router]);

  if (!error) {
    return (
      <AuthScreen
        title="正在登录"
        description={<span role="status" className="wait-reveal">正在完成登录…</span>}
      >
        {null}
      </AuthScreen>
    );
  }
  return (
    <AuthScreen title="登录未完成" description={error}>
      <Button className="w-full" render={<Link href="/login" />}>
        返回登录
      </Button>
    </AuthScreen>
  );
}

export default function OidcSsoCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <Inner />
    </Suspense>
  );
}
