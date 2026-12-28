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

  return (
    <AuthScreen
      title={status === "ok" ? "邮箱已验证" : status === "err" ? "链接无效" : "正在验证"}
      description={status === "err" ? "请重新申请验证邮件，使用最新的链接。" : undefined}
    >
      {status !== "loading" && (
        <Button className="w-full" nativeButton={false} render={<Link href="/login" />}>
          返回登录
        </Button>
      )}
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
