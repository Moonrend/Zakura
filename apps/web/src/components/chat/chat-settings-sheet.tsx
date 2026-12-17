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
import type { SettingsSaveIndicator } from "@/components/settings-shell";

export interface ChatSettingsSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  agentName?: string;
  agentId: string | null;
  spaceId?: string | null;
  saveStatus: React.ComponentProps<typeof SettingsSaveIndicator>["status"];
  saveError: React.ComponentProps<typeof SettingsSaveIndicator>["error"];
  followUpMode: CloudAgentFollowUpMode;
  onFollowUpModeChange: (value: CloudAgentFollowUpMode) => void;
  onAgentUpdated?: (patch: Partial<AgentListItem>) => void;
  onAgentDeleted?: (agentId: string) => void;
}

export function ChatSettingsSheet({
  open,
  onOpenChange,
  agentId,
  spaceId,
  saveStatus,
  saveError,
  followUpMode,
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
      externalSaveStatus={saveStatus}
      externalSaveError={saveError}
      onUpdated={onAgentUpdated}
      onDeleted={onAgentDeleted}
      extraSection={
        <div className="space-y-3 border-t border-border/70 pt-4">
          <div className="flex items-center justify-between gap-4">
            <div className="min-w-0 space-y-0.5">
              <Label htmlFor="chat-follow-up-mode" className="text-sm font-medium">
                执行中发消息
              </Label>
              <p className="text-xs text-muted-foreground">
                Agent 运行期间收到新消息时的处理方式
              </p>
            </div>
            <Select
              value={followUpMode}
              onValueChange={(value) => {
                if (value === "steer" || value === "queue") {
                  onFollowUpModeChange(value);
                }
              }}
              items={[
                { value: "steer", label: "注入" },
                { value: "queue", label: "排队" },
              ]}
            >
              <SelectTrigger id="chat-follow-up-mode" className="w-24">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="steer">注入</SelectItem>
                <SelectItem value="queue">排队</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {spaceId ? (
            <div>
              <Button
                variant="outline"
                size="sm"
                nativeButton={false}
                render={
                  <Link
                    href={`/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/approvals`}
                  />
                }
              >
                空间设置
                <ArrowUpRight className="size-3.5 text-muted-foreground" />
              </Button>
            </div>
          ) : null}
        </div>
      }
    />
  );
}
