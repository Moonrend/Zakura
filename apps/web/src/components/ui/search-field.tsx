"use client";

import { Search, X } from "lucide-react";

import { cn } from "@/lib/utils";

/**
 * 列表页统一的搜索框：左侧放大镜、右侧一键清空、Esc 清空。
 * 外观与 FF Input 一致（发丝线、hover 填充、聚焦加深边框）。
 * 搭配 `useFuzzySearch` 使用，模糊匹配而不是严格子串。
 */
export function SearchField({
  value,
  onValueChange,
  placeholder = "搜索…",
  className,
  autoFocus,
  size = "default",
  "aria-label": ariaLabel,
}: {
  value: string;
  onValueChange: (value: string) => void;
  placeholder?: string;
  className?: string;
  autoFocus?: boolean;
  size?: "default" | "compact";
  "aria-label"?: string;
}) {
  return (
    <div className={cn("relative min-w-0", className)}>
      <Search
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
      />
      <input
        type="search"
        value={value}
        autoFocus={autoFocus}
        placeholder={placeholder}
        aria-label={ariaLabel ?? placeholder}
        onChange={(e) => onValueChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape" && value) {
            e.preventDefault();
            onValueChange("");
          }
        }}
        className={cn(
          "w-full rounded-[4px] border border-border bg-transparent pr-8 pl-8 text-body text-foreground outline-none pointer-coarse:text-[16px]",
          "[&::-webkit-search-cancel-button]:hidden",
          size === "compact" ? "h-7" : "h-9",
          "placeholder:text-muted-foreground hover:bg-hover focus:border-foreground/40 focus:hover:bg-transparent",
        )}
      />
      {value ? (
        <button
          type="button"
          aria-label="清空搜索"
          onClick={() => onValueChange("")}
          className="absolute top-1/2 right-1.5 grid size-6 -translate-y-1/2 place-items-center rounded-[4px] text-muted-foreground hover:bg-hover hover:text-foreground"
        >
          <X aria-hidden="true" className="size-3.5" />
        </button>
      ) : null}
    </div>
  );
}

/** 搜索无结果时的占位 */
export function NoSearchResult({ query }: { query: string }) {
  return (
    <p className="px-3 py-6 text-body text-muted-foreground">
      没有匹配「{query}」的结果
    </p>
  );
}
