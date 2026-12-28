"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { fetchTenantUsage } from "@/lib/user-usage";
import type { UserUsageTenantRowDto } from "@zakura/shared";
import { useMe } from "@/components/me-context";
import { UserUsagePanel } from "@/components/usage/user-usage-panel";
import { SettingsHeader } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

export default function TenantUsagePage() {
  const me = useMe();
  const router = useRouter();
  const saas = me.edition === "saas" || me.multiTenant === true;
  const isAdmin = me.role === "owner" || me.role === "admin" || me.isPlatformAdmin;
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [rows, setRows] = useState<UserUsageTenantRowDto[] | null>(null);

  useEffect(() => {
    if (!saas) router.replace("/dashboard/settings/team");
  }, [saas, router]);

  useEffect(() => {
    if (!saas || !isAdmin) return;
    setFailed(false);
    void fetchTenantUsage(30)
      .then((r) => setRows(r.users))
      .catch((err) => {
        toast.error(err instanceof Error ? err.message : String(err));
        setFailed(true);
      });
  }, [isAdmin, saas, attempt]);

  if (!saas) return null;

  if (!isAdmin) {
    return (
      <div className="settings-page">
        <SettingsHeader title="我的用量" />
        <UserUsagePanel scope="me" />
      </div>
    );
  }

  return (
    <div className="settings-page">
      <SettingsHeader title="成员用量" description="近 30 天" />
      {failed ? (
        <button className="text-sm underline" onClick={() => setAttempt(attempt + 1)}>重新加载用量</button>
      ) : !rows ? (
        <PageLoading />
      ) : (
        <Table data-records>
          <TableHeader>
            <TableRow>
              <TableHead>成员</TableHead>
              <TableHead>最近活跃</TableHead>
              <TableHead>登录</TableHead>
              <TableHead>会话</TableHead>
              <TableHead>回合</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((u) => (
              <TableRow key={u.userId}>
                <TableCell>
                  <Link
                    href={`/dashboard/settings/usage/${encodeURIComponent(u.userId)}`}
                    className="font-medium hover:underline"
                  >
                    {u.name || u.email}
                  </Link>
                  {u.name?.trim() ? (
                    <div className="text-[13px] text-muted-foreground">{u.email}</div>
                  ) : null}
                </TableCell>
                <TableCell data-label="最近活跃"
                  className="text-[13px] text-muted-foreground"
                  title={u.lastSeenAt ? formatAbsolute(u.lastSeenAt) : undefined}
                >
                  {u.lastSeenAt ? formatRelative(u.lastSeenAt) : "—"}
                </TableCell>
                <TableCell data-label="登录" className="tabular-nums">{u.logins}</TableCell>
                <TableCell data-label="会话" className="tabular-nums">{u.sessionsStarted}</TableCell>
                <TableCell data-label="回合" className="tabular-nums">
                  {u.runsOk + u.runsError}
                  {u.runsError ? (
                    <span className="text-muted-foreground"> · {u.runsError} 失败</span>
                  ) : null}
                </TableCell>
              </TableRow>
            ))}
            {rows.length === 0 ? (
              <TableRow>
                <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                  当前团队还没有成员
                </TableCell>
              </TableRow>
            ) : null}
          </TableBody>
        </Table>
      )}
    </div>
  );
}
