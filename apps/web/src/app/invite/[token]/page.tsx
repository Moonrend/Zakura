"use client";

import { useEffect, useState } from "react";
import { useParams, useRouter } from "next/navigation";
import { toast } from "sonner";
import { Loader2 } from "lucide-react";
import { api, setSession } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { AuthField, AuthScreen } from "@/components/auth-screen";
import Link from "next/link";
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (error) {
    return (
      <AuthScreen title="无法打开邀请">
        <p role="alert" className="mb-4">{error}</p>
        <Button variant="outline" onClick={() => window.location.reload()}>重试</Button>
      </AuthScreen>
    );
  }
  if (!info || meEmail === undefined) {
    return <AuthScreen title="加入团队"><p role="status">正在加载邀请…</p></AuthScreen>;
  }

  const mismatch = meEmail && meEmail.toLowerCase() !== info.email.toLowerCase();
  const role = info.role === "admin" ? "管理员" : info.role === "member" ? "成员" : info.role;
  return (
    <AuthScreen title="加入团队">
      <dl className="mb-5 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-xl bg-surface-2 p-4">
        <dt className="text-muted-foreground">团队</dt><dd>{info.tenant.name}</dd>
        <dt className="text-muted-foreground">角色</dt><dd>{role}</dd>
        <dt className="text-muted-foreground">邀请邮箱</dt><dd>{info.email}</dd>
      </dl>
      {mismatch ? (
        <>
          <p role="alert" className="mb-4">当前账号 {meEmail} 与邀请邮箱不符。请切换账号后接受邀请。</p>
          <Button className="w-full" nativeButton={false} render={
            <Link href={`/login?email=${encodeURIComponent(info.email)}&next=${encodeURIComponent(window.location.pathname)}`} />
          }>切换账号</Button>
        </>
      ) : (
        <form className="space-y-4" onSubmit={(event) => { event.preventDefault(); void accept(); }}>
          {!meEmail && (
            <>
              <AuthField htmlFor="name" label="显示名称（选填）">
                <Input id="name" autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} />
              </AuthField>
              <AuthField htmlFor="password" label="密码（至少 8 位）">
                <Input
                  id="password"
                  type="password"
                  required
                  minLength={8}
                  aria-describedby="invite-password-hint"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
                <p id="invite-password-hint" className="text-muted-foreground">
                  已有账号请使用原密码，否则将创建新账号。
                </p>
              </AuthField>
            </>
          )}
          <Button type="submit" className="w-full" disabled={busy}>
            {busy && <Loader2 className="animate-spin" />}
            接受邀请
          </Button>
        </form>
      )}
    </AuthScreen>
  );
}
