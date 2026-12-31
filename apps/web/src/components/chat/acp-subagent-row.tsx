"use client";

import { useState } from "react";
import { ChevronRight, GitBranch } from "lucide-react";
import { Disclosure } from "@/components/ui/disclosure";
import type { TimelineItem } from "@/lib/cloud-agent";
import { cn } from "@/lib/utils";

type Subagent = Extract<TimelineItem, { kind: "subagent" }>;

const STATUS: Record<string, string> = {
  pending: "等待中",
  running: "运行中",
  in_progress: "运行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
};

/**
 * An ACP subagent inside its parent turn: one fixed-height row (title, state,
 * latest line) that opens to the child's messages and tool rows. Streaming
 * only changes the collapsed row's latest line, so nothing below moves.
 */
export function AcpSubagentRow({ item }: { item: Subagent }) {
  const [open, setOpen] = useState(false);
  const status = item.status ? STATUS[item.status] ?? item.status : null;
  const running = item.status === "running" || item.status === "in_progress" || item.status === "pending";
  return (
    <div className="flex w-full min-w-0 flex-col items-start">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="group/row -ml-1.5 flex h-7 w-full max-w-full min-w-0 items-center gap-2 rounded-lg pr-2 pl-1.5 text-left text-[13px] text-muted-foreground hover:text-foreground"
        title={item.description}
      >
        <GitBranch aria-hidden className="size-3.5 shrink-0 opacity-60" />
        <span className="min-w-0 max-w-[60%] truncate text-foreground/90" title={item.title}>{item.title}</span>
        {status ? <span className={cn("shrink-0 text-[11px]", item.status === "failed" && "text-destructive")}>{status}</span> : null}
        {/* The only part that changes while the child streams. */}
        <span className={cn("min-w-0 flex-1 truncate text-[12px] text-muted-foreground/70", running && "text-shimmer")}>{item.latest}</span>
        <ChevronRight className={cn("size-3 shrink-0 text-muted-foreground/40 transition-transform duration-200 ease-fluid", open && "rotate-90")} />
      </button>
      <Disclosure open={open} className="w-full max-w-full">
        {open ? (
          <div className="flex min-w-0 flex-col gap-1.5 py-1.5 pr-1 pl-[26px] text-[12.5px]">
            {item.cwd ? <span className="font-mono text-[11px] text-muted-foreground">{item.cwd}</span> : null}
            {item.lines.map((line, i) => (
              <p
                key={i}
                className={cn(
                  "whitespace-pre-wrap wrap-anywhere",
                  line.role === "thought" || line.role === "message" ? "text-muted-foreground" : "text-foreground",
                )}
              >
                {line.text}
              </p>
            ))}
            {item.tools.map((tool) => (
              <div key={tool.toolCallId} className="flex min-w-0 items-center gap-2 text-muted-foreground">
                <span className="min-w-0 truncate">{tool.title}</span>
                {tool.status ? <span className="shrink-0 text-[11px]">{STATUS[tool.status] ?? tool.status}</span> : null}
              </div>
            ))}
            {item.lines.length === 0 && item.tools.length === 0 ? (
              <span className="text-muted-foreground">还没有输出</span>
            ) : null}
          </div>
        ) : null}
      </Disclosure>
    </div>
  );
}
