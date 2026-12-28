"use client";

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { AnimatePresence, motion, useReducedMotion } from "framer-motion";
import { Button } from "@/components/ui/button";
import { useIsMobile } from "@/hooks/use-mobile";
import { cn } from "@/lib/utils";
import { AgentCharacter } from "./agent-character";
import { labels, type Mood } from "./agent-character/state";
import { BotAvatar } from "./bot-avatar";
import { AcpTaskRecords } from "./acp-task-records";
import { acpTasksByMessage, approvalSession } from "@/lib/acp-tasks";
import { pendingToolApprovals } from "@/lib/tool-approvals";
import { resolveToolApproval } from "@/lib/cloud-agent";
import { ToolApprovalTray } from "./tool-approval-card";
import { toast } from "sonner";
import { BotFile } from "./bot-file";
import { BotMainControls, type BotMain } from "./bot-main-controls";
import {
  BotCollapsibleText,
  BotFloatingCollapseButton,
  useBotLongMessageCollapse,
} from "./bot-message-content";
import { BotMessageMenu, type BotMessageReaction } from "./bot-message-menu";
import type {
  SpaceBotActiveMember,
  SpaceBotMember,
  SpaceBotSharedGroup,
} from "./space-bot-inbox";
import {
  ArrowUp,
  AtSign,
  Plus,
  ChevronLeft,
  MessageSquare,
  Settings2,
  Users,
  X,
  Paperclip,
  Loader2,
} from "lucide-react";
import type { CloudAgentAttachment, CloudAgentEvent } from "@zakura/shared";

export type BotProfileMeta = {
  name: string;
  color?: string | null;
  shape?: string | null;
};

const HEADER_SPRING = {
  type: "spring" as const,
  stiffness: 460,
  damping: 32,
  mass: 0.7,
};

const SEND_SPRING = {
  type: "spring" as const,
  stiffness: 560,
  damping: 26,
  mass: 0.55,
};

export type BotReplyTarget = {
  messageId: string;
  senderName: string;
  text: string;
};

