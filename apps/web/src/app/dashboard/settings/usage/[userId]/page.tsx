"use client";

import { api } from "@/lib/api";
import { personName, type Person } from "@/lib/people";
import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { ArrowLeft } from "lucide-react";
import { useMe } from "@/components/me-context";
import { UserUsagePanel } from "@/components/usage/user-usage-panel";
import { SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";

export default function TenantUserUsagePage() {
  const params = useParams<{ userId: string }>();
  const userId = params.userId;
  const me = useMe();
  const router = useRouter();
  const saas = me.edition === "saas" || me.multiTenant === true;

  const admin = me.role === "owner" || me.role === "admin" || me.isPlatformAdmin;
  useEffect(() => {
    if (!saas) router.replace("/dashboard/settings/team");
    else if (!admin) router.replace("/dashboard/settings/usage");
  }, [saas, admin, router]);

  const [member, setMember] = useState("");
  useEffect(() => {
    if (!saas || !admin || !userId) return;
    let active = true;
    void api<{ person: Person }>(`/api/tenant/people/${encodeURIComponent(userId)}`)
      .then(({ person }) => { if (active) setMember(personName(person)); })
      .catch(() => { if (active) setMember(""); });
    return () => { active = false; };
  }, [saas, admin, userId]);

  if (!saas || !admin) return null;

  return (
    <div className="settings-page">
      <Button
        size="sm"
        variant="ghost"
        className="-ml-2"
        nativeButton={false}
        render={<Link href="/dashboard/settings/usage" />}
      >
        <ArrowLeft />
        返回成员用量
      </Button>
      <SettingsHeader title="成员用量" description={member} />
      <UserUsagePanel userId={userId} scope="tenant" />
    </div>
  );
}
