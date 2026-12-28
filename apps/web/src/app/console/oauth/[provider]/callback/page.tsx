"use client";

import { Card } from "@/components/ui/card";
import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { X } from "lucide-react";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { isSafeInternalPath } from "@/lib/safe-url";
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
        }>(`/api/auth/oauth/${encodeURIComponent(provider)}/callback`, {
          method: "POST",
          json: { code, state },
        });
        if (res.mfaRequired && res.mfaTicket) {
          router.replace(
            `/login?mfa_ticket=${encodeURIComponent(res.mfaTicket)}&mfa_methods=${encodeURIComponent(res.methods?.join(",") ?? "")}`,
          );
          return;
        } else if (res.mfaEnrollmentRequired) {
          setError("该账号需要先完成双因素认证初始化，请用已配置的登录方式在设置中启用。");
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
          res.next && res.next !== "/chat" && isSafeInternalPath(res.next)
            ? res.next
            : fallback;
        router.replace(next);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    })();
  }, [params, provider, router]);

  if (!error) {
    // 成功路径：静默加载，浏览器进度条已足够反馈
    return <PageLoading />;
  }

  return (
    <div className="grid min-h-svh place-items-center p-6">
      <Card className="w-full max-w-sm items-center px-5 text-center animate-in-page">
        <div className="flex items-center justify-center">
          <div className="flex size-10 items-center justify-center rounded-lg border border-destructive/30 text-destructive">
            <X className="size-4" />
          </div>
        </div>
        <p className="text-sm text-muted-foreground">{error}</p>
        <Button variant="outline" size="sm" nativeButton={false} render={<Link href="/login" />}>
          返回登录
        </Button>
      </Card>
    </div>
  );
}

export default function OauthLoginCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <CallbackInner />
    </Suspense>
  );
}
