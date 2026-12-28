"use client";

import { FolderKanban } from "lucide-react";
import { cn } from "@/lib/utils";
import { PresenceAvatars } from "./presence-avatars";
import type { PresenceLocation } from "@zakura/shared";

export function ChatProjectRow({
  slug,
  name,
  sessionCount,
  peers,
  onOpen,
  onPickUser,
}: {
  slug: string;
  name: string;
  sessionCount: number;
  peers: PresenceLocation[];
  onOpen: (slug: string) => void;
  onPickUser?: (userId: string) => void;
}) {
  return (
    <button
      type="button"
      title={name}
      onClick={() => onOpen(slug)}
      className={cn(
        "project-shortcut group flex min-h-10 w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm",
        "text-foreground transition-colors duration-150 ease-fluid hover:bg-hover",
      )}
    >
      <FolderKanban className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
      <span className="min-w-0 flex-1 truncate">{name}</span>
      <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{sessionCount}<span className="sr-only"> 条对话</span></span>
      <PresenceAvatars peers={peers} onPick={onPickUser} />
    </button>
  );
}
