"use client";

import { useMemo, useState } from "react";
import type { CloudAgentEvent } from "@zakura/shared";
import { builtinToolLabel } from "@/lib/builtin-tool-label";
import { isSilentAgentTool } from "@zakura/shared";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { cn } from "@/lib/utils";

const TYPE_LABEL: Record<string, string> = {
  user_message: "用户消息",
  run_start: "Run 开始",
  assistant_delta: "增量输出",
  assistant_message: "助手消息",
  tool_call_start: "工具开始",
  tool_call_args: "工具参数",
  tool_call_result: "工具结果",
  run_status: "状态",
  run_end: "Run 结束",
  run_error: "错误",
  run_log: "日志",
  memory_updated: "记忆更新",
  context_sources: "上下文来源",
  context_compacting: "开始压缩",
  context_compacted: "上下文压缩",
  session_update: "会话更新",
};

function summarize(ev: CloudAgentEvent): string {
  const p = ev.payload as Record<string, unknown>;
  switch (ev.type) {
    case "user_message":
    case "assistant_message":
      return String(p.content ?? "").slice(0, 120);
    case "assistant_delta":
      return String(p.delta ?? "").slice(0, 120);
    case "tool_call_start":
      return String(builtinToolLabel(p.name) ?? p.title ?? p.name ?? "");
    case "tool_call_args":
      return String(p.arguments ?? "").slice(0, 120);
    case "tool_call_result": {
      const err = p.isError === true ? "失败 · " : "";
      const ms = typeof p.durationMs === "number" ? ` (${p.durationMs}ms)` : "";
      return `${err}${String(builtinToolLabel(p.name) ?? p.name ?? "")}${ms}: ${String(p.resultText ?? "").slice(0, 100)}`;
    }
    case "run_status":
      return `${String(p.status ?? "")}${p.detail ? ` · ${String(p.detail)}` : ""}`;
    case "run_log": {
      const data = p.data ? ` ${JSON.stringify(p.data)}` : "";
      return `${String(p.message ?? "")}${data}`.slice(0, 200);
    }
    case "run_error":
      return String(p.message ?? "");
    case "memory_updated": {
      const items = Array.isArray(p.items) ? p.items : [];
      return `${items.length} 条`;
    }
    case "context_sources": {
      const items = Array.isArray(p.items) ? p.items : [];
      return `${items.length} 条`;
    }
    case "context_compacting": {
      const older = typeof p.olderMessages === "number" ? p.olderMessages : 0;
      return `压缩中${older ? ` · ${older} 条` : ""}`;
    }
    case "context_compacted": {
      const before = typeof p.beforeChars === "number" ? p.beforeChars : 0;
      const after = typeof p.afterChars === "number" ? p.afterChars : 0;
      const saved = Math.max(0, Math.round((before - after) / 4));
      const source =
        p.source === "manual"
          ? "手动"
          : p.source === "soft"
            ? "预压"
            : p.source === "fork"
              ? "派生"
              : p.source === "overflow"
                ? "溢出恢复"
                : "自动";
      const model = typeof p.model === "string" && p.model ? ` · ${p.model}` : "";
      const fail = p.failed === true ? " · 降级" : "";
      return `${source}压缩 · 约释放 ${saved.toLocaleString("zh-CN")} tokens${model}${fail}`;
    }
    case "session_update":
      return String(p.title ?? "");
    default:
      return "";
  }
}

function levelClass(ev: CloudAgentEvent): string {
  const p = ev.payload as Record<string, unknown>;
  if (ev.type === "run_error") return "text-destructive";
  if (ev.type === "run_log" && p.level === "warn") return "text-warning-foreground";
  if (ev.type === "run_log" && p.level === "error") return "text-destructive";
  return "text-muted-foreground";
}

export function RunLogDrawer({
  open,
  onOpenChange,
  events,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  events: CloudAgentEvent[];
}) {
  const [verbose, setVerbose] = useState(false);

  const rows = useMemo(() => {
    const silentIds = new Set<string>();
    for (const e of events) {
      const p = e.payload as Record<string, unknown>;
      if (
        e.type === "tool_call_start" &&
        typeof p.name === "string" &&
        isSilentAgentTool(p.name) &&
        typeof p.toolCallId === "string"
      ) {
        silentIds.add(p.toolCallId);
      }
    }
    const visible = events.filter((e) => {
      const p = e.payload as Record<string, unknown>;
      if (
        e.type === "tool_call_start" ||
        e.type === "tool_call_args" ||
        e.type === "tool_call_result"
      ) {
        if (typeof p.toolCallId === "string" && silentIds.has(p.toolCallId)) return false;
        if (typeof p.name === "string" && isSilentAgentTool(p.name)) return false;
      }
      if (
        e.type === "run_status" &&
        typeof p.detail === "string" &&
        isSilentAgentTool(p.detail)
      ) {
        return false;
      }
      return true;
    });
    if (verbose) return visible;
    return visible.filter(
      (e) =>
        e.type !== "assistant_delta" &&
        e.type !== "tool_call_args" &&
        e.type !== "run_status",
    );
  }, [events, verbose]);

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="flex w-full flex-col sm:max-w-xl">
        <SheetHeader>
          <SheetTitle>运行日志</SheetTitle>
        </SheetHeader>
        <div className="mx-4 flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-2 p-3">
          <div className="text-xs text-muted-foreground">{rows.length} 条事件</div>
          <div className="flex items-center gap-2">
            <Label htmlFor="log-verbose" className="text-xs text-muted-foreground">
              显示增量和状态
            </Label>
            <Switch id="log-verbose" checked={verbose} onCheckedChange={setVerbose} />
          </div>
        </div>
        <ScrollArea className="mt-2 min-h-0 flex-1">
          <div className="flex flex-col gap-1 text-sm">
            {rows.map((ev) => (
              <div key={ev.id} className="space-y-1 px-4 py-3 wrap-anywhere">
                <div className="flex flex-wrap items-baseline gap-x-2">
                  <span>{TYPE_LABEL[ev.type] ?? ev.type}</span>
                  <span className="text-xs tabular-nums text-muted-foreground">
                    {new Date(ev.createdAt).toLocaleTimeString()}
                  </span>
                </div>
                <p className={cn("whitespace-pre-wrap", levelClass(ev))}>{summarize(ev)}</p>
              </div>
            ))}
            {rows.length === 0 && (
              <div className="px-3 py-8 text-center text-muted-foreground">暂无事件</div>
            )}
          </div>
        </ScrollArea>
      </SheetContent>
    </Sheet>
  );
}
