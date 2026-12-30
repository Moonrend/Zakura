"use client";

import { useCallback, useEffect, useState, type MouseEvent } from "react";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

/** Rows shaped like the table while its first page loads. Shown after 300ms. */
export function TableLoadingRows({ columns, rows = 5 }: { columns: number; rows?: number }) {
  return (
    <>
      {Array.from({ length: rows }, (_, row) => (
        <TableRow key={row} className="wait-reveal" aria-hidden="true">
          {Array.from({ length: columns }, (_, col) => (
            <TableCell key={col}>
              <div className={cn("h-4 rounded-[4px] bg-hover", col === 0 ? "w-40" : "w-16")} />
            </TableCell>
          ))}
        </TableRow>
      ))}
    </>
  );
}

/**
 * A table row that opens its item on click, like a list row. Clicks on the
 * row's own controls, and on menus portalled out of it, are left alone.
 */
export function openRowOnClick(open: () => void) {
  return (e: MouseEvent<HTMLTableRowElement>) => {
    const target = e.target as HTMLElement;
    if (!e.currentTarget.contains(target)) return;
    if (target.closest("a, button, input, [role='menuitem'], [role='switch'], [role='combobox']")) return;
    if (window.getSelection()?.toString()) return;
    open();
  };
}

/** A filter above a list. The first option is the unfiltered state. */
export function FilterSelect({
  label,
  value,
  onChange,
  options,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: Array<{ value: string; label: string }>;
}) {
  return (
    <Select size="compact" value={value} onValueChange={onChange}>
      <SelectTrigger aria-label={label} className="w-32" />
      <SelectContent>
        {options.map((o, i) => (
          <SelectItem key={o.value} index={i} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/**
 * Which rows have an action in flight. Several rows can be busy at once, and
 * each finishing action clears only its own row.
 */
export function useBusyRows() {
  const [busy, setBusy] = useState<ReadonlySet<string>>(() => new Set());
  const run = useCallback(async (id: string, action: () => Promise<void>) => {
    setBusy((s) => new Set(s).add(id));
    try {
      await action();
    } finally {
      setBusy((s) => {
        const next = new Set(s);
        next.delete(id);
        return next;
      });
    }
  }, []);
  return { isBusy: (id: string) => busy.has(id), run };
}

/** After the last row of the last page goes away, step back to the page that now ends the list. */
export function useClampPage(list: {
  loading: boolean;
  error: string | null;
  items: unknown[];
  page: number;
  pageSize: number;
  total: number;
  setPage: (page: number) => void;
}) {
  const { loading, error, items, page, pageSize, total, setPage } = list;
  useEffect(() => {
    if (loading || error || items.length || page <= 1) return;
    setPage(Math.max(1, Math.ceil(total / pageSize)));
  }, [loading, error, items.length, page, pageSize, total, setPage]);
}
