"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { toast } from "sonner";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import {
  AuthField,
  AuthFooter,
  AuthMessage,
  AuthPasswordInput,
  AuthPending,
  AuthScreen,
  authLinkClass,
} from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

type InviteInfo = {
  email: string;
  role: string;
  expiresAt: string;
  tenant: { name: string; slug: string };
};

export default function InviteAcceptPage() {
  const params = useParams<{ token: string }>();
  const router = useRouter();
  const token = params.token;
  const [info, setInfo] = useState<InviteInfo | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [acceptError, setAcceptError] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [meEmail, setMeEmail] = useState<string | null>();

  useEffect(() => {
    void (async () => {
      try {
        setInfo(await api<InviteInfo>(`/api/invites/${encodeURIComponent(token)}`));
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      }
      try {
        const me = await api<{ user: { email: string } }>("/api/me");
        setMeEmail(me.user.email);
      } catch {
        setMeEmail(null);
      }
    })();
  }, [token]);

  async function accept() {
    setBusy(true);
    setAcceptError(null);
    try {
      const res = await api<{
        session: string;
        tenant: {
          onboardingCompleted?: boolean;
          onboardingSteps?: Record<string, unknown> | string;
        };
      }>(`/api/invites/${encodeURIComponent(token)}/accept`, {
        method: "POST",
        json: meEmail
          ? {}
          : { email: info?.email, password, name: name || undefined },
      });
      setSession(res.session);
      toast.success("已加入团队");
      router.push(
        res.tenant?.onboardingCompleted === false
          ? "/onboarding"
          : defaultChatHref(res.tenant?.onboardingSteps),
      );
    } catch (err) {
      setAcceptError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  const backToLogin = (
    <AuthFooter>
      <Link href="/login" className={authLinkClass}>
        返回登录
      </Link>
    </AuthFooter>
  );

  if (error) {
    return (
      <AuthScreen title="无法打开邀请" description={error} footer={backToLogin}>
        <Button variant="secondary" className="w-full" onClick={() => window.location.reload()}>
          重试
        </Button>
      </AuthScreen>
    );
  }
  if (!info || meEmail === undefined) {
    return (
      <AuthScreen title="加入团队">
        <AuthPending label="正在加载邀请" />
      </AuthScreen>
    );
  }

  const mismatch = meEmail && meEmail.toLowerCase() !== info.email.toLowerCase();
  const role = info.role === "admin" ? "管理员" : info.role === "member" ? "成员" : info.role;
  const description = (
    <>
      <span className="text-foreground">{info.tenant.name}</span> 邀请{" "}
      <span className="text-foreground">{info.email}</span> 以{role}身份加入。
    </>
  );

  if (mismatch) {
    return (
      <AuthScreen title="加入团队" description={description}>
        <div className="grid gap-4">
          <p>当前登录的是 {meEmail}，与邀请邮箱不符。切换到邀请邮箱后再接受邀请。</p>
          <Button
            className="w-full"
            render={
              <Link href={`/login?email=${encodeURIComponent(info.email)}&next=${encodeURIComponent(window.location.pathname)}`} />
            }
          >
            切换账号
          </Button>
        </div>
      </AuthScreen>
    );
  }

  return (
    <AuthScreen title="加入团队" description={description}>
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          void accept();
        }}
      >
        {!meEmail ? (
          <>
            <input
              type="email"
              name="username"
              autoComplete="username"
              value={info.email}
              readOnly
              tabIndex={-1}
              aria-hidden="true"
              className="sr-only"
            />
            <AuthField
              label="密码"
              htmlFor="password"
              hint="已有账号请输入原密码；没有账号将用这个密码创建，至少 8 位。"
            >
              <AuthPasswordInput
                id="password"
                minLength={8}
                autoComplete="current-password"
                autoFocus
                value={password}
                onChange={(value) => {
                  setPassword(value);
                  setAcceptError(null);
                }}
              />
            </AuthField>
            <AuthField label="显示名称" htmlFor="name" action={<span className="text-muted-foreground">选填</span>}>
              <Input id="name" autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} />
            </AuthField>
          </>
        ) : null}
        <Button type="submit" className="mt-1 w-full" loading={busy}>
          接受邀请
        </Button>
        {acceptError ? <AuthMessage>{acceptError}</AuthMessage> : null}
      </form>
    </AuthScreen>
  );
}
