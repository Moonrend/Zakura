"use client";

import { api } from "@/lib/api";
import { personName, type Person } from "@/lib/people";
import { useEffect, useState } from "react";
import { useParams, useRouter } from "next/navigation";
import { useMe } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { UserUsagePanel } from "@/components/usage/user-usage-panel";
import { PageHeader, PageShell } from "@/components/settings-shell";

export default function TenantUserUsagePage() {
  const params = useParams<{ userId: string }>();
  const userId = params.userId;
  const me = useMe();
  const router = useRouter();
  const saas = me.edition === "saas" || me.multiTenant === true;

  const { can } = usePermissions();
  const admin = can("usage.view") || me.isPlatformAdmin === true;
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
    <PageShell width="narrow">
      <PageHeader
        back={{ href: "/dashboard/settings/usage", label: "成员用量" }}
        title={member || "成员用量"}
        description="近 30 天的登录、会话和活动。"
      />
      <UserUsagePanel userId={userId} scope="tenant" />
    </PageShell>
  );
}
