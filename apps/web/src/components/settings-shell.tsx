"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { AlertCircle, Check, ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { cn } from "@/lib/utils";
import type { SaveStatus } from "@/hooks/use-auto-save";

// One layout vocabulary for every console page. See apps/web/DESIGN.md.
//
//   <PageShell width="narrow">
//     <PageHeader title="账户" actions={…} />
//     <SettingsSection title="个人资料">
//       <SettingsRow label="显示名称" description="…"><Input /></SettingsRow>
//     </SettingsSection>
//     <ListGroup>
//       <ListRow title="hk-1" description="Linux" href="…" meta="在线" />
//     </ListGroup>
//   </PageShell>

type PageWidth = "narrow" | "default" | "wide";

const PAGE_WIDTH: Record<PageWidth, string> = {
  narrow: "max-w-[45rem]",
  default: "max-w-[64rem]",
  wide: "max-w-none",
};

/** The page column. Sections inside sit 32px apart. */
export function PageShell({
  children,
  className,
  width = "default",
}: {
  children: ReactNode;
  className?: string;
  width?: PageWidth;
}) {
  return (
    <div className={cn("mx-auto flex w-full min-w-0 flex-col gap-8", PAGE_WIDTH[width], className)}>
      {children}
    </div>
  );
}

/** Page name, an optional one-line description and the page's actions (one primary at most). */
export function PageHeader({
  title,
  description,
  actions,
  back,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  back?: { href: string; label: string };
  className?: string;
}) {
  return (
    <header className={cn("flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-3", className)}>
      <div className="min-w-0 flex-1 basis-64">
        {back ? (
          <Link
            href={back.href}
            className="mb-2 inline-flex items-center gap-1 rounded-[2px] text-body text-muted-foreground hover:text-foreground"
          >
            <ChevronLeft aria-hidden="true" className="size-3.5" />
            {back.label}
          </Link>
        ) : null}
        <h1 className="text-[20px] leading-7 font-medium text-balance wrap-anywhere">{title}</h1>
        {description ? (
          <p className="mt-1 max-w-[66ch] text-body text-pretty text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex min-w-0 max-w-full shrink-0 flex-wrap items-center gap-2">{actions}</div>
      ) : null}
    </header>
  );
}

/** @deprecated Same as PageHeader. */
export const SettingsHeader = PageHeader;

/** Autosave state, shown next to what it saves. Quiet while idle. */
export function SettingsSaveIndicator({
  status,
  error,
  className,
}: {
  status: SaveStatus;
  error?: string | null;
  className?: string;
}) {
  if (status === "idle") return null;
  if (status === "error") {
    return (
      <span
        role="alert"
        className={cn("inline-flex max-w-full items-center gap-1 text-caption text-destructive", className)}
      >
        <AlertCircle aria-hidden="true" className="size-3.5 shrink-0" />
        <span className="wrap-anywhere">{error || "保存失败"}</span>
      </span>
    );
  }
  return (
    <span role="status" className={cn("inline-flex items-center gap-1 text-caption text-muted-foreground", className)}>
      {status === "saved" ? <Check aria-hidden="true" className="size-3.5" /> : null}
      {status === "dirty" ? "未保存" : status === "saving" ? "正在保存…" : "已保存"}
    </span>
  );
}

/**
 * A titled group of settings. Rows sit in one hairline box, divided by
 * hairlines. `plain` drops the box for content that brings its own surface
 * (a table, a list group).
 */
