"use client";

import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Label } from "@/components/ui/label";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
    <nav aria-label={title}>
      <FluidList axis="xy" gapClick={false} className="-mx-2 grid gap-1 sm:grid-cols-2">
        {items.map(([path, label]) => (
          <FluidItem key={path}>
            <Link href={`${base}/${path}`}
              className="flex min-h-11 items-center justify-between rounded-lg px-3 text-sm focus-visible:ring-2 focus-visible:ring-ring active:bg-selected">
              {label}<ChevronRight aria-hidden="true" className="size-4 text-muted-foreground" />
            </Link>
          </FluidItem>
        ))}
      </FluidList>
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

/** 一组相关设置共用一个表面。已有表面（例如数据表）只复用标题和间距。 */
export function SettingsSection({
  id, title, description, action, children, className, contentClassName, plain = false,
  "aria-label": ariaLabel,
}: {
  id?: string;
  "aria-label"?: string;
  title?: React.ReactNode;
  description?: React.ReactNode;
  action?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  contentClassName?: string;
  plain?: boolean;
}) {
  const header = title || description || action ? (
    <CardHeader className={cn("flex flex-wrap items-center justify-between gap-3", plain && "px-0")}>
      <div className="min-w-0 flex-1 basis-40 space-y-1 wrap-anywhere">
        {title && <CardTitle><h2>{title}</h2></CardTitle>}
        {description && <CardDescription className="text-[13px] leading-5">{description}</CardDescription>}
      </div>
      {action && <CardAction className="min-w-0 max-w-full self-center">{action}</CardAction>}
    </CardHeader>
  ) : null;

  return (
    <section id={id} aria-label={ariaLabel} className={cn("min-w-0 scroll-mt-20", className)}>
      {plain ? (
        <div className="space-y-3">{header}{children}</div>
      ) : (
        <Card className="settings-section min-w-0 overflow-visible motion-reduce:transition-none">
          {header}
          <CardContent className={cn("min-w-0 space-y-4 wrap-anywhere", contentClassName)}>
            {children}
          </CardContent>
        </Card>
      )}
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
        "flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2.5 first:pt-0 last:pb-0",
        stacked && "grid grid-cols-1 gap-y-2",
        className,
      )}
    >
      <div className="min-w-0 flex-1 basis-32 space-y-1 wrap-anywhere">
        {htmlFor ? (
          <Label htmlFor={htmlFor} className="block leading-5">{label}</Label>
        ) : (
          <div className="text-sm font-medium leading-5">{label}</div>
        )}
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
          className="min-h-10 rounded-lg px-3 py-2 text-left text-sm text-muted-foreground transition-colors hover:bg-hover hover:text-foreground active:bg-selected focus-visible:ring-2 focus-visible:ring-ring aria-[current=location]:bg-muted aria-[current=location]:text-foreground"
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
