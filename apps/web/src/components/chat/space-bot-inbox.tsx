"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { AnimatePresence, LayoutGroup, motion, useReducedMotion } from "framer-motion";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { labels, type Mood } from "./agent-character/state";
import { useBotInboxActivity } from "./use-bot-inbox-activity";
import { AgentCharacter } from "./agent-character";
import { BotAvatar } from "./bot-avatar";
import { Plus, Search } from "lucide-react";
import { cn } from "@/lib/utils";

export type SpaceBotMember = {
  id: string;
  name: string;
  slug?: string;
  description?: string;
  avatarUrl?: string;
  avatarColor?: string;
  avatarShape?: string;
};

export type SpaceBotActiveMember = {
  id: string;
  name: string;
  mood: Mood;
  avatarUrl?: string;
  avatarColor?: string;
  avatarShape?: string;
};

export type SpaceBotSharedGroup = {
  id: string;
  name: string;
  spaceId?: string;
  preview?: string;
};

export type SpaceBot = {
  id: string;
  kind?: "bot" | "group";
  isGroup?: boolean;
  name: string;
  description?: string;
  spaceId: string;
  spaceName: string;
  avatarUrl?: string;
  avatarColor?: string;
  avatarShape?: string;
  status?: string;
  preview?: string;
  members?: SpaceBotMember[];
  activeMembers?: SpaceBotActiveMember[];
  sharedGroups?: SpaceBotSharedGroup[];
};

export function isSpaceBotGroup(bot: Pick<SpaceBot, "id" | "kind" | "isGroup" | "description">): boolean {
  return (
    bot.kind === "group" ||
    Boolean(bot.isGroup) ||
    bot.id.startsWith("grp_") ||
    bot.description === "Bot group"
  );
}

const PILL_SPRING = {
  type: "spring" as const,
  stiffness: 480,
  damping: 34,
  mass: 0.68,
};

const AVATAR_SPRING = {
  type: "spring" as const,
  stiffness: 520,
  damping: 26,
  mass: 0.6,
};

