"use client";

import { useEffect, useState } from "react";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { chatSessionHref } from "@/lib/nav";
import { displaySessionTitle } from "@/components/chat/chat-helpers";
import {
  fetchMyUsage,
  fetchUserUsage,
  USAGE_ACTION_LABEL,
  type UserUsageBundle,
} from "@/lib/user-usage";
import { ListGroup, ListRow, SettingsLoadError, SettingsRow, SettingsSection, tableGroupClass } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const tableBox =
  tableGroupClass;

function Fact({ children, title }: { children: React.ReactNode; title?: string }) {
  return (
    <span className="text-body tabular-nums" title={title}>
      {children}
    </span>
  );
}

export function UserUsagePanel({
  userId,
  scope = "tenant",
}: {
  userId?: string;
  scope?: "tenant" | "all" | "me";
}) {
  const [attempt, setAttempt] = useState(0);
  const [data, setData] = useState<UserUsageBundle | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError("");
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
        if (!cancelled) setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [userId, scope, attempt]);

  if (loading) return <PageLoading />;
  if (!data) {
    return <SettingsLoadError label="用量" error={error || "无法加载用量"} onRetry={() => setAttempt(attempt + 1)} />;
  }

  const { totals } = data.summary;
  const runs = totals.runsOk + totals.runsError;

  return (
    <>
      <SettingsSection title="近 30 天">
        <SettingsRow label="登录">
          <Fact>{totals.logins} 次</Fact>
        </SettingsRow>
        <SettingsRow label="新建会话">
          <Fact>{totals.sessionsStarted} 个</Fact>
        </SettingsRow>
        <SettingsRow label="回合" description={totals.runsError ? `其中 ${totals.runsError} 次失败或取消。` : undefined}>
          <Fact>{runs} 次</Fact>
        </SettingsRow>
        <SettingsRow label="最近活跃">
          <Fact title={data.summary.lastSeenAt ? formatAbsolute(data.summary.lastSeenAt) : undefined}>
            {data.summary.lastSeenAt ? formatRelative(data.summary.lastSeenAt) : "—"}
          </Fact>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection plain title="活动" description={`共 ${data.eventTotal} 条，显示最近的 ${data.events.length} 条。`}>
        <div className={tableBox}>
          <Table size="compact">
            <TableHeader>
              <TableRow>
                <TableHead className="w-32">活动</TableHead>
                <TableHead>详情</TableHead>
                <TableHead className="w-28">时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.events.length ? (
                data.events.map((event, index) => (
                  <TableRow key={event.id} index={index}>
                    <TableCell className="text-foreground">
                      {USAGE_ACTION_LABEL[event.action] ?? event.action}
                      {event.status !== "ok" ? <span className="ml-2 text-destructive">异常</span> : null}
                    </TableCell>
                    <TableCell className="wrap-anywhere">{event.summary || "—"}</TableCell>
                    <TableCell>
                      <time dateTime={event.createdAt} title={formatAbsolute(event.createdAt)}>
                        {formatRelative(event.createdAt)}
                      </time>
                    </TableCell>
                  </TableRow>
                ))
              ) : (
                <TableEmpty columns={3} rows={2} title="近 30 天没有活动" />
              )}
            </TableBody>
          </Table>
        </div>
      </SettingsSection>

      {data.sessions.length ? (
        <SettingsSection plain title="最近会话">
          <ListGroup aria-label="最近会话">
            {data.sessions.map((session) => (
              <ListRow
                key={session.id}
                title={displaySessionTitle(session.title)}
                href={chatSessionHref(session.agentId, session.id)}
                meta={
                  <time dateTime={session.updatedAt} title={formatAbsolute(session.updatedAt)}>
                    {formatRelative(session.updatedAt)}
                  </time>
                }
              />
            ))}
          </ListGroup>
        </SettingsSection>
      ) : null}
    </>
  );
}
