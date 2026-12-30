"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { MoreHorizontal } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import type { AdminRunnerRow } from "@/lib/admin";
import { statusLabel } from "@/lib/runners";
import { usePagedList } from "@/hooks/use-paged-list";
import { RunnerError } from "@/components/runner-page";
import { EmptyState, ListGroup, ListRow, PageHeader, PageShell } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { DataTablePagination } from "@/components/ui/data-table";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Tooltip } from "@/components/ui/tooltip";

const SHARED = [["all", "全部设备"], ["shared", "已共享"], ["private", "未共享"]] as const;
const STATUS = [["all", "全部状态"], ["online", "在线"], ["offline", "离线"]] as const;
const SORT = [["name-asc", "名称升序"], ["name-desc", "名称降序"], ["status-asc", "状态升序"], ["status-desc", "状态降序"]] as const;

function Filter({ label, value, options, onChange }: {
  label: string;
  value: string;
  options: readonly (readonly [string, string])[];
  onChange: (value: string) => void;
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger aria-label={label} className="w-32" />
      <SelectContent>
        {options.map(([key, text], index) => <SelectItem key={key} index={index} value={key}>{text}</SelectItem>)}
      </SelectContent>
    </Select>
  );
}

/** SaaS-only — stripped from OSS builds. */
export default function AdminRunnersPage() {
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const [shared, setShared] = useState("all");
  const [status, setStatus] = useState("all");
  const [busy, setBusy] = useState<string | null>(null);
  const list = usePagedList<AdminRunnerRow>({
    path: "/api/admin/runners", defaultSort: "name", defaultOrder: "asc", filters: { shared, status },
  });
  const filtered = list.query || status !== "all" || shared !== "all";

  async function toggleShared(row: AdminRunnerRow) {
    if (busy || !await confirm({
      title: `${row.isShared ? "取消共享" : "共享"}「${row.name}」？`,
      description: row.isShared ? "其他团队将无法再绑定这台设备。" : "所有团队都能绑定并使用这台设备。",
      confirmLabel: row.isShared ? "取消共享" : "共享",
      destructive: row.isShared,
    })) return;
    setBusy(row.id);
    try {
      await api(`/api/admin/runners/${row.id}`, { method: "PATCH", json: { isShared: !row.isShared } });
      if (list.items.length === 1 && list.page > 1 && shared !== "all") list.setPage(list.page - 1);
      else list.reload();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  return (
    <PageShell>
      <PageHeader title="设备共享" description="共享的设备可以被所有团队绑定使用。" />
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <SearchField value={list.query} onValueChange={list.setQuery} placeholder="搜索设备、团队或创建者" className="min-w-48 flex-1" />
          <Filter label="筛选共享状态" value={shared} options={SHARED} onChange={setShared} />
          <Filter label="筛选在线状态" value={status} options={STATUS} onChange={setStatus} />
          <Filter label="排序方式" value={`${list.sortState.sort}-${list.sortState.order}`} options={SORT} onChange={(value) => {
            const [sort, order] = value.split("-");
            list.setSortState({ sort: sort!, order: order === "asc" ? "asc" : "desc" });
          }} />
        </div>
        {list.loading ? <PageLoading /> : list.error ? <RunnerError error={list.error} retry={list.reload} /> : (
          <ListGroup aria-label="设备共享列表">
            {list.items.length === 0 ? (
              <EmptyState title={filtered ? "没有匹配的设备" : "还没有设备"} />
            ) : list.items.map((row) => (
              <ListRow key={row.id} title={row.name}
                description={[row.tenantName || "未知团队", row.createdByEmail].filter(Boolean).join("，")}
                meta={<>{row.isShared ? <span>已共享</span> : null}<span>{statusLabel(row.status)}</span></>}
                actions={<>
                  <Button variant="secondary" size="compact" loading={busy === row.id} disabled={!!busy && busy !== row.id}
                    aria-label={`${row.isShared ? "取消共享" : "共享"}${row.name}`} onClick={() => void toggleShared(row)}>
                    {row.isShared ? "取消共享" : "共享"}
                  </Button>
                  <DropdownMenu size="compact">
                    <Tooltip content="更多操作">
                      <DropdownTrigger render={
                        <Button variant="ghost" size="icon-compact" aria-label={`更多操作，${row.name}`}><MoreHorizontal /></Button>
                      } />
                    </Tooltip>
                    <DropdownContent align="end">
                      <MenuItem index={0} label="查看团队" onSelect={() => router.push(`/dashboard/admin/tenants/${row.tenantId}`)} />
                      {row.createdByUserId ? (
                        <MenuItem index={1} label="查看创建者" onSelect={() => router.push(`/dashboard/admin/users/${row.createdByUserId}`)} />
                      ) : null}
                    </DropdownContent>
                  </DropdownMenu>
                </>} />
            ))}
          </ListGroup>
        )}
        {list.total > list.pageSize && <DataTablePagination page={list.page} pageSize={list.pageSize}
          total={list.total} loading={list.loading} onPageChange={list.setPage} onPageSizeChange={list.setPageSize} />}
      </div>
    </PageShell>
  );
}
