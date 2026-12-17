"use client";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import {
  AnimatePresence,
  motion,
  useReducedMotion,
  type Variants,
} from "framer-motion";
import {
  Bot,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  Route,
} from "lucide-react";
import type { AgentListItem } from "@/lib/agents";
import { gatewaySpaceId } from "@/lib/cloud-agent";
import { cn } from "@/lib/utils";

export interface SwitcherSpaceOption {
  id: string;
  name: string;
}

export interface SpaceAgentSwitcherProps {
  spaces: ReadonlyArray<SwitcherSpaceOption>;
  agents: ReadonlyArray<AgentListItem>;
  currentSpaceId: string | null;
  currentAgentId: string | null;
  isBotTab?: boolean;
  variant?: "sidebar" | "header";
  /** Optional override label for header trigger (e.g. "Agent · Project"). */
  headerLabel?: string;
  /** Lazily fetch agents for a Space when not yet loaded; returns that Space's agents. */
  onEnsureSpaceAgents: (spaceId: string) => Promise<AgentListItem[]>;
  /** Called when the user picks an Agent or `gateway:<spaceId>` inside a Space. */
  onSelectTarget: (spaceId: string, targetAgentId: string) => void;
  /** Called when the user picks the Bot mode item inside a Space submenu. */
  onSelectBot: (spaceId: string) => void;
  className?: string;
}

function isBotGroupItem(item: AgentListItem): boolean {
  return (
    Array.isArray(item.config?.botGroupMembers) ||
    item.description === "Bot group"
  );
}

// 1px border + 6px (`p-1.5`) padding on both Layer 1 and Layer 2 gives exact 1:1 row alignment
const ROW_INSET = 7;
const VIEWPORT_GAP = 8;
const TRIGGER_OFFSET = 6;
const MIN_POPUP_WIDTH = 248;
const MAX_POPUP_WIDTH = 296;

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

const POPOVER_SPRING = {
  type: "spring" as const,
  stiffness: 520,
  damping: 36,
  mass: 0.7,
};

interface Layer1Coords {
  left: number;
  top?: number;
  bottom?: number;
  width: number;
  originY: "top" | "bottom";
}

interface Layer2State {
  spaceId: string;
  left: number;
  top: number;
  width: number;
  maxBodyHeight: number;
}

