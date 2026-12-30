"use client";

import { Gauge, Scissors } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

export type ContextWindowInfo = {
  usedTokens: number;
  limitTokens: number;
  ratio: number;
  messageCount: number;
  toolResultCount: number;
  summaryCount: number;
  lastSummary?: string;
  lastCompactedAt?: string;
  lastSavedTokens?: number;
  systemSessionId?: string;
  /** measured=上游 prompt_tokens；model=有 contextLimit；estimated=纯估算 */
  source: "model" | "estimated" | "measured";
  /** Session cost an ACP Agent reported with its usage. */
  cost?: { amount: number; currency: string };
};

function formatCost(cost: { amount: number; currency: string }): string {
  try {
    return new Intl.NumberFormat("zh-CN", { style: "currency", currency: cost.currency, maximumFractionDigits: 4 }).format(cost.amount);
  } catch {
    return `${cost.amount} ${cost.currency}`.trim();
  }
}

function formatNumber(n: number): string {
  return new Intl.NumberFormat("zh-CN").format(Math.max(0, Math.round(n)));
}

function formatPercent(ratio: number): string {
  return `${Math.round(Math.min(1, Math.max(0, ratio)) * 100)}%`;
}

function ringTone(ratio: number): string {
  if (ratio >= 0.9) return "text-destructive";
  if (ratio >= 0.72) return "text-foreground";
  return "text-muted-foreground";
}

export function ContextWindowButton({
  info,
  open,
  disabled,
  compacting,
  onOpenChange,
  onCompact,
  compactable = true,
}: {
  info: ContextWindowInfo;
  open: boolean;
  disabled?: boolean;
  compacting?: boolean;
  onOpenChange: (open: boolean) => void;
  onCompact: () => void;
  /** False when the Agent compacts on its own (ACP): no compact button. */
  compactable?: boolean;
}) {
  const dash = 2 * Math.PI * 15;
  const progress = Math.min(1, Math.max(0, info.ratio));
  const offset = dash * (1 - progress);
  const saved = info.lastSavedTokens ?? 0;
  const canCompact = !disabled && info.messageCount > 4 && !compacting;

  return (
    <>
      <Tooltip content={`上下文窗口 ${info.limitTokens ? formatPercent(info.ratio) : "容量未知"}`}>
        <span className="relative inline-flex shrink-0">
          <Button
            size="icon"
            variant="ghost"
            aria-label="内容窗口"
            disabled={disabled}
            onClick={() => onOpenChange(true)}
            className={cn("rounded-full", ringTone(info.ratio))}
          >
            <Gauge />
          </Button>
          <svg
            viewBox="0 0 36 36"
            aria-hidden
            className={cn(
              "pointer-events-none absolute inset-0 size-full",
              ringTone(info.ratio),
              disabled && "opacity-50",
            )}
          >
            <circle
              cx="18"
              cy="18"
              r="15"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              className="opacity-15"
            />
            <circle
              cx="18"
              cy="18"
              r="15"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeDasharray={dash}
              strokeDashoffset={offset}
              strokeLinecap="round"
              className="origin-center -rotate-90 transition-[stroke-dashoffset] duration-300"
            />
          </svg>
        </span>
      </Tooltip>

      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent className="overflow-y-auto sm:max-w-md">
          <SheetHeader>
            <SheetTitle>内容窗口</SheetTitle>
            <SheetDescription>
              当前对话进入模型前的上下文用量（CJK 感知估算；有上游 usage 时会校准）。
            </SheetDescription>
          </SheetHeader>
          <div className="space-y-4 px-4 pb-5 text-sm">
            <div className="flex items-center gap-4">
              <div className="relative grid size-20 shrink-0 place-items-center">
                <svg viewBox="0 0 80 80" aria-hidden className="absolute inset-0 size-full">
                  <circle
                    cx="40"
                    cy="40"
                    r="32"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="6"
                    className="text-muted-foreground/15"
                  />
                  <circle
                    cx="40"
                    cy="40"
                    r="32"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="6"
                    strokeDasharray={2 * Math.PI * 32}
                    strokeDashoffset={2 * Math.PI * 32 * (1 - progress)}
                    strokeLinecap="round"
                    className={cn(
                      "origin-center -rotate-90 transition-[stroke-dashoffset] duration-300",
                      ringTone(info.ratio),
                    )}
                  />
                </svg>
                <span className="text-sm font-medium tabular-nums">
                  {info.limitTokens ? formatPercent(info.ratio) : "—"}
                </span>
              </div>
              <div className="min-w-0 flex-1">
                <div className="text-base font-medium">
                  {formatNumber(info.usedTokens)} / {info.limitTokens ? formatNumber(info.limitTokens) : "容量未知"}
                </div>
                <div className="mt-1 text-muted-foreground">
                  {info.source === "measured"
                    ? "用量含上游 prompt 实测校准"
                    : info.source === "model"
                      ? "窗口来自模型元数据 · 用量为估算"
                      : "默认窗口 · 用量为估算"}
                </div>
              </div>
            </div>

            <div className="space-y-1 rounded-xl bg-surface-2 p-2">
              <div className="flex items-center justify-between px-3 py-2">
                <span className="text-muted-foreground">消息</span>
                <span className="font-medium tabular-nums">
                  {formatNumber(info.messageCount)}
                </span>
              </div>
              <div className="flex items-center justify-between px-3 py-2">
                <span className="text-muted-foreground">工具结果</span>
                <span className="font-medium tabular-nums">
                  {formatNumber(info.toolResultCount)}
                </span>
              </div>
              <div className="flex items-center justify-between px-3 py-2">
                <span className="text-muted-foreground">摘要</span>
                <span className="font-medium tabular-nums">
                  {formatNumber(info.summaryCount)}
                </span>
              </div>
            </div>

            {info.lastSummary ? (
              <div className="rounded-lg px-0.5 py-1">
                <div className="mb-1 text-xs text-muted-foreground">最近摘要</div>
                <p className="line-clamp-6 whitespace-pre-wrap leading-6">
                  {info.lastSummary}
                </p>
              </div>
            ) : null}

            {saved > 0 ? (
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <Scissors className="size-3.5" />
                上次压缩约释放 {formatNumber(saved)} tokens
              </div>
            ) : null}

            {info.cost ? (
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>本对话费用（Agent 报告）</span>
                <span className="tabular-nums text-foreground">{formatCost(info.cost)}</span>
              </div>
            ) : null}

            {info.systemSessionId ? (
              <div className="text-xs text-muted-foreground">
                AI 调用输入/输出已记录为系统对话。
              </div>
            ) : null}

            {compactable ? (
              <Button
                className="w-full"
                variant={info.ratio >= 0.72 ? "primary" : "secondary"}
                disabled={!canCompact}
                loading={compacting}
                leadingIcon={Scissors}
                onClick={onCompact}
              >
                压缩上下文
              </Button>
            ) : null}
          </div>
        </SheetContent>
      </Sheet>
    </>
  );
}