export function SpaceBotInbox({
  space,
  selected,
  preferred,
  selectedMood,
  open,
  onBotsLoaded,
  onGroupsLoaded,
  onCanManageLoaded,
  createWithBotId,
  onClearCreateWithBot,
  refreshNonce = 0,
  mobileAccount,
}: {
  mobileAccount: ReactNode;
  space: string;
  selected: string | null;
  preferred?: string | null;
  selectedMood: Mood;
  open: (target: SpaceBot, options?: { auto?: boolean }) => Promise<void>;
  onBotsLoaded?: (bots: SpaceBot[]) => void;
  onGroupsLoaded?: (groups: SpaceBot[]) => void;
  onCanManageLoaded?: (canManage: boolean) => void;
  createWithBotId?: string | null;
  onClearCreateWithBot?: () => void;
  refreshNonce?: number;
}) {
  const prefersReducedMotion = useReducedMotion();
  const activity = useBotInboxActivity(space);
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const [bots, setBots] = useState<SpaceBot[] | null>(null);
  const [groups, setGroups] = useState<SpaceBot[]>([]);
  const [opening, setOpening] = useState<string | null>(null);
  const [clickedPulse, setClickedPulse] = useState<Record<string, number>>({});
  const [canManage, setCanManage] = useState(false);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [members, setMembers] = useState<string[]>([]);
  const [error, setError] = useState("");

  const selectedRef = useRef(selected);
  selectedRef.current = selected;
  const preferredRef = useRef(preferred);
  preferredRef.current = preferred;
  const openRef = useRef(open);
  openRef.current = open;
  const onBotsLoadedRef = useRef(onBotsLoaded);
  onBotsLoadedRef.current = onBotsLoaded;
  const onGroupsLoadedRef = useRef(onGroupsLoaded);
  onGroupsLoadedRef.current = onGroupsLoaded;
  const onCanManageLoadedRef = useRef(onCanManageLoaded);
  onCanManageLoadedRef.current = onCanManageLoaded;
  const autoOpenedRef = useRef(false);

  useEffect(() => {
    if (!createWithBotId) return;
    setError("");
    setMembers((prev) => (prev.includes(createWithBotId) ? prev : [createWithBotId]));
    setCreating(true);
    onClearCreateWithBot?.();
  }, [createWithBotId, onClearCreateWithBot]);

  useEffect(() => {
    autoOpenedRef.current = false;
  }, [space]);

  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      pending = true;
      try {
        const result = await api<{
          bots: SpaceBot[];
          groups?: SpaceBot[];
          canManage: boolean;
        }>(
          `/api/zakurabot/bots?spaceId=${encodeURIComponent(space)}`,
          { cacheTtlMs: false, signal: controller.signal },
        );
        if (!controller.signal.aborted) {
          const rawBots = result.bots.filter((bot) => bot.spaceId === space);
          const realBots = rawBots.filter((bot) => !isSpaceBotGroup(bot));
          const legacyInlineGroups = rawBots.filter((bot) => isSpaceBotGroup(bot));
          const scopedGroups = [
            ...(result.groups ?? []).filter((g) => g.spaceId === space),
            ...legacyInlineGroups,
          ].map((g) => ({ ...g, kind: "group" as const, isGroup: true }));
          setBots(realBots);
          setGroups(scopedGroups);
          // Only sync REAL bots up into agents state — never pollute agents with group rooms!
          onBotsLoadedRef.current?.(realBots);
          onGroupsLoadedRef.current?.(scopedGroups);
          setCanManage(result.canManage);
          onCanManageLoadedRef.current?.(result.canManage);
          setError("");
          if (!autoOpenedRef.current) {
            autoOpenedRef.current = true;
            const allConversations = [...scopedGroups, ...realBots];
            const alreadySelected =
              selectedRef.current &&
              allConversations.some((item) => item.id === selectedRef.current);
            if (!alreadySelected) {
              const target =
                (preferredRef.current
                  ? allConversations.find((item) => item.id === preferredRef.current)
                  : undefined) ?? realBots[0] ?? scopedGroups[0];
              if (target) {
                void openRef.current(target, { auto: true }).catch((cause) => {
                  if (!controller.signal.aborted)
                    setError(
                      cause instanceof Error ? cause.message : String(cause),
                    );
                });
              }
            }
          }
        }
      } catch (cause) {
        if (!controller.signal.aborted)
          setError(cause instanceof Error ? cause.message : String(cause));
      } finally {
        pending = false;
      }
    }
    void refresh();
    const timer = window.setInterval(refresh, 10000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [space, refreshNonce]);

  const groupableBots = bots ?? [];
  const qLower = query.toLocaleLowerCase();
  const filteredGroups = groups.filter(
    (g) =>
      g.name.toLocaleLowerCase().includes(qLower) ||
      (g.members ?? []).some((m) => m.name.toLocaleLowerCase().includes(qLower)),
  );
  const filteredDirectBots =
    bots?.filter((bot) => bot.name.toLocaleLowerCase().includes(qLower)) ?? [];
  const totalMatches = filteredGroups.length + filteredDirectBots.length;

  return (
    <div
      className="min-h-0 flex-1 overflow-auto px-2 py-1"
      aria-label="当前 Space 的 Bots"
    >
      <div className="flex items-center justify-end gap-2 px-2 py-3 md:justify-between">
        <div className="mr-auto md:hidden">{mobileAccount}</div>
        <span className="mr-auto hidden font-semibold md:inline md:text-sm">
          消息
        </span>
        <motion.button
          type="button"
          aria-label="搜索 Bot"
          aria-expanded={searching}
          whileTap={prefersReducedMotion ? undefined : { scale: 0.88 }}
          whileHover={prefersReducedMotion ? undefined : { scale: 1.05 }}
          transition={AVATAR_SPRING}
          className={cn("bot-round", searching && "bg-accent text-foreground")}
          onClick={() => {
            setSearching(!searching);
            setQuery("");
          }}
        >
          <Search size={20} />
        </motion.button>
        {canManage && groupableBots.length >= 2 && (
          <motion.button
            type="button"
            aria-label="发起群聊"
            whileTap={prefersReducedMotion ? undefined : { scale: 0.88 }}
            whileHover={
              prefersReducedMotion ? undefined : { scale: 1.05, rotate: 90 }
            }
            transition={AVATAR_SPRING}
            className="bot-round"
            onClick={() => {
              setError("");
              setCreating(true);
            }}
          >
            <Plus size={22} />
          </motion.button>
        )}
      </div>

      <AnimatePresence initial={false}>
        {searching && (
          <motion.div
            key="bot-search-bar"
            initial={
              prefersReducedMotion
                ? { opacity: 0 }
                : { height: 0, opacity: 0, y: -6 }
            }
            animate={
              prefersReducedMotion
                ? { opacity: 1 }
                : { height: "auto", opacity: 1, y: 0 }
            }
            exit={
              prefersReducedMotion
                ? { opacity: 0 }
                : { height: 0, opacity: 0, y: -6 }
            }
            transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
            className="overflow-hidden"
          >
            <input
              autoFocus
              aria-label="搜索 Bot 名称"
              placeholder="搜索"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="mb-2 w-full rounded-xl bg-muted px-3 py-2 text-base outline-none focus-visible:ring-2 focus-visible:ring-ring/50 md:text-sm"
            />
          </motion.div>
        )}
      </AnimatePresence>

      <Dialog
        open={creating}
        onOpenChange={(value) => {
          if (!opening) setCreating(value);
        }}
      >
        <DialogContent className="max-h-[min(88dvh,calc(var(--vv-height,100dvh)-2rem))] overflow-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle>发起群聊</DialogTitle>
            <DialogDescription>
              选择当前 Space 中的 2–8 位成员
            </DialogDescription>
          </DialogHeader>
          <form
            className="grid min-h-0 gap-2.5"
            onSubmit={async (event) => {
              event.preventDefault();
              setOpening("group");
              try {
                const group = await api<{
                  id: string;
                  name: string;
                  kind?: "group";
                  description?: string;
                  members?: SpaceBotMember[];
                }>(
                  "/api/zakurabot/groups",
                  { method: "POST", json: { spaceId: space, name, members } },
                );
                const selectedMembers =
                  group.members ??
                  groupableBots.filter((item) => members.includes(item.id));
                const createdGroup: SpaceBot = {
                  ...group,
                  kind: "group",
                  isGroup: true,
                  spaceId: space,
                  spaceName: bots?.[0]?.spaceName || "",
                  description:
                    group.description ||
                    selectedMembers.map((m) => m.name).join("、"),
                  members: selectedMembers,
                };
                setGroups((rows) => {
                  const next = [
                    createdGroup,
                    ...rows.filter((row) => row.id !== createdGroup.id),
                  ];
                  onGroupsLoadedRef.current?.(next);
                  return next;
                });
                setCreating(false);
                setMembers([]);
                setName("");
                await open(createdGroup);
              } catch (cause) {
                setError(
                  cause instanceof Error ? cause.message : String(cause),
                );
              } finally {
                setOpening(null);
              }
            }}
          >
            <Input
              aria-label="群聊名称"
              placeholder="群聊名称"
              maxLength={100}
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
            <span className="mt-1 text-xs text-muted-foreground">
              已选 {members.length} / 8
            </span>
            <div className="max-h-64 space-y-1 overflow-y-auto">
              {groupableBots.map((bot) => (
                <label
                  key={bot.id}
                  className="flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-2.5 text-sm transition-colors hover:bg-hover"
                >
                  <Checkbox
                    checked={members.includes(bot.id)}
                    disabled={
                      !members.includes(bot.id) && members.length >= 8
                    }
                    onCheckedChange={(checked) =>
                      setMembers(
                        checked
                          ? [...members, bot.id]
                          : members.filter((id) => id !== bot.id),
                      )
                    }
                  />
                  <BotAvatar
                    name={bot.name}
                    url={bot.avatarUrl}
                    color={bot.avatarColor}
                    shape={bot.avatarShape}
                  />
                  {bot.name}
                </label>
              ))}
            </div>
            {error && (
              <p role="alert" className="text-xs text-destructive">
                {error}
              </p>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={opening !== null}
                onClick={() => setCreating(false)}
              >
                取消
              </Button>
              <Button
                type="submit"
                disabled={
                  opening !== null || members.length < 2 || !name.trim()
                }
              >
                创建群聊
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {error && !creating && (
        <p role="alert" className="px-2 py-3 text-sm text-destructive">
          {error}
        </p>
      )}
      {!error && !bots?.length && groups.length === 0 && (
        <p role="status" className="px-2 py-3 text-sm text-muted-foreground">
          {bots ? "这个 Space 还没有 Bot" : "正在载入会话…"}
        </p>
      )}
      {!!query && bots && totalMatches === 0 && (
        <p role="status" className="px-3 text-sm text-muted-foreground">
          没有匹配的群聊或 Bot
        </p>
      )}

      {!creating && totalMatches > 0 && (
        <LayoutGroup id={`bot-inbox:${space}`}>
          <div className="space-y-3">
            {[
              ...(filteredGroups.length > 0
                ? [{ key: "groups", label: `群聊 (${filteredGroups.length})`, items: filteredGroups }]
                : []),
              ...(filteredDirectBots.length > 0
                ? [{ key: "direct", label: groups.length > 0 ? `私聊 (${filteredDirectBots.length})` : "", items: filteredDirectBots }]
                : []),
            ].map((section) => (
              <div key={section.key} className="space-y-0.5">
                {section.label ? (
                  <div className="px-2.5 pb-0.5 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground/80">
                    {section.label}
                  </div>
                ) : null}
                {section.items.map((bot, idx) => {
                  const isSelected = selected === bot.id;
                  const isOpening = opening === bot.id;
                  const highlightTarget =
                    opening !== null && opening !== "group"
                      ? opening === bot.id
                      : isSelected;
                  const isGroupRow = isSpaceBotGroup(bot);
                  const mood =
                    isSelected && selectedMood !== "idle"
                      ? selectedMood
                      : activity
                        ? (activity[bot.id] ?? "idle")
                        : bot.status === "busy"
                          ? "working"
                          : "idle";
                  const activeNames =
                    isGroupRow && bot.activeMembers && bot.activeMembers.length > 0
                      ? bot.activeMembers.map((m) => m.name).join("、")
                      : "";
                  const subtitle =
                    mood === "idle" || mood === "sending"
                      ? bot.preview || bot.description
                      : activeNames
                        ? `${activeNames} ${labels[mood]}`
                        : labels[mood];
                  const pulseCount = clickedPulse[bot.id] ?? 0;
                  const sharedGroupCount = !isGroupRow ? (bot.sharedGroups?.length ?? 0) : 0;

                  return (
                    <motion.button
                      layout={prefersReducedMotion ? false : "position"}
                      initial={
                        prefersReducedMotion
                          ? false
                          : { opacity: 0, y: 6 }
                      }
                      animate={{ opacity: 1, y: 0 }}
                      transition={{
                        opacity: {
                          duration: 0.16,
                          delay: Math.min(idx * 0.025, 0.15),
                        },
                        y: {
                          duration: 0.2,
                          delay: Math.min(idx * 0.025, 0.15),
                          ease: [0.32, 0.72, 0, 1],
                        },
                        layout: PILL_SPRING,
                      }}
                      whileTap={
                        prefersReducedMotion ? undefined : { scale: 0.975 }
                      }
                      type="button"
                      key={bot.id}
                      disabled={opening !== null}
                      aria-busy={isOpening}
                      aria-pressed={isSelected}
                      className={cn(
                        "group relative flex min-h-20 w-full items-center gap-4 overflow-hidden rounded-xl px-3 py-2 text-left transition-colors duration-150 md:min-h-[58px] md:gap-[9px] md:px-2.5",
                        !highlightTarget && "hover:bg-muted/60",
                      )}
                      onClick={async () => {
                        autoOpenedRef.current = true;
                        setClickedPulse((prev) => ({
                          ...prev,
                          [bot.id]: (prev[bot.id] ?? 0) + 1,
                        }));
                        setOpening(bot.id);
                        try {
                          await open(bot);
                        } catch (cause) {
                          setError(
                            cause instanceof Error ? cause.message : String(cause),
                          );
                        } finally {
                          setOpening(null);
                        }
                      }}
                    >
                      {highlightTarget ? (
                        <motion.span
                          layoutId="bot-inbox-selected-pill"
                          aria-hidden="true"
                          transition={
                            prefersReducedMotion ? { duration: 0.01 } : PILL_SPRING
                          }
                          className="pointer-events-none absolute inset-0 rounded-xl bg-muted shadow-surface-1"
                        />
                      ) : null}

                      <motion.span
                        key={`avatar:${bot.id}:${pulseCount}`}
                        initial={
                          prefersReducedMotion || pulseCount === 0
                            ? false
                            : { scale: 0.86, rotate: -6 }
                        }
                        animate={
                          isOpening && !prefersReducedMotion
                            ? { scale: [1, 1.07, 1], rotate: 0 }
                            : { scale: highlightTarget ? 1.03 : 1, rotate: 0 }
                        }
                        transition={
                          isOpening && !prefersReducedMotion
                            ? { duration: 0.7, repeat: Infinity, ease: "easeInOut" }
                            : AVATAR_SPRING
                        }
                        className="relative z-[1] inline-flex shrink-0 items-center justify-center transition-transform duration-150 group-hover:scale-[1.04]"
                      >
                        {isGroupRow && bot.members && bot.members.length >= 2 && mood === "idle" ? (
                          <span className="relative inline-flex size-11 items-center justify-center md:size-[34px]">
                            <span className="absolute left-0 top-0">
                              <AgentCharacter
                                mood="idle"
                                name={bot.members[0]!.name}
                                color={bot.members[0]!.avatarColor}
                                shape={bot.members[0]!.avatarShape}
                                className="size-7 md:size-[22px]"
                                svgClassName="size-7 md:size-[22px]"
                              />
                            </span>
                            <span className="absolute bottom-0 right-0 rounded-full ring-2 ring-background">
                              <AgentCharacter
                                mood="idle"
                                name={bot.members[1]!.name}
                                color={bot.members[1]!.avatarColor}
                                shape={bot.members[1]!.avatarShape}
                                className="size-7 md:size-[22px]"
                                svgClassName="size-7 md:size-[22px]"
                              />
                            </span>
                          </span>
                        ) : bot.avatarUrl && mood === "idle" ? (
                          <BotAvatar
                            name={bot.name}
                            color={bot.avatarColor}
                            url={bot.avatarUrl}
                            shape={bot.avatarShape}
                            className="size-11 md:size-[34px]"
                          />
                        ) : (
                          <AgentCharacter
                            mood={mood}
                            name={bot.name}
                            color={bot.avatarColor}
                            shape={bot.avatarShape}
                            className="size-11 md:size-[34px]"
                            svgClassName="size-11 md:size-9"
                          />
                        )}
                      </motion.span>

                      <span className="relative z-[1] min-w-0 flex-1">
                        <span className="flex items-center gap-1.5">
                          <span
                            className={cn(
                              "block min-w-0 flex-1 truncate text-[17px] font-medium transition-transform duration-150 md:text-[13px]",
                              highlightTarget && "md:translate-x-0.5",
                            )}
                          >
                            {bot.name}
                          </span>
                          {isGroupRow && bot.members && bot.members.length > 0 ? (
                            <span className="shrink-0 rounded-md bg-background/70 px-1.5 py-0.5 text-[10px] text-muted-foreground">
                              {bot.members.length}人
                            </span>
                          ) : sharedGroupCount > 0 ? (
                            <span
                              title={`共同参与 ${sharedGroupCount} 个群聊`}
                              className="shrink-0 rounded-md bg-background/70 px-1.5 py-0.5 text-[10px] text-muted-foreground"
                            >
                              共{sharedGroupCount}群
                            </span>
                          ) : null}
                        </span>
                        <AnimatePresence mode="wait" initial={false}>
                          {subtitle ? (
                            <motion.span
                              key={
                                mood === "idle" || mood === "sending"
                                  ? `preview:${subtitle}`
                                  : `mood:${mood}`
                              }
                              initial={
                                prefersReducedMotion
                                  ? false
                                  : { opacity: 0, y: 3 }
                              }
                              animate={{ opacity: 1, y: 0 }}
                              exit={
                                prefersReducedMotion
                                  ? undefined
                                  : { opacity: 0, y: -3 }
                              }
                              transition={{ duration: 0.14 }}
                              className="mt-1 block truncate text-[15px] text-muted-foreground md:text-xs"
                            >
                              {subtitle}
                            </motion.span>
                          ) : null}
                        </AnimatePresence>
                      </span>
                    </motion.button>
                  );
                })}
              </div>
            ))}
          </div>
        </LayoutGroup>
      )}
    </div>
  );
}
