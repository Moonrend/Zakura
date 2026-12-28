"use client";

import {
  Archive,
  ArrowRightLeft,
  Bot,
  Check,
  Clock,
  Cpu,
  GitBranch,
  GitFork,
  Loader2,
  MoreHorizontal,
  Pencil,
  Route,
  Terminal,
  Trash2,
} from "lucide-react";
import { motion } from "framer-motion";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { type CloudSession } from "@/lib/cloud-agent";
import { chatSessionHref, shouldLetBrowserHandleClick } from "@/lib/nav";
import { resolveSessionKindBadge, type SessionKindBadge } from "./chat-helpers";
import { PresenceAvatars } from "./presence-avatars";
import type { PresenceLocation } from "@zakura/shared";

export interface ChatSessionRowProps {
  session: CloudSession;
  agentId: string | null;
  /** 当前打开的会话 */
  sessionId: string | null;
  /** 正在切换中的会话（乐观高亮 + spinner） */
  pendingSessionId: string | null;
  acpRuntimes: { id: string; label: string }[];
  projects: { slug: string; name: string }[];
  renamingId: string | null;
  renameValue: string;
  onRenameValueChange: (value: string) => void;
  onRenamingIdChange: (id: string | null) => void;
  onCommitRename: () => void | Promise<void>;
  onLoadSession: (agentId: string, sessionId: string) => void | Promise<void>;
  onCloseNav: () => void;
  onFork: (sessionId: string) => void | Promise<void>;
  onMove: (sessionId: string, project: string | null) => void | Promise<void>;
  onArchive: (sessionId: string) => void | Promise<void>;
  onDelete: (sessionId: string) => void | Promise<void>;
  peers?: PresenceLocation[];
  onPickUser?: (userId: string) => void;
  /** 侧栏当前所在项目；被钉住的会话可能属于别的项目 */
  listProject?: string | null;
}

const SESSION_INDICATOR_SPRING = {
  type: "spring" as const,
  stiffness: 500,
  damping: 38,
  mass: 0.7,
};

export function SessionKindPill({ badge }: { badge: SessionKindBadge }) {
  const Icon =
    badge.variant === "acp"
      ? Terminal
      : badge.variant === "delegate"
        ? ArrowRightLeft
        : badge.variant === "subagent"
          ? GitBranch
          : badge.variant === "bot"
            ? Bot
            : badge.variant === "automation"
              ? Clock
              : badge.variant === "gateway"
                ? Route
                : Cpu;
  return (
    <span
      title={badge.tooltip}
      className={cn(
        "inline-flex max-w-[5.75rem] shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[10px] font-medium leading-none",
        badge.variant === "acp"
          ? "border border-border/75 bg-muted/85 text-foreground/80"
          : "bg-muted/75 text-muted-foreground",
      )}
    >
      <Icon className="size-2.5 shrink-0 opacity-75" />
      <span className="truncate">{badge.label}</span>
    </span>
  );
}

