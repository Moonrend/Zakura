"use client";

import type { ComponentType } from "react";
import { Check } from "lucide-react";
import { BrandIcon } from "@/components/brand-icon";
import { Switch } from "@/components/ui/switch";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

type IconComponent = ComponentType<{ className?: string }>;

export function PluginIconTile({
  brandId,
  name,
  homepage,
  mcpUrl,
  iconUrl,
  fallbackIcon: FallbackIcon,
  className,
}: {
  brandId?: string | null;
  name?: string | null;
  homepage?: string | null;
  mcpUrl?: string | null;
  iconUrl?: string | null;
  fallbackIcon?: IconComponent;
  className?: string;
}) {
  const hasBrandSource = Boolean(
    iconUrl ||
      homepage ||
      (mcpUrl && !mcpUrl.includes("localhost") && !mcpUrl.includes("127.0.0.1")) ||
      (brandId && brandId.includes(".")),
  );

  if (hasBrandSource) {
    return (
      <BrandIcon
        brandId={brandId}
        name={name}
        homepage={homepage}
        mcpUrl={mcpUrl}
        iconUrl={iconUrl}
        size="md"
        className={cn(
          "size-10 rounded-xl border-border/55 bg-surface-2/80 dark:bg-surface-3",
          className,
        )}
      />
    );
  }

  return (
    <div
      aria-hidden="true"
      className={cn(
        "flex size-10 shrink-0 items-center justify-center rounded-xl bg-surface-2 text-muted-foreground ring-1 ring-border/45 dark:bg-surface-3",
        className,
      )}
    >
      {FallbackIcon ? (
        <FallbackIcon className="size-[18px]" />
      ) : (
        <span className="text-xs font-medium">
          {(name || "?").trim().slice(0, 2).toUpperCase()}
        </span>
      )}
    </div>
  );
}

export function InstalledPluginRow({
  title,
  provenance,
  provenanceTone = "muted",
  statusSuffix,
  brandId,
  homepage,
  mcpUrl,
  iconUrl,
  fallbackIcon,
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
  brandId?: string | null;
  homepage?: string | null;
  mcpUrl?: string | null;
  iconUrl?: string | null;
  fallbackIcon?: IconComponent;
  checked?: boolean;
  switchDisabled?: boolean;
  switchAriaLabel?: string;
  onToggle?: (next: boolean) => void;
  onOpen: () => void;
}) {
  return (
    <div className="group relative flex items-center gap-3 rounded-xl p-2.5 transition-colors duration-150 ease-fluid hover:bg-surface-2/85 dark:hover:bg-surface-3/75">
      <button
        type="button"
        onClick={onOpen}
        className="flex min-w-0 flex-1 items-center gap-3 rounded-lg text-left outline-none after:absolute after:inset-0 after:rounded-xl focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <PluginIconTile
          brandId={brandId}
          name={title}
          homepage={homepage}
          mcpUrl={mcpUrl}
          iconUrl={iconUrl}
          fallbackIcon={fallbackIcon}
        />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium text-foreground">
            {title}
          </span>
          <span className="mt-0.5 block truncate text-xs">
            <span
              className={cn(
                provenanceTone === "inherited" && "text-success",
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
  brandId,
  homepage,
  mcpUrl,
  iconUrl,
  fallbackIcon,
  onClick,
}: {
  title: string;
  description: string;
  installed?: boolean;
  brandId?: string | null;
  homepage?: string | null;
  mcpUrl?: string | null;
  iconUrl?: string | null;
  fallbackIcon?: IconComponent;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="group flex w-full items-center gap-3.5 rounded-xl p-2.5 text-left transition-colors duration-150 ease-fluid hover:bg-surface-2/85 focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none dark:hover:bg-surface-3/75"
    >
      <PluginIconTile
        brandId={brandId}
        name={title}
        homepage={homepage}
        mcpUrl={mcpUrl}
        iconUrl={iconUrl}
        fallbackIcon={fallbackIcon}
      />
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">
            {title}
          </span>
          {installed ? (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-success">
              <Check className="size-3" />
              已装
            </span>
          ) : null}
        </span>
        <span className="mt-0.5 block truncate text-xs text-muted-foreground">
          {description || "点击查看并安装"}
        </span>
      </span>
    </button>
  );
}

export function PluginRowSkeleton({ count = 6 }: { count?: number }) {
  return (
    <div
      aria-hidden="true"
      className="grid gap-1.5 sm:grid-cols-2"
    >
      {Array.from({ length: count }).map((_, i) => (
        <div key={i} className="flex items-center gap-3.5 rounded-xl p-2.5">
          <Skeleton className="size-10 shrink-0 rounded-xl" />
          <div className="min-w-0 flex-1 space-y-1.5">
            <Skeleton className="h-3.5 w-2/5 rounded-md" />
            <Skeleton className="h-3 w-4/5 rounded-md" />
          </div>
        </div>
      ))}
    </div>
  );
}
