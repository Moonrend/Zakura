"use client";

import { cn } from "@/lib/utils";

type ProgressLinearProps = {
  /** 0–100；不定进度时传 null / undefined 并设 indeterminate */
  value?: number | null;
  indeterminate?: boolean;
  className?: string;
  trackClassName?: string;
  barClassName?: string;
  /** 顶部贴边细条 */
  flush?: boolean;
};

export function ProgressLinear({
  value,
  indeterminate = false,
  className,
  trackClassName,
  barClassName,
  flush,
}: ProgressLinearProps) {
  const pct =
    typeof value === "number" ? Math.max(0, Math.min(100, value)) : indeterminate ? null : 0;

  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct ?? undefined}
      aria-busy={indeterminate || (pct != null && pct < 100)}
      className={cn(
        "w-full overflow-hidden bg-muted",
        flush ? "h-0.5" : "h-1 rounded-full",
        className,
        trackClassName,
      )}
    >
      <div
        className={cn(
          "h-full rounded-full transition-[width] duration-300 ease-out",
          indeterminate
            ? "w-2/5 animate-progress-indeterminate bg-foreground/70"
            : "bg-foreground",
          barClassName,
        )}
        style={
          indeterminate || pct == null
            ? undefined
            : { width: `${pct}%` }
        }
      />
    </div>
  );
}

/**
 * 页面/区块加载占位：内容形状的静态骨架，等待超过 300ms 才出现，短等待不闪。
 */
export function PageLoading({ className, rows = 3 }: { className?: string; rows?: number }) {
  return (
    <div role="status" className={cn("wait-reveal grid gap-3 py-2", className)}>
      <span className="sr-only">正在加载</span>
      {Array.from({ length: rows }, (_, i) => (
        <div
          key={i}
          className={cn(
            "h-4 rounded-[4px] bg-hover",
            i === rows - 1 ? "w-2/5" : i % 2 === 1 ? "w-3/4" : "w-full",
          )}
        />
      ))}
    </div>
  );
}
