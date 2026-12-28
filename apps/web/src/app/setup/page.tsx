"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { Loader2 } from "lucide-react";
import { api, setSession } from "@/lib/api";
import { AuthScreen, AuthField } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

/** System setup — register the admin account (single-tenant by default). */
export default function SetupPage() {
  const router = useRouter();
  const [loading, setLoading] = useState(false);
  const [form, setForm] = useState({
    adminEmail: "",
    adminPassword: "",
    adminName: "Admin",
  });

  return (
    <AuthScreen title="创建管理员账号">
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setLoading(true);
          try {
            const res = await api<{ session: string }>("/api/setup", {
              method: "POST",
              json: form,
            });
            setSession(res.session);
            toast.success("安装完成");
            router.push("/onboarding");
          } catch (err) {
            toast.error(err instanceof Error ? err.message : String(err));
          } finally {
            setLoading(false);
          }
        }}
      >
        <AuthField htmlFor="email" label="邮箱">
          <Input
            id="email"
            type="email"
            required
            autoComplete="username"
            value={form.adminEmail}
            onChange={(e) => setForm((f) => ({ ...f, adminEmail: e.target.value }))}
          />
        </AuthField>
        <AuthField htmlFor="password" label="密码（至少 8 位）">
          <Input
            id="password"
            type="password"
            required
            minLength={8}
            autoComplete="new-password"
            value={form.adminPassword}
            onChange={(e) => setForm((f) => ({ ...f, adminPassword: e.target.value }))}
          />
        </AuthField>
        <AuthField htmlFor="adminName" label="显示名称">
          <Input
            id="adminName"
            value={form.adminName}
            onChange={(e) => setForm((f) => ({ ...f, adminName: e.target.value }))}
          />
        </AuthField>
        <Button type="submit" className="w-full" disabled={loading}>
          {loading ? <Loader2 className="animate-spin" /> : null}
          {loading ? "创建中…" : "创建账号"}
        </Button>
      </form>
    </AuthScreen>
  );
}
