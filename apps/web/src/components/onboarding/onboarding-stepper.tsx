"use client";

import { useState, type KeyboardEvent, type ReactNode } from "react";
import { Check, Eye, EyeOff } from "lucide-react";
import { BrandMark } from "@/components/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Button } from "@/components/ui/button";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

export type OnboardingStepId = "ai" | "mcp" | "computer" | "agent";

export type StepState = "pending" | "active" | "done" | "skipped";

export type OnboardingStepperItem = {
  id: OnboardingStepId;
  label: string;
  state: StepState;
  canNavigate?: boolean;
};

/** Brand on the left; leaving the guide and the theme on the right. */
export function OnboardingHeader({
  busy,
  onSkipAll,
}: {
  busy?: boolean;
  onSkipAll?: () => void;
}) {
  return (
    <header className="flex h-14 items-center justify-between gap-4 px-4 sm:px-6">
      <BrandMark iconClassName="size-6" />
      <div className="flex items-center gap-1">
        {onSkipAll ? (
          <Button type="button" variant="ghost" size="compact" disabled={busy} onClick={onSkipAll}>
            跳过引导
          </Button>
        ) : null}
        <ThemeToggle />
      </div>
    </header>
  );
}

/** Step names in one line, the current one in the foreground, and where you are in words. */
export function OnboardingSteps({
  steps,
  busy,
  onSelectStep,
}: {
  steps: OnboardingStepperItem[];
  busy?: boolean;
  onSelectStep?: (id: OnboardingStepId) => void;
}) {
  const current = Math.max(0, steps.findIndex((s) => s.state === "active"));
  return (
    <nav aria-label="设置进度" className="flex min-h-5 flex-wrap items-center gap-x-5 gap-y-1 text-body">
      {steps.map(({ id, label, state, canNavigate }) => {
        const active = state === "active";
        return (
          <button
            key={id}
            type="button"
            disabled={busy || !canNavigate || active}
            aria-current={active ? "step" : undefined}
            onClick={() => onSelectStep?.(id)}
            className={cn(
              "inline-flex items-center gap-1 rounded-[2px] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
              active ? "font-medium text-foreground" : "text-muted-foreground enabled:hover:text-foreground",
            )}
          >
            {label}
            {state === "done" ? <Check className="size-3.5" aria-hidden="true" /> : null}
            {state === "done" ? <span className="sr-only">已完成</span> : null}
            {state === "skipped" ? <span className="sr-only">已跳过</span> : null}
          </button>
        );
      })}
      <span className="ml-auto text-caption text-muted-foreground">
        第 {current + 1} 步，共 {steps.length} 步
      </span>
    </nav>
  );
}

/**
 * The step's buttons, in the same place on every step: 上一步 on the left,
 * 跳过 and the primary action on the right. Pinned to the bottom of the
 * window, so the buttons never move with the height of the step.
 */
export function OnboardingNav({
  onBack,
  onSkip,
  next,
  disabled,
}: {
  onBack?: () => void;
  onSkip?: () => void;
  next: {
    label: string;
    onClick?: () => void;
    type?: "button" | "submit";
    disabled?: boolean;
    loading?: boolean;
  };
  disabled?: boolean;
}) {
  return (
    <div className="sticky bottom-0 z-10 -mx-6 mt-auto border-t border-border bg-background px-6 py-4">
      <div className="flex items-center gap-2">
        {onBack ? (
          <Button type="button" variant="secondary" disabled={disabled} onClick={onBack}>
            上一步
          </Button>
        ) : null}
        <div className="ml-auto flex items-center gap-2">
          {onSkip ? (
            <Button type="button" variant="ghost" disabled={disabled} onClick={onSkip}>
              跳过
            </Button>
          ) : null}
          <Button
            type={next.type ?? "button"}
            loading={next.loading}
            disabled={disabled || next.disabled}
            onClick={next.onClick}
          >
            {next.label}
          </Button>
        </div>
      </div>
    </div>
  );
}

export type ChoiceOption<T extends string> = {
  value: T;
  title: ReactNode;
  description?: ReactNode;
  leading?: ReactNode;
  meta?: ReactNode;
};

