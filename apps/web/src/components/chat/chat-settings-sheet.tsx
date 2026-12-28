"use client";

import Link from "next/link";
import { ArrowUpRight } from "lucide-react";
import type { CloudAgentFollowUpMode } from "@zakura/shared";
import type { AgentListItem } from "@/lib/agents";
import { AgentEditSheet } from "@/components/agent-edit-sheet";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

export interface ChatSettingsSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  agentId: string | null;
  spaceId?: string | null;
  onFollowUpModeChange: (value: CloudAgentFollowUpMode) => void;
  onAgentUpdated?: (patch: Partial<AgentListItem>) => void;
  onAgentDeleted?: (agentId: string) => void;
}

export function ChatSettingsSheet({
  open,
  onOpenChange,
  agentId,
  spaceId,
  onFollowUpModeChange,
  onAgentUpdated,
  onAgentDeleted,
}: ChatSettingsSheetProps) {
  return (
    <AgentEditSheet
      open={open}
      onOpenChange={onOpenChange}
      agentId={agentId}
      spaceId={spaceId}
      hideChatButton
      onUpdated={onAgentUpdated}
      onDeleted={onAgentDeleted}
      extraSection={(followUpMode, saveMode) => (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Label htmlFor="chat-follow-up-mode" className="text-sm font-normal">
              运行时发送消息
            </Label>
            <Select
              value={followUpMode}
              onValueChange={(value) => {
                if (value === "steer" || value === "queue") {
                  saveMode(value);
                  onFollowUpModeChange(value);
                }
              }}
              items={[
                { value: "steer", label: "本轮补充" },
                { value: "queue", label: "下轮排队" },
              ]}
            >
              <SelectTrigger id="chat-follow-up-mode" className="w-24 rounded-[6px] shadow-none">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="steer">本轮补充</SelectItem>
                <SelectItem value="queue">下轮排队</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {spaceId ? (
            <div>
              <Button
                variant="outline"
                size="sm"
                nativeButton={false}
                render={<Link href={`/dashboard/spaces/${encodeURIComponent(spaceId)}`} />}
              >
                空间设置
                <ArrowUpRight className="size-3.5 text-muted-foreground" />
              </Button>
            </div>
          ) : null}
        </div>
      )}
    />
  );
}