export function BotThread({
  sessionKey,
  main,
  mood,
  events,
  hasMore = false,
  loadingOlder = false,
  onLoadOlder,
  value,
  change,
  send,
  attach,
  attachments,
  removeAttachment,
  active,
  pending,
  connectionStatus,
  inboxOpen = false,
  openInbox,
  keyboardOpen = false,
  group,
  groupMembers,
  initialActiveMembers,
  initialActivitySeq = 0,
  onGroupRunning,
  initialReactions,
  replyTarget,
  onReplyTargetChange,
  name,
  avatar,
  color,
  shape,
  botProfiles,
  agentId,
  viewer,
  sharedGroups,
  allSpaceBots,
  canManageGroup = false,
  onEditBot,
  onOpenBotDM,
  onOpenGroup,
  onCreateGroupWithBot,
  onUpdateGroup,
}: {
  sessionKey: string;
  main?: BotMain;
  mood: Mood;
  group: boolean;
  groupMembers?: ReadonlyArray<SpaceBotMember>;
  initialActiveMembers?: ReadonlyArray<SpaceBotActiveMember>;
  initialActivitySeq?: number;
  onGroupRunning?: (running: boolean) => void;
  initialReactions?: Readonly<Record<string, BotMessageReaction[]>>;
  replyTarget?: BotReplyTarget | null;
  onReplyTargetChange?: (target: BotReplyTarget | null) => void;
  name: string;
  avatar?: string | null;
  color?: string | null;
  shape?: string | null;
  botProfiles?: ReadonlyMap<string, BotProfileMeta>;
  agentId: string;
  viewer?: string;
  sharedGroups?: ReadonlyArray<SpaceBotSharedGroup>;
  allSpaceBots?: ReadonlyArray<SpaceBotMember>;
  canManageGroup?: boolean;
  onEditBot?: () => void;
  onOpenBotDM?: (botId: string) => void;
  onOpenGroup?: (groupId: string) => void;
  onCreateGroupWithBot?: (botId: string) => void;
  onUpdateGroup?: (name: string, memberIds: string[]) => Promise<void>;
  events: CloudAgentEvent[];
  hasMore?: boolean;
  loadingOlder?: boolean;
  onLoadOlder?: () => void;
  value: string;
  change: (value: string) => void;
  send: () => void;
  attach: (files: File[]) => void;
  attachments: CloudAgentAttachment[];
  removeAttachment: (path: string) => void;
  active: string | null;
  pending: boolean;
  connectionStatus?: React.ReactNode;
  inboxOpen?: boolean;
  openInbox: () => void;
  keyboardOpen?: boolean;
}) {
  const prefersReducedMotion = useReducedMotion();
  const isMobile = useIsMobile();
  const list = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const headerRef = useRef<HTMLElement>(null);
  const mountedAt = useRef(Date.now());
  const following = useRef(true);
  const dock = useRef<HTMLDivElement>(null);
  const editor = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<{ x: number; y: number } | null>(null);
  const [sendPulse, setSendPulse] = useState(0);
  const [rosterOpen, setRosterOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState(false);
  const [draftGroupName, setDraftGroupName] = useState(name);
  const [draftMemberIds, setDraftMemberIds] = useState<string[]>([]);
  const [savingGroup, setSavingGroup] = useState(false);
  const [sharedGroupsOpen, setSharedGroupsOpen] = useState(false);
  const [workTarget, setWorkTarget] = useState<string | null>(null);
  const [highlightedMessageId, setHighlightedMessageId] = useState<string | null>(null);
  const highlightTimerRef = useRef<number | null>(null);
  const pendingJumpRef = useRef<{ messageId: string; attempts: number } | null>(null);

  useEffect(() => {
    setRosterOpen(false);
    setEditingGroup(false);
    setSharedGroupsOpen(false);
    setHighlightedMessageId(null);
    pendingJumpRef.current = null;
  }, [sessionKey]);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
    };
  }, []);

  const sortedEvents = useMemo(
    () => [...events].sort((a, b) => a.seq - b.seq),
    [events],
  );

  const effectiveMembers = useMemo<SpaceBotMember[]>(() => {
    let latest: SpaceBotMember[] | null = null;
    for (const ev of sortedEvents) {
      if ((ev.type as string) === "group_updated") {
        const p = ev.payload as Record<string, unknown>;
        if (Array.isArray(p.members)) {
          latest = p.members as SpaceBotMember[];
        }
      }
    }
    return latest ?? (groupMembers ? [...groupMembers] : []);
  }, [sortedEvents, groupMembers]);

  const liveActiveBots = useMemo<SpaceBotActiveMember[]>(() => {
    if (!group) return [];
    const map = new Map<string, SpaceBotActiveMember>();
    if (initialActiveMembers) {
      for (const item of initialActiveMembers) {
        map.set(item.id, item);
      }
    }
    for (const ev of sortedEvents) {
      const t = ev.type as string;
      const p = ev.payload as Record<string, unknown>;
      if (t === "group_activity" && ev.seq > initialActivitySeq) {
        const sid = typeof p.senderAgentId === "string" ? p.senderAgentId : "";
        if (!sid) continue;
        if (p.active === true) {
          const memberMeta = effectiveMembers.find((m) => m.id === sid);
          const profile = botProfiles?.get(sid);
          const rawMood = typeof p.mood === "string" && Object.hasOwn(labels, p.mood)
            ? (p.mood as Mood)
            : "thinking";
          map.set(sid, {
            id: sid,
            name:
              (typeof p.botName === "string" && p.botName) ||
              memberMeta?.name ||
              profile?.name ||
              "Bot",
            mood: rawMood,
            avatarColor: memberMeta?.avatarColor ?? profile?.color ?? undefined,
            avatarShape: memberMeta?.avatarShape ?? profile?.shape ?? undefined,
            avatarUrl: memberMeta?.avatarUrl,
          });
        } else {
          map.delete(sid);
        }
      }
    }
    return Array.from(map.values());
  }, [group, initialActiveMembers, initialActivitySeq, sortedEvents, effectiveMembers, botProfiles]);

  useEffect(() => {
    onGroupRunning?.(liveActiveBots.length > 0);
  }, [liveActiveBots.length, onGroupRunning]);

  const reactionsByMessageId = useMemo(() => {
    const map = new Map<string, BotMessageReaction[]>();
    if (initialReactions) {
      for (const [mid, list] of Object.entries(initialReactions)) {
        map.set(mid, [...list]);
      }
    }
    for (const ev of sortedEvents) {
      if ((ev.type as string) !== "message_reaction") continue;
      const p = ev.payload as Record<string, unknown>;
      const mid = typeof p.messageId === "string" ? p.messageId : "";
      const emoji = typeof p.emoji === "string" ? p.emoji : "";
      const uid =
        typeof p.actorId === "string" && p.actorId
          ? p.actorId
          : typeof p.userId === "string"
            ? p.userId
            : "";
      if (!mid || !emoji || !uid) continue;
      const list = map.get(mid) ? [...map.get(mid)!] : [];
      if (p.action === "remove") {
        map.set(
          mid,
          list.filter((r) => !(r.userId === uid && r.emoji === emoji)),
        );
      } else if (!list.some((r) => r.userId === uid && r.emoji === emoji)) {
        list.push({
          userId: uid,
          emoji,
          actorKind: typeof p.actorKind === "string" ? p.actorKind : undefined,
          actorName: typeof p.actorName === "string" ? p.actorName : undefined,
        });
        map.set(mid, list);
      }
    }
    return map;
  }, [initialReactions, sortedEvents]);

  const mentionQuery = useMemo(() => {
    if (!group || effectiveMembers.length === 0) return null;
    const match = /(?:^|\s)@([^\s@]{0,24})$/.exec(value);
    if (!match) return null;
    return match[1]!.toLocaleLowerCase();
  }, [group, effectiveMembers.length, value]);

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    return effectiveMembers.filter(
      (m) =>
        !mentionQuery ||
        m.name.toLocaleLowerCase().includes(mentionQuery) ||
        (m.slug && m.slug.toLocaleLowerCase().includes(mentionQuery)),
    );
  }, [effectiveMembers, mentionQuery]);

  const insertMention = useCallback(
    (botName: string) => {
      const next = /(?:^|\s)@([^\s@]{0,24})$/.test(value)
        ? value.replace(/@([^\s@]{0,24})$/, `@${botName} `)
        : `${value}${value && !value.endsWith(" ") ? " " : ""}@${botName} `;
      change(next);
      editor.current?.focus();
    },
    [value, change],
  );

  const failedMessages = useMemo(() => {
    const failed = new Set<string>();
    if (group) return failed;
    // A retry answers the original message. Older runs may lack an explicit
    // reply target, and the server uses ev:<id> for legacy messages without IDs.
    const attempts = new Map<string, string>();
    const failedRuns = new Set<string>();
    let lastMessage = "";
    for (const event of sortedEvents) {
      const p = event.payload as Record<string, unknown>;
      const run = event.runId ?? (typeof p.runId === "string" ? p.runId : "");
      if (event.type === "user_message" && !p.steer) {
        lastMessage = p.acpTaskId ? "" : String(p.messageId || `ev:${event.id}`);
        if (lastMessage && run) attempts.set(lastMessage, run);
      } else if (event.type === "run_start" && run) {
        const target = typeof p.replyToMessageId === "string" ? p.replyToMessageId : lastMessage;
        if (target) attempts.set(target, run);
      } else if (run && (event.type === "run_error" || (event.type === "run_end" && p.status === "failed"))) {
        failedRuns.add(run);
      }
    }
    for (const [message, run] of attempts) {
      if (failedRuns.has(run)) failed.add(message);
    }
    return failed;
  }, [sortedEvents, group]);
  const tasks = useMemo(() => acpTasksByMessage(sortedEvents), [sortedEvents]);
  const approvals = useMemo(() => pendingToolApprovals(sortedEvents), [sortedEvents]);
  const messages = useMemo(
    () =>
      sortedEvents.flatMap((event) => {
        const p = event.payload as Record<string, unknown>;
        if (
          p.acpTaskId ||
          event.type !== "user_message" &&
          !(event.type === "bot_message" && (
            (p.toolCallId && !p.sourceMessageId) ||
            (!group && (p.taskId || (p.sourceMessageId && String(p.messageId).startsWith("final:"))))
          ))
        )
          return [];
        const files = Array.isArray(p.attachments)
          ? p.attachments.filter(
              (file) => file && typeof file.id === "string",
            )
          : [];
        const isUserMsg = event.type === "user_message";
        const msgUserId = typeof p.userId === "string" ? p.userId : "";
        const mine =
          isUserMsg && (!group || !viewer || !msgUserId || msgUserId === viewer);
        const senderId = isUserMsg
          ? msgUserId || null
          : typeof p.senderAgentId === "string" && p.senderAgentId
            ? p.senderAgentId
            : null;
        const displayName = isUserMsg
          ? (typeof p.userName === "string" && p.userName.trim()) || "用户"
          : (typeof p.botName === "string" && p.botName.trim()) || "Bot";
        const rawQuote =
          p.replyTo && typeof p.replyTo === "object" && !Array.isArray(p.replyTo)
            ? (p.replyTo as Record<string, unknown>)
            : null;
        const quoteMessageId =
          (rawQuote && typeof rawQuote.messageId === "string" && rawQuote.messageId) ||
          (typeof p.replyToMessageId === "string" && p.replyToMessageId) ||
          "";
        const replyTo =
          rawQuote && typeof rawQuote.text === "string"
            ? {
                messageId: quoteMessageId,
                senderName:
                  typeof rawQuote.senderName === "string"
                    ? rawQuote.senderName
                    : "",
                text: rawQuote.text,
              }
            : null;
        return [
          {
            files,
            at: new Date(event.createdAt),
            name: displayName,
            senderId,
            sender: senderId ?? displayName,
            avatarColor:
              typeof p.avatarColor === "string" ? p.avatarColor : undefined,
            avatarShape:
              typeof p.avatarShape === "string" ? p.avatarShape : undefined,
            replyTo,
            id: event.id,
            runId: event.runId,
            messageId: String(p.messageId ?? event.id),
            replyFailed: isUserMsg && failedMessages.has(String(p.messageId || `ev:${event.id}`)),
            mine,
            isUserMsg,
            viaDmBridge: p.via === "dm_bridge",
            taskId: !isUserMsg && typeof p.taskId === "string" ? p.taskId : null,
            taskRunId: typeof p.taskRunId === "string" ? p.taskRunId : null,
            text: typeof p.content === "string" ? p.content : "",
          },
        ];
      }),
    [sortedEvents, group, viewer, failedMessages],
  );

  const working = new Set<unknown>();
  for (const event of events) {
    if (!active || event.runId !== active) continue;
    const p = event.payload as Record<string, unknown>;
    if (event.type === "tool_call_start") working.add(p.toolCallId);
    if (event.type === "tool_call_result") working.delete(p.toolCallId);
  }
  const waiting = group
    ? liveActiveBots.length > 0 || pending
    : Boolean(active || pending) &&
      (working.size > 0 ||
        !messages.some((m) => !m.mine && active && m.runId === active));

  const scrollSnapshotRef = useRef<{
    sessionKey: string;
    firstId?: string;
    lastId?: string;
    count: number;
    scrollHeight: number;
    scrollTop: number;
  }>({
    sessionKey,
    firstId: messages[0]?.id,
    lastId: messages.at(-1)?.id,
    count: messages.length,
    scrollHeight: 0,
    scrollTop: 0,
  });

  const botCollapse = useBotLongMessageCollapse({
    sessionKey,
    viewportRef: list,
    headerRef,
    bottomDockRef: dock,
    onScrollAnchored: (viewport) => {
      following.current =
        viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 80;
      scrollSnapshotRef.current.scrollTop = viewport.scrollTop;
      scrollSnapshotRef.current.scrollHeight = viewport.scrollHeight;
    },
  });

  const requestOlderHistory = useCallback(() => {
    if (!hasMore || loadingOlder || !onLoadOlder) return;
    const viewport = list.current;
    if (viewport) {
      scrollSnapshotRef.current = {
        ...scrollSnapshotRef.current,
        scrollHeight: viewport.scrollHeight,
        scrollTop: viewport.scrollTop,
      };
    }
    onLoadOlder();
  }, [hasMore, loadingOlder, onLoadOlder]);

  const scrollAndHighlightMessage = useCallback(
    (targetMessageId: string): boolean => {
      const container = content.current;
      if (!container || !targetMessageId) return false;
      const targetRow = Array.from(
        container.querySelectorAll<HTMLElement>("[data-message-id]"),
      ).find((el) => el.dataset.messageId === targetMessageId);
      if (!targetRow) return false;
      following.current = false;
      targetRow.scrollIntoView({
        behavior: prefersReducedMotion ? "auto" : "smooth",
        block: "center",
      });
      setHighlightedMessageId(targetMessageId);
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
      highlightTimerRef.current = window.setTimeout(() => {
        setHighlightedMessageId((cur) => (cur === targetMessageId ? null : cur));
        highlightTimerRef.current = null;
      }, 1800);
      return true;
    },
    [prefersReducedMotion],
  );

  const jumpToQuotedMessage = useCallback(
    (targetMessageId: string) => {
      if (!targetMessageId) return;
      if (scrollAndHighlightMessage(targetMessageId)) {
        pendingJumpRef.current = null;
        return;
      }
      if (hasMore && onLoadOlder) {
        pendingJumpRef.current = { messageId: targetMessageId, attempts: 1 };
        requestOlderHistory();
      }
    },
    [scrollAndHighlightMessage, hasMore, onLoadOlder, requestOlderHistory],
  );

  useEffect(() => {
    const pendingJump = pendingJumpRef.current;
    if (!pendingJump || loadingOlder) return;
    if (scrollAndHighlightMessage(pendingJump.messageId)) {
      pendingJumpRef.current = null;
      return;
    }
    if (hasMore && pendingJump.attempts < 6) {
      pendingJumpRef.current = {
        messageId: pendingJump.messageId,
        attempts: pendingJump.attempts + 1,
      };
      requestOlderHistory();
    } else {
      pendingJumpRef.current = null;
    }
  }, [messages, loadingOlder, hasMore, scrollAndHighlightMessage, requestOlderHistory]);

  const mergedGroupThinkingStatus = useMemo(() => {
    if (!group || liveActiveBots.length === 0) return null;
    if (liveActiveBots.length === 1) {
      const only = liveActiveBots[0]!;
      return {
        names: only.name,
        status: labels[only.mood],
        aria: `${only.name} ${labels[only.mood]}`,
      };
    }
    const firstMood = liveActiveBots[0]!.mood;
    const sameMood = liveActiveBots.every((b) => b.mood === firstMood);
    const displayNames =
      liveActiveBots.length <= 3
        ? liveActiveBots.map((b) => b.name).join("、")
        : `${liveActiveBots
            .slice(0, 2)
            .map((b) => b.name)
            .join("、")} 等 ${liveActiveBots.length} 人`;
    if (sameMood) {
      return {
        names: displayNames,
        status: labels[firstMood],
        aria: `${displayNames} ${labels[firstMood]}`,
      };
    }
    const mixed = liveActiveBots
      .slice(0, 3)
      .map((b) => `${b.name} ${labels[b.mood]}`)
      .join(" · ");
    return {
      names: mixed,
      status: "",
      aria: mixed,
    };
  }, [group, liveActiveBots]);

  const triggerSend = useCallback(() => {
    if (pending || (!value.trim() && !attachments.length)) return;
    following.current = true;
    setSendPulse((n) => n + 1);
    send();
  }, [pending, value, attachments.length, send]);

  const previous = useRef<{
    sessionKey: string;
    ids: Set<string>;
    last?: string;
    waitingHeight: number;
  } | null>(null);

  // Scroll anchoring on prepend vs auto-follow on bottom arrivals / thread switch
  useLayoutEffect(() => {
    const viewport = list.current;
    if (!viewport) return;
    const prev = scrollSnapshotRef.current;
    const firstId = messages[0]?.id;
    const lastId = messages.at(-1)?.id;

    if (prev.sessionKey !== sessionKey) {
      following.current = true;
      mountedAt.current = Date.now();
      viewport.scrollTop = viewport.scrollHeight;
    } else {
      const prependedAtTop =
        Boolean(prev.firstId && firstId && prev.firstId !== firstId) &&
        messages.some((m) => m.id === prev.firstId);
      if (prependedAtTop) {
        const delta = viewport.scrollHeight - prev.scrollHeight;
        if (delta > 0) {
          viewport.scrollTop = prev.scrollTop + delta;
        }
      } else if (
        following.current &&
        (messages.length !== prev.count || lastId !== prev.lastId || waiting)
      ) {
        viewport.scrollTop = viewport.scrollHeight;
      }
    }

    scrollSnapshotRef.current = {
      sessionKey,
      firstId,
      lastId,
      count: messages.length,
      scrollHeight: viewport.scrollHeight,
      scrollTop: viewport.scrollTop,
    };
  }, [sessionKey, messages, waiting, active]);

  // Auto-fetch another page if history hasMore and either viewport isn't filled yet
  // or a delta-heavy event page yielded no visible bubbles while user is at the top.
  const prevEventsLenRef = useRef(events.length);
  useEffect(() => {
    const viewport = list.current;
    const eventsGrew = events.length !== prevEventsLenRef.current;
    prevEventsLenRef.current = events.length;
    if (!viewport || !hasMore || loadingOlder || !onLoadOlder) return;
    const notScrollableYet = viewport.scrollHeight <= viewport.clientHeight + 64;
    const pinnedNearTopAfterChunk = eventsGrew && viewport.scrollTop < 96;
    if (notScrollableYet || pinnedNearTopAfterChunk) {
      const id = window.setTimeout(() => {
        requestOlderHistory();
      }, 40);
      return () => window.clearTimeout(id);
    }
  }, [events.length, messages.length, hasMore, loadingOlder, onLoadOlder, requestOlderHistory]);

  // Vivid spring pop-in for newly sent user messages, bot replies, and typing handoff
  useLayoutEffect(() => {
    const container = content.current;
    if (!container) return;
    const prior = previous.current;
    const indicator = container.querySelector<HTMLElement>("[data-waiting]");
    previous.current = {
      sessionKey,
      ids: new Set(messages.map((m) => m.id)),
      last: messages.at(-1)?.id,
      waitingHeight: indicator?.offsetHeight ?? 0,
    };
    if (
      !prior ||
      prior.sessionKey !== sessionKey ||
      matchMedia("(prefers-reduced-motion: reduce)").matches
    ) {
      return;
    }
    const anchor = messages.findIndex((m) => m.id === prior.last);
    const pop = (row: HTMLElement, startHeight: number, mine: boolean) => {
      row.animate(
        [
          { height: `${startHeight}px`, overflow: "clip" },
          { height: `${row.offsetHeight}px`, overflow: "clip" },
        ],
        { duration: 280, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
      );
      const bubble = row.querySelector<HTMLElement>("[data-bubble]");
      if (bubble) {
        const origin = mine ? "bottom right" : "bottom left";
        bubble.animate(
          mine
            ? [
                {
                  opacity: 0,
                  transform: "translateY(16px) scale(0.84)",
                  transformOrigin: origin,
                },
                {
                  opacity: 1,
                  transform: "translateY(-1.5px) scale(1.02)",
                  transformOrigin: origin,
                  offset: 0.72,
                },
                {
                  opacity: 1,
                  transform: "translateY(0) scale(1)",
                  transformOrigin: origin,
                },
              ]
            : [
                {
                  opacity: 0.2,
                  transform: `translateY(10px) scale(${startHeight ? 0.93 : 0.84})`,
                  transformOrigin: origin,
                },
                {
                  opacity: 1,
                  transform: "translateY(-1px) scale(1.012)",
                  transformOrigin: origin,
                  offset: 0.74,
                },
                {
                  opacity: 1,
                  transform: "none",
                  transformOrigin: origin,
                },
              ],
          { duration: 320, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
        );
      }
      const avatarEl = row.querySelector<HTMLElement>("[data-sender-avatar]");
      if (avatarEl) {
        avatarEl.animate(
          [
            { opacity: 0, transform: "scale(0.6) translateY(6px)" },
            { opacity: 1, transform: "scale(1.08) translateY(-1px)", offset: 0.7 },
            { opacity: 1, transform: "scale(1) translateY(0)" },
          ],
          { duration: 320, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
        );
      }
    };
    let handoff = prior.waitingHeight;
    for (const row of container.querySelectorAll<HTMLElement>(
      "[data-message-index]",
    )) {
      const index = Number(row.dataset.messageIndex);
      const message = messages[index];
      if (!message) continue;
      if (
        index <= anchor ||
        prior.ids.has(message.id) ||
        (anchor < 0 &&
          !prior.waitingHeight &&
          message.at.getTime() < mountedAt.current)
      )
        continue;
      pop(row, message.mine ? 0 : handoff, message.mine);
      if (!message.mine) handoff = 0;
    }
    if (indicator && !prior.waitingHeight) pop(indicator, 0, false);
  }, [sessionKey, messages, waiting]);

  useLayoutEffect(() => {
    const viewport = list.current;
    if (!viewport || !content.current) return;
    const observer = new ResizeObserver(() => {
      if (
        !botCollapse.skipAutoFollowRef.current &&
        following.current &&
        !loadingOlder
      ) {
        viewport.scrollTop = viewport.scrollHeight;
      }
      scrollSnapshotRef.current.scrollHeight = viewport.scrollHeight;
      scrollSnapshotRef.current.scrollTop = viewport.scrollTop;
    });
    observer.observe(content.current);
    return () => observer.disconnect();
  }, [botCollapse.skipAutoFollowRef, loadingOlder, sessionKey]);

  useLayoutEffect(() => {
    const bar = dock.current;
    const body = content.current;
    const viewportEl = list.current;
    if (!bar || !body) return;
    const sync = () => {
      body.style.paddingBottom = `${Math.ceil(bar.getBoundingClientRect().height) + 12}px`;
      if (
        !botCollapse.skipAutoFollowRef.current &&
        following.current &&
        list.current
      ) {
        list.current.scrollTop = list.current.scrollHeight;
      }
    };
    const observer = new ResizeObserver(sync);
    observer.observe(bar);
    if (viewportEl) observer.observe(viewportEl);
    sync();
    return () => {
      observer.disconnect();
    };
  }, [botCollapse.skipAutoFollowRef, sessionKey, keyboardOpen]);

  const canSend = !pending && Boolean(value.trim() || attachments.length);

  const portrait = avatar && mood === "idle" ? (
    <BotAvatar name={name} url={avatar} color={color} shape={shape} className="size-[26px] md:size-7" />
  ) : (
    <AgentCharacter mood={mood} name={name} color={color} shape={shape} />
  );

  return (
    <motion.section
      initial={prefersReducedMotion ? false : { opacity: 0, scale: 0.992 }}
      animate={{ opacity: 1, scale: 1 }}
      transition={{ duration: 0.22, ease: [0.32, 0.72, 0, 1] }}
      className="bot-thread relative isolate flex min-h-0 min-w-0 flex-1 flex-col bg-background"
      onTouchStart={(e) => {
        const t = e.touches[0];
        edge.current = { x: t.clientX, y: t.clientY };
      }}
      onTouchEnd={(e) => {
        const t = e.changedTouches[0];
        if (
          edge.current &&
          edge.current.x < 32 &&
          t.clientX - edge.current.x > 70 &&
          Math.abs(t.clientY - edge.current.y) < 40
        )
          openInbox();
        edge.current = null;
      }}
      onKeyDown={(e) => {
        if (
          e.key === "Escape" &&
          !e.defaultPrevented &&
          e.currentTarget.contains(e.target as Node)
        )
          openInbox();
      }}
    >
      <header
        ref={headerRef}
        className="bot-header relative z-10 flex items-center gap-2 border-b px-3 md:px-4"
      >
        <Button
          variant="ghost"
          size="icon"
          aria-label="侧边栏"
          aria-expanded={inboxOpen}
          title={inboxOpen ? "收起侧边栏" : "展开侧边栏"}
          className="bot-round press pointer-events-auto"
          onClick={openInbox}
        >
          <motion.span
            initial={false}
            animate={{ rotate: !isMobile && !inboxOpen ? 180 : 0 }}
            transition={
              prefersReducedMotion ? { duration: 0.01 } : HEADER_SPRING
            }
            className="inline-flex items-center justify-center"
          >
            <ChevronLeft size={22} />
          </motion.span>
        </Button>
        <div className="bot-identity min-w-0 overflow-hidden">
          <AnimatePresence mode="popLayout" initial={false}>
            <motion.span
              key={agentId}
              initial={
                prefersReducedMotion
                  ? { opacity: 0 }
                  : { opacity: 0, y: 8, scale: 0.94 }
              }
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={
                prefersReducedMotion
                  ? { opacity: 0 }
                  : { opacity: 0, y: -8, scale: 0.94 }
              }
              transition={HEADER_SPRING}
              className="flex min-w-0 items-center gap-2"
            >
              {group && effectiveMembers.length >= 2 ? (
                <span className="flex -space-x-1.5">
                  {effectiveMembers.slice(0, 3).map((m) => {
                    const activeState = liveActiveBots.find((a) => a.id === m.id);
                    return (
                      <span
                        key={m.id}
                        className="inline-flex rounded-full ring-2 ring-background"
                      >
                        <AgentCharacter
                          mood={activeState?.mood ?? "idle"}
                          name={m.name}
                          color={m.avatarColor}
                          shape={m.avatarShape}
                          className="size-6"
                          svgClassName="size-6"
                        />
                      </span>
                    );
                  })}
                </span>
              ) : !group && onEditBot ? (
                <button
                  type="button"
                  aria-label={`编辑 Bot：${name}`}
                  aria-haspopup="dialog"
                  title="编辑 Bot"
                  className="pointer-events-auto grid size-11 shrink-0 cursor-pointer place-items-center rounded-full hover:bg-accent focus-visible:outline-offset-[-3px]!"
                  onClick={onEditBot}
                >
                  {portrait}
                </button>
              ) : portrait}
              <span title={name} className="truncate text-base font-semibold">
                {name}
              </span>
              {group && effectiveMembers.length > 0 && (
                <span className="text-xs text-muted-foreground">
                  ({effectiveMembers.length})
                </span>
              )}
            </motion.span>
          </AnimatePresence>
        </div>
        {group && effectiveMembers.length > 0 && (
          <div className="bot-header-actions relative ml-auto shrink-0">
            <Button
              variant="ghost"
              size="icon"
              type="button"
              aria-label="群成员"
              aria-expanded={rosterOpen}
              title="查看群成员、发起私聊或管理群聊"
              className="bot-round press"
              onClick={() => {
                setRosterOpen((v) => !v);
                setEditingGroup(false);
              }}
            >
              <Users size={18} />
            </Button>
            <AnimatePresence>
              {rosterOpen && (
                <motion.div
                  initial={{ opacity: 0, y: -6, scale: 0.96 }}
                  animate={{ opacity: 1, y: 0, scale: 1 }}
                  exit={{ opacity: 0, y: -6, scale: 0.96 }}
                  transition={{ duration: 0.16 }}
                  className="absolute right-0 top-11 z-30 w-80 rounded-2xl border border-border/80 bg-popover p-2.5 text-popover-foreground shadow-surface-5"
                >
                  <div className="mb-1.5 flex items-center justify-between px-1.5 text-xs font-medium text-muted-foreground">
                    <span>
                      {editingGroup
                        ? "编辑群聊房间"
                        : `群成员 (${effectiveMembers.length}) · 独立 Bot 房间`}
                    </span>
                    <div className="flex items-center gap-1">
                      {canManageGroup && onUpdateGroup && !editingGroup ? (
                        <button
                          type="button"
                          title="编辑群名称与成员"
                          onClick={() => {
                            setDraftGroupName(name);
                            setDraftMemberIds(effectiveMembers.map((m) => m.id));
                            setEditingGroup(true);
                          }}
                          className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] hover:bg-muted hover:text-foreground"
                        >
                          <Settings2 size={12} />
                          管理
                        </button>
                      ) : null}
                      <button
                        type="button"
                        aria-label="关闭成员列表"
                        onClick={() => {
                          setRosterOpen(false);
                          setEditingGroup(false);
                        }}
                        className="rounded-md p-1 hover:bg-muted"
                      >
                        <X size={13} />
                      </button>
                    </div>
                  </div>

                  {editingGroup && onUpdateGroup ? (
                    <form
                      className="space-y-2 px-1 pt-1"
                      onSubmit={async (e) => {
                        e.preventDefault();
                        if (!draftGroupName.trim() || draftMemberIds.length < 2 || savingGroup) return;
                        setSavingGroup(true);
                        try {
                          await onUpdateGroup(draftGroupName.trim(), draftMemberIds);
                          setEditingGroup(false);
                        } finally {
                          setSavingGroup(false);
                        }
                      }}
                    >
                      <input
                        aria-label="群聊名称"
                        value={draftGroupName}
                        onChange={(e) => setDraftGroupName(e.target.value)}
                        maxLength={100}
                        placeholder="群聊名称"
                        className="w-full rounded-xl border border-border/70 bg-muted/60 px-2.5 py-1.5 text-xs text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      />
                      <div className="max-h-52 space-y-1 overflow-y-auto">
                        {(allSpaceBots && allSpaceBots.length > 0 ? allSpaceBots : effectiveMembers).map((b) => {
                          const checked = draftMemberIds.includes(b.id);
                          return (
                            <label
                              key={b.id}
                              className="flex cursor-pointer items-center gap-2 rounded-xl px-2 py-1.5 text-xs hover:bg-muted/60"
                            >
                              <input
                                type="checkbox"
                                checked={checked}
                                disabled={!checked && draftMemberIds.length >= 8}
                                onChange={(ev) => {
                                  setDraftMemberIds((prev) =>
                                    ev.target.checked
                                      ? [...prev, b.id]
                                      : prev.filter((id) => id !== b.id),
                                  );
                                }}
                                className="rounded"
                              />
                              <AgentCharacter
                                mood="idle"
                                name={b.name}
                                color={b.avatarColor}
                                shape={b.avatarShape}
                                className="size-6 shrink-0"
                                svgClassName="size-6"
                              />
                              <span className="truncate font-medium">{b.name}</span>
                            </label>
                          );
                        })}
                      </div>
                      <div className="flex items-center justify-between pt-1">
                        <span className="text-[11px] text-muted-foreground">
                          已选 {draftMemberIds.length} / 8（至少 2 人）
                        </span>
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => setEditingGroup(false)}
                            className="rounded-lg px-2 py-1 text-xs text-muted-foreground hover:bg-muted"
                          >
                            取消
                          </button>
                          <button
                            type="submit"
                            disabled={savingGroup || draftMemberIds.length < 2 || !draftGroupName.trim()}
                            className="rounded-lg bg-foreground px-2.5 py-1 text-xs font-medium text-background disabled:opacity-50"
                          >
                            {savingGroup ? "保存中…" : "保存"}
                          </button>
                        </div>
                      </div>
                    </form>
                  ) : (
                    <div className="max-h-64 space-y-1 overflow-y-auto">
                      {effectiveMembers.map((m) => {
                        const activeState = liveActiveBots.find((a) => a.id === m.id);
                        const mMood = activeState?.mood ?? "idle";
                        return (
                          <div
                            key={m.id}
                            className="flex items-center gap-2 rounded-xl px-2 py-1.5 text-sm hover:bg-muted/60"
                          >
                            <AgentCharacter
                              mood={mMood}
                              name={m.name}
                              color={m.avatarColor}
                              shape={m.avatarShape}
                              className="size-7 shrink-0"
                              svgClassName="size-7"
                            />
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-xs font-medium">
                                {m.name}
                              </div>
                              <div className="truncate text-[11px] text-muted-foreground">
                                {mMood !== "idle"
                                  ? labels[mMood]
                                  : m.description || "独立 Bot 成员"}
                              </div>
                            </div>
                            {onOpenBotDM ? (
                              <button
                                type="button"
                                title={`打开与 ${m.name} 的一对一私聊`}
                                onClick={() => {
                                  setRosterOpen(false);
                                  onOpenBotDM(m.id);
                                }}
                                className="inline-flex items-center gap-1 rounded-lg bg-muted px-2 py-1 text-[11px] font-medium text-foreground/80 hover:bg-accent hover:text-foreground"
                              >
                                <MessageSquare size={11} />
                                私聊
                              </button>
                            ) : null}
                            <button
                              type="button"
                              onClick={() => {
                                insertMention(m.name);
                                setRosterOpen(false);
                              }}
                              className="rounded-lg bg-muted px-2 py-1 text-[11px] font-medium text-foreground/80 hover:bg-accent hover:text-foreground"
                            >
                              @Ta
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </motion.div>
              )}
            </AnimatePresence>
          </div>
        )}
        {!group && ((sharedGroups && sharedGroups.length > 0) || (canManageGroup && onCreateGroupWithBot && (allSpaceBots?.length ?? 0) >= 2)) && (
          <div className="bot-header-actions relative ml-auto shrink-0">
            {sharedGroups && sharedGroups.length > 0 ? (
              <>
                <button
                  type="button"
                  aria-label="共同群聊"
                  aria-expanded={sharedGroupsOpen}
                  title="查看共同参与的群聊（记忆与上下文互通）"
                  onClick={() => setSharedGroupsOpen((v) => !v)}
                  className="bot-groups"
                >
                  <Users size={13} />
                  <span>共同群聊 ({sharedGroups.length})</span>
                </button>
                <AnimatePresence>
                  {sharedGroupsOpen && (
                    <motion.div
                      initial={{ opacity: 0, y: -6, scale: 0.96 }}
                      animate={{ opacity: 1, y: 0, scale: 1 }}
                      exit={{ opacity: 0, y: -6, scale: 0.96 }}
                      transition={{ duration: 0.16 }}
                      className="absolute right-0 top-10 z-30 w-72 rounded-2xl border border-border/80 bg-popover p-2.5 text-popover-foreground shadow-surface-5"
                    >
                      <div className="mb-1.5 flex items-center justify-between px-1.5 text-xs font-medium text-muted-foreground">
                        <span>与 {name} 的共同群聊</span>
                        <button
                          type="button"
                          aria-label="关闭共同群聊"
                          onClick={() => setSharedGroupsOpen(false)}
                          className="rounded-md p-1 hover:bg-muted"
                        >
                          <X size={13} />
                        </button>
                      </div>
                      <div className="max-h-56 space-y-1 overflow-y-auto">
                        {sharedGroups.map((g) => (
                          <button
                            key={g.id}
                            type="button"
                            onClick={() => {
                              setSharedGroupsOpen(false);
                              onOpenGroup?.(g.id);
                            }}
                            className="flex w-full flex-col items-start gap-0.5 rounded-xl px-2.5 py-1.5 text-left transition-colors hover:bg-muted/70"
                          >
                            <span className="w-full truncate text-xs font-medium text-foreground">
                              {g.name}
                            </span>
                            {g.preview ? (
                              <span className="w-full truncate text-[11px] text-muted-foreground">
                                {g.preview}
                              </span>
                            ) : (
                              <span className="text-[11px] text-muted-foreground">
                                点击跳转群聊 · 上下文互通
                              </span>
                            )}
                          </button>
                        ))}
                      </div>
                      {canManageGroup && onCreateGroupWithBot && (allSpaceBots?.length ?? 0) >= 2 ? (
                        <button
                          type="button"
                          onClick={() => {
                            setSharedGroupsOpen(false);
                            onCreateGroupWithBot(agentId);
                          }}
                          className="mt-1.5 flex w-full items-center justify-center gap-1.5 rounded-xl border border-border/60 bg-muted/40 px-2.5 py-1.5 text-xs font-medium text-foreground/85 hover:bg-muted"
                        >
                          <Plus size={13} />
                          拉 {name} 发起新群聊
                        </button>
                      ) : null}
                    </motion.div>
                  )}
                </AnimatePresence>
              </>
            ) : canManageGroup && onCreateGroupWithBot ? (
              <button
                type="button"
                title={`拉 ${name} 与其他 Bot 发起群聊`}
                onClick={() => onCreateGroupWithBot(agentId)}
                className="bot-groups"
              >
                <Plus size={13} />
                <span>拉群聊</span>
              </button>
            ) : null}
          </div>
        )}
        {!group && main && (
          <BotMainControls
            main={main}
            agentId={agentId}
            viewer={viewer ?? ""}
            target={workTarget}
            setTarget={setWorkTarget}
          />
        )}
      </header>
      {connectionStatus}

      <div
        ref={list}
        role="log"
        aria-label="消息"
        className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
        onScroll={(e) => {
          const el = e.currentTarget;
          following.current =
            el.scrollHeight - el.scrollTop - el.clientHeight < 80;
          scrollSnapshotRef.current.scrollTop = el.scrollTop;
          scrollSnapshotRef.current.scrollHeight = el.scrollHeight;
          if (el.scrollTop < 120 && hasMore && !loadingOlder) {
            requestOlderHistory();
          }
        }}
      >
        <motion.div
          key={sessionKey}
          ref={content}
          initial={
            prefersReducedMotion
              ? false
              : { opacity: 0, y: 10 }
          }
          animate={{ opacity: 1, y: 0 }}
          transition={{ duration: 0.22, ease: [0.22, 1, 0.36, 1] }}
          className="mx-auto flex w-full max-w-2xl flex-col px-4 pb-3 pt-3 md:pt-5"
        >
          <AnimatePresence initial={false}>
            {(loadingOlder || hasMore) && (
              <motion.div
                key="bot-history-loader"
                initial={
                  prefersReducedMotion
                    ? { opacity: 0 }
                    : { opacity: 0, y: -6, scale: 0.96 }
                }
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={
                  prefersReducedMotion
                    ? { opacity: 0 }
                    : { opacity: 0, y: -4, scale: 0.96 }
                }
                transition={{ duration: 0.16 }}
                className="mb-2 flex justify-center"
              >
                {loadingOlder ? (
                  <span
                    role="status"
                    className="inline-flex items-center gap-1.5 rounded-full bg-muted/75 px-3 py-1 text-xs text-muted-foreground"
                  >
                    <Loader2 className="size-3.5 animate-spin" />
                    正在加载更早消息…
                  </span>
                ) : (
                  <button
                    type="button"
                    onClick={requestOlderHistory}
                    className="press inline-flex items-center gap-1.5 rounded-full bg-muted/55 px-3 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                  >
                    上滑或点击加载更早消息
                  </button>
                )}
              </motion.div>
            )}
          </AnimatePresence>

          {!messages.length && !waiting && !hasMore && !loadingOlder && (
            <p role="status" className="mx-auto max-w-sm py-12 text-center text-sm leading-relaxed text-muted-foreground">
              {group ? "发送第一条消息，或输入 @ 提及群里的 Bot。" : `向 ${name} 发送消息，开始对话。`}
            </p>
          )}
          {messages.map((m, i) => {
            const prev = messages[i - 1];
            const startsPeriod =
              !prev ||
              m.at.getTime() - prev.at.getTime() > 3600000 ||
              prev.at.toDateString() !== m.at.toDateString();
            const grouped =
              !startsPeriod &&
              prev &&
              prev.mine === m.mine &&
              prev.sender === m.sender;
            const memberMeta = m.senderId
              ? effectiveMembers.find((item) => item.id === m.senderId)
              : undefined;
            const senderProfile =
              (m.senderId ? botProfiles?.get(m.senderId) : undefined) ??
              botProfiles?.get(`name:${m.name}`);
            const senderName = memberMeta?.name || senderProfile?.name || m.name;
            const senderColor =
              memberMeta?.avatarColor ?? senderProfile?.color ?? m.avatarColor;
            const senderShape =
              memberMeta?.avatarShape ?? senderProfile?.shape ?? m.avatarShape;
            const quotedIdx =
              m.replyTo?.messageId
                ? messages.findIndex((item) => item.messageId === m.replyTo!.messageId)
                : -1;
            const isRedundantBotQuote =
              !m.isUserMsg &&
              quotedIdx >= 0 &&
              quotedIdx < i &&
              i - quotedIdx <= 2 &&
              m.at.getTime() - messages[quotedIdx]!.at.getTime() < 5 * 60_000;
            const showReplyQuote = Boolean(m.replyTo && m.replyTo.text && !isRedundantBotQuote);
            const isHighlighted = highlightedMessageId === m.messageId;

            return (
              <div
                key={m.id}
                data-message-index={i}
                data-message-id={m.messageId}
                className={cn(
                  "flow-root w-full min-w-0 rounded-2xl transition-colors duration-500",
                  isHighlighted && "bg-amber-500/12 ring-1 ring-amber-500/35 dark:bg-amber-400/12",
                )}
              >
                {startsPeriod && (
                  <time
                    dateTime={m.at.toISOString()}
                    className="mb-1 mt-4 block text-center text-xs font-medium text-muted-foreground"
                  >
                    {m.at.toLocaleString(undefined, {
                      month: "short",
                      day: "numeric",
                      hour: "numeric",
                      minute: "2-digit",
                    })}
                  </time>
                )}
                <div
                  data-bot-collapsible-id={!m.isUserMsg ? m.messageId : undefined}
                  className={`flex items-start gap-2 ${m.mine ? "justify-end" : "justify-start"} ${grouped ? "mt-1.5" : "mt-5"}`}
                >
                  {group && !m.mine ? (
                    grouped ? (
                      <span aria-hidden="true" className="size-7 shrink-0" />
                    ) : !m.isUserMsg && m.senderId && onOpenBotDM ? (
                      <button
                        type="button"
                        data-sender-avatar
                        aria-label={`与 ${senderName} 私聊`}
                        title={`与 ${senderName} 私聊`}
                        onClick={() => onOpenBotDM(m.senderId!)}
                        className="inline-flex shrink-0 rounded-full hover:bg-muted"
                      >
                        <AgentCharacter
                          mood="idle"
                          name={senderName}
                          color={senderColor}
                          shape={senderShape}
                          label={senderName}
                          className="size-7"
                          svgClassName="size-7"
                        />
                      </button>
                    ) : (
                      <span data-sender-avatar className="inline-flex shrink-0">
                        <AgentCharacter
                          mood="idle"
                          name={senderName}
                          color={senderColor}
                          shape={senderShape}
                          label={senderName}
                          className="size-7"
                          svgClassName="size-7"
                        />
                      </span>
                    )
                  ) : null}
                  <div
                    data-bubble
                    className={`flex min-w-0 max-w-[88%] flex-col gap-1 ${m.mine ? "items-end" : "items-start"}`}
                  >
                    {group && !m.mine && !grouped && (
                      <span className="flex min-h-7 max-w-full flex-wrap items-center gap-x-2 text-sm font-semibold">
                        <span>{senderName}</span>
                        {m.viaDmBridge ? (
                          <span className="text-xs font-normal text-muted-foreground">
                            私聊同步
                          </span>
                        ) : null}
                      </span>
                    )}
                    {main && m.taskId && (
                      <button
                        type="button"
                        title={`任务 ID：${m.taskId}${m.taskRunId ? ` · 运行 ID：${m.taskRunId}` : ""}`}
                        onClick={() => setWorkTarget(m.taskId)}
                        className="min-h-7 text-[13px] font-medium underline decoration-current/40 underline-offset-4 hover:decoration-current"
                      >
                        查看任务并追问
                      </button>
                    )}
                    {showReplyQuote && m.replyTo && (
                      m.replyTo.messageId ? (
                        <button
                          type="button"
                          title="点击跳转到被引用消息"
                          onClick={() => jumpToQuotedMessage(m.replyTo!.messageId)}
                          className={`max-w-full cursor-pointer truncate border-l-2 border-foreground/30 px-2 py-1.5 text-left text-xs text-muted-foreground transition-colors hover:border-foreground/60 hover:bg-muted hover:text-foreground ${
                            m.mine ? "mr-1" : "ml-1"
                          }`}
                        >
                          {m.replyTo.senderName ? `${m.replyTo.senderName}：` : ""}
                          {m.replyTo.text}
                        </button>
                      ) : (
                        <div
                          className={`max-w-full truncate border-l-2 border-foreground/30 px-2 py-1.5 text-xs text-muted-foreground ${
                            m.mine ? "mr-1" : "ml-1"
                          }`}
                        >
                          {m.replyTo.senderName ? `${m.replyTo.senderName}：` : ""}
                          {m.replyTo.text}
                        </div>
                      )
                    )}
                    {m.text &&
                      !(
                        m.mine &&
                        m.files.length &&
                        m.text ===
                          `📎 ${m.files.map((f) => f.name ?? "File").join(", ")}`
                      ) && (
                        <BotMessageMenu
                          mine={m.mine}
                          text={m.text}
                          viewer={viewer}
                          disableActiveScale={
                            !m.isUserMsg && botCollapse.isExpanded(m.messageId)
                          }
                          liveReactions={reactionsByMessageId.get(m.messageId)}
                          path={`/api/zakurabot/agents/${encodeURIComponent(agentId)}/messages/${encodeURIComponent(m.messageId)}/reactions`}
                          reply={() => {
                            if (onReplyTargetChange) {
                              onReplyTargetChange({
                                messageId: m.messageId,
                                senderName: m.mine ? "我" : senderName,
                                text: m.text,
                              });
                              editor.current?.focus();
                              return;
                            }
                            change(
                              `${m.text
                                .split("\n")
                                .map((line) => `> ${line}`)
                                .join("\n")}\n\n${value}`,
                            );
                            editor.current?.focus();
                          }}
                        >
                          {!m.isUserMsg ? (
                            <BotCollapsibleText
                              messageId={m.messageId}
                              text={m.text}
                              expanded={botCollapse.isExpanded(m.messageId)}
                              defaultLineHeightPx={isMobile ? 23 : 20}
                              onExpand={botCollapse.expandMessage}
                              onCollapsibleChange={
                                botCollapse.registerCollapsible
                              }
                            />
                          ) : undefined}
                        </BotMessageMenu>
                      )}
                    {m.files.map((file, index) => (
                      <BotFile
                        key={`${file.id}:${index}`}
                        agentId={agentId}
                        file={file}
                      />
                    ))}
                    {m.replyFailed && (
                      <p role="status" className="text-xs text-destructive">本次回复失败，请重试。</p>
                    )}
                    {m.isUserMsg && <AcpTaskRecords bot tasks={tasks.get(m.messageId)} agentId={agentId} />}
                  </div>
                </div>
              </div>
            );
          })}

          {waiting && (
            <div data-waiting className="flow-root">
              {group && liveActiveBots.length > 0 && mergedGroupThinkingStatus ? (
                <div className="mt-3 flex items-center gap-2">
                  <div className="flex shrink-0 items-center -space-x-2">
                    {liveActiveBots.slice(0, 4).map((bot) => (
                      <span
                        key={bot.id}
                        title={`${bot.name} ${labels[bot.mood]}`}
                        className="inline-flex rounded-full ring-2 ring-background dark:ring-[#181818]"
                      >
                        <AgentCharacter
                          mood={bot.mood}
                          name={bot.name}
                          color={bot.avatarColor}
                          shape={bot.avatarShape}
                          className="size-7 shrink-0"
                          svgClassName="size-7"
                        />
                      </span>
                    ))}
                  </div>
                  <div
                    data-bubble
                    role="status"
                    aria-label={mergedGroupThinkingStatus.aria}
                    className="flex min-h-9 min-w-0 items-center gap-1.5"
                  >
                    <span className="text-xs font-medium text-foreground">
                      {mergedGroupThinkingStatus.names}
                    </span>
                    {mergedGroupThinkingStatus.status ? (
                      <span className="mr-0.5 shrink-0 text-xs text-muted-foreground">
                        {mergedGroupThinkingStatus.status}
                      </span>
                    ) : null}
                  </div>
                </div>
              ) : (
                <div
                  data-bubble
                  role="status"
                  aria-label={labels[mood]}
                  className={`mt-2 flex min-h-9 items-center text-xs text-muted-foreground ${group ? "ml-9" : ""}`}
                >
                  {labels[mood]}…
                </div>
              )}
            </div>
          )}
        </motion.div>
      </div>

      <div
        ref={dock}
        className={cn(
          "pointer-events-none absolute inset-x-0 bottom-0 z-10 mx-auto w-full max-w-2xl px-3 md:pb-3",
          keyboardOpen
            ? "pb-2"
            : "pb-[max(.75rem,var(--vv-safe-bottom,env(safe-area-inset-bottom)))]",
        )}
      >
        <div className="pointer-events-none absolute inset-x-0 bottom-full mb-2 flex justify-center">
          <BotFloatingCollapseButton
            visible={botCollapse.activeExpandedMessageId !== null}
            onClick={botCollapse.collapseActiveMessage}
          />
        </div>
        {!group && <ToolApprovalTray items={approvals} onResolve={async input => {
          try {
            await resolveToolApproval(agentId, approvalSession(events, events[0]?.sessionId ?? "", input.requestId), input);
          } catch (err) {
            toast.error(String(err));
            throw err;
          }
        }} />}
        <motion.form
          key={`dock-pulse:${sendPulse}`}
          initial={
            prefersReducedMotion || sendPulse === 0
              ? false
              : { scale: 0.992, y: 1.5 }
          }
          animate={{ scale: 1, y: 0 }}
          transition={SEND_SPRING}
          className="bot-compose pointer-events-auto relative flex items-end gap-2 md:rounded-2xl md:border md:bg-background md:p-2"
          onSubmit={(e) => {
            e.preventDefault();
            triggerSend();
          }}
        >
          {main?.allowAttachments !== false && (
            <>
              <input
                ref={picker}
                type="file"
                multiple
                hidden
                onChange={(e) => {
                  attach(Array.from(e.target.files || []));
                  e.target.value = "";
                }}
              />
              <motion.div
                whileTap={prefersReducedMotion ? undefined : { scale: 0.88 }}
                whileHover={prefersReducedMotion ? undefined : { scale: 1.05 }}
                transition={SEND_SPRING}
                className="md:absolute md:bottom-2 md:left-2"
              >
                <Button
                  variant="ghost"
                  size="icon"
                  type="button"
                  aria-label="选择图片或文件"
                  className="bot-round"
                  onClick={() => picker.current?.click()}
                >
                  <Plus size={20} />
                </Button>
              </motion.div>
            </>
          )}

          <div className="bot-editor min-w-0 flex-1 rounded-2xl border border-border/70 bg-muted transition-colors focus-within:border-ring md:rounded-none md:border-0 md:bg-transparent">
            <AnimatePresence initial={false}>
              {replyTarget && (
                <motion.div
                  key="reply-target-banner"
                  initial={prefersReducedMotion ? { opacity: 0 } : { height: 0, opacity: 0 }}
                  animate={prefersReducedMotion ? { opacity: 1 } : { height: "auto", opacity: 1 }}
                  exit={prefersReducedMotion ? { opacity: 0 } : { height: 0, opacity: 0 }}
                  transition={{ duration: 0.14 }}
                  className="flex items-center justify-between gap-2 border-b border-border/50 px-3 py-1.5 text-xs text-muted-foreground"
                >
                  <span className="min-w-0 truncate">
                    回复 <strong className="font-medium text-foreground">{replyTarget.senderName}</strong>：{replyTarget.text}
                  </span>
                  <button
                    type="button"
                    aria-label="取消引用回复"
                    onClick={() => onReplyTargetChange?.(null)}
                    className="rounded-md p-1 hover:bg-background/80 hover:text-foreground"
                  >
                    <X size={13} />
                  </button>
                </motion.div>
              )}
              {group && mentionCandidates.length > 0 && (
                <motion.div
                  key="mention-picker-bar"
                  initial={prefersReducedMotion ? { opacity: 0 } : { height: 0, opacity: 0 }}
                  animate={prefersReducedMotion ? { opacity: 1 } : { height: "auto", opacity: 1 }}
                  exit={prefersReducedMotion ? { opacity: 0 } : { height: 0, opacity: 0 }}
                  transition={{ duration: 0.14 }}
                  className="flex items-center gap-1.5 overflow-x-auto border-b border-border/50 px-3 py-1.5"
                >
                  <AtSign size={13} className="shrink-0 text-muted-foreground" />
                  {mentionCandidates.map((m) => (
                    <button
                      key={m.id}
                      type="button"
                      onClick={() => insertMention(m.name)}
                      className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-border/70 bg-background px-2.5 py-0.5 text-xs font-medium hover:bg-accent"
                    >
                      <AgentCharacter
                        mood="idle"
                        name={m.name}
                        color={m.avatarColor}
                        shape={m.avatarShape}
                        className="size-4"
                        svgClassName="size-4"
                      />
                      {m.name}
                    </button>
                  ))}
                </motion.div>
              )}
            </AnimatePresence>
            <AnimatePresence initial={false}>
              {attachments.length > 0 && (
                <motion.ul
                  key="pending-attachments"
                  aria-label="待发送附件"
                  initial={
                    prefersReducedMotion
                      ? { opacity: 0 }
                      : { height: 0, opacity: 0 }
                  }
                  animate={
                    prefersReducedMotion
                      ? { opacity: 1 }
                      : { height: "auto", opacity: 1 }
                  }
                  exit={
                    prefersReducedMotion
                      ? { opacity: 0 }
                      : { height: 0, opacity: 0 }
                  }
                  transition={{ duration: 0.16 }}
                  className="flex gap-2 overflow-x-auto p-2"
                >
                  <AnimatePresence initial={false}>
                    {attachments.map((file) => (
                      <motion.li
                        key={file.path}
                        layout={!prefersReducedMotion}
                        initial={
                          prefersReducedMotion
                            ? { opacity: 0 }
                            : { opacity: 0, scale: 0.86 }
                        }
                        animate={{ opacity: 1, scale: 1 }}
                        exit={
                          prefersReducedMotion
                            ? { opacity: 0 }
                            : { opacity: 0, scale: 0.86 }
                        }
                        transition={SEND_SPRING}
                        className="flex max-w-48 shrink-0 items-center gap-1 rounded-xl border bg-background px-2 py-1 text-xs"
                      >
                        <Paperclip size={14} />
                        <span className="truncate">{file.name}</span>
                        <button
                          type="button"
                          aria-label={`移除 ${file.name}`}
                          className="press p-2"
                          onClick={() => removeAttachment(file.path)}
                        >
                          <X size={14} />
                        </button>
                      </motion.li>
                    ))}
                  </AnimatePresence>
                </motion.ul>
              )}
            </AnimatePresence>

            <div className="flex items-end pl-4 md:flex-col md:items-stretch md:pl-0">
              <textarea
                ref={editor}
                aria-label="消息"
                placeholder={`向 ${name} 提问`}
                rows={1}
                value={value}
                onChange={(e) => change(e.target.value)}
                onKeyDown={(e) => {
                  if (
                    e.key === "Enter" &&
                    !e.shiftKey &&
                    !e.nativeEvent.isComposing &&
                    e.nativeEvent.keyCode !== 229
                  ) {
                    e.preventDefault();
                    if (!e.repeat) triggerSend();
                  }
                }}
                className="field-sizing-content max-h-[min(8rem,calc(var(--vv-height,100dvh)*0.26))] min-h-11 min-w-0 flex-1 resize-none bg-transparent py-2.5 text-base leading-6 outline-none md:min-h-12 md:px-2"
              />
              <motion.button
                type="submit"
                aria-label="发送"
                disabled={!canSend}
                animate={
                  prefersReducedMotion
                    ? undefined
                    : { scale: canSend ? 1 : 0.92 }
                }
                whileTap={
                  !canSend || prefersReducedMotion
                    ? undefined
                    : { scale: 0.84 }
                }
                transition={SEND_SPRING}
                className="relative m-1.5 inline-flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-full bg-foreground text-background transition-colors hover:bg-foreground/85 disabled:pointer-events-none disabled:bg-muted disabled:text-muted-foreground md:self-end"
              >
                <AnimatePresence mode="popLayout" initial={false}>
                  <motion.span
                    key={sendPulse}
                    initial={
                      prefersReducedMotion || sendPulse === 0
                        ? false
                        : { y: 15, opacity: 0, scale: 0.7 }
                    }
                    animate={{ y: 0, opacity: 1, scale: 1 }}
                    exit={
                      prefersReducedMotion
                        ? undefined
                        : { y: -15, opacity: 0, scale: 0.7 }
                    }
                    transition={SEND_SPRING}
                    className="inline-flex items-center justify-center"
                  >
                    <ArrowUp size={20} strokeWidth={3} />
                  </motion.span>
                </AnimatePresence>
              </motion.button>
            </div>
          </div>
        </motion.form>
      </div>
    </motion.section>
  );
}
