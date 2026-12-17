"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { api } from "@/lib/api";
import type { AdminRunnerRow } from "@/lib/admin";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { usePagedList } from "@/hooks/use-paged-list";
import { SettingsHeader } from "@/components/settings-shell";
import { Badge } from "@/components/ui/badge";
import {
  DataTablePagination,
  ListToolbar,
  SortableTableHead,
  TableEmpty,
} from "@/components/ui/data-table";
import { SearchField } from "@/components/ui/search-field";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

const COL_COUNT = 6;

const SHARED_OPTIONS = [
  { value: "all", label: "全部" },
  { value: "shared", label: "已共享" },
  { value: "private", label: "未共享" },
];

const STATUS_OPTIONS = [
  { value: "all", label: "全部" },
  { value: "online", label: "在线" },
  { value: "offline", label: "离线" },
];

/** SaaS-only — stripped from OSS builds. */
export default function AdminRunnersPage() {
  const [shared, setShared] = useState("all");
  const [status, setStatus] = useState("all");
  const filters = useMemo(() => ({ shared, status }), [shared, status]);

  const list = usePagedList<AdminRunnerRow>({
    path: "/api/admin/runners",
    defaultSort: "createdAt",
    filters,
  });

  const [busyId, setBusyId] = useState<string | null>(null);

  async function toggleShared(runner: AdminRunnerRow, isShared: boolean) {
    setBusyId(runner.id);
    try {
      const res = await api<{ runner: { id: string; isShared: boolean } }>(
        `/api/admin/runners/${runner.id}`,
        { method: "PATCH", json: { isShared } },
      );
      list.patchItem((r) => r.id === runner.id, { isShared: res.runner.isShared });
      toast.success(isShared ? "已设为共享 Runner" : "已取消共享");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyId(null);
    }
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="共享 Runner"
        description="标记为共享后任意团队可绑定"
      />

      <ListToolbar>
        <SearchField
          value={list.query}
          onValueChange={list.setQuery}
          placeholder="搜索名称、团队或创建者…"
          className="w-full sm:w-72"
          aria-label="搜索 Runner"
        />
        <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span>共享</span>
          <Select
            value={shared}
            items={SHARED_OPTIONS}
            onValueChange={(value) => {
              if (value) setShared(value);
            }}
          >
            <SelectTrigger
              aria-label="筛选共享状态"
              className="min-w-24 text-xs text-foreground"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SHARED_OPTIONS.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span>状态</span>
          <Select
            value={status}
            items={STATUS_OPTIONS}
            onValueChange={(value) => {
              if (value) setStatus(value);
            }}
          >
            <SelectTrigger
              aria-label="筛选在线状态"
              className="min-w-24 text-xs text-foreground"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {STATUS_OPTIONS.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </ListToolbar>

      {list.error ? (
        <p className="rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs text-destructive">
          {list.error}
        </p>
      ) : null}

      <Table>
        <TableHeader>
          <TableRow>
            <SortableTableHead
              columnKey="name"
              state={list.sortState}
              onSortChange={list.setSortState}
            >
              名称
            </SortableTableHead>
            <TableHead>所属团队</TableHead>
            <TableHead>创建者</TableHead>
            <SortableTableHead
              columnKey="status"
              state={list.sortState}
              onSortChange={list.setSortState}
            >
              状态
            </SortableTableHead>
            <SortableTableHead
              columnKey="lastSeenAt"
              state={list.sortState}
              onSortChange={list.setSortState}
            >
              最后在线
            </SortableTableHead>
            <TableHead className="w-20">共享</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {list.loading || !list.items.length ? (
            <TableEmpty
              colSpan={COL_COUNT}
              loading={list.loading}
              message={
                list.query
                  ? `没有匹配「${list.query}」的 Runner`
                  : "暂无远程 Runner。请先在任一管理员团队下创建 Runner。"
              }
            />
          ) : (
            list.items.map((r) => (
              <TableRow key={r.id}>
                <TableCell>
                  <div className="font-medium">{r.name}</div>
                  <div className="font-mono text-[11px] text-muted-foreground">{r.slug}</div>
                </TableCell>
                <TableCell className="text-xs">
                  <Link
                    href={`/dashboard/admin/tenants/${r.tenantId}`}
                    className="hover:underline"
                  >
                    {r.tenantName ?? r.tenantSlug ?? r.tenantId}
                  </Link>
                </TableCell>
                <TableCell className="text-xs">
                  {r.createdByUserId ? (
                    <Link
                      href={`/dashboard/admin/users/${r.createdByUserId}`}
                      className="hover:underline"
                    >
                      {r.createdByEmail ?? r.createdByUserId}
                    </Link>
                  ) : (
                    "—"
                  )}
                  {r.ownerIsPlatformAdmin ? (
                    <Badge variant="secondary" className="ml-1">
                      管理员
                    </Badge>
                  ) : null}
                </TableCell>
                <TableCell>
                  <Badge variant="outline">{r.status}</Badge>
                </TableCell>
                <TableCell
                  className="text-xs text-muted-foreground"
                  title={formatAbsolute(r.lastSeenAt)}
                >
                  {formatRelative(r.lastSeenAt, "从未")}
                </TableCell>
                <TableCell>
                  <Switch
                    checked={r.isShared}
                    disabled={busyId === r.id}
                    onCheckedChange={(v) => void toggleShared(r, v)}
                  />
                </TableCell>
              </TableRow>
            ))
          )}
        </TableBody>
      </Table>

      <DataTablePagination
        page={list.page}
        pageSize={list.pageSize}
        total={list.total}
        loading={list.loading}
        onPageChange={list.setPage}
        onPageSizeChange={list.setPageSize}
      />
    </div>
  );
}
