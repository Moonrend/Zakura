"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import { AuthScreen } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function VerifyInner() {
  const token = useSearchParams().get("token") ?? "";
  const [status, setStatus] = useState<"loading" | "ok" | "err">("loading");

  useEffect(() => {
    if (!token) {
      setStatus("err");
      return;
    }
    void api("/api/auth/verify-email", { method: "POST", json: { token } })
      .then(() => setStatus("ok"))
      .catch(() => setStatus("err"));
  }, [token]);

  if (status === "loading") {
    return (
      <AuthScreen
        title="验证邮箱"
        description={<span role="status" className="wait-reveal">正在验证链接…</span>}
      >
        {null}
      </AuthScreen>
    );
  }

  return (
    <AuthScreen
      title={status === "ok" ? "邮箱已验证" : "链接无效"}
      description={status === "ok" ? "现在可以登录了。" : "链接已失效或不完整。请重新申请验证邮件，使用最新的链接。"}
    >
      <Button className="w-full" variant={status === "ok" ? "primary" : "secondary"} render={<Link href="/login" />}>
        {status === "ok" ? "登录" : "返回登录"}
      </Button>
    </AuthScreen>
  );
}

export default function VerifyEmailPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <VerifyInner />
    </Suspense>
  );
}
