"use client";

import { ArrowDown, ArrowUp, ChevronsUpDown } from "lucide-react";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { TableEmpty as FluidTableEmpty, TableHead } from "@/components/ui/table";

export type SortOrder = "asc" | "desc";

export type SortState = { sort: string; order: SortOrder };

/** Above a table: search and filters on the left, actions on the right. No box of its own. */
export function ListToolbar({
  children,
  actions,
  className,
}: {
  children: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex min-w-0 flex-wrap items-center gap-2", className)}>
      {children}
      {actions ? <div className="ml-auto flex items-center gap-2">{actions}</div> : null}
    </div>
  );
}

/**
 * 可排序表头。点击在 desc → asc → desc 之间切换；切到别的列时重置为 desc。
 */
export function SortableTableHead({
  columnKey,
  state,
  onSortChange,
  children,
  className,
  align = "left",
}: {
  columnKey: string;
  state: SortState;
  onSortChange: (next: SortState) => void;
  children: React.ReactNode;
  className?: string;
  align?: "left" | "right";
}) {
  const active = state.sort === columnKey;
  const Icon = !active ? ChevronsUpDown : state.order === "asc" ? ArrowUp : ArrowDown;

  return (
    <TableHead
      className={cn("p-0", className)}
      aria-sort={active ? (state.order === "asc" ? "ascending" : "descending") : "none"}
    >
      <button
        type="button"
        onClick={() =>
          onSortChange({
            sort: columnKey,
            order: active && state.order === "desc" ? "asc" : "desc",
          })
        }
        className={cn(
          "flex w-full items-center gap-1 rounded-[4px] px-3 py-(--table-cell-py) text-left hover:text-foreground",
          align === "right" && "justify-end",
          active ? "text-foreground" : "text-muted-foreground",
        )}
      >
        <span className="truncate">{children}</span>
        <Icon aria-hidden="true" className={cn("size-3 shrink-0", !active && "opacity-50")} />
      </button>
    </TableHead>
  );
}

/** 表内空态 / 加载态占位行 */
export function TableEmpty({
  colSpan,
  loading,
  message = "暂无数据",
}: {
  colSpan: number;
  loading?: boolean;
  message?: React.ReactNode;
}) {
  if (loading) {
    return (
      <tr aria-busy="true">
        <td colSpan={colSpan} className="p-0">
          <div role="status" className="wait-reveal grid gap-3 px-3 py-4">
            <span className="sr-only">正在加载</span>
            <div className="h-4 w-full rounded-[4px] bg-hover" />
            <div className="h-4 w-3/4 rounded-[4px] bg-hover" />
            <div className="h-4 w-2/5 rounded-[4px] bg-hover" />
          </div>
        </td>
      </tr>
    );
  }
  return <FluidTableEmpty columns={colSpan} description={message} />;
}

/**
 * 分页条：总数 + 上/下一页 + 每页条数。
 * page 从 1 开始，与服务端 API 一致。
 */
export function DataTablePagination({
  page,
  pageSize,
  total,
  loading,
  onPageChange,
  onPageSizeChange,
  pageSizeOptions = [20, 50, 100],
  className,
}: {
  page: number;
  pageSize: number;
  total: number;
  loading?: boolean;
  onPageChange: (page: number) => void;
  onPageSizeChange?: (pageSize: number) => void;
  pageSizeOptions?: number[];
  className?: string;
}) {
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const from = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const to = Math.min(page * pageSize, total);

  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-2 text-caption text-muted-foreground", className)}>
      <span className="tabular-nums">
        {total > 0 ? `第 ${from}–${to} 条，共 ${total} 条` : "共 0 条"}
      </span>
      <div className="flex items-center gap-2">
        {onPageSizeChange ? (
          <Select
            size="compact"
            value={String(pageSize)}
            onValueChange={(v) => {
              if (v) onPageSizeChange(Number(v));
            }}
          >
            <SelectTrigger aria-label="每页条数" className="w-28" />
            <SelectContent>
              {pageSizeOptions.map((n, index) => (
                <SelectItem key={n} index={index} value={String(n)}>
                  {`${n} 条/页`}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        <span className="tabular-nums">
          {page} / {pageCount}
        </span>
        <Button
          size="compact"
          variant="secondary"
          disabled={page <= 1 || loading}
          onClick={() => onPageChange(page - 1)}
        >
          上一页
        </Button>
        <Button
          size="compact"
          variant="secondary"
          disabled={page >= pageCount || loading}
          onClick={() => onPageChange(page + 1)}
        >
          下一页
        </Button>
      </div>
    </div>
  );
}
