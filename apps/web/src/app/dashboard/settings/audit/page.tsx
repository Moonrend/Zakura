"use client";

import { useCallback, useEffect, useState } from "react";
import { Clock, Download, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { SettingsHeader, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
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
  actorType: string;
  actorId: string | null;
  targetType: string | null;
  ip: string | null;
  createdAt: string;
};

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

  const load = useCallback(async () => {
    const res = await api<{ items: Item[]; retentionDays: number }>(
      `/api/tenant/audit?limit=80${action ? `&action=${encodeURIComponent(action)}` : ""}`,
    );
    setItems(res.items);
    setRetentionDays(res.retentionDays);
    setLoading(false);
  }, [action]);

  useEffect(() => {
    if (!admin) return;
    void load().catch((err) => toast.error(err instanceof Error ? err.message : String(err)));
  }, [admin, load]);

  async function saveRetention() {
    const days = Math.max(1, Number(draftRetention) || 1);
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
        <SettingsHeader title="合规审计" description="仅管理员可查看。" />
      </div>
    );
  }
  if (loading) return <PageLoading />;

  return (
    <div className="settings-page">
      <SettingsHeader
        title="合规审计"
        description="登录、成员、SSO、SCIM 与域名变更记录"
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setDraftRetention(String(retentionDays));
                setRetentionOpen(true);
              }}
            >
              <Clock className="size-3.5" />
              保留期限（{retentionDays} 天）
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={async () => {
                const { getSession } = await import("@/lib/api");
                const res = await fetch(
                  `/api/tenant/audit?format=csv${action ? `&action=${encodeURIComponent(action)}` : ""}`,
                  {
                    headers: { Authorization: `Bearer ${getSession() ?? ""}` },
                  },
                );
                const blob = await res.blob();
                const url = URL.createObjectURL(blob);
                const a = document.createElement("a");
                a.href = url;
                a.download = "audit.csv";
                a.click();
                URL.revokeObjectURL(url);
              }}
            >
              <Download className="size-3.5" />
              导出 CSV
            </Button>
          </>
        }
      />

      <SettingsSection title="筛选">
        <form
          className="flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            void load();
          }}
        >
          <Input
            className="max-w-sm"
            placeholder="按动作筛选，例如 auth.login"
            value={action}
            onChange={(e) => setAction(e.target.value)}
          />
          <Button type="submit" size="sm">
            查询
          </Button>
        </form>
      </SettingsSection>

      <SettingsSection title="最近事件">
        <Table>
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
                  <TableCell className="whitespace-nowrap text-xs">
                    {new Date(row.createdAt).toLocaleString()}
                  </TableCell>
                  <TableCell className="font-mono text-xs">{row.action}</TableCell>
                  <TableCell className="text-xs">
                    {row.actorType}
                    {row.actorId ? ` · ${row.actorId.slice(0, 8)}` : ""}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">{row.ip ?? "—"}</TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </SettingsSection>

      <Dialog open={retentionOpen} onOpenChange={setRetentionOpen}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>审计日志保留期限</DialogTitle>
            <DialogDescription>
              超过保留天数的历史审计事件将自动清理。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-1.5">
            <Label htmlFor="audit-retention-days">保留天数</Label>
            <Input
              id="audit-retention-days"
              type="number"
              min={1}
              value={draftRetention}
              onChange={(e) => setDraftRetention(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRetentionOpen(false)}>
              取消
            </Button>
            <Button disabled={savingRetention} onClick={() => void saveRetention()}>
              {savingRetention ? <Loader2 className="animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
