"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import Link from "next/link";
import { useEffect, useState } from "react";
import { Clock, Download, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api, apiUrl, getSession } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import { Table, TableHeader, TableBody, TableRow, TableHead, TableCell } from "@/components/ui/table";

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

function actorLabel(row: Item, currentUser?: string) {
  const type = row.actor?.type ?? row.actorType;
  const id = row.actor?.id ?? row.actorId;
  if (type === "user" && id) {
    return <Link className="underline underline-offset-4" href={`/dashboard/people/${encodeURIComponent(id)}`}>{id === currentUser ? "我" : "查看成员"}</Link>;
  }
  return type === "system" ? "系统" : type === "api_key" ? "API 密钥" : type || "—";
}

export default function AuditSettingsPage() {
  const me = useMe();
  const admin = me.role === "owner" || me.role === "admin" || me.isPlatformAdmin;
  const [items, setItems] = useState<Item[]>([]);
  const [action, setAction] = useState("");
  const [retentionDays, setRetentionDays] = useState(365);
  const [retentionOpen, setRetentionOpen] = useState(false);
  const [draftRetention, setDraftRetention] = useState("365");
  const [savingRetention, setSavingRetention] = useState(false);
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
    }).catch((err) => {
      if (active) setError(err instanceof Error ? err.message : String(err));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [admin, filter, attempt]);

  const days = Number(draftRetention);
  const validRetention = Number.isInteger(days) && days >= 1 && days <= 3650;

  async function saveRetention() {
    if (!validRetention || savingRetention) return;
    setSavingRetention(true);
    try {
      const res = await api<{ retentionDays: number }>("/api/tenant/audit/retention", {
        method: "PUT",
        json: { retentionDays: days },
      });
      setRetentionDays(res.retentionDays);
      setRetentionOpen(false);
      toast.success("已保存保留期限");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingRetention(false);
    }
  }

  if (!admin) {
    return (
      <div className="settings-page">
        <SettingsHeader title="审计日志" description="仅管理员可查看。" />
      </div>
    );
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="审计日志"
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              disabled={loading || !!error}
              onClick={() => {
                setDraftRetention(String(retentionDays));
                setRetentionOpen(true);
              }}
            >
              <Clock className="size-3.5" />
              {loading || error ? "保留期限" : `保留 ${retentionDays} 天`}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={loading || !!error || action.trim() !== filter}
              onClick={async () => {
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
                }
              }}
            >
              <Download className="size-3.5" />
              导出 CSV
            </Button>
          </>
        }
      />

      <form
        className="flex items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setFilter(action.trim());
          setAttempt((value) => value + 1);
        }}
      >
        <Input
          className="min-w-0 max-w-sm flex-1"
          aria-label="按动作筛选"
          placeholder="动作，如 auth.login"
          value={action}
          onChange={(event) => setAction(event.target.value)}
        />
        <Button type="submit" size="sm">查询</Button>
      </form>
      {loading ? <PageLoading /> : error ? <p role="alert" className="text-sm text-destructive">{error}</p> : (
        <Table data-records>
          <TableHeader>
            <TableRow>
              <TableHead>时间</TableHead>
              <TableHead>动作</TableHead>
              <TableHead>操作者</TableHead>
              <TableHead>IP</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.length === 0 ? (
              <TableRow>
                <TableCell colSpan={4} className="py-8 text-center text-muted-foreground">
                  暂无匹配的审计事件
                </TableCell>
              </TableRow>
            ) : (
              items.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className="text-[13px]">{new Date(row.createdAt).toLocaleString()}</TableCell>
                  <TableCell data-label="动作" className="font-mono text-[13px]">{row.action}</TableCell>
                  <TableCell data-label="操作者">{actorLabel(row, me.user?.id)}</TableCell>
                  <TableCell data-label="IP" className="text-[13px] text-muted-foreground">{(row.actor?.ip ?? row.ip) || "—"}</TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      )}

      <Dialog open={retentionOpen} onOpenChange={setRetentionOpen}>
        <SettingsDialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>审计日志保留期限</DialogTitle>
            <DialogDescription>
              超过保留天数的历史审计事件将自动清理。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="audit-retention-days">保留天数</Label>
            <Input
              id="audit-retention-days"
              type="number"
              min={1}
              max={3650}
              value={draftRetention}
              aria-invalid={!validRetention}
              aria-describedby={validRetention ? undefined : "retention-error"}
              onChange={(e) => setDraftRetention(e.target.value)}
            />
            {!validRetention ? (
              <p id="retention-error" role="alert" className="text-sm text-destructive">请输入 1 至 3650 之间的整数。</p>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRetentionOpen(false)}>
              取消
            </Button>
            <Button disabled={!validRetention || savingRetention} onClick={() => void saveRetention()}>
              {savingRetention ? <Loader2 className="animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>
    </div>
  );
}
