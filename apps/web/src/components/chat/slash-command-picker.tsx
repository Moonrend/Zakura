"use client";

import { motion } from "framer-motion";
import { Blocks, SquareTerminal } from "lucide-react";

import { cn } from "@/lib/utils";
import type { ComposerSlashItem } from "@/lib/composer-slash";

const SLASH_HIGHLIGHT_SPRING = {
  type: "spring" as const,
  stiffness: 560,
  damping: 40,
  mass: 0.65,
};

export function SlashCommandPicker({
  items,
  activeIndex,
  onHover,
  onSelect,
}: {
  items: readonly ComposerSlashItem[];
  activeIndex: number;
  onHover: (index: number) => void;
  onSelect: (item: ComposerSlashItem) => void;
}) {
  if (items.length === 0) {
    return (
      <div className="rounded-xl border border-border/75 bg-popover px-3 py-2 text-xs text-muted-foreground shadow-surface-5">
        没有匹配的命令
      </div>
    );
  }

  return (
    <div
      role="listbox"
      aria-label="斜杠命令"
      className="overflow-hidden rounded-xl border border-border/75 bg-popover text-popover-foreground shadow-surface-5"
    >
      <div className="max-h-[min(16rem,calc(var(--vv-height,100dvh)*0.32))] overflow-y-auto p-1">
        {items.map((item, index) => {
          const Icon = item.kind === "skill" ? Blocks : SquareTerminal;
          const active = index === activeIndex;
          return (
            <button
              key={item.id}
              type="button"
              role="option"
              aria-selected={active}
              onMouseEnter={() => onHover(index)}
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(item);
              }}
              className={cn(
                "relative flex w-full items-start gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors duration-100",
                active ? "text-foreground" : "text-foreground/90",
              )}
            >
              {active ? (
                <motion.span
                  layoutId="slash-command-active-bg"
                  transition={SLASH_HIGHLIGHT_SPRING}
                  aria-hidden
                  className="pointer-events-none absolute inset-0 rounded-lg bg-muted"
                />
              ) : null}
              <Icon className="relative z-[1] mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
              <span className="relative z-[1] min-w-0 flex-1">
                <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span className="truncate font-mono text-[13px]">
                    /{item.name}
                  </span>
                  {item.kind === "command" && item.input?.hint ? (
                    <span className="max-w-full truncate rounded bg-foreground/[0.06] px-1.5 py-0.5 font-mono text-[10.5px] leading-none text-muted-foreground">
                      {item.input.hint}
                    </span>
                  ) : item.kind === "command" && item.input === null ? (
                    <span className="shrink-0 rounded border border-border/60 px-1 py-0.5 text-[10px] leading-none text-muted-foreground/75">
                      无参数
                    </span>
                  ) : null}
                </span>
                {item.description ? (
                  <span className="mt-0.5 line-clamp-2 text-[11px] text-muted-foreground">
                    {item.description}
                  </span>
                ) : null}
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