/** A ListGroup whose rows are one choice: the selected row is filled and checked. Arrow keys move the choice. */
export function ChoiceList<T extends string>({
  label,
  value,
  onChange,
  options,
  disabled,
  className,
}: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: ReadonlyArray<ChoiceOption<T>>;
  disabled?: boolean;
  className?: string;
}) {
  const selectedIndex = options.findIndex((o) => o.value === value);

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const keys = ["ArrowDown", "ArrowRight", "ArrowUp", "ArrowLeft"];
    if (!keys.includes(event.key) || disabled) return;
    const radios = Array.from(
      event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]'),
    );
    const at = radios.indexOf(event.target as HTMLButtonElement);
    if (at === -1) return;
    event.preventDefault();
    const step = event.key === "ArrowDown" || event.key === "ArrowRight" ? 1 : -1;
    const next = (at + step + radios.length) % radios.length;
    radios[next]?.focus();
    const option = options[next];
    if (option) onChange(option.value);
  }

  return (
    <FluidList
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled || undefined}
      gapClick={false}
      onKeyDown={onKeyDown}
      className={cn("flex min-w-0 flex-col gap-0.5 rounded-xl border border-border bg-card p-1", className)}
      highlightClassName="rounded-[4px]"
    >
      {options.map((option, index) => {
        const selected = option.value === value;
        return (
          <FluidItem key={option.value}>
            <button
              type="button"
              role="radio"
              aria-checked={selected}
              tabIndex={selected || (selectedIndex === -1 && index === 0) ? 0 : -1}
              disabled={disabled}
              onClick={() => onChange(option.value)}
              className="flex min-h-11 w-full min-w-0 items-center gap-3 rounded-[4px] px-3 py-2 text-left outline-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50 aria-checked:bg-selected"
            >
              {option.leading ? (
                <span className="flex size-5 shrink-0 items-center justify-center text-muted-foreground [&_svg:not([class*='size-'])]:size-4">
                  {option.leading}
                </span>
              ) : null}
              <span className="min-w-0 flex-1">
                <span className="block truncate text-body font-medium">{option.title}</span>
                {option.description ? (
                  <span className="block truncate text-caption text-muted-foreground">{option.description}</span>
                ) : null}
              </span>
              {option.meta ? (
                <span className="shrink-0 text-caption text-muted-foreground">{option.meta}</span>
              ) : null}
              <Check
                aria-hidden="true"
                className={cn("size-4 shrink-0", selected ? "text-foreground" : "invisible")}
              />
            </button>
          </FluidItem>
        );
      })}
    </FluidList>
  );
}

/** Options most people never change, closed by default. */
export function OnboardingAdvanced({
  label = "高级",
  children,
  defaultOpen = false,
  onOpenChange,
}: {
  label?: string;
  children: ReactNode;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <Accordion
      type="single"
      value={open ? "advanced" : ""}
      onValueChange={(v: string) => {
        setOpen(v === "advanced");
        onOpenChange?.(v === "advanced");
      }}
      className="-mx-3 w-auto"
    >
      <AccordionItem value="advanced" highlight="trigger">
        <AccordionTrigger>{label}</AccordionTrigger>
        <AccordionContent className="[&>div]:text-foreground">{children}</AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

/** The result of the action right above it. */
export function StepMessage({ children, tone = "error" }: { children: ReactNode; tone?: "error" | "info" }) {
  return (
    <p
      role={tone === "error" ? "alert" : "status"}
      className={cn("text-caption", tone === "error" ? "text-destructive" : "text-muted-foreground")}
    >
      {children}
    </p>
  );
}

/** Rows shaped like a list while it loads. Shown only on a wait longer than 300ms. */
export function StepPending({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div role="status" className="wait-reveal flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex min-h-11 items-center gap-3 px-3 py-2">
          <div className="h-4 w-1/3 rounded-sm bg-hover" />
        </div>
      ))}
    </div>
  );
}

/** A key or token field with a show/hide toggle inside its right edge. */
export function SecretInput({
  id,
  value,
  onChange,
  placeholder,
  disabled,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  disabled?: boolean;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div className="relative">
      <Input
        id={id}
        className="pr-10"
        type={visible ? "text" : "password"}
        autoComplete="new-password"
        spellCheck={false}
        placeholder={placeholder}
        disabled={disabled}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <button
        type="button"
        disabled={disabled}
        className="absolute inset-y-0 right-0 grid w-9 place-items-center rounded-r-[4px] text-muted-foreground transition-colors duration-150 hover:text-foreground focus-visible:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        onClick={() => setVisible((v) => !v)}
        aria-label={visible ? "隐藏密钥" : "显示密钥"}
        aria-pressed={visible}
      >
        {visible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
      </button>
    </div>
  );
}
