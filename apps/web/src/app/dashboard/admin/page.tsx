"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { errorMessage, type AdminStats } from "@/lib/admin";
import {
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsSection,
} from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";

/** SaaS-only — stripped from OSS builds. */
export default function AdminOverviewPage() {
  const [stats, setStats] = useState<AdminStats | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    void (async () => {
      try {
        const s = await api<AdminStats>("/api/admin/stats", { cacheTtlMs: false });
        if (!cancelled) setStats(s);
      } catch (err) {
        if (!cancelled) setError(errorMessage(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [attempt]);

  if (loading || error || !stats) {
    return (
      <PageShell width="narrow">
        <PageHeader title="概览" />
        {loading ? (
          <PageLoading rows={4} />
        ) : (
          <SettingsLoadError label="概览" error={error ?? "加载失败"} onRetry={() => setAttempt((n) => n + 1)} />
        )}
      </PageShell>
    );
  }

  const { users, tenants, runners } = stats;
  const hasSuspended = users.suspended > 0 || tenants.suspended > 0;

  return (
    <PageShell width="narrow">
      <PageHeader title="概览" />

      <SettingsSection plain>
        <ListGroup aria-label="平台概览">
          <ListRow
            title="用户"
            description={`近 7 天新增 ${users.newLast7d} 人，平台管理员 ${users.admins} 名。`}
            meta={<span className="tabular-nums">{users.total}</span>}
            href="/dashboard/admin/users"
          />
          <ListRow
            title="团队"
            description={`近 7 天新增 ${tenants.newLast7d} 个。`}
            meta={<span className="tabular-nums">{tenants.total}</span>}
            href="/dashboard/admin/tenants"
          />
          <ListRow
            title="远程 Runner"
            description={`${runners.online} 台在线，${runners.shared} 台共享。`}
            meta={<span className="tabular-nums">{runners.total}</span>}
            href="/dashboard/admin/runners"
          />
        </ListGroup>
      </SettingsSection>

      {hasSuspended ? (
        <SettingsSection title="已封禁" plain>
          <ListGroup aria-label="已封禁">
            {users.suspended > 0 ? (
              <ListRow
                title={`${users.suspended} 名用户`}
                href="/dashboard/admin/users?status=suspended"
              />
            ) : null}
            {tenants.suspended > 0 ? (
              <ListRow
                title={`${tenants.suspended} 个团队`}
                href="/dashboard/admin/tenants?status=suspended"
              />
            ) : null}
          </ListGroup>
        </SettingsSection>
      ) : null}
    </PageShell>
  );
}
