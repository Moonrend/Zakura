"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { chatSessionHref } from "@/lib/nav";
import {
  fetchMyUsage,
  fetchUserUsage,
  USAGE_ACTION_LABEL,
  type UserUsageBundle,
} from "@/lib/user-usage";
import { SettingsSection } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";

export function UserUsagePanel({
  userId,
  scope = "tenant",
}: {
  userId?: string;
  scope?: "tenant" | "all" | "me";
}) {
  const [attempt, setAttempt] = useState(0);
  const [data, setData] = useState<UserUsageBundle | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setData(null);
    const load =
      scope === "me" || !userId
        ? fetchMyUsage(30)
        : fetchUserUsage(userId, { days: 30, scope });
    void load
      .then((bundle) => {
        if (!cancelled) setData(bundle);
      })
      .catch((err) => {
        if (!cancelled) toast.error(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [userId, scope, attempt]);

  if (loading) return <PageLoading />;
  if (!data) return <button className="text-sm underline" onClick={() => setAttempt(attempt + 1)}>重新加载用量</button>;

  const { totals } = data.summary;

  return (
    <>
      <SettingsSection title="用量（近 30 天）">
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
          <Stat label="登录" value={totals.logins} />
          <Stat label="会话" value={totals.sessionsStarted} />
          <Stat
            label="回合"
            value={totals.runsOk + totals.runsError}
            hint={totals.runsError ? `${totals.runsError} 失败/取消` : undefined}
          />
          <Stat
            label="最近活跃"
            value={data.summary.lastSeenAt ? formatRelative(data.summary.lastSeenAt) : "—"}
            title={data.summary.lastSeenAt ? formatAbsolute(data.summary.lastSeenAt) : undefined}
          />
        </div>
      </SettingsSection>

      <SettingsSection title={`活动（${data.eventTotal}）`}>
        {data.events.length ? (
          <ul className="space-y-1 text-sm">
            {data.events.map((event) => (
              <li key={event.id} className="flex items-baseline justify-between gap-3 py-3 first:pt-0 last:pb-0">
                <div className="min-w-0">
                  {USAGE_ACTION_LABEL[event.action] ?? event.action}
                  {event.status !== "ok" && <span className="ml-2 text-destructive">异常</span>}
                  {event.summary && <p className="mt-1 text-[13px] text-muted-foreground">{event.summary}</p>}
                </div>
                <time className="shrink-0 text-[13px] text-muted-foreground" dateTime={event.createdAt} title={formatAbsolute(event.createdAt)}>
                  {formatRelative(event.createdAt)}
                </time>
              </li>
            ))}
          </ul>
        ) : <p className="text-sm text-muted-foreground">暂无活动</p>}
      </SettingsSection>

      {data.sessions.length ? (
        <SettingsSection title="最近会话">
          <ul className="space-y-1 text-sm">
            {data.sessions.map((session) => (
              <li key={session.id} className="flex items-baseline justify-between gap-3 py-3 first:pt-0 last:pb-0">
                <Link href={chatSessionHref(session.agentId, session.id)} className="hover:underline">
                  {session.title || "未命名"}
                </Link>
                <time className="shrink-0 text-[13px] text-muted-foreground" dateTime={session.updatedAt} title={formatAbsolute(session.updatedAt)}>
                  {formatRelative(session.updatedAt)}
                </time>
              </li>
            ))}
          </ul>
        </SettingsSection>
      ) : null}
    </>
  );
}

function Stat({
  label,
  value,
  hint,
  title,
}: {
  label: string;
  value: string | number;
  hint?: string;
  title?: string;
}) {
  return (
    <div className="min-w-0" title={title}>
      <div className="text-[13px] text-muted-foreground">{label}</div>
      <div className="mt-1 text-xl font-normal tabular-nums">{value}</div>
      {hint ? <div className="text-[13px] text-muted-foreground">{hint}</div> : null}
    </div>
  );
}
