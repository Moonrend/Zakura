"use client";

import { useId } from "react";
import { LayoutGroup, motion } from "framer-motion";
import { Check, Loader2 } from "lucide-react";
import { BrandMark } from "@/components/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { cn } from "@/lib/utils";

export type OnboardingStepId = "ai" | "mcp" | "computer" | "agent";

export type StepState = "pending" | "active" | "done" | "skipped";

export type OnboardingStepperItem = {
  id: OnboardingStepId;
  label: string;
  state: StepState;
  detail?: string | null;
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
  const groupId = useId();

  return (
    <header className="mx-auto flex w-full max-w-5xl flex-wrap items-center justify-between gap-x-4 gap-y-2 px-5 pt-4 pb-2 sm:px-8 sm:pt-5">
      <BrandMark iconClassName="size-6" />

      {steps && steps.length > 0 ? (
        <nav
          aria-label="设置进度"
          className="order-3 flex w-full items-center justify-center sm:order-2 sm:w-auto"
        >
          <LayoutGroup id={groupId}>
            <FluidList
              axis="x"
              highlightClassName="rounded-lg"
              className="inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-xl bg-surface-2/80 p-1 dark:bg-muted/50"
            >
              {steps.map((item) => {
                const isActive = item.state === "active";
                const isDone = item.state === "done";
                const clickable = Boolean(item.canNavigate && !isActive && !busy);

                return (
                  <FluidItem key={item.id} className="shrink-0">
                    <button
                      type="button"
                      disabled={!clickable && !isActive}
                      aria-current={isActive ? "step" : undefined}
                      onClick={() => {
                        if (clickable) onSelectStep?.(item.id);
                      }}
                      className={cn(
                        "relative inline-flex h-7 items-center gap-1.5 rounded-lg px-3 text-xs whitespace-nowrap transition-colors duration-150 ease-fluid",
                        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50",
                        isActive
                          ? "font-medium text-foreground"
                          : isDone
                            ? "text-foreground/80 hover:text-foreground"
                            : "text-muted-foreground hover:text-foreground/80",
                        !clickable && !isActive && "cursor-not-allowed opacity-55",
                      )}
                    >
                      {isActive ? (
                        <motion.span
                          layoutId="onboarding-active-pill"
                          transition={{
                            type: "spring",
                            stiffness: 520,
                            damping: 38,
                            mass: 0.7,
                          }}
                          aria-hidden="true"
                          className="pointer-events-none absolute inset-0 rounded-lg bg-card shadow-surface-1"
                        />
                      ) : null}

                      <span className="relative z-[1] inline-flex items-center gap-1.5">
                        {isDone && !isActive ? (
                          <Check className="size-3 stroke-[2.25] text-success" />
                        ) : null}
                        <span>{item.label}</span>
                        {item.detail && !isActive ? (
                          <span className="max-w-24 truncate text-muted-foreground">
                            · {item.detail}
                          </span>
                        ) : null}
                      </span>
                    </button>
                  </FluidItem>
                );
              })}
            </FluidList>
          </LayoutGroup>
        </nav>
      ) : null}

      <div className="order-2 flex items-center gap-1 sm:order-3">
        {onSkipAll ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={onSkipAll}
            className="h-8 px-2.5 text-xs text-muted-foreground hover:text-foreground"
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
