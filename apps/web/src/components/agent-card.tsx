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
  "inline-flex size-10 md:size-9 items-center justify-center rounded-lg text-muted-foreground",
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
        className="agent-row relative flex h-full items-center gap-3 border-b px-1 py-4 sm:px-3"
      >
        <button
          type="button"
          onClick={() => onSelect(agent)}
          className="absolute inset-0 z-[1] cursor-pointer rounded-lg"
          aria-label={`编辑 ${agent.name}`}
        />
        <span className="flex size-9 shrink-0 items-center justify-center">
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
        <div className="min-w-0 flex-1">
          <h3 className="text-base font-semibold">{agent.name}</h3>
          <p className="mt-1 line-clamp-2 text-sm text-muted-foreground">
            {agent.description || agent.slug}
          </p>
          {agent.spaceName && <p className="mt-1 text-xs text-muted-foreground">{agent.spaceName}</p>}
          {hasError && (
            <p role="status" className="mt-1 text-xs">异常，{agent.lastError}</p>
          )}
        </div>
        <div className="relative z-[2] flex items-center gap-1">
          <Link href={chatAgentHref(agent.id)} className={ACTION_BTN} title="开始对话" aria-label={`与 ${agent.name} 对话`}>
            <MessageSquare className="size-4" />
          </Link>
          <button
            type="button"
            onClick={() => onSelect(agent)}
            className={ACTION_BTN}
            title="编辑 Agent"
            aria-label={`编辑 ${agent.name} 的设置`}
          >
            <Settings2 className="size-4" />
          </button>
        </div>
      </div>
    </FluidItem>
  );
}
