"use client";

import Link from "next/link";
import { Check, Loader2, AlertCircle, ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";
import type { SaveStatus } from "@/hooks/use-auto-save";

export function SettingsLoadError({ label, error, onRetry }: {
  label: string;
  error: string;
  onRetry: () => void;
}) {
  return (
    <SettingsSection title={label} action={
      <button className="min-h-9 text-sm underline underline-offset-4" onClick={onRetry} type="button" aria-label={`重新加载${label}`}>重试</button>
    }>
      <p role="alert" className="text-sm text-destructive">{error}</p>
    </SettingsSection>
  );
}

export function SettingsLinks({ title, base, items }: {
  title: string;
  base: string;
  items: [string, string][];
}) {
  return <SettingsSection title={title}>
    <nav aria-label={title} className="grid gap-1 sm:grid-cols-2">
      {items.map(([path, label]) => <Link key={path} href={`${base}/${path}`}
        className="flex items-center justify-between rounded-md px-3 py-2 text-sm hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring">
        {label}<ChevronRight aria-hidden="true" className="size-4 text-muted-foreground" />
      </Link>)}
    </nav>
  </SettingsSection>;
}

/** Dashboard 内容区统一宽度；勿在页面再套一层 max-w / mx-auto */
export function PageShell({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return <div className={cn("page-shell", className)}>{children}</div>;
}

/** 主标题只放页面名称或当前对象。操作放 actions，说明只用于判断或操作。 */
export function SettingsHeader({
  title,
  description,
  actions,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-x-4 gap-y-3",
        className,
      )}
    >
      <div className="min-w-0 space-y-1 wrap-anywhere">
        <h1 className="font-heading text-[28px] leading-9 font-normal tracking-[-0.02em] md:text-[34px] md:leading-11">
          {title}
        </h1>
        {description ? (
          <p className="max-w-prose text-sm text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{actions}</div>
      ) : null}
    </div>
  );
}

/** 自动保存状态指示 */
export function SettingsSaveIndicator({
  status,
  error,
  className,
}: {
  status: SaveStatus;
  error?: string | null;
  className?: string;
}) {
  if (status === "idle") {
    return (
      <span className={cn("text-xs text-muted-foreground", className)}>
        自动保存
      </span>
    );
  }
  if (status === "dirty") {
    return (
      <span className={cn("text-xs text-muted-foreground", className)}>
        未保存…
      </span>
    );
  }
  if (status === "saving") {
    return (
      <span
        className={cn(
          "inline-flex items-center gap-1 text-xs text-muted-foreground",
          className,
        )}
      >
        <Loader2 className="size-3 animate-spin" />
        保存中
      </span>
    );
  }
  if (status === "saved") {
    return (
      <span
        className={cn(
          "inline-flex items-center gap-1 text-xs text-muted-foreground",
          className,
        )}
      >
        <Check className="size-3 text-success" />
        已保存
      </span>
    );
  }
  return (
    <span
      className={cn(
        "inline-flex max-w-full items-center gap-1 text-xs text-destructive",
        className,
      )}
      title={error ?? undefined}
    >
      <AlertCircle className="size-3 shrink-0" />
      <span className="wrap-anywhere">{error || "保存失败"}</span>
    </span>
  );
}

/** 同级区块以细线分隔。表单与操作区保留独立布局。 */
export function SettingsSection({
  id,
  title,
  description,
  children,
  className,
  action,
}: {
  id?: string;
  title?: React.ReactNode;
  description?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  action?: React.ReactNode;
}) {
  return (
    <section
      id={id}
      className={cn(
        "settings-section min-w-0 scroll-mt-20 space-y-4 not-first:border-t not-first:pt-5",
        className,
      )}
    >
      {title || description || action ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 space-y-1 wrap-anywhere">
            {title ? (
              <h2 className="text-base font-medium text-foreground">{title}</h2>
            ) : null}
            {description ? (
              <p className="text-[13px] leading-5 text-muted-foreground">{description}</p>
            ) : null}
          </div>
          {action ? <div className="min-w-0 max-w-full">{action}</div> : null}
        </div>
      ) : null}
      {children}
    </section>
  );
}

/**
 * 设置行：标题 + 可选说明 + 右侧控件。
 * 简单开关类设置的统一形态，便于分类扩展。
 */
export function SettingsRow({
  label,
  description,
  children,
  className,
  htmlFor,
  stacked = false,
}: {
  label: React.ReactNode;
  description?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  htmlFor?: string;
  stacked?: boolean;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0",
        stacked && "grid grid-cols-1 gap-y-2",
        className,
      )}
    >
      <div className="min-w-0 flex-1 basis-32 space-y-1 wrap-anywhere">
        <label
          htmlFor={htmlFor}
          className="text-sm font-medium leading-5 peer-disabled:cursor-not-allowed peer-disabled:opacity-70"
        >
          {label}
        </label>
        {description ? (
          <p className="text-[13px] leading-5 text-muted-foreground">
            {description}
          </p>
        ) : null}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{children}</div>
    </div>
  );
}

/** 设置分类侧栏导航（可扩展） */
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
    <nav aria-label="设置分类" className={cn("flex flex-wrap gap-1 md:flex-col", className)}>
      {items.map((item) => (
        <button
          key={item.id}
          type="button"
          aria-current={activeId === item.id ? "location" : undefined}
          onClick={() => {
            onSelect?.(item.id);
            document.getElementById(`settings-${item.id}`)?.scrollIntoView({ block: "start" });
          }}
          className="rounded-[6px] px-3 py-2 text-left text-sm text-muted-foreground hover:text-foreground aria-current:bg-muted aria-current:text-foreground"
        >
          {item.label}
          {item.description ? <span className="mt-1 block text-xs">{item.description}</span> : null}
        </button>
      ))}
    </nav>
  );
}

/** 表格操作列：右对齐图标按钮组 */
export function TableActions({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex items-center justify-end gap-1", className)}>
      {children}
    </div>
  );
}
