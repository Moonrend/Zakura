"use client";

import { useState } from "react";
import Link from "next/link";
import { MessageSquare, Settings2 } from "lucide-react";
import { AgentCharacter } from "@/components/chat/agent-character";
import type { Mood } from "@/components/chat/agent-character/state";
import { BotAvatar } from "@/components/chat/bot-avatar";
import { type AgentListItem } from "@/lib/agents";
import { chatAgentHref } from "@/lib/nav";
import { cn } from "@/lib/utils";
import { FluidItem } from "@/components/ui/fluid-hover";

const ACTION_BTN = cn(
  "inline-flex size-7 items-center justify-center rounded-lg text-muted-foreground",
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
  const [hovered, setHovered] = useState(false);
  const hasError = Boolean(agent.lastError);
  const effectiveMood: Mood = hasError
    ? "sad"
    : hovered
      ? "listening"
      : "idle";
  const avatarColor =
    agent.avatarColor ||
    (typeof agent.config?.avatarColor === "string"
      ? agent.config.avatarColor
      : null);
  const avatarShape =
    agent.avatarShape ||
    (typeof agent.config?.avatarShape === "string"
      ? agent.config.avatarShape
      : null);

  return (
    <FluidItem className="h-full">
      <div
        onMouseEnter={() => setHovered(true)}
        onMouseLeave={() => setHovered(false)}
        onFocus={() => setHovered(true)}
        onBlur={() => setHovered(false)}
        className={cn(
          "group relative flex items-center gap-3.5 rounded-2xl bg-card p-3.5 shadow-surface-2",
          "transition-[box-shadow,transform] duration-200 ease-fluid hover:shadow-surface-3",
          "sm:h-full sm:min-h-[10.75rem] sm:flex-col sm:items-stretch sm:justify-between sm:p-4",
        )}
      >
        <button
          type="button"
          onClick={() => onSelect(agent)}
          className="absolute inset-0 z-[1] cursor-pointer rounded-2xl text-left focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none"
          aria-label={`编辑 ${agent.name}`}
        />

        <div className="flex items-start justify-between gap-2">
          <span
            className={cn(
              "flex size-11 shrink-0 items-center justify-center rounded-xl transition-colors duration-200 ease-fluid",
              hasError
                ? "bg-destructive/12 text-destructive"
                : "bg-surface-2 text-foreground/90 dark:bg-muted/70",
            )}
          >
            {agent.avatarUrl && !hasError && !hovered ? (
              <BotAvatar
                name={agent.name}
                url={agent.avatarUrl}
                color={avatarColor}
                shape={avatarShape}
                className="size-8"
              />
            ) : (
              <AgentCharacter
                mood={effectiveMood}
                name={agent.name}
                color={avatarColor}
                shape={avatarShape}
              />
            )}
          </span>

          <div className="hidden items-center gap-1 sm:flex">
            {hasError ? (
              <span
                className="px-1 text-xs text-destructive"
                title={agent.lastError ?? undefined}
              >
                异常
              </span>
            ) : null}
            <div
              className={cn(
                "relative z-[2] flex translate-y-0.5 items-center gap-0.5 opacity-0 transition-[opacity,transform] duration-150 ease-fluid",
                "group-hover:translate-y-0 group-hover:opacity-100 group-focus-within:translate-y-0 group-focus-within:opacity-100",
              )}
            >
              <Link
                href={chatAgentHref(agent.id)}
                className={ACTION_BTN}
                title="开始对话"
              >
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
        </div>

        <div className="min-w-0 flex-1 sm:mt-auto sm:pt-5">
          <div className="flex items-baseline justify-between gap-2">
            <h3 className="truncate text-[15px] font-medium tracking-tight text-foreground">
              {agent.name}
            </h3>
            {hasError ? (
              <span
                className="shrink-0 text-xs text-destructive sm:hidden"
                title={agent.lastError ?? undefined}
              >
                异常
              </span>
            ) : null}
          </div>
          {agent.description ? (
            <p className="mt-0.5 line-clamp-1 text-xs text-muted-foreground sm:mt-1 sm:line-clamp-2 sm:leading-relaxed">
              {agent.description}
            </p>
          ) : (
            <p className="mt-0.5 truncate text-xs text-muted-foreground/75">
              {agent.slug}
            </p>
          )}
          {agent.spaceName ? (
            <p className="mt-1 truncate text-[11px] text-muted-foreground/70">
              {agent.spaceName}
            </p>
          ) : null}
        </div>

        <div className="relative z-[2] flex items-center gap-0.5 sm:hidden">
          <Link
            href={chatAgentHref(agent.id)}
            className={ACTION_BTN}
            title="开始对话"
          >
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
