"use client";

import { Check } from "lucide-react";
import { Switch } from "@/components/ui/switch";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

export function InstalledPluginRow({
  title,
  provenance,
  provenanceTone = "muted",
  statusSuffix,
  checked,
  switchDisabled,
  switchAriaLabel,
  onToggle,
  onOpen,
}: {
  title: string;
  provenance: string;
  provenanceTone?: "inherited" | "muted" | "error";
  statusSuffix?: string | null;
  checked?: boolean;
  switchDisabled?: boolean;
  switchAriaLabel?: string;
  onToggle?: (next: boolean) => void;
  onOpen: () => void;
}) {
  return (
    <div className="relative flex items-center gap-3 py-3 hover:bg-surface-2/85 dark:hover:bg-surface-3/75">
      <button
        type="button"
        onClick={onOpen}
        className="flex min-w-0 flex-1 items-center gap-3 rounded-[6px] text-left outline-none after:absolute after:inset-0 after:rounded-[6px] focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <span className="min-w-0 flex-1">
          <span className="block text-sm font-medium text-foreground">
            {title}
          </span>
          <span className="mt-1 block text-[13px]">
            <span
              className={cn(
                provenanceTone === "inherited" && "text-muted-foreground",
                provenanceTone === "error" && "text-destructive",
                provenanceTone === "muted" && "text-muted-foreground",
              )}
            >
              {provenance}
            </span>
            {statusSuffix ? (
              <span className="text-muted-foreground">{statusSuffix}</span>
            ) : null}
          </span>
        </span>
      </button>

      {typeof checked === "boolean" && onToggle ? (
        <div
          className="relative z-10 shrink-0 pl-1"
          onClick={(e) => e.stopPropagation()}
        >
          <Switch
            size="sm"
            checked={checked}
            disabled={switchDisabled}
            aria-label={switchAriaLabel ?? `切换 ${title}`}
            onCheckedChange={(next) => onToggle(next)}
          />
        </div>
      ) : null}
    </div>
  );
}

export function MarketplacePluginRow({
  title,
  description,
  installed = false,
  onClick,
}: {
  title: string;
  description: string;
  installed?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex w-full items-center rounded-[6px] py-3 text-left hover:bg-surface-2/85 focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none dark:hover:bg-surface-3/75"
    >
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1.5">
          <span className="min-w-0 text-sm font-medium text-foreground">
            {title}
          </span>
          {installed ? (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-xs text-muted-foreground">
              <Check className="size-3" />
              已安装
            </span>
          ) : null}
        </span>
        <span className="mt-1 block text-[13px] text-muted-foreground">
          {description}
        </span>
      </span>
    </button>
  );
}

export function PluginRowSkeleton({ count = 6 }: { count?: number }) {
  return (
    <div
      aria-hidden="true"
      className="grid gap-x-6 sm:grid-cols-2"
    >
      {Array.from({ length: count }).map((_, i) => (
        <div key={i} className="flex items-center gap-3 rounded-[6px] py-3">
          <div className="min-w-0 flex-1 space-y-1.5">
            <Skeleton className="h-3.5 w-2/5 rounded-md" />
            <Skeleton className="h-3 w-4/5 rounded-md" />
          </div>
        </div>
      ))}
    </div>
  );
}
