"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { Download } from "lucide-react";
import { toast } from "sonner";
import { api, apiUrl, getSession } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import {
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
  tableGroupClass,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { ListToolbar } from "@/components/ui/data-table";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Item = {
  id: string;
  action: string;
  actor?: { type: string; id: string; ip: string };
  actorType?: string;
  actorId?: string | null;
  targetType: string | null;
  ip?: string | null;
  createdAt: string;
};

const tableBox =
  tableGroupClass;

function actorLabel(row: Item, currentUser?: string) {
  const type = row.actor?.type ?? row.actorType;
  const id = row.actor?.id ?? row.actorId;
  if (type === "user" && id) {
    return (
      <Link
        className="text-foreground underline decoration-foreground/25 underline-offset-[3px] hover:decoration-foreground"
        href={`/dashboard/people/${encodeURIComponent(id)}`}
      >
        {id === currentUser ? "我" : "查看成员"}
      </Link>
    );
  }
  return type === "system" ? "系统" : type === "api_key" ? "API 密钥" : type || "—";
}

export default function AuditSettingsPage() {
  const me = useMe();
  const { can, isTeamAdmin } = usePermissions();
  const admin = can("audit.view") || me.isPlatformAdmin === true;
  // Changing how long events are kept is team policy, not viewing.
  const canSetRetention = isTeamAdmin || me.isPlatformAdmin === true;
  const [items, setItems] = useState<Item[]>([]);
  const [action, setAction] = useState("");
  const [retentionDays, setRetentionDays] = useState<number | null>(null);
  const [draftRetention, setDraftRetention] = useState("");
  const retentionLoaded = useRef(false);
  const [savingRetention, setSavingRetention] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [loading, setLoading] = useState(true);

  const [filter, setFilter] = useState("");
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!admin) return;
    let active = true;
    setLoading(true);
    setError("");
    void api<{ items: Item[]; retentionDays: number }>(
      `/api/tenant/audit?limit=80${filter ? `&action=${encodeURIComponent(filter)}` : ""}`,
    ).then((res) => {
      if (!active) return;
      setItems(res.items);
      setRetentionDays(res.retentionDays);
      if (!retentionLoaded.current) {
        retentionLoaded.current = true;
        setDraftRetention(String(res.retentionDays));
      }
    }).catch((err) => {
      if (active) setError(err instanceof Error ? err.message : String(err));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [admin, filter, attempt]);

  const days = Number(draftRetention);
  const validRetention = Number.isInteger(days) && days >= 1 && days <= 3650;
  const retentionDirty = retentionDays !== null && draftRetention !== String(retentionDays);

  async function saveRetention() {
    if (!validRetention || savingRetention) return;
    setSavingRetention(true);
    try {
      const res = await api<{ retentionDays: number }>("/api/tenant/audit/retention", {
        method: "PUT",
        json: { retentionDays: days },
      });
      setRetentionDays(res.retentionDays);
      setDraftRetention(String(res.retentionDays));
      toast.success("已保存保留期限");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingRetention(false);
    }
  }

  async function exportCsv() {
    setExporting(true);
    try {
      const res = await fetch(
        apiUrl(`/api/tenant/audit?format=csv${filter ? `&action=${encodeURIComponent(filter)}` : ""}`),
        { headers: { Authorization: `Bearer ${getSession() ?? ""}` } },
      );
      if (!res.ok) throw new Error("导出失败");
      const url = URL.createObjectURL(await res.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = "audit.csv";
      a.click();
      URL.revokeObjectURL(url);
    } catch {
      toast.error("导出失败，请重试");
    } finally {
      setExporting(false);
    }
  }

  if (!admin) {
    return (
      <PageShell>
        <PageHeader title="审计日志" description={permissionNeededText("audit.view")} />
      </PageShell>
    );
  }

  return (
    <PageShell>
      <PageHeader
        title="审计日志"
        description="团队里的登录、配置和权限变更，显示最近 80 条。"
        actions={
          <Button
            variant="secondary"
            leadingIcon={Download}
            loading={exporting}
            disabled={loading || !!error || action.trim() !== filter}
            onClick={() => void exportCsv()}
          >
            导出 CSV
          </Button>
        }
      />

      {retentionDays !== null && canSetRetention ? (
        <SettingsSection title="保留期限">
          <SettingsRow
            label="保留天数"
            description="超过这个天数的事件会自动清理，可填 1 到 3650。"
            htmlFor="audit-retention-days"
          >
            <Input
              id="audit-retention-days"
              type="number"
              className="w-28"
              min={1}
              max={3650}
              value={draftRetention}
              aria-invalid={!validRetention}
              aria-describedby={validRetention ? undefined : "retention-error"}
              onChange={(e) => setDraftRetention(e.target.value)}
            />
            {!validRetention ? (
              <p id="retention-error" role="alert" className="w-full text-right text-caption text-destructive">
                请输入 1 至 3650 之间的整数。
              </p>
            ) : null}
          </SettingsRow>
          <SettingsFooter>
            <Button loading={savingRetention} disabled={!retentionDirty || !validRetention} onClick={() => void saveRetention()}>
              保存
            </Button>
          </SettingsFooter>
        </SettingsSection>
      ) : null}

      <SettingsSection plain title="事件">
        <div className="flex flex-col gap-3">
          <form
            onSubmit={(event) => {
              event.preventDefault();
              setFilter(action.trim());
              setAttempt((value) => value + 1);
            }}
          >
            <ListToolbar>
              <Input
                size="compact"
                className="w-64"
                aria-label="按动作筛选"
                placeholder="按动作筛选，如 auth.login"
                value={action}
                onChange={(event) => setAction(event.target.value)}
              />
              <Button type="submit" size="compact" variant="secondary">
                筛选
              </Button>
            </ListToolbar>
          </form>
          {error ? (
            <SettingsLoadError label="审计日志" error={error} onRetry={() => setAttempt((value) => value + 1)} />
          ) : loading ? (
            <PageLoading rows={6} />
          ) : (
            <div className={tableBox}>
              <Table size="compact">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-48">时间</TableHead>
                    <TableHead>动作</TableHead>
                    <TableHead className="w-32">操作者</TableHead>
                    <TableHead className="w-40">IP</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.length === 0 ? (
                    <TableEmpty columns={4} title={filter ? `没有匹配「${filter}」的事件` : "还没有审计事件"} />
                  ) : (
                    items.map((row, index) => (
                      <TableRow key={row.id} index={index}>
                        <TableCell className="tabular-nums">{new Date(row.createdAt).toLocaleString()}</TableCell>
                        <TableCell className="font-mono text-foreground">{row.action}</TableCell>
                        <TableCell>{actorLabel(row, me.user?.id)}</TableCell>
                        <TableCell className="font-mono">{(row.actor?.ip ?? row.ip) || "—"}</TableCell>
                      </TableRow>
                    ))
                  )}
                </TableBody>
              </Table>
            </div>
          )}
        </div>
      </SettingsSection>
    </PageShell>
  );
}
