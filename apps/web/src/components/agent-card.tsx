"use client";

import { Card } from "@/components/ui/card";
import { useId } from "react";
import Link from "next/link";
import { MessageSquare, Pencil } from "lucide-react";
import { BotAvatar } from "@/components/chat/bot-avatar";
import type { AgentListItem } from "@/lib/agents";
import { chatAgentHref } from "@/lib/nav";

// 只在预览中隐藏重复字段和引导页的两版默认简介，不修改编辑数据。
function previewDescription(agent: AgentListItem) {
  const text = agent.description?.trim();
  if (
    !text ||
    text === agent.name ||
    text === agent.slug ||
    text === agent.spaceName ||
    text === "日常智能助手，协助对话、检索与调用工具" ||
    text === "引导自动创建的默认 Agent"
  ) {
    return null;
  }
  return text;
}

export function AgentCard({
  agent,
  onSelect,
}: {
  agent: AgentListItem;
  onSelect: () => void;
}) {
  const workspaceUnavailable = agent.workspaceStatus === "error" || agent.workspace?.status === "error";
  const descriptionId = useId();
  const description = workspaceUnavailable ? "工作区不可用" : previewDescription(agent);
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
    <Card className="flex-row items-center gap-0 overflow-visible py-0 pr-1 hover:shadow-surface-3">
      <Link
        href={chatAgentHref(agent.id)}
        aria-label={`与 ${agent.name} 对话`}
        aria-describedby={description ? descriptionId : undefined}
        title={`与 ${agent.name} 对话`}
        className="group flex min-h-16 min-w-0 flex-1 items-center gap-3 rounded-2xl px-3 py-2 transition-colors hover:bg-hover active:bg-selected focus-visible:outline-2 focus-visible:outline-ring"
      >
        <BotAvatar
          name={agent.name}
          url={agent.avatarUrl}
          color={avatarColor}
          shape={avatarShape}
          className="size-10 shrink-0"
        />
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium sm:text-[15px]">{agent.name}</span>
          {description && (
            <span
              id={descriptionId}
              role={workspaceUnavailable ? "status" : undefined}
              className={`block truncate text-xs ${workspaceUnavailable ? "text-destructive" : "text-muted-foreground"}`}
            >
              {description}
            </span>
          )}
        </span>
        <MessageSquare aria-hidden="true" className="size-4 shrink-0 text-muted-foreground group-hover:text-foreground" />
      </Link>
      <button
        type="button"
        onClick={onSelect}
        title="编辑 Bot"
        aria-label={`编辑 ${agent.name}`}
        className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-hover hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:size-11"
      >
        <Pencil aria-hidden="true" className="size-4" />
      </button>
    </Card>
  );
}