export function SpaceAgentSwitcher({
  spaces,
  agents,
  currentSpaceId,
  currentAgentId,
  isBotTab = false,
  variant = "sidebar",
  headerLabel,
  onEnsureSpaceAgents,
  onSelectTarget,
  onSelectBot,
  className,
}: SpaceAgentSwitcherProps) {
  const prefersReducedMotion = useReducedMotion();
  const [mounted, setMounted] = useState(false);
  useEffect(() => {
    setMounted(true);
  }, []);

  const [open, setOpen] = useState(false);
  const [layer1Pos, setLayer1Pos] = useState<Layer1Coords | null>(null);
  const [layer2, setLayer2] = useState<Layer2State | null>(null);
  const [loadingSpaceId, setLoadingSpaceId] = useState<string | null>(null);

  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const layer1Ref = useRef<HTMLDivElement | null>(null);
  const rowRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const loadedSpacesRef = useRef<Set<string>>(new Set());
  const requestSeqRef = useRef(0);

  useEffect(() => {
    for (const item of agents) {
      if (
        item.spaceId &&
        !item.id.startsWith("gateway:") &&
        !isBotGroupItem(item)
      ) {
        loadedSpacesRef.current.add(item.spaceId);
      }
    }
  }, [agents]);

  const computeTriggerAnchor = useCallback((): Layer1Coords | null => {
    const el = triggerRef.current;
    if (!el || typeof window === "undefined") return null;
    const rect = el.getBoundingClientRect();
    const desiredWidth =
      variant === "sidebar"
        ? Math.min(
            MAX_POPUP_WIDTH,
            Math.max(MIN_POPUP_WIDTH, Math.round(rect.width)),
          )
        : 264;
    const width = Math.min(desiredWidth, window.innerWidth - VIEWPORT_GAP * 2);
    const left = Math.min(
      Math.max(VIEWPORT_GAP, Math.round(rect.left)),
      Math.max(VIEWPORT_GAP, window.innerWidth - width - VIEWPORT_GAP),
    );

    const estHeight = Math.min(340, spaces.length * 42 + 44);
    const belowSpace =
      window.innerHeight - rect.bottom - TRIGGER_OFFSET - VIEWPORT_GAP;
    if (belowSpace < Math.min(estHeight, 180) && rect.top > belowSpace) {
      return {
        left,
        bottom: Math.max(
          VIEWPORT_GAP,
          Math.round(window.innerHeight - rect.top + TRIGGER_OFFSET),
        ),
        width,
        originY: "bottom",
      };
    }
    return {
      left,
      top: Math.round(rect.bottom + TRIGGER_OFFSET),
      width,
      originY: "top",
    };
  }, [spaces.length, variant]);

  const closeAll = useCallback(() => {
    setOpen(false);
  }, []);

  const closeSecondary = useCallback(() => {
    setLayer2(null);
  }, []);

  const ensureSpaceLoaded = useCallback(
    (spaceId: string) => {
      if (!loadedSpacesRef.current.has(spaceId)) {
        const seq = ++requestSeqRef.current;
        setLoadingSpaceId(spaceId);
        void onEnsureSpaceAgents(spaceId)
          .then(() => {
            loadedSpacesRef.current.add(spaceId);
          })
          .finally(() => {
            if (requestSeqRef.current === seq) {
              setLoadingSpaceId(null);
            }
          });
      }
    },
    [onEnsureSpaceAgents],
  );

  const handleToggleOpen = useCallback(() => {
    if (open) {
      closeAll();
      return;
    }
    const pos = computeTriggerAnchor();
    if (!pos) return;
    setLayer1Pos(pos);
    setLayer2(null);
    if (isBotTab) {
      const targetId = currentSpaceId ?? spaces[0]?.id;
      if (targetId) ensureSpaceLoaded(targetId);
    }
    setOpen(true);
  }, [open, closeAll, computeTriggerAnchor, isBotTab, currentSpaceId, spaces, ensureSpaceLoaded]);

  const openSecondaryForSpace = useCallback(
    (spaceId: string) => {
      const l1El = layer1Ref.current;
      const rowEl = rowRefs.current.get(spaceId);
      if (!l1El || !rowEl || !layer1Pos || typeof window === "undefined") {
        return;
      }

      const l1Rect = l1El.getBoundingClientRect();
      const rowRect = rowEl.getBoundingClientRect();

      // Normalize against any in-flight spring scale/translation on Layer 1
      // so fast clicks still land Layer 2 on the exact settled row coordinate.
      const currentScale =
        l1Rect.width > 0 ? l1Rect.width / layer1Pos.width : 1;
      const relativeRowTop =
        (rowRect.top - l1Rect.top) / (currentScale || 1);
      const baseL1Top =
        layer1Pos.originY === "top" && layer1Pos.top !== undefined
          ? layer1Pos.top
          : l1Rect.top;
      const settledRowTop = baseL1Top + relativeRowTop;

      let top = Math.round(settledRowTop - ROW_INSET);
      const minRequiredRoom = 216;
      if (window.innerHeight - top - VIEWPORT_GAP < minRequiredRoom) {
        top = Math.max(
          VIEWPORT_GAP,
          window.innerHeight - minRequiredRoom - VIEWPORT_GAP,
        );
      }
      const maxBodyHeight = Math.max(
        140,
        Math.min(360, window.innerHeight - top - 58 - VIEWPORT_GAP),
      );

      setLayer2({
        spaceId,
        left: layer1Pos.left,
        top,
        width: layer1Pos.width,
        maxBodyHeight,
      });

      ensureSpaceLoaded(spaceId);
    },
    [layer1Pos, ensureSpaceLoaded],
  );

  // Re-anchor smoothly if viewport resizes while open.
  useEffect(() => {
    if (!open) return;
    function onResize() {
      const next = computeTriggerAnchor();
      if (next) setLayer1Pos(next);
      setLayer2(null);
    }
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [open, computeTriggerAnchor]);

  // Escape closes Layer 2 first, then Layer 1.
  useEffect(() => {
    if (!open) return;
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        if (layer2) {
          setLayer2(null);
        } else {
          closeAll();
        }
      }
    }
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [open, layer2, closeAll]);

  const currentSpace = useMemo(
    () => spaces.find((s) => s.id === currentSpaceId) ?? spaces[0] ?? null,
    [spaces, currentSpaceId],
  );

  const lockToCurrentSpace = Boolean(isBotTab && currentSpace);

  const isCurrentGateway = Boolean(
    currentAgentId && gatewaySpaceId(currentAgentId),
  );

  const currentAgent = useMemo(
    () =>
      currentAgentId
        ? agents.find((a) => a.id === currentAgentId) ?? null
        : null,
    [agents, currentAgentId],
  );

  const activeSpace = useMemo(
    () =>
      lockToCurrentSpace
        ? currentSpace
        : layer2
          ? spaces.find((s) => s.id === layer2.spaceId) ?? null
          : null,
    [lockToCurrentSpace, currentSpace, spaces, layer2],
  );

  const activeSpaceAgents = useMemo(
    () =>
      activeSpace
        ? agents.filter(
            (a) =>
              a.spaceId === activeSpace.id &&
              !a.id.startsWith("gateway:") &&
              !isBotGroupItem(a),
          )
        : [],
    [agents, activeSpace],
  );

  const handlePickTarget = useCallback(
    (spaceId: string, targetId: string) => {
      onSelectTarget(spaceId, targetId);
      closeAll();
    },
    [onSelectTarget, closeAll],
  );

  const handlePickBot = useCallback(
    (spaceId: string) => {
      onSelectBot(spaceId);
      closeAll();
    },
    [onSelectBot, closeAll],
  );

  const primaryTitle = isBotTab
    ? "Bot"
    : isCurrentGateway
      ? "AI Gateway"
      : currentAgent?.name ?? "选择 Agent";

  const secondarySubtitle = isBotTab
    ? "切换当前空间角色"
    : (currentSpace?.name ?? "选择空间");

  const resolvedHeaderLabel =
    headerLabel || (isBotTab ? "Bot" : primaryTitle);

  const avatarInitial =
    (currentAgent?.name ?? currentSpace?.name ?? "A")
      .trim()
      .slice(0, 1)
      .toUpperCase() || "A";

  const openTransition = prefersReducedMotion
    ? { duration: 0.01 }
    : POPOVER_SPRING;
  const closeTransition = prefersReducedMotion
    ? { duration: 0.01 }
    : { duration: 0.16, ease: FLUID_EASE };

  const layer2CardVariants = useMemo<Variants>(
    () =>
      prefersReducedMotion
        ? {
            closed: {
              opacity: 0,
              pointerEvents: "none",
              transition: { duration: 0.01 },
            },
            open: {
              opacity: 1,
              pointerEvents: "auto",
              transition: { duration: 0.01 },
            },
          }
        : {
            closed: {
              opacity: 0,
              scale: 0.985,
              pointerEvents: "none",
              transition: {
                opacity: { duration: 0.13, delay: 0.06, ease: FLUID_EASE },
                scale: { duration: 0.18, ease: FLUID_EASE },
              },
            },
            open: {
              opacity: 1,
              scale: 1,
              pointerEvents: "auto",
              transition: {
                opacity: { duration: 0.12, ease: FLUID_EASE },
                scale: POPOVER_SPRING,
              },
            },
          },
    [prefersReducedMotion],
  );

  const layer2ArrowVariants = useMemo<Variants>(
    () =>
      prefersReducedMotion
        ? {
            closed: { rotate: 0, transition: { duration: 0.01 } },
            open: { rotate: 90, transition: { duration: 0.01 } },
          }
        : {
            closed: {
              rotate: 0,
              transition: { duration: 0.18, ease: FLUID_EASE },
            },
            open: {
              rotate: 90,
              transition: POPOVER_SPRING,
            },
          },
    [prefersReducedMotion],
  );

  const layer2BodyVariants = useMemo<Variants>(
    () =>
      prefersReducedMotion
        ? {
            closed: { height: 0, opacity: 0, transition: { duration: 0.01 } },
            open: {
              height: "auto",
              opacity: 1,
              transition: { duration: 0.01 },
            },
          }
        : {
            closed: {
              height: 0,
              opacity: 0,
              transition: {
                height: { duration: 0.2, ease: FLUID_EASE },
                opacity: { duration: 0.12, ease: FLUID_EASE },
              },
            },
            open: {
              height: "auto",
              opacity: 1,
              transition: {
                height: { duration: 0.24, ease: FLUID_EASE },
                opacity: { duration: 0.18, delay: 0.03, ease: FLUID_EASE },
              },
            },
          },
    [prefersReducedMotion],
  );

  const layer2ContentVariants = useMemo<Variants>(
    () =>
      prefersReducedMotion
        ? {
            closed: { y: 0, transition: { duration: 0.01 } },
            open: { y: 0, transition: { duration: 0.01 } },
          }
        : {
            closed: {
              y: -6,
              transition: { duration: 0.18, ease: FLUID_EASE },
            },
            open: {
              y: 0,
              transition: { duration: 0.24, ease: FLUID_EASE },
            },
          },
    [prefersReducedMotion],
  );

  return (
    <>
      {variant === "header" ? (
        <button
          ref={triggerRef}
          type="button"
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={handleToggleOpen}
          title="切换 Space、Agent 与 Bot"
          className={cn(
            "group inline-flex min-w-0 items-center gap-1 rounded-lg px-2 py-1 text-sm text-foreground/90",
            "transition-colors duration-150 ease-fluid hover:bg-hover hover:text-foreground",
            "focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none",
            open && "bg-hover text-foreground",
            className,
          )}
        >
          <span className="min-w-0 truncate">
            {resolvedHeaderLabel}
          </span>
          <ChevronDown
            className={cn(
              "size-3.5 shrink-0 text-muted-foreground transition-transform duration-200 ease-fluid group-hover:text-foreground",
              open && "rotate-180 text-foreground",
            )}
          />
        </button>
      ) : (
        <button
          ref={triggerRef}
          type="button"
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-label="切换 Space、Agent 与 Bot"
          onClick={handleToggleOpen}
          className={cn(
            "group flex w-full min-w-0 items-center gap-2.5 rounded-xl bg-card px-2.5 py-2 text-left shadow-surface-2",
            "transition-[background-color,box-shadow,transform] duration-150 ease-fluid",
            "hover:bg-hover active:scale-[0.99] focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none",
            open && "bg-hover",
            className,
          )}
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted text-xs font-medium text-foreground">
            {isBotTab ? (
              <Bot className="size-3.5 text-muted-foreground" />
            ) : isCurrentGateway ? (
              <Route className="size-3.5 text-muted-foreground" />
            ) : (
              avatarInitial
            )}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-sm font-medium leading-tight text-foreground">
              {primaryTitle}
            </span>
            <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">
              {secondarySubtitle}
            </span>
          </span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground transition-colors group-hover:text-foreground" />
        </button>
      )}

      {mounted
        ? createPortal(
            <AnimatePresence onExitComplete={() => setLayer2(null)}>
              {open && layer1Pos ? (
                <motion.div
                  key="switcher-portal-root"
                  initial={{ opacity: 1 }}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0, transition: closeTransition }}
                  className={cn(
                    "fixed inset-0 z-[70]",
                    !open && "pointer-events-none",
                  )}
                >
                  {/* Transparent click-away layer so the popover floats cleanly in place */}
                  <div
                    aria-hidden="true"
                    onClick={closeAll}
                    className="fixed inset-0"
                  />

                  {/* Layer 1: Primary Floating Popover Anchored at Click Position */}
                  {lockToCurrentSpace && activeSpace ? (
                    <motion.div
                      ref={layer1Ref}
                      role="dialog"
                      aria-label="切换当前空间角色与网关"
                      initial={{
                        opacity: 0,
                        scale: 0.96,
                        y: layer1Pos.originY === "top" ? -6 : 6,
                      }}
                      animate={{
                        opacity: 1,
                        scale: 1,
                        y: 0,
                      }}
                      exit={{
                        opacity: 0,
                        scale: 0.96,
                        y: layer1Pos.originY === "top" ? -5 : 5,
                        transition: closeTransition,
                      }}
                      transition={openTransition}
                      style={{
                        position: "fixed",
                        left: layer1Pos.left,
                        ...(layer1Pos.originY === "top"
                          ? { top: layer1Pos.top }
                          : { bottom: layer1Pos.bottom }),
                        width: layer1Pos.width,
                        transformOrigin:
                          layer1Pos.originY === "top"
                            ? "top left"
                            : "bottom left",
                      }}
                      className="z-[71] overflow-hidden rounded-2xl border border-border/80 bg-popover p-1.5 text-popover-foreground shadow-surface-5"
                    >
                      <div className="scrollbar-subtle max-h-[min(56vh,340px)] space-y-0.5 overflow-y-auto">
                        <div className="px-2.5 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground">
                          Agents
                        </div>
                        {loadingSpaceId === activeSpace.id &&
                        activeSpaceAgents.length === 0 ? (
                          <div className="space-y-1 px-1 py-1">
                            <div className="h-9 animate-pulse rounded-xl bg-muted/60" />
                            <div className="h-9 animate-pulse rounded-xl bg-muted/40" />
                          </div>
                        ) : activeSpaceAgents.length === 0 ? (
                          <div className="px-2.5 py-2 text-xs text-muted-foreground">
                            暂无 Agent
                          </div>
                        ) : (
                          activeSpaceAgents.map((item) => {
                            const selected =
                              !isBotTab && currentAgentId === item.id;
                            const initial =
                              item.name.trim().slice(0, 1).toUpperCase() || "A";
                            return (
                              <button
                                key={item.id}
                                type="button"
                                aria-pressed={selected}
                                onClick={() =>
                                  handlePickTarget(activeSpace.id, item.id)
                                }
                                className={cn(
                                  "flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left",
                                  "transition-colors duration-150 ease-fluid",
                                  selected
                                    ? "bg-selected/45 text-foreground"
                                    : "text-foreground/90 hover:bg-hover",
                                )}
                              >
                                <span className="flex min-w-0 items-center gap-2.5">
                                  <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-[11px] font-medium text-foreground">
                                    {initial}
                                  </span>
                                  <span className="min-w-0">
                                    <span className="block truncate text-sm font-medium leading-snug">
                                      {item.name}
                                    </span>
                                    {item.description ? (
                                      <span className="block truncate text-xs text-muted-foreground">
                                        {item.description}
                                      </span>
                                    ) : null}
                                  </span>
                                </span>
                                {selected ? (
                                  <Check className="size-3.5 shrink-0 text-foreground" />
                                ) : null}
                              </button>
                            );
                          })
                        )}

                        <div className="mx-2 my-1 border-t border-border/60" />

                        <button
                          type="button"
                          aria-pressed={true}
                          onClick={() => handlePickBot(activeSpace.id)}
                          className="flex w-full items-center justify-between gap-2 rounded-xl bg-selected/45 px-2.5 py-2 text-left text-foreground transition-colors duration-150 ease-fluid"
                        >
                          <span className="flex min-w-0 items-center gap-2.5">
                            <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                              <Bot className="size-3.5" />
                            </span>
                            <span className="min-w-0">
                              <span className="block truncate text-sm font-medium leading-snug">
                                Bot
                              </span>
                              <span className="block truncate text-xs text-muted-foreground">
                                空间 Bot 与群聊对话
                              </span>
                            </span>
                          </span>
                          <Check className="size-3.5 shrink-0 text-foreground" />
                        </button>

                        <button
                          type="button"
                          aria-pressed={false}
                          onClick={() =>
                            handlePickTarget(
                              activeSpace.id,
                              `gateway:${activeSpace.id}`,
                            )
                          }
                          className="flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left text-foreground/90 transition-colors duration-150 ease-fluid hover:bg-hover"
                        >
                          <span className="flex min-w-0 items-center gap-2.5">
                            <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                              <Route className="size-3.5" />
                            </span>
                            <span className="min-w-0">
                              <span className="block truncate text-sm font-medium leading-snug">
                                AI Gateway
                              </span>
                              <span className="block truncate text-xs text-muted-foreground">
                                外部客户端网关对话
                              </span>
                            </span>
                          </span>
                        </button>
                      </div>
                    </motion.div>
                  ) : (
                    <>
                  <motion.div
                    ref={layer1Ref}
                    role="dialog"
                    aria-label="选择 Space"
                    initial={{
                      opacity: 0,
                      scale: 0.96,
                      y: layer1Pos.originY === "top" ? -6 : 6,
                    }}
                    animate={{
                      opacity: 1,
                      scale: 1,
                      y: 0,
                    }}
                    exit={{
                      opacity: 0,
                      scale: 0.96,
                      y: layer1Pos.originY === "top" ? -5 : 5,
                      transition: closeTransition,
                    }}
                    transition={openTransition}
                    style={{
                      position: "fixed",
                      left: layer1Pos.left,
                      ...(layer1Pos.originY === "top"
                        ? { top: layer1Pos.top }
                        : { bottom: layer1Pos.bottom }),
                      width: layer1Pos.width,
                      transformOrigin:
                        layer1Pos.originY === "top"
                          ? "top left"
                          : "bottom left",
                    }}
                    className="z-[71] overflow-hidden rounded-2xl border border-border/80 bg-popover p-1.5 text-popover-foreground shadow-surface-5"
                  >
                    <div className="px-2.5 pt-1 pb-1 text-[11px] font-medium text-muted-foreground">
                      Spaces
                    </div>

                    <div
                      onScroll={() => {
                        if (layer2) closeSecondary();
                      }}
                      className="scrollbar-subtle max-h-[min(52vh,300px)] space-y-0.5 overflow-y-auto"
                    >
                      {spaces.length === 0 ? (
                        <div className="px-2.5 py-3 text-xs text-muted-foreground">
                          暂无可用 Space
                        </div>
                      ) : (
                        spaces.map((space) => {
                          const isCurrent = space.id === currentSpaceId;
                          const isExpanded = layer2?.spaceId === space.id;
                          const initial =
                            space.name.trim().slice(0, 1).toUpperCase() || "S";
                          return (
                            <button
                              key={space.id}
                              ref={(el) => {
                                if (el) rowRefs.current.set(space.id, el);
                                else rowRefs.current.delete(space.id);
                              }}
                              type="button"
                              aria-expanded={isExpanded}
                              onClick={(e) => {
                                e.stopPropagation();
                                if (isExpanded) {
                                  closeSecondary();
                                } else {
                                  openSecondaryForSpace(space.id);
                                }
                              }}
                              className={cn(
                                "group flex h-10 w-full items-center justify-between gap-2.5 rounded-xl px-2.5 text-left",
                                "transition-colors duration-150 ease-fluid",
                                isCurrent
                                  ? "bg-muted/65 text-foreground"
                                  : "text-foreground/90 hover:bg-hover",
                              )}
                            >
                              <span className="flex min-w-0 items-center gap-2.5">
                                <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-[11px] font-medium text-foreground/85">
                                  {initial}
                                </span>
                                <span className="truncate text-sm font-medium">
                                  {space.name}
                                </span>
                                {isCurrent ? (
                                  <span
                                    aria-label="当前空间"
                                    className="size-1.5 shrink-0 rounded-full bg-foreground/55"
                                  />
                                ) : null}
                              </span>

                              <ChevronRight
                                className={cn(
                                  "size-4 shrink-0 text-muted-foreground transition-transform duration-200 ease-fluid",
                                  "group-hover:translate-x-0.5 group-hover:text-foreground",
                                  isExpanded && "rotate-90 text-foreground",
                                )}
                              />
                            </button>
                          );
                        })
                      )}
                    </div>

                    {/* Opaque internal depth scrim so Layer 1 recedes cleanly without background text bleed-through */}
                    <div
                      aria-hidden="true"
                      className={cn(
                        "pointer-events-none absolute inset-0 rounded-2xl bg-background/45 transition-opacity duration-200 ease-fluid dark:bg-black/35",
                        activeSpace ? "opacity-100" : "opacity-0",
                      )}
                    />
                  </motion.div>

                  {/* Layer 2: Secondary Floating Popover Aligned Directly Over Clicked Space Row */}
                  <AnimatePresence>
                    {layer2 && activeSpace ? (
                      <motion.div
                        key={activeSpace.id}
                        role="dialog"
                        aria-label={`${activeSpace.name} 角色、Bot 与网关`}
                        variants={layer2CardVariants}
                        initial="closed"
                        animate="open"
                        exit="closed"
                        style={{
                          position: "fixed",
                          left: layer2.left,
                          top: layer2.top,
                          width: layer2.width,
                          transformOrigin: "top center",
                        }}
                        className="z-[72] rounded-2xl border border-border bg-popover p-1.5 text-popover-foreground shadow-surface-6"
                      >
                        {/* Top Item: 1:1 Aligned Space Name + State Directional Arrow (Click to close Layer 2) */}
                        <button
                          type="button"
                          aria-expanded="true"
                          onClick={closeSecondary}
                          title="收起并选择其他 Space"
                          className="group flex h-10 w-full items-center justify-between gap-2.5 rounded-xl bg-muted/75 px-2.5 text-left transition-colors duration-150 ease-fluid hover:bg-muted"
                        >
                          <span className="flex min-w-0 items-center gap-2.5">
                            <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-background text-[11px] font-medium text-foreground shadow-surface-1">
                              {activeSpace.name
                                .trim()
                                .slice(0, 1)
                                .toUpperCase() || "S"}
                            </span>
                            <span className="truncate text-sm font-medium text-foreground">
                              {activeSpace.name}
                            </span>
                            {activeSpace.id === currentSpaceId ? (
                              <span
                                aria-label="当前空间"
                                className="size-1.5 shrink-0 rounded-full bg-foreground/55"
                              />
                            ) : null}
                          </span>

                          <motion.span
                            variants={layer2ArrowVariants}
                            className="inline-flex shrink-0 items-center justify-center text-foreground"
                          >
                            <ChevronRight className="size-4" />
                          </motion.span>
                        </button>

                        {/* Smoothly Unrolling Agents & AI Gateway Drawer */}
                        <motion.div
                          variants={layer2BodyVariants}
                          className="overflow-hidden"
                        >
                          <motion.div
                            variants={layer2ContentVariants}
                            style={{ maxHeight: layer2.maxBodyHeight }}
                            className="scrollbar-subtle mt-1 space-y-0.5 overflow-y-auto border-t border-border/60 pt-1"
                          >
                            <div className="px-2.5 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground">
                              Agents
                            </div>

                            {loadingSpaceId === activeSpace.id &&
                            activeSpaceAgents.length === 0 ? (
                              <div className="space-y-1 px-1 py-1">
                                <div className="h-9 animate-pulse rounded-xl bg-muted/60" />
                                <div className="h-9 animate-pulse rounded-xl bg-muted/40" />
                              </div>
                            ) : activeSpaceAgents.length === 0 ? (
                              <div className="px-2.5 py-2 text-xs text-muted-foreground">
                                暂无 Agent
                              </div>
                            ) : (
                              activeSpaceAgents.map((item) => {
                                const selected =
                                  !isBotTab && currentAgentId === item.id;
                                const initial =
                                  item.name.trim().slice(0, 1).toUpperCase() ||
                                  "A";
                                return (
                                  <button
                                    key={item.id}
                                    type="button"
                                    aria-pressed={selected}
                                    onClick={() =>
                                      handlePickTarget(activeSpace.id, item.id)
                                    }
                                    className={cn(
                                      "flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left",
                                      "transition-colors duration-150 ease-fluid",
                                      selected
                                        ? "bg-selected/45 text-foreground"
                                        : "text-foreground/90 hover:bg-hover",
                                    )}
                                  >
                                    <span className="flex min-w-0 items-center gap-2.5">
                                      <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-[11px] font-medium text-foreground">
                                        {initial}
                                      </span>
                                      <span className="min-w-0">
                                        <span className="block truncate text-sm font-medium leading-snug">
                                          {item.name}
                                        </span>
                                        {item.description ? (
                                          <span className="block truncate text-xs text-muted-foreground">
                                            {item.description}
                                          </span>
                                        ) : null}
                                      </span>
                                    </span>
                                    {selected ? (
                                      <Check className="size-3.5 shrink-0 text-foreground" />
                                    ) : null}
                                  </button>
                                );
                              })
                            )}

                            <div className="mx-2 my-1 border-t border-border/60" />

                            {(() => {
                              const botSelected =
                                isBotTab &&
                                activeSpace.id ===
                                  (currentSpaceId ?? currentSpace?.id ?? null);
                              return (
                                <button
                                  type="button"
                                  aria-pressed={botSelected}
                                  onClick={() => handlePickBot(activeSpace.id)}
                                  className={cn(
                                    "flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left",
                                    "transition-colors duration-150 ease-fluid",
                                    botSelected
                                      ? "bg-selected/45 text-foreground"
                                      : "text-foreground/90 hover:bg-hover",
                                  )}
                                >
                                  <span className="flex min-w-0 items-center gap-2.5">
                                    <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                                      <Bot className="size-3.5" />
                                    </span>
                                    <span className="min-w-0">
                                      <span className="block truncate text-sm font-medium leading-snug">
                                        Bot
                                      </span>
                                      <span className="block truncate text-xs text-muted-foreground">
                                        空间 Bot 与群聊对话
                                      </span>
                                    </span>
                                  </span>
                                  {botSelected ? (
                                    <Check className="size-3.5 shrink-0 text-foreground" />
                                  ) : null}
                                </button>
                              );
                            })()}

                            {(() => {
                              const gatewayId = `gateway:${activeSpace.id}`;
                              const gatewaySelected =
                                !isBotTab && currentAgentId === gatewayId;
                              return (
                                <button
                                  type="button"
                                  aria-pressed={gatewaySelected}
                                  onClick={() =>
                                    handlePickTarget(activeSpace.id, gatewayId)
                                  }
                                  className={cn(
                                    "flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left",
                                    "transition-colors duration-150 ease-fluid",
                                    gatewaySelected
                                      ? "bg-selected/45 text-foreground"
                                      : "text-foreground/90 hover:bg-hover",
                                  )}
                                >
                                  <span className="flex min-w-0 items-center gap-2.5">
                                    <span className="flex size-6 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                                      <Route className="size-3.5" />
                                    </span>
                                    <span className="min-w-0">
                                      <span className="block truncate text-sm font-medium leading-snug">
                                        AI Gateway
                                      </span>
                                      <span className="block truncate text-xs text-muted-foreground">
                                        外部客户端网关对话
                                      </span>
                                    </span>
                                  </span>
                                  {gatewaySelected ? (
                                    <Check className="size-3.5 shrink-0 text-foreground" />
                                  ) : null}
                                </button>
                              );
                            })()}
                          </motion.div>
                        </motion.div>
                      </motion.div>
                    ) : null}
                  </AnimatePresence>
                    </>
                  )}
                </motion.div>
              ) : null}
            </AnimatePresence>,
            document.body,
          )
        : null}
    </>
  );
}
