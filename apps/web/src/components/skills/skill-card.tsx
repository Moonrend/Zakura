"use client";

import {
  BadgeCheck,
  Check,
  Download,
  GitFork,
  HardDrive,
  Package,
  Star,
} from "lucide-react";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  formatCount,
  type SkillSearchItem,
  type SkillStoreId,
} from "@/lib/skills";

const STORE_ICON: Record<SkillStoreId, typeof Package> = {
  builtin: Package,
  curated: BadgeCheck,
  "skills-sh": Package,
  github: GitFork,
};

export function SkillCard({
  item,
  onOpen,
  className,
}: {
  item: SkillSearchItem;
  onOpen: () => void;
  className?: string;
}) {
  const installs = formatCount(item.installs);
  const stars = formatCount(item.stars);
  const Icon = STORE_ICON[item.store] ?? Package;

  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        "group flex h-full w-full flex-col gap-2.5 rounded-xl bg-card p-3.5 text-left shadow-surface-2 transition-[box-shadow,transform] duration-150 ease-fluid hover:shadow-surface-3 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none sm:p-4",
        className,
      )}
    >
      <div className="flex w-full items-start gap-2.5">
        <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface-2 text-muted-foreground dark:bg-muted/70">
          <Icon className="size-4" />
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-1.5">
            <span
              className="truncate text-sm font-medium text-foreground"
              title={item.name}
            >
              {item.name}
            </span>
            {item.installed ? (
              <span className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-success">
                <Check className="size-3" />
                已装
              </span>
            ) : null}
          </span>
          <span
            className="block truncate font-mono text-[11px] text-muted-foreground"
            title={item.source}
          >
            {item.source}
          </span>
        </span>
      </div>

      {item.description ? (
        <p className="line-clamp-2 min-h-8 text-xs leading-4 text-muted-foreground sm:line-clamp-3 sm:min-h-12 sm:leading-5">
          {item.description}
        </p>
      ) : null}

      <div className="mt-auto flex w-full flex-wrap items-center gap-x-2.5 gap-y-1 pt-0.5 text-[11px] text-muted-foreground">
        {installs ? (
          <span className="inline-flex items-center gap-1 tabular-nums">
            <Download className="size-3" />
            {installs}
          </span>
        ) : null}
        {stars ? (
          <span className="inline-flex items-center gap-1 tabular-nums">
            <Star className="size-3" />
            {stars}
          </span>
        ) : null}
        {item.cached ? (
          <span className="inline-flex items-center gap-1">
            <HardDrive className="size-3" />
            缓存
          </span>
        ) : null}
        <span className="ml-auto text-foreground/70 transition-colors group-hover:text-foreground">
          {item.installed ? "重装 →" : "安装 →"}
        </span>
      </div>
    </button>
  );
}

export function SkillCardSkeleton() {
  return (
    <div
      aria-hidden="true"
      className="flex h-full flex-col gap-2.5 rounded-xl bg-card p-3.5 shadow-surface-2 sm:p-4"
    >
      <div className="flex items-start gap-2.5">
        <Skeleton className="mt-0.5 size-8 shrink-0 rounded-lg" />
        <div className="min-w-0 flex-1 space-y-1.5 pt-0.5">
          <Skeleton className="h-4 w-2/5 rounded-md" />
          <Skeleton className="h-3 w-3/5 rounded-md" />
        </div>
      </div>
      <div className="space-y-1.5 pt-0.5">
        <Skeleton className="h-3.5 w-full rounded-md" />
        <Skeleton className="h-3.5 w-4/5 rounded-md" />
      </div>
      <div className="mt-auto flex items-center justify-between pt-1">
        <Skeleton className="h-3 w-14 rounded-md" />
        <Skeleton className="h-3 w-12 rounded-md" />
      </div>
    </div>
  );
}
