"use client";

import { Card, CardContent } from "@/components/ui/card";
import { useEffect, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { api } from "@/lib/api";
import type { AdminStats } from "@/lib/admin";
import { SettingsHeader } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";

/** SaaS-only — stripped from OSS builds. */
export default function AdminOverviewPage() {
  const [stats, setStats] = useState<AdminStats | null>(null);
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    void (async () => {
      try {
        const s = await api<AdminStats>("/api/admin/stats", { cacheTtlMs: false });
        if (!cancelled) setStats(s);
      } catch (err) {
        if (!cancelled) toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [attempt]);

  if (loading) {
    return (
      <PageLoading />
    );
  }

  if (!stats) return <button className="text-sm underline" onClick={() => setAttempt(attempt + 1)}>重新加载概览</button>;

  const { users, tenants, runners } = stats;
  const rows = [
    { label: "用户", path: "users", count: users.total, detail: `近 7 天新增 ${users.newLast7d} · ${users.admins} 名管理员`, suspended: users.suspended },
    { label: "团队", path: "tenants", count: tenants.total, detail: `近 7 天新增 ${tenants.newLast7d}`, suspended: tenants.suspended },
    { label: "远程 Runner", path: "runners", count: runners.total, detail: `${runners.online} 在线 · ${runners.shared} 共享` },
  ];
  return (
    <div className="settings-page">
      <SettingsHeader title="概览" />
      <ul className="grid gap-4 @3xl/settings:grid-cols-3">
        {rows.map(({ path, label, count, detail, suspended }) => (
          <li key={path}>
            <Card className="relative h-full transition-[background-color,box-shadow] duration-150 ease-fluid hover:shadow-surface-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring active:bg-selected">
              <CardContent className="space-y-3">
                <Link href={`/dashboard/admin/${path}`} className="flex items-center justify-between gap-3 font-medium after:absolute after:inset-0">
                  {label}<span className="text-2xl font-normal tabular-nums">{count}</span>
                </Link>
                <div className="flex flex-wrap gap-x-3 gap-y-1 text-[13px] text-muted-foreground">
                  {detail}
                  {suspended ? (
                    <Link className="relative underline underline-offset-4" href={`/dashboard/admin/${path}?status=suspended`}>
                      已封禁 {suspended}
                    </Link>
                  ) : null}
                </div>
              </CardContent>
            </Card>
          </li>
        ))}
      </ul>
    </div>
  );
}
