"use client";

import { useEffect, useState } from "react";
import { AnimatePresence, motion } from "motion/react";
import { ChevronRight, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { builtinToolLabel } from "@/lib/builtin-tool-label";
import { cn } from "@/lib/utils";
import type { PendingToolApproval } from "@/lib/tool-approvals";

const APPROVAL_EASE = [0.32, 0.72, 0, 1] as const;

type ApprovalDecision = { requestId: string; decision: "approved" | "denied"; alwaysAllow?: boolean; optionId?: string; cancelled?: boolean };

export function ToolApprovalTray({ items, onResolve, inert }: {
  items: PendingToolApproval[];
  onResolve: (input: ApprovalDecision) => Promise<unknown>;
  /** While another conversation opens: keep showing this one's tray, not actionable. */
  inert?: boolean;
}) {
  const [submitted, setSubmitted] = useState<Set<string>>(() => new Set());
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!items.length) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [items.length]);
  const pending = items.filter(item => !submitted.has(item.requestId) && !item.resolved
    && (!item.expiresAt || Date.parse(item.expiresAt) > now));
  const item = pending[0];
  return (
    // initial={false}: a tray that is already pending when its conversation
    // opens is part of that conversation's first frame, not an arrival.
    <AnimatePresence initial={false}>
      {item ? (
        <motion.aside
          key="tool-approval-tray"
          aria-label="待审批工具调用"
          inert={inert || undefined}
          initial={{ opacity: 0, y: 12, scale: 0.96 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          exit={{ opacity: 0, y: 10, scale: 0.96 }}
          transition={{ duration: 0.2, ease: APPROVAL_EASE }}
          className="pointer-events-none absolute inset-x-4 bottom-full z-30 pb-3"
        >
          <div className="mx-auto flex max-w-3xl justify-end">
            <div className="pointer-events-auto w-full max-w-sm overflow-hidden rounded-2xl border border-border/80 bg-popover text-popover-foreground shadow-surface-6">
              <div className="flex items-center justify-between px-3.5 pt-3 text-xs text-muted-foreground">
                <span>等待你的批准</span>
                {pending.length > 1 ? <span>还有 {pending.length - 1} 项</span> : null}
              </div>
              <ToolApprovalCard
                key={item.requestId}
                item={item}
                onResolve={async (input) => {
                  await onResolve(input);
                  setSubmitted((current) => new Set(current).add(input.requestId));
                }}
              />
            </div>
          </div>
        </motion.aside>
      ) : null}
    </AnimatePresence>
  );
}

export function ToolApprovalCard({ item, onResolve }: {
  item: PendingToolApproval;
  onResolve: (input: ApprovalDecision) => Promise<unknown>;
}) {
  const [pending, setPending] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(false);
  let argumentsText = item.argumentsJson ?? "";
  let fields: Record<string, unknown> = {};
  try {
    const parsed: unknown = JSON.parse(argumentsText);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) fields = parsed as Record<string, unknown>;
    argumentsText = JSON.stringify(parsed, null, 2);
  } catch { /* Preserve non-JSON command text. */ }
  const summary = ["command", "cmd", "path", "url", "target", "computerId"].flatMap(key => typeof fields[key] === "string" ? [`${key}: ${fields[key]}`] : []);
  const expired = !!item.expiresAt && Date.parse(item.expiresAt) <= Date.now();
  const seconds = item.expiresAt ? Math.max(0, Math.ceil((Date.parse(item.expiresAt) - Date.now()) / 1000)) : null;
  async function resolve(decision: "approved" | "denied", optionId?: string, cancelled?: boolean) {
    if (pending || expired) return;
    setPending(true);
    try { await onResolve({ requestId: item.requestId, decision, alwaysAllow: false, optionId, cancelled }); }
    catch { /* The caller reports errors; keep the card available for retry. */ }
    finally { setPending(false); }
  }
  if (item.resolved || expired) return null;
  return <div className="max-h-[min(26rem,calc(var(--vv-height,100dvh)*0.48))] space-y-2.5 overflow-y-auto p-3.5 text-sm">
    <div className="flex items-start gap-2"><ShieldCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" /><span className="min-w-0 truncate font-medium" title={item.qualifiedName || item.toolName || undefined}>{builtinToolLabel(item.qualifiedName || item.toolName) || item.title || item.qualifiedName || item.toolName || "工具调用"}</span>{item.provider === "zakura" ? <span className="ml-auto shrink-0 pt-0.5 text-[11px] text-muted-foreground">Zakura 工具</span> : null}</div>
    {item.summary ? <p className="whitespace-pre-wrap break-words rounded-xl bg-surface-2/60 p-2.5 font-mono text-xs">{item.summary}</p> : summary.length || argumentsText ? <pre className="max-h-28 overflow-auto whitespace-pre-wrap break-words rounded-xl bg-surface-2/60 p-2.5 font-mono text-xs">{summary.length ? summary.join("\n") : argumentsText}</pre> : <p className="text-xs text-muted-foreground">未提供调用参数</p>}
    {item.ai?.degraded ? <p className="text-xs text-muted-foreground">AI 审批不可用，请人工确认。</p> : item.ai?.decision === "deny" ? <p className="text-xs text-muted-foreground">AI 建议拒绝{item.ai.rationale ? `：${item.ai.rationale}` : ""}</p> : item.reason === "ai_low_confidence" ? <p className="text-xs text-muted-foreground">AI 置信度不足，请人工确认。</p> : null}
    {argumentsText || item.ai ? (
      <div className="text-xs text-muted-foreground">
        <button
          type="button"
          aria-expanded={detailsOpen}
          onClick={() => setDetailsOpen((v) => !v)}
          className="inline-flex items-center gap-1 rounded-md py-0.5 text-muted-foreground transition-colors hover:text-foreground"
        >
          <ChevronRight
            className={cn(
              "size-3.5 transition-transform duration-200 ease-fluid",
              detailsOpen && "rotate-90",
            )}
          />
          调用详情
        </button>
        <Disclosure open={detailsOpen}>
          <div className="pt-2 space-y-2">
            {argumentsText ? <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-xl bg-surface-2/70 p-2.5 font-mono text-[11px] text-foreground">{argumentsText}</pre> : null}
            {item.ai ? <div className="space-y-1"><p>{item.ai.model}</p>{Number.isFinite(item.ai.confidence) ? <p>置信度 {Math.round(item.ai.confidence * 100)}%</p> : null}{item.ai.rationale ? <p className="break-words">{item.ai.rationale}</p> : null}</div> : null}
          </div>
        </Disclosure>
      </div>
    ) : null}
    {item.childSessionId && <p className="text-xs break-all text-muted-foreground">子会话 {item.childSessionId}</p>}
    <div className="flex flex-wrap items-center gap-2 pt-0.5">
      {seconds !== null ? <span className="mr-auto text-[11px] tabular-nums text-muted-foreground">{seconds < 60 ? `${seconds} 秒` : `${Math.ceil(seconds / 60)} 分钟`}后超时</span> : <span className="mr-auto" />}
      {item.acpOptions?.length ? <>
        {item.acpOptions.map(o => <Button key={o.optionId} size="compact" variant={o.kind === "allow_once" ? "primary" : "secondary"} className="h-auto whitespace-normal break-all" disabled={pending}
          onClick={() => void resolve(o.kind.startsWith("allow_") ? "approved" : "denied", o.optionId)}>
          {o.name}{o.kind.endsWith("_always") ? (o.kind === "allow_always" ? "（记住允许）" : "（记住拒绝）") : ""}
        </Button>)}
        <Button size="compact" variant="ghost" disabled={pending} onClick={() => void resolve("denied", undefined, true)}>取消</Button>
      </> : <>
        <Button size="compact" variant="ghost" disabled={pending} onClick={() => void resolve("denied")}>拒绝</Button>
        <Button size="compact" variant="primary" loading={pending} onClick={() => void resolve("approved")}>批准</Button>
      </>}
    </div>
  </div>;
}
