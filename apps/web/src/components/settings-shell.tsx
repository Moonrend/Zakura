"use client";

import { useId } from "react";
import Link from "next/link";
import { LayoutGroup, motion } from "framer-motion";
import { Check, Loader2, AlertCircle, ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";
import type { SaveStatus } from "@/hooks/use-auto-save";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";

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

/**
 * 页面顶栏：标题 + 右侧操作。
 *
 * 标题用 text-xl/2xl 而不是原来的 text-lg。原先几乎所有字号都挤在 14–18px 之间，
 * h1 只比正文大一点点、小标签又只小一点点，层级全靠灰度区分 —— 结果每块内容都在
 * 同一个音量上喊，页面显得又吵又不稳。跟正文拉开一档真实的字号差，
 * 眼睛才能一眼找到「这一页是关于什么的」。
 */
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
        "flex flex-wrap items-start justify-between gap-x-3 gap-y-2",
        className,
      )}
    >
      <div className="min-w-0 space-y-1">
        <h1 className="font-heading text-xl font-semibold tracking-tight sm:text-2xl">
          {title}
        </h1>
        {description ? (
          <p className="max-w-prose text-sm text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">{actions}</div>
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
          "inline-flex animate-pop items-center gap-1 text-xs text-muted-foreground",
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
        "inline-flex max-w-[14rem] items-center gap-1 text-xs text-destructive",
        className,
      )}
      title={error ?? undefined}
    >
      <AlertCircle className="size-3 shrink-0" />
      <span className="truncate">{error || "保存失败"}</span>
    </span>
  );
}

/** 单层设置区块：M3 Large 同心圆角容器，内嵌表格自动降为次级容器色避免卡片套卡片 */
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
        "settings-section scroll-mt-20 space-y-3.5 rounded-2xl bg-card p-5 shadow-surface-2 transition-[box-shadow,background-color] duration-150 ease-fluid",
        className,
      )}
    >
      {title || description || action ? (
        <div className="flex flex-wrap items-start justify-between gap-2.5">
          <div className="min-w-0 space-y-0.5">
            {title ? (
              <div className="text-[15px] font-medium tracking-tight text-foreground">{title}</div>
            ) : null}
            {description ? (
              <p className="text-xs leading-relaxed text-muted-foreground">{description}</p>
            ) : null}
          </div>
          {action ? <div className="shrink-0">{action}</div> : null}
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
        "flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2.5 first:pt-0 last:pb-0",
        stacked && "grid grid-cols-1 gap-y-1.5",
        className,
      )}
    >
      <div className="min-w-0 flex-1 basis-32 space-y-0.5">
        <label
          htmlFor={htmlFor}
          className="text-sm font-medium leading-none peer-disabled:cursor-not-allowed peer-disabled:opacity-70"
        >
          {label}
        </label>
        {description ? (
          <p className="text-xs leading-relaxed text-muted-foreground">
            {description}
          </p>
        ) : null}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-1.5">{children}</div>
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
  const navId = useId();
  return (
    <LayoutGroup id={navId}>
      <FluidList
        className={cn(
          "scrollbar-subtle scrollbar-x-compact scrollbar-edge-pad -mx-1 flex gap-1 overflow-x-auto px-1 pb-1 md:mx-0 md:flex-col md:overflow-visible md:px-0 md:pb-0",
          className,
        )}
        aria-label="设置分类"
      >
        {items.map((item) => {
          const active = activeId === item.id;
          return (
            <FluidItem key={item.id} className="shrink-0 md:w-full">
              <button
                type="button"
                onClick={() => {
                  onSelect?.(item.id);
                  const el = document.getElementById(`settings-${item.id}`);
                  el?.scrollIntoView({ behavior: "smooth", block: "start" });
                }}
                className={cn(
                  "weight-hover relative w-full shrink-0 rounded-lg px-3 py-2 text-left text-sm transition-colors duration-150 ease-fluid",
                  active
                    ? "font-medium text-accent-foreground"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                {active ? (
                  <motion.span
                    layoutId="settings-category-active-bg"
                    transition={{
                      type: "spring",
                      stiffness: 500,
                      damping: 38,
                      mass: 0.7,
                    }}
                    aria-hidden
                    className="pointer-events-none absolute inset-0 rounded-lg bg-selected/50"
                  />
                ) : null}
                <div className="relative z-[1]">{item.label}</div>
                {item.description ? (
                  <div className="relative z-[1] mt-0.5 hidden text-[11px] font-normal opacity-80 md:block">
                    {item.description}
                  </div>
                ) : null}
              </button>
            </FluidItem>
          );
        })}
      </FluidList>
    </LayoutGroup>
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
    <div className={cn("flex items-center justify-end gap-0.5 [&>button]:press [&>a]:press", className)}>
      {children}
    </div>
  );
}
