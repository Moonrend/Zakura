"use client";

import { Suspense, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import {
  AuthField,
  AuthFooter,
  AuthMessage,
  AuthPasswordInput,
  AuthScreen,
  authLinkClass,
} from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function ResetInner() {
  const token = useSearchParams().get("token") ?? "";
  const [password, setPassword] = useState("");
  const [done, setDone] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!token) {
    return (
      <AuthScreen title="重置链接不完整" description="链接缺少必要的信息，请重新获取一封邮件。">
        <Button className="w-full" render={<Link href="/forgot-password" />}>
          重新获取链接
        </Button>
      </AuthScreen>
    );
  }

  if (done) {
    return (
      <AuthScreen title="密码已更新" description="请使用新密码重新登录。">
        <Button className="w-full" render={<Link href="/login" />}>
          重新登录
        </Button>
      </AuthScreen>
    );
  }

  return (
    <AuthScreen
      title="设置新密码"
      description="保存后，其他设备将退出登录。"
      footer={
        <AuthFooter>
          <Link href="/login" className={authLinkClass}>
            返回登录
          </Link>
        </AuthFooter>
      }
    >
      <form
        className="grid gap-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setLoading(true);
          setError(null);
          try {
            await api("/api/auth/reset-password", { method: "POST", json: { token, password } });
            setDone(true);
          } catch (err) {
            setError(err instanceof Error ? err.message : String(err));
          } finally {
            setLoading(false);
          }
        }}
      >
        <AuthField label="新密码" htmlFor="password" hint="至少 10 位">
          <AuthPasswordInput
            id="password"
            minLength={10}
            autoComplete="new-password"
            autoFocus
            value={password}
            onChange={(value) => {
              setPassword(value);
              setError(null);
            }}
          />
        </AuthField>
        <Button type="submit" className="w-full" loading={loading}>
          保存密码
        </Button>
        {error ? <AuthMessage>{error}</AuthMessage> : null}
      </form>
    </AuthScreen>
  );
}

export default function ResetPasswordPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <ResetInner />
    </Suspense>
  );
}
