"use client";

import Link from "next/link";
import { MessageSquare, Settings2 } from "lucide-react";
import { type AgentListItem } from "@/lib/agents";
import { chatAgentHref } from "@/lib/nav";
import { cn } from "@/lib/utils";
import { FluidItem } from "@/components/ui/fluid-hover";

export function workspaceState(agent: AgentListItem): {
  label: string;
  tone: "ready" | "busy" | "error" | "idle";
} {
  if (agent.lastError) return { label: "有错误", tone: "error" };
  switch (agent.workspaceStatus) {
    case "ready":
    case "running":
      return { label: "运行中", tone: "ready" };
    case "starting":
    case "provisioning":
      return { label: "启动中", tone: "busy" };
    case "error":
    case "failed":
      return { label: "启动失败", tone: "error" };
    case "stopped":
      return { label: "已停止", tone: "idle" };
    default:
      return { label: agent.needsContainer ? "未启动" : "就绪", tone: "idle" };
  }
}

const ACTION_BTN = cn(
  "inline-flex size-7 items-center justify-center rounded-md text-muted-foreground",
  "transition-[background-color,color,transform] duration-150 ease-fluid",
  "hover:bg-hover hover:text-foreground",
  "focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none",
  "press",
);

export function AgentCard({
  agent,
  onSelect,
}: {
  agent: AgentListItem;
  onSelect: (agent: AgentListItem) => void;
}) {
  const state = workspaceState(agent);
  const initial = agent.name.trim().slice(0, 1).toUpperCase() || "A";

  return (
    <FluidItem>
      <div className="group relative flex items-center gap-3 rounded-xl bg-card p-3 shadow-surface-2 sm:h-full sm:min-h-[10rem] sm:flex-col sm:items-stretch sm:p-4">
        <button
          type="button"
          onClick={() => onSelect(agent)}
          className="absolute inset-0 z-[1] cursor-pointer rounded-xl text-left focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none"
          aria-label={`编辑 ${agent.name}`}
        />

        <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-sm font-medium">
          {initial}
        </span>

        <div className="min-w-0 flex-1 sm:mt-auto sm:pt-6">
          <div className="flex items-baseline justify-between gap-2">
            <h3 className="truncate text-sm font-medium tracking-tight">{agent.name}</h3>
            <span className="shrink-0 text-xs text-muted-foreground sm:hidden">{state.label}</span>
          </div>
          {agent.description ? (
            <p className="mt-0.5 line-clamp-1 text-xs text-muted-foreground sm:mt-1 sm:line-clamp-2 sm:leading-relaxed">
              {agent.description}
            </p>
          ) : (
            <p className="mt-0.5 truncate text-xs text-muted-foreground/70">{agent.slug}</p>
          )}
          {agent.spaceName ? (
            <p className="mt-0.5 truncate text-[11px] text-muted-foreground/70">
              {agent.spaceName}
            </p>
          ) : null}
        </div>

        <span className="absolute top-4 right-4 hidden text-xs text-muted-foreground sm:block">
          {state.label}
        </span>

        <div
          className={cn(
            "relative z-[2] flex items-center gap-0.5 sm:opacity-0 sm:transition-opacity sm:duration-150 sm:ease-fluid",
            "sm:group-hover:opacity-100 sm:group-focus-within:opacity-100",
          )}
        >
          <Link href={chatAgentHref(agent.id)} className={ACTION_BTN} title="开始对话">
            <MessageSquare className="size-3.5" />
          </Link>
          <button
            type="button"
            onClick={() => onSelect(agent)}
            className={ACTION_BTN}
            title="编辑 Agent"
          >
            <Settings2 className="size-3.5" />
          </button>
        </div>
      </div>
    </FluidItem>
  );
}