/** 侧边栏单条会话：内联重命名 + 操作菜单（Fork / 移动 / 归档 / 删除） */
export function ChatSessionRow({
  session: s,
  agentId,
  sessionId,
  pendingSessionId,
  acpRuntimes,
  projects,
  renamingId,
  renameValue,
  onRenameValueChange,
  onRenamingIdChange,
  onCommitRename,
  onLoadSession,
  onCloseNav,
  onFork,
  onMove,
  onArchive,
  onDelete,
  peers = [],
  onPickUser,
  listProject = null,
}: ChatSessionRowProps) {
  const activeTargetId = pendingSessionId ?? sessionId;
  const isActive = activeTargetId !== null && s.id === activeTargetId;
  const kindBadge = resolveSessionKindBadge(s, acpRuntimes);
  return (
    <div
      aria-busy={s.id === pendingSessionId || undefined}
      className={cn(
        "group animate-rise relative flex items-center rounded-lg text-sm",
        "transition-colors duration-150 ease-fluid",
        isActive
          ? "text-foreground session-row-active"
          : "text-foreground/70 hover:text-foreground",
      )}
    >
      {isActive && (
        <>
          <motion.span
            layoutId="chat-active-session-bg"
            transition={SESSION_INDICATOR_SPRING}
            aria-hidden
            className="pointer-events-none absolute inset-0 rounded-lg bg-background shadow-[0_0_0_1px_var(--border)]"
          />
          <motion.span
            layoutId="chat-active-session-bar"
            transition={SESSION_INDICATOR_SPRING}
            aria-hidden
            className="pointer-events-none absolute top-1/2 left-0 z-[1] h-4 w-[2.5px] -translate-y-1/2 rounded-full bg-foreground/65"
          />
        </>
      )}
      {renamingId === s.id ? (
        <Input
          autoFocus
          value={renameValue}
          onChange={(e) => onRenameValueChange(e.target.value)}
          onBlur={() => void onCommitRename()}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              void onCommitRename();
            }
            if (e.key === "Escape") onRenamingIdChange(null);
          }}
          className="mx-1 my-0.5 h-7 min-w-0 flex-1 px-2 text-base md:text-sm"
        />
      ) : (
        <>
          {/*
            A real anchor, not a button: the session already has a deep link
            (syncChatUrl writes /chat?agent=…&session=…), so making the row an
            <a href> is what enables right-click "copy link", long-press on
            mobile, and cmd/middle-click into a new tab. The onClick keeps the
            fast in-place load for plain clicks and steps aside otherwise.
          */}
          <a
            href={agentId ? chatSessionHref(agentId, s.id) : undefined}
            className="weight-hover relative z-[1] flex min-w-0 flex-1 items-center gap-1.5 truncate px-2 py-1.5 text-left"
            onClick={(e) => {
              if (!agentId || shouldLetBrowserHandleClick(e)) return;
              e.preventDefault();
              void onLoadSession(agentId, s.id);
              onCloseNav();
            }}
          >
            <span className="min-w-0 flex-1 truncate">{s.title}</span>
            {kindBadge ? <SessionKindPill badge={kindBadge} /> : null}
            {s.project && s.project !== listProject ? (
              <span className="max-w-[5.5rem] shrink-0 truncate text-[10px] text-muted-foreground">
                {s.project}
              </span>
            ) : null}
            {s.id === pendingSessionId ? (
              <Loader2
                aria-label="加载中"
                className="size-3 shrink-0 animate-spin text-muted-foreground"
              />
            ) : s.activeRunId ? (
              <span
                aria-label="运行中"
                className="running-halo relative h-1.5 w-1.5 shrink-0 rounded-full bg-foreground/70 text-foreground/70"
              />
            ) : null}
          </a>
          <PresenceAvatars
            peers={peers}
            onPick={onPickUser}
            className="relative z-[1] pr-0.5"
          />
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <button
                  type="button"
                  aria-label="会话操作"
                  className="relative z-[1] mr-1 rounded p-1 text-muted-foreground transition-opacity duration-150 hover:bg-muted max-md:opacity-60 md:opacity-0 md:group-hover:opacity-100 md:data-[popup-open]:opacity-100"
                />
              }
            >
              <MoreHorizontal className="h-3.5 w-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="min-w-28">
              {s.origin?.channel === "openai-gateway" && !agentId?.startsWith("gateway:") ? (
                <DropdownMenuItem onClick={() => void onFork(s.id)}>
                  <GitFork />
                  Fork 后续聊
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem
                onClick={() => {
                  // 等菜单把焦点还回去再切到输入框，否则立刻 blur 把重命名提交掉
                  const id = s.id;
                  const title = s.title;
                  window.setTimeout(() => {
                    onRenamingIdChange(id);
                    onRenameValueChange(title);
                  }, 0);
                }}
              >
                <Pencil />
                重命名
              </DropdownMenuItem>
              <DropdownMenuSub>
                <DropdownMenuSubTrigger disabled={agentId?.startsWith("gateway:")}>移到项目</DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="min-w-32">
                  {projects.map((p) => (
                    <DropdownMenuItem key={p.slug} onClick={() => void onMove(s.id, p.slug)}>
                      {p.name}
                      {s.project === p.slug ? <Check className="h-3.5 w-3.5" /> : null}
                    </DropdownMenuItem>
                  ))}
                  {s.project ? (
                    <DropdownMenuItem onClick={() => void onMove(s.id, null)}>
                      移出到其他对话
                    </DropdownMenuItem>
                  ) : null}
                  {projects.length === 0 && !s.project ? (
                    <DropdownMenuItem disabled>暂无项目</DropdownMenuItem>
                  ) : null}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
              <DropdownMenuItem onClick={() => void onArchive(s.id)}>
                <Archive />
                归档
              </DropdownMenuItem>
              <DropdownMenuItem variant="destructive" onClick={() => void onDelete(s.id)}>
                <Trash2 />
                删除
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </>
      )}
    </div>
  );
}