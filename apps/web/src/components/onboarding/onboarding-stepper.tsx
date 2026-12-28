"use client";

import { Check, Loader2 } from "lucide-react";
import { BrandMark } from "@/components/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export type OnboardingStepId = "ai" | "mcp" | "computer" | "agent";

export type StepState = "pending" | "active" | "done" | "skipped";

export type OnboardingStepperItem = {
  id: OnboardingStepId;
  label: string;
  state: StepState;
  canNavigate?: boolean;
};

export function OnboardingHeader({
  steps,
  busy,
  onSelectStep,
  onSkipAll,
}: {
  steps?: OnboardingStepperItem[];
  busy?: boolean;
  onSelectStep?: (id: OnboardingStepId) => void;
  onSkipAll?: () => void;
}) {
  return (
    <header className="mx-auto flex max-w-3xl flex-wrap items-center justify-between gap-y-2 px-4 pt-4 md:px-6">
      <BrandMark iconClassName="size-6" />
      {steps && (
        <nav aria-label="设置进度" className="order-3 grid w-full grid-cols-4 gap-1 rounded-xl bg-surface-2 p-1">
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
                  "flex min-h-10 items-center justify-center gap-1 rounded-lg text-sm transition-colors focus-visible:outline-2 enabled:active:bg-selected pointer-coarse:min-h-11",
                  active ? "bg-card font-medium shadow-surface-2" : "text-muted-foreground enabled:hover:bg-hover enabled:hover:text-foreground",
                )}
              >
                {state === "done" && <Check className="size-3" aria-hidden="true" />}
                {label}
                {state === "done" && <span className="sr-only">已完成</span>}
                {state === "skipped" && <span className="sr-only">已跳过</span>}
              </button>
            );
          })}
        </nav>
      )}

      <div className="flex items-center gap-1">
        {onSkipAll ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={onSkipAll}
            className="h-9 px-2 text-sm text-muted-foreground hover:text-foreground"
          >
            {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
            跳过引导
          </Button>
        ) : null}
        <ThemeToggle />
      </div>
    </header>
  );
}
