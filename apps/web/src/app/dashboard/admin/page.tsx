"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { ChevronRight } from "lucide-react";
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
      <ul className="divide-y border-y">
        {rows.map(({ path, label, count, detail, suspended }) => (
          <li key={path} className="flex flex-wrap items-center justify-between gap-2 py-4">
            <Link href={`/dashboard/admin/${path}`} className="group flex min-w-0 flex-1 basis-56 items-center gap-3">
              <div className="min-w-0 flex-1">
                <span className="text-base group-hover:underline">{label}</span>
                <p className="mt-1 text-[13px] text-muted-foreground">{detail}</p>
              </div>
              <span className="text-xl tabular-nums">{count}</span>
              <ChevronRight aria-hidden className="size-4 text-muted-foreground" />
            </Link>
            {suspended ? (
              <Link className="text-sm underline underline-offset-4" href={`/dashboard/admin/${path}?status=suspended`}>
                已封禁 {suspended}
              </Link>
            ) : null}
          </li>
        ))}
      </ul>
    </div>
  );
}
