"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { fetchTenantUsage } from "@/lib/user-usage";
import type { UserUsageTenantRowDto } from "@zakura/shared";
import { useMe } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { UserUsagePanel } from "@/components/usage/user-usage-panel";
import { PageHeader, PageShell, SettingsLoadError, tableGroupClass } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const tableBox =
  tableGroupClass;

export default function TenantUsagePage() {
  const me = useMe();
  const router = useRouter();
  const saas = me.edition === "saas" || me.multiTenant === true;
  const { can } = usePermissions();
  const isAdmin = can("usage.view") || me.isPlatformAdmin === true;
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [rows, setRows] = useState<UserUsageTenantRowDto[] | null>(null);

  useEffect(() => {
    if (!saas) router.replace("/dashboard/settings/team");
  }, [saas, router]);

  useEffect(() => {
    if (!saas || !isAdmin) return;
    setError("");
    void fetchTenantUsage(30)
      .then((r) => setRows(r.users))
      .catch((err) => setError(err instanceof Error ? err.message : String(err)));
  }, [isAdmin, saas, attempt]);

  if (!saas) return null;

  if (!isAdmin) {
    return (
      <PageShell width="narrow">
        <PageHeader title="我的用量" description="你近 30 天的登录、会话和回合。" />
        <UserUsagePanel scope="me" />
      </PageShell>
    );
  }

  return (
    <PageShell>
      <PageHeader title="成员用量" description="每位成员近 30 天的登录、会话和回合次数。点成员查看明细。" />
      {error ? (
        <SettingsLoadError label="用量" error={error} onRetry={() => setAttempt(attempt + 1)} />
      ) : !rows ? (
        <PageLoading rows={5} />
      ) : (
        <div className={tableBox}>
          <Table size="compact">
            <TableHeader>
              <TableRow>
                <TableHead>成员</TableHead>
                <TableHead className="w-32">最近活跃</TableHead>
                <TableHead className="w-20 text-right">登录</TableHead>
                <TableHead className="w-20 text-right">会话</TableHead>
                <TableHead className="w-20 text-right">回合</TableHead>
                <TableHead className="w-20 text-right">失败</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((u, index) => (
                <TableRow key={u.userId} index={index}>
                  <TableCell>
                    <Link
                      href={`/dashboard/settings/usage/${encodeURIComponent(u.userId)}`}
                      className="block font-medium text-foreground"
                    >
                      {u.name || u.email}
                    </Link>
                    {u.name?.trim() ? <span className="block text-caption">{u.email}</span> : null}
                  </TableCell>
                  <TableCell title={u.lastSeenAt ? formatAbsolute(u.lastSeenAt) : undefined}>
                    {u.lastSeenAt ? formatRelative(u.lastSeenAt) : "—"}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{u.logins}</TableCell>
                  <TableCell className="text-right tabular-nums">{u.sessionsStarted}</TableCell>
                  <TableCell className="text-right tabular-nums">{u.runsOk + u.runsError}</TableCell>
                  <TableCell className="text-right tabular-nums">{u.runsError || "—"}</TableCell>
                </TableRow>
              ))}
              {rows.length === 0 ? <TableEmpty columns={6} title="当前团队还没有成员" /> : null}
            </TableBody>
          </Table>
        </div>
      )}
    </PageShell>
  );
}
