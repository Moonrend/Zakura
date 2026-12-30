"use client";

import { Pencil } from "lucide-react";
import { BotAvatar } from "@/components/chat/bot-avatar";
import { ListRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/tooltip";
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

/** One Bot in a ListGroup: the row opens its chat, the pencil opens its settings. */
export function AgentCard({
  agent,
  onSelect,
}: {
  agent: AgentListItem;
  onSelect: () => void;
}) {
  const workspaceUnavailable = agent.workspaceStatus === "error" || agent.workspace?.status === "error";
  const description = previewDescription(agent);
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
    <ListRow
      href={chatAgentHref(agent.id)}
      leading={
        <BotAvatar
          name={agent.name}
          url={agent.avatarUrl}
          color={avatarColor}
          shape={avatarShape}
          className="size-6 shrink-0"
        />
      }
      title={agent.name}
      description={description}
      meta={workspaceUnavailable ? <span role="status" className="text-destructive">工作区不可用</span> : null}
      actions={
        <Tooltip content="编辑 Bot">
          <Button
            variant="ghost"
            size="icon-compact"
            aria-label={`编辑 ${agent.name}`}
            onClick={onSelect}
          >
            <Pencil />
          </Button>
        </Tooltip>
      }
    />
  );
}