export function SettingsSection({
  id,
  title,
  description,
  action,
  children,
  className,
  contentClassName,
  plain = false,
  "aria-label": ariaLabel,
}: {
  id?: string;
  "aria-label"?: string;
  title?: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
  contentClassName?: string;
  plain?: boolean;
}) {
  const header = title || description || action ? (
    <div className="mb-3 flex min-w-0 flex-wrap items-end justify-between gap-x-4 gap-y-2">
      <div className="min-w-0 flex-1 basis-48">
        {title ? <h2 className="text-subtitle font-medium wrap-anywhere">{title}</h2> : null}
        {description ? (
          <p className="mt-0.5 max-w-[66ch] text-caption text-pretty text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {action ? <div className="flex min-w-0 flex-wrap items-center gap-2">{action}</div> : null}
    </div>
  ) : null;

  return (
    <section id={id} aria-label={ariaLabel} className={cn("min-w-0 scroll-mt-20", className)}>
      {header}
      {plain ? (
        <div className={cn("min-w-0", contentClassName)}>{children}</div>
      ) : (
        <div
          className={cn(
            "min-w-0 rounded-xl border border-border bg-card px-4 wrap-anywhere",
            "[&>*]:py-3 [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border",
            contentClassName,
          )}
        >
          {children}
        </div>
      )}
    </section>
  );
}

/** Put on a Switch inside a SettingsRow: the row already shows the name, the switch keeps it for screen readers. */
export const switchLabelHidden = "[&>span:last-child]:sr-only";

/** One setting: name and a short explanation on the left, its control on the right. */
export function SettingsRow({
  label,
  description,
  children,
  className,
  htmlFor,
  stacked = false,
}: {
  label: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  className?: string;
  htmlFor?: string;
  stacked?: boolean;
}) {
  return (
    <div
      data-settings-row=""
      className={cn(
        "flex min-h-12 min-w-0 flex-wrap items-center justify-between gap-x-6 gap-y-2 py-3",
        stacked && "flex-col items-stretch",
        className,
      )}
    >
      {/* The 14rem basis keeps the label column readable beside its control; a
          stacked row runs vertically, where a basis would become a height. */}
      <div className={cn("min-w-0", !stacked && "flex-1 basis-56")}>
        {htmlFor ? (
          <Label htmlFor={htmlFor} className="text-body leading-5 font-medium">{label}</Label>
        ) : (
          <div className="text-body font-medium wrap-anywhere">{label}</div>
        )}
        {description ? (
          <p className="mt-0.5 max-w-[60ch] text-caption text-pretty text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {children != null ? (
        <div
          className={cn(
            "flex min-w-0 max-w-full flex-wrap items-center gap-2",
            stacked ? "justify-start" : "justify-end",
          )}
        >
          {children}
        </div>
      ) : null}
    </div>
  );
}

/** Buttons that act on the whole section, e.g. 保存. Goes last inside a SettingsSection. */
export function SettingsFooter({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("flex flex-wrap items-center justify-end gap-2", className)}>{children}</div>;
}

/**
 * A list of things you can open or act on: devices, agents, keys. One hairline
 * box, rows inset 4px with a hover highlight that glides between them.
 */
export function ListGroup({
  children,
  className,
  "aria-label": ariaLabel,
}: {
  children: ReactNode;
  className?: string;
  "aria-label"?: string;
}) {
  return (
    <FluidList
      role="list"
      aria-label={ariaLabel}
      gapClick={false}
      className={cn("flex min-w-0 flex-col gap-0.5 rounded-xl border border-border bg-card p-1", className)}
      highlightClassName="rounded-[4px]"
    >
      {children}
    </FluidList>
  );
}

type ListRowProps = {
  title: ReactNode;
  description?: ReactNode;
  leading?: ReactNode;
  /** Status text or a badge. Part of the clickable row. */
  meta?: ReactNode;
  /** Controls of their own (a switch, a ⋯ menu). Sit beside the clickable row, never inside it. */
  actions?: ReactNode;
  /** Opens a page. The row becomes a link and ends in a chevron. */
  href?: string;
  /** Opens something in place (a dialog). The row becomes a button. */
  onClick?: () => void;
  id?: string;
  disabled?: boolean;
  className?: string;
  "aria-haspopup"?: "dialog" | "menu";
};

/** One row of a ListGroup. */
export function ListRow({
  title,
  description,
  leading,
  meta,
  actions,
  href,
  onClick,
  id,
  disabled,
  className,
  "aria-haspopup": ariaHaspopup,
}: ListRowProps) {
  const content = (
    <>
      {leading ? (
        <span className="flex min-h-5 min-w-5 shrink-0 items-center justify-center text-muted-foreground [&_svg:not([class*='size-'])]:size-4">
          {leading}
        </span>
      ) : null}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-body font-medium">{title}</span>
        {description ? (
          <span className="block truncate text-caption text-muted-foreground">{description}</span>
        ) : null}
      </span>
      {meta ? (
        <span className="flex shrink-0 items-center gap-2 text-caption text-muted-foreground">{meta}</span>
      ) : null}
      {href ? <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" /> : null}
    </>
  );
  const rowClass = cn(
    "flex min-h-11 min-w-0 flex-1 items-center gap-3 rounded-[4px] px-3 py-2 text-left",
    disabled && "pointer-events-none opacity-50",
    className,
  );
  return (
    <FluidItem role="listitem" className="flex min-w-0 items-center gap-1">
      {href ? (
        <Link id={id} href={href} className={rowClass} aria-disabled={disabled || undefined}>
          {content}
        </Link>
      ) : onClick ? (
        <button id={id} type="button" aria-haspopup={ariaHaspopup} disabled={disabled} onClick={onClick} className={rowClass}>
          {content}
        </button>
      ) : (
        <div id={id} className={rowClass}>
          {content}
        </div>
      )}
      {actions ? <div className="flex shrink-0 items-center gap-1 pr-2">{actions}</div> : null}
    </FluidItem>
  );
}

/** The box around a table: the same hairline frame as a group, scrolling sideways when the columns don't fit. */
export const tableGroupClass =
  "min-w-0 overflow-x-auto rounded-xl border border-border bg-card p-1 [&_tbody>tr:last-child>td]:border-transparent";

export function TableGroup({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn(tableGroupClass, className)}>{children}</div>;
}

/** What an empty list says, and the one thing to do about it. Sits inside the group it would fill. */
export function EmptyState({
  title,
  description,
  action,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex min-w-0 flex-col items-start gap-1 px-3 py-6", className)}>
      <p className="text-body font-medium">{title}</p>
      {description ? <p className="max-w-[60ch] text-caption text-pretty text-muted-foreground">{description}</p> : null}
      {action ? <div className="mt-3 flex flex-wrap gap-2">{action}</div> : null}
    </div>
  );
}

export function SettingsLoadError({ label, error, onRetry }: {
  label: string;
  error: string;
  onRetry: () => void;
}) {
  return (
    <div role="alert" className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-body">
      <span className="min-w-0 text-destructive wrap-anywhere">{error}</span>
      <Button variant="secondary" size="compact" onClick={onRetry} aria-label={`重新加载${label}`}>
        重试
      </Button>
    </div>
  );
}

export function SettingsLinks({ title, base, items }: {
  title: string;
  base: string;
  items: [string, string][];
}) {
  return (
    <SettingsSection title={title} plain>
      <nav aria-label={title}>
        <ListGroup>
          {items.map(([path, label]) => (
            <ListRow key={path} title={label} href={`${base}/${path}`} />
          ))}
        </ListGroup>
      </nav>
    </SettingsSection>
  );
}

/** In-page category list for long settings pages. */
export function SettingsCategoryNav({
  items,
  activeId,
  onSelect,
  className,
}: {
  items: Array<{ id: string; label: string; description?: string }>;
  activeId?: string;
  onSelect?: (id: string) => void;
  className?: string;
}) {
  return (
    <nav aria-label="设置分类" className={cn("flex flex-wrap gap-0.5 md:flex-col", className)}>
      {items.map((item) => (
        <button
          key={item.id}
          type="button"
          aria-current={activeId === item.id ? "location" : undefined}
          onClick={() => {
            onSelect?.(item.id);
            document.getElementById(`settings-${item.id}`)?.scrollIntoView({ block: "start" });
          }}
          className="min-h-8 rounded-[4px] px-2.5 py-1.5 text-left text-body text-muted-foreground hover:bg-hover hover:text-foreground aria-[current=location]:bg-selected aria-[current=location]:font-medium aria-[current=location]:text-foreground"
        >
          {item.label}
          {item.description ? <span className="mt-0.5 block text-caption">{item.description}</span> : null}
        </button>
      ))}
    </nav>
  );
}

/** Row actions in a table: right-aligned compact icon buttons. */
export function TableActions({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex items-center justify-end gap-1", className)}>
      {children}
    </div>
  );
}
