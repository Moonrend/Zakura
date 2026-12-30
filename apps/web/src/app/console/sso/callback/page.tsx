"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { isSafeInternalPath } from "@/lib/safe-url";
import { AuthScreen, secondFactorHref, takeLoginNext } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function Inner() {
  const router = useRouter();
  const params = useSearchParams();
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const ticket = params.get("ticket");
    void (async () => {
      if (!ticket) {
        setError("缺少票据");
        return;
      }
      try {
        const res = await api<{
          session?: string;
          next?: string;
          mfaRequired?: boolean;
          mfaTicket?: string;
          methods?: string[];
          mfaEnrollmentRequired?: boolean;
          mfaEnrollmentTicket?: string;
        }>("/api/auth/sso/ticket", {
          method: "POST",
          json: { ticket },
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
        router.replace(
          takeLoginNext() ??
            (res.next && res.next !== "/chat" && isSafeInternalPath(res.next)
              ? res.next
              : defaultChatHref()),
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

export default function SsoTicketCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <Inner />
    </Suspense>
  );
}
