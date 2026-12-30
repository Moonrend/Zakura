"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { isSafeInternalPath } from "@/lib/safe-url";
import { AuthScreen, secondFactorHref, takeLoginNext } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function CallbackInner() {
  const router = useRouter();
  const params = useSearchParams();
  const routeParams = useParams<{ provider: string }>();
  const provider = routeParams.provider;
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const code = params.get("code");
    const state = params.get("state");
    const err = params.get("error");
    const errDesc = params.get("error_description");

    void (async () => {
      if (!provider || err || !code || !state) {
        setError(errDesc || err || (!provider ? "缺少 OAuth 提供商" : "缺少授权码"));
        return;
      }
      try {
        const res = await api<{
          session?: string;
          next?: string;
          tenant?: {
            onboardingCompleted?: boolean;
            onboardingSteps?: Record<string, unknown> | string;
          };
          mfaRequired?: boolean;
          mfaTicket?: string;
          methods?: string[];
          mfaEnrollmentRequired?: boolean;
          mfaEnrollmentTicket?: string;
        }>(`/api/auth/oauth/${encodeURIComponent(provider)}/callback`, {
          method: "POST",
          json: { code, state },
        });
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
        const fallback =
          res.tenant?.onboardingCompleted === false
            ? "/onboarding"
            : defaultChatHref(res.tenant?.onboardingSteps);
        const next =
          takeLoginNext() ??
          (res.next && res.next !== "/chat" && isSafeInternalPath(res.next)
            ? res.next
            : fallback);
        router.replace(next);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    })();
  }, [params, provider, router]);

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

export default function OauthLoginCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <CallbackInner />
    </Suspense>
  );
}
