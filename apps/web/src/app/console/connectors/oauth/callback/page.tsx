"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { AuthScreen } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function CallbackInner() {
  const router = useRouter();
  const params = useSearchParams();
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const code = params.get("code");
    const state = params.get("state");
    const err = params.get("error");
    const errDesc = params.get("error_description");

    void (async () => {
      if (err || !code || !state) {
        setError(errDesc || err || "缺少授权码");
        return;
      }
      try {
        await api<{ ok: true; ref: string; profileKey: string; agentId: string }>(
          "/api/connectors/oauth/complete",
          { method: "POST", json: { code, state } },
        );
        toast.success("授权完成");
        router.replace("/dashboard/spaces");
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    })();
  }, [params, router]);

  if (!error) {
    return (
      <AuthScreen
        title="正在完成授权"
        description={<span role="status" className="wait-reveal">正在保存连接器的授权…</span>}
      >
        {null}
      </AuthScreen>
    );
  }

  return (
    <AuthScreen title="授权未完成" description={error}>
      <Button className="w-full" render={<Link href="/dashboard/spaces" />}>
        返回空间
      </Button>
    </AuthScreen>
  );
}

export default function ConnectorOauthCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <CallbackInner />
    </Suspense>
  );
}
