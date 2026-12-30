"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { api, setSession } from "@/lib/api";
import {
  AuthField,
  AuthMessage,
  AuthPasswordInput,
  AuthScreen,
} from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

/** System setup — register the admin account (single-tenant by default). */
export default function SetupPage() {
  const router = useRouter();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [form, setForm] = useState({
    adminEmail: "",
    adminPassword: "",
    adminName: "Admin",
  });

  function update(patch: Partial<typeof form>) {
    setForm((f) => ({ ...f, ...patch }));
    setError(null);
  }

  return (
    <AuthScreen title="创建管理员账号" description="这个账号管理整个服务器。">
      <form
        className="grid gap-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setLoading(true);
          setError(null);
          try {
            const res = await api<{ session: string }>("/api/setup", {
              method: "POST",
              json: form,
            });
            setSession(res.session);
            toast.success("安装完成");
            router.push("/onboarding");
          } catch (err) {
            setError(err instanceof Error ? err.message : String(err));
            setLoading(false);
          }
        }}
      >
        <AuthField htmlFor="email" label="邮箱">
          <Input
            id="email"
            type="email"
            required
            autoFocus
            autoComplete="username"
            value={form.adminEmail}
            onChange={(e) => update({ adminEmail: e.target.value })}
          />
        </AuthField>
        <AuthField htmlFor="password" label="密码" hint="至少 8 位">
          <AuthPasswordInput
            id="password"
            minLength={8}
            autoComplete="new-password"
            value={form.adminPassword}
            onChange={(value) => update({ adminPassword: value })}
          />
        </AuthField>
        <AuthField htmlFor="adminName" label="显示名称">
          <Input
            id="adminName"
            autoComplete="name"
            value={form.adminName}
            onChange={(e) => update({ adminName: e.target.value })}
          />
        </AuthField>
        <Button type="submit" className="mt-1 w-full" loading={loading}>
          创建账号
        </Button>
        {error ? <AuthMessage>{error}</AuthMessage> : null}
      </form>
    </AuthScreen>
  );
}
