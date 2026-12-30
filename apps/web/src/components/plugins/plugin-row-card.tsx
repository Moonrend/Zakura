"use client";

import { useState } from "react";
import { Brain, Cable, Globe, MoreHorizontal, Plug, Puzzle, Terminal, Zap, type LucideIcon } from "lucide-react";
import { brandIconUrl } from "@/components/brand-icon";
import { Button } from "@/components/ui/button";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { ListRow, switchLabelHidden } from "@/components/settings-shell";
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

/** A 20px mark for a ListRow `leading`: the brand favicon for public catalog entries, else the category glyph. */
export function PluginIcon({ title, category, homepage, iconUrl }: {
  title: string;
  category: PluginCategory;
  homepage?: string;
  iconUrl?: string;
}) {
  // Only public catalog URLs should reach the favicon service, never custom MCP endpoints.
  const src = iconUrl || faviconFor(homepage);
  return <IconImage key={src ?? category} src={src} title={title} category={category} />;
}

function faviconFor(homepage?: string): string | null {
  if (!homepage) return null;
  try {
    return brandIconUrl(new URL(homepage).hostname.replace(/^www\./, ""), 64);
  } catch {
    return null;
  }
}

function IconImage({ src, category }: { src: string | null; title: string; category: PluginCategory }) {
  const [failed, setFailed] = useState(false);
  if (!src || failed) {
    const Icon = categoryIcons[category];
    return <Icon aria-hidden="true" className="size-4" />;
  }
  return (
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={src}
      alt=""
      className="size-4 rounded-[2px] object-contain"
      loading="lazy"
      referrerPolicy="no-referrer"
      onError={() => setFailed(true)}
    />
  );
}

/** An installed plugin: the row opens it, the switch beside it enables it, ⋯ holds the rest. */
export function InstalledPluginRow({
  title, category, homepage, iconUrl, description, status, error, checked, switchDisabled, onToggle, href, onOpen, menu = [],
}: {
  title: string;
  category: PluginCategory;
  homepage?: string;
  iconUrl?: string;
  description?: string;
  status?: string;
  error?: boolean;
  checked?: boolean;
  switchDisabled?: boolean;
  onToggle?: (next: boolean) => void;
  href?: string;
  onOpen?: () => void;
  menu?: RowMenuItem[];
}) {
  return (
    <ListRow
      leading={<PluginIcon title={title} category={category} homepage={homepage} iconUrl={iconUrl} />}
      title={title}
      description={description}
      meta={status ? <span className={error ? "text-destructive" : undefined}>{status}</span> : undefined}
      href={href}
      onClick={href ? undefined : onOpen}
      aria-haspopup={href ? undefined : "dialog"}
      actions={
        typeof checked === "boolean" && onToggle || menu.length > 0 ? (
          <>
            {typeof checked === "boolean" && onToggle ? (
              <Switch
                label={`启用 ${title}`}
                className={switchLabelHidden}
                checked={checked}
                disabled={switchDisabled}
                onToggle={() => onToggle(!checked)}
              />
            ) : null}
            <RowMenu label={`${title} 的更多操作`} items={menu} />
          </>
        ) : undefined
      }
    />
  );
}

/** A catalog entry: the row opens its install dialog; 安装 beside it does the same until it is installed. */
export function MarketplacePluginRow({ title, category, homepage, iconUrl, description, installed, meta, actionLabel = "安装", onClick }: {
  title: string;
  category: PluginCategory;
  homepage?: string;
  iconUrl?: string;
  description?: string;
  /** One-of-a-kind plugins: shows 已安装 and drops the action. */
  installed?: boolean;
  /** Plugins that can be added several times: status text beside an action that stays. */
  meta?: string;
  actionLabel?: string;
  onClick: () => void;
}) {
  return (
    <ListRow
      leading={<PluginIcon title={title} category={category} homepage={homepage} iconUrl={iconUrl} />}
      title={title}
      description={description}
      meta={installed ? "已安装" : meta}
      aria-haspopup="dialog"
      onClick={onClick}
      actions={installed ? undefined : (
        <Button variant="secondary" size="compact" aria-label={`${actionLabel} ${title}`} onClick={onClick}>
          {actionLabel}
        </Button>
      )}
    />
  );
}

export type RowMenuItem = {
  label: string;
  onSelect: () => void;
  destructive?: boolean;
  disabled?: boolean;
};

/** The ⋯ menu beside a list row. */
export function RowMenu({ label, items }: { label: string; items: RowMenuItem[] }) {
  if (items.length === 0) return null;
  return (
    <DropdownMenu size="compact">
      <DropdownTrigger
        render={
          <Button variant="ghost" size="icon-compact" aria-label={label}>
            <MoreHorizontal />
          </Button>
        }
      />
      <DropdownContent align="end">
        {items.map((item, index) => (
          <MenuItem
            key={item.label}
            index={index}
            label={item.label}
            destructive={item.destructive}
            disabled={item.disabled}
            onSelect={item.onSelect}
          />
        ))}
      </DropdownContent>
    </DropdownMenu>
  );
}

/** Placeholder rows shaped like a ListGroup. Appear only after a 300ms wait. */
export function ListSkeleton({ rows = 3, label = "正在加载", className }: {
  rows?: number;
  label?: string;
  className?: string;
}) {
  return (
    <div role="status" className={cn("wait-reveal flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1", className)}>
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} aria-hidden="true" className="flex min-h-11 items-center gap-3 px-3 py-2">
          <div className="size-4 shrink-0 rounded-[4px] bg-hover" />
          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <div className={cn("h-3 rounded-[4px] bg-hover", i % 2 ? "w-1/3" : "w-2/5")} />
            <div className={cn("h-2.5 rounded-[4px] bg-hover", i % 2 ? "w-3/5" : "w-1/2")} />
          </div>
        </div>
      ))}
    </div>
  );
}
