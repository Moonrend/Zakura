"use client";

import type { ReactNode } from "react";
import { Brain, Cable, Check, Globe, Plug, Puzzle, Terminal, Zap, type LucideIcon } from "lucide-react";
import { BrandIcon } from "@/components/brand-icon";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import type { PluginCategory } from "@/lib/plugins";
import { cn } from "@/lib/utils";

export const categoryIcons: Record<PluginCategory, LucideIcon> = {
  all: Puzzle,
  skills: Zap,
  mcp: Cable,
  acp: Terminal,
  connectors: Plug,
  web: Globe,
  memory: Brain,
};

const iconColors: Record<PluginCategory, string> = {
  all: "bg-muted text-muted-foreground",
  skills: "bg-amber-500/10 text-amber-700 dark:text-amber-400",
  mcp: "bg-sky-500/10 text-sky-700 dark:text-sky-400",
  acp: "bg-violet-500/10 text-violet-700 dark:text-violet-400",
  connectors: "bg-teal-500/10 text-teal-700 dark:text-teal-400",
  web: "bg-blue-500/10 text-blue-700 dark:text-blue-400",
  memory: "bg-indigo-500/10 text-indigo-700 dark:text-indigo-400",
};

type PluginIdentity = {
  title: string;
  category: PluginCategory;
  homepage?: string;
  iconUrl?: string;
};

export function PluginIconTile({ title, category, homepage, iconUrl }: PluginIdentity) {
  const Icon = categoryIcons[category];
  // Only public catalog URLs should reach the favicon service, never custom MCP endpoints.
  if (iconUrl || homepage) {
    return (
      <BrandIcon key={iconUrl || homepage} name={title} homepage={homepage} iconUrl={iconUrl}
        className="rounded-xl border-transparent bg-surface-2 dark:bg-surface-4" />
    );
  }
  return (
    <span aria-hidden className={cn("grid size-10 shrink-0 place-items-center rounded-xl", iconColors[category])}>
      <Icon className="size-5" />
    </span>
  );
}

export function PluginGroup({ title, action, children }: {
  title: ReactNode;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Card className="@container min-w-0 gap-3 pb-2 sm:pb-3">
      <CardHeader className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-base font-medium">{title}</h2>
        {action}
      </CardHeader>
      <CardContent className="min-w-0">{children}</CardContent>
    </Card>
  );
}

const gridClass = "-mx-2 grid grid-cols-1 gap-1 @min-[38rem]:grid-cols-2";

export function PluginGrid({ children }: { children: ReactNode }) {
  return (
    <FluidList data-plugin-grid="" axis="xy" gapClick={false} className={gridClass}
      highlightClassName="rounded-xl bg-hover [@media(hover:none)]:hidden">
      {children}
    </FluidList>
  );
}

const rowButton = "flex min-w-0 items-center gap-3 rounded-xl p-2.5 text-left outline-none transition-colors duration-150 ease-fluid active:bg-active focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring motion-reduce:transition-none";

export function InstalledPluginRow({
  provenance, provenanceTone, statusSuffix, checked, switchDisabled, onToggle, onOpen, ...identity
}: PluginIdentity & {
  provenance: string;
  provenanceTone?: "inherited" | "muted" | "error";
  statusSuffix?: string | null;
  checked?: boolean;
  switchDisabled?: boolean;
  onToggle?: (next: boolean) => void;
  onOpen: () => void;
}) {
  return (
    <FluidItem className="flex min-w-0 items-center rounded-xl">
      <button type="button" onClick={onOpen}
        className={cn(rowButton, "flex-1 after:absolute after:inset-0 after:rounded-xl")}>
        <PluginIconTile {...identity} />
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium" title={identity.title}>{identity.title}</span>
          <span className="mt-0.5 block text-[13px] text-muted-foreground">
            <span className={cn(provenanceTone === "error" && "text-destructive",
              provenanceTone === "inherited" && "text-success")}>{provenance}</span>
            {statusSuffix}
          </span>
        </span>
      </button>
      {typeof checked === "boolean" && onToggle && (
        <div className="relative z-10 flex min-h-11 shrink-0 items-center px-3">
          <Switch checked={checked} disabled={switchDisabled} aria-label={`切换 ${identity.title}`}
            onCheckedChange={onToggle} />
        </div>
      )}
    </FluidItem>
  );
}

export function MarketplacePluginRow({ description, installed, onClick, ...identity }: PluginIdentity & {
  description: string;
  installed?: boolean;
  onClick: () => void;
}) {
  return (
    <FluidItem className="min-w-0">
      <button type="button" onClick={onClick} className={cn(rowButton, "h-full w-full")}>
        <PluginIconTile {...identity} />
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-2">
            <span className="truncate font-medium" title={identity.title}>{identity.title}</span>
            {installed && (
              <span className="inline-flex shrink-0 items-center gap-0.5 text-xs text-success">
                <Check aria-hidden className="size-3" />已安装
              </span>
            )}
          </span>
          <span className="mt-0.5 line-clamp-2 text-[13px] text-muted-foreground" title={description}>
            {description}
          </span>
        </span>
      </button>
    </FluidItem>
  );
}

export function PluginRowSkeleton({ count = 6 }: { count?: number }) {
  return (
    <div role="status" aria-label="正在加载插件" data-plugin-grid="" className={gridClass}>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} aria-hidden className="flex items-center gap-3 p-2.5">
          <Skeleton className="size-10 shrink-0 rounded-xl" />
          <div className="min-w-0 flex-1 space-y-2">
            <Skeleton className="h-3.5 w-2/5 rounded-md" />
            <Skeleton className="h-3 w-4/5 rounded-md" />
          </div>
        </div>
      ))}
    </div>
  );
}
