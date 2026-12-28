"use client";

import { SettingsSection } from "@/components/settings-shell";
import { useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { api } from "@/lib/api";
import type { AdminRunnerRow } from "@/lib/admin";
import { statusLabel } from "@/lib/runners";
import { usePagedList } from "@/hooks/use-paged-list";
import { RunnerError, RunnerPage, runnerDialog } from "@/components/runner-page";
import { Button } from "@/components/ui/button";
import { DataTablePagination } from "@/components/ui/data-table";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";

const filterStyle = "h-9 rounded-md border bg-background px-2 text-sm transition-colors duration-150 ease-fluid hover:bg-muted motion-reduce:transition-none";

/** SaaS-only — stripped from OSS builds. */
export default function AdminRunnersPage() {
  const [shared, setShared] = useState("all");
  const [status, setStatus] = useState("all");
  const [selected, setSelected] = useState<AdminRunnerRow | null>(null);
  const [busy, setBusy] = useState(false);
  const list = usePagedList<AdminRunnerRow>({
    path: "/api/admin/runners", defaultSort: "name", defaultOrder: "asc", filters: { shared, status },
  });

  async function toggleShared() {
    if (!selected || busy) return;
    setBusy(true);
    try {
      await api(`/api/admin/runners/${selected.id}`, { method: "PATCH", json: { isShared: !selected.isShared } });
      setSelected(null);
      if (list.items.length === 1 && list.page > 1 && shared !== "all") list.setPage(list.page - 1);
      else list.reload();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <RunnerPage title="设备共享">
      <SettingsSection aria-label="设备共享列表">
        <div className="flex flex-wrap items-center gap-2">
          <SearchField value={list.query} onValueChange={list.setQuery} placeholder="搜索设备、团队或创建者" className="basis-full sm:flex-1" />
          <select aria-label="筛选共享状态" className={filterStyle} value={shared} onChange={(event) => setShared(event.target.value)}>
            <option value="all">全部设备</option>
            <option value="shared">已共享</option>
            <option value="private">未共享</option>
          </select>
          <select aria-label="筛选在线状态" className={filterStyle} value={status} onChange={(event) => setStatus(event.target.value)}>
            <option value="all">全部状态</option>
            <option value="online">在线</option>
            <option value="offline">离线</option>
          </select>
          <select aria-label="排序方式" className={filterStyle} value={`${list.sortState.sort}-${list.sortState.order}`}
            onChange={(event) => {
              const [sort, order] = event.target.value.split("-");
              list.setSortState({ sort: sort!, order: order === "asc" ? "asc" : "desc" });
            }}>
            <option value="name-asc">名称升序</option>
            <option value="name-desc">名称降序</option>
            <option value="status-asc">状态升序</option>
            <option value="status-desc">状态降序</option>
          </select>
        </div>
        {list.loading ? <PageLoading /> : list.error ? <RunnerError error={list.error} retry={list.reload} /> :
          list.items.length === 0 ? (
            <p className="text-muted-foreground">{list.query || status !== "all" || shared !== "all" ? "没有匹配的设备" : "暂无设备"}</p>
          ) : (
            <ul className="space-y-2">
              {list.items.map((row) => (
                <li key={row.id} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0">
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                      <p className="text-base">{row.name}</p>
                      <span className="text-muted-foreground">{statusLabel(row.status)}</span>
                    </div>
                    <div className="flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground">
                      <Link href={`/dashboard/admin/tenants/${row.tenantId}`} className="hover:underline">{row.tenantName || "查看团队"}</Link>
                      {row.createdByUserId && <Link href={`/dashboard/admin/users/${row.createdByUserId}`} className="hover:underline">
                        {row.createdByEmail || "查看创建者"}
                      </Link>}
                    </div>
                  </div>
                  <Button variant="outline" aria-label={`${row.isShared ? "取消共享" : "共享"}${row.name}`} onClick={() => setSelected(row)}>
                    {row.isShared ? "取消共享" : "共享"}
                  </Button>
                </li>
              ))}
            </ul>
          )}
        {list.total > list.pageSize && <DataTablePagination className="text-sm [&>div]:flex-wrap" page={list.page} pageSize={list.pageSize}
          total={list.total} loading={list.loading} onPageChange={list.setPage} onPageSizeChange={list.setPageSize} />}
      </SettingsSection>
      <Dialog open={!!selected} onOpenChange={(open) => { if (!open) setSelected(null); }}>
        <DialogContent className={runnerDialog}>
          <DialogHeader>
            <DialogTitle className="pr-8">{selected?.isShared ? "取消共享" : "共享"}「{selected?.name}」？</DialogTitle>
            <DialogDescription>{selected?.isShared ? "其他团队将无法再绑定这台设备。" : "所有团队都能绑定并使用这台设备。"}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setSelected(null)}>取消</Button>
            <Button disabled={busy} onClick={toggleShared}>{selected?.isShared ? "确认取消共享" : "确认共享"}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </RunnerPage>
  );
}
