"use client";

import { useCallback, useEffect, useId, useState, type ReactNode } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { ArrowLeft, Loader2, MonitorOff, Play, SquareTerminal, X } from "lucide-react";
import Link from "next/link";
import { api } from "@/lib/api";
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Tabs, TabsItem } from "@/components/ui/tabs";
import { Tooltip } from "@/components/ui/tooltip";
import { WorkspaceDesktop } from "@/components/workspace-desktop";
import { WorkspaceTerminalEmbed } from "@/components/workspace-terminal-dialog";
import { computerAccessMessage, computerErrorMessage } from "@/lib/session-resources";
import type { ConversationComputer } from "./use-conversation-computer";

/**
 * The side panel beside the conversation: 文件 | 电脑 | 终端. One panel with
 * tabs (no split workbench). It slides in from the right, its left edge
 * resizes it, and its width and last tab are remembered. Tabs stay mounted
 * once opened while the panel is open, so a terminal keeps its shell across
 * tab switches; closing the panel ends them.
 */

export type WorkbenchTab = "files" | "computer" | "terminal";

export const WORKBENCH_LABELS: Record<WorkbenchTab, string> = { files: "文件", computer: "电脑", terminal: "终端" };

const WIDTH_KEY = "zakura.chat.workbench.width";
const TAB_KEY = "zakura.chat.workbench.tab";
export const WORKBENCH_MIN_WIDTH = 320;
const DEFAULT_WIDTH = 480;
/** The card's margin on the right (matches the chat panel's 0.5rem). */
const EDGE = 8;

function maxWidth() {
  return typeof window === "undefined" ? 960 : Math.max(WORKBENCH_MIN_WIDTH, Math.round(window.innerWidth * 0.6));
}
const clampWidth = (w: number) => Math.min(maxWidth(), Math.max(WORKBENCH_MIN_WIDTH, Math.round(w)));

export function readWorkbenchTab(userId: string | null | undefined): WorkbenchTab | null {
  try {
    const value = localStorage.getItem(`${TAB_KEY}:${userId ?? ""}`);
    return value === "files" || value === "computer" || value === "terminal" ? value : null;
  } catch {
    return null;
  }
}

export function writeWorkbenchTab(userId: string | null | undefined, tab: WorkbenchTab) {
  try {
    localStorage.setItem(`${TAB_KEY}:${userId ?? ""}`, tab);
  } catch {
    /* storage may be unavailable */
  }
}

function useWorkbenchWidth() {
  const [width, setWidth] = useState(() => {
    try {
      const stored = Number(localStorage.getItem(WIDTH_KEY));
      return Number.isFinite(stored) && stored > 0 ? clampWidth(stored) : clampWidth(DEFAULT_WIDTH);
    } catch {
      return DEFAULT_WIDTH;
    }
  });
  useEffect(() => {
    const onResize = () => setWidth((w) => clampWidth(w));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  const commit = useCallback((w: number) => {
    try {
      localStorage.setItem(WIDTH_KEY, String(w));
    } catch {
      /* ignore */
    }
  }, []);
  return { width, setWidth, commit };
}

export function WorkbenchPanel({
  open,
  isMobile,
  tabs,
  tab,
  computerSelector,
  targetKey,
  onTabChange,
  onClose,
  renderTab,
}: {
  open: boolean;
  isMobile: boolean;
  /** Tabs available for this conversation, in order. */
  tabs: WorkbenchTab[];
  tab: WorkbenchTab;
  computerSelector: ReactNode;
  targetKey: string;
  onTabChange: (tab: WorkbenchTab) => void;
  onClose: () => void;
  /** Content of one tab; called for every tab opened since the panel opened. */
  renderTab: (tab: WorkbenchTab) => ReactNode;
}) {
  const reduced = useReducedMotion();
  const { width, setWidth, commit } = useWorkbenchWidth();
  const [dragging, setDragging] = useState(false);
  const idPrefix = useId();
  // Tabs opened since the panel opened stay mounted (terminal keeps its shell).
  const [visited, setVisited] = useState<ReadonlySet<WorkbenchTab>>(() => new Set([tab]));
  const [previousTarget, setPreviousTarget] = useState(targetKey);
  if (targetKey !== previousTarget) {
    setPreviousTarget(targetKey);
    setVisited(new Set(open ? [tab] : []));
  } else if (open && !visited.has(tab)) setVisited(new Set(visited).add(tab));
  if (!open && visited.size > 0) setVisited(new Set());

  const header = (
    <div className="flex h-11 shrink-0 items-center gap-1 border-b border-border px-2">
      {isMobile ? (
        <Button size="icon" variant="ghost" aria-label="返回对话" onClick={onClose} className="max-md:size-11">
          <ArrowLeft />
        </Button>
      ) : null}
      {computerSelector}
      <div className="flex-1">
        {tabs.length > 1 ? (
          <Tabs
            size="compact"
            idPrefix={idPrefix}
            selectedIndex={Math.max(0, tabs.indexOf(tab))}
            onSelect={(i) => {
              const next = tabs[i];
              if (next) onTabChange(next);
            }}
          >
            {tabs.map((t, i) => (
              <TabsItem key={t} index={i} label={WORKBENCH_LABELS[t]} />
            ))}
          </Tabs>
        ) : (
          <span className="px-2 text-sm">{WORKBENCH_LABELS[tab]}</span>
        )}
      </div>
      {isMobile ? null : (
        <Tooltip content="关闭面板">
          <Button size="icon-compact" variant="ghost" aria-label="关闭面板" onClick={onClose}>
            <X />
          </Button>
        </Tooltip>
      )}
    </div>
  );

  const body = (
    <div className="relative min-h-0 flex-1">
      {tabs.map((t, i) =>
        visited.has(t) ? (
          <motion.div
            key={t}
            id={`${idPrefix}-panel-${i}`}
            role="tabpanel"
            aria-labelledby={`${idPrefix}-tab-${i}`}
            aria-hidden={t !== tab || undefined}
            inert={t !== tab || undefined}
            className={cn("absolute inset-0 flex min-h-0 flex-col", t !== tab && "pointer-events-none")}
            initial={false}
            animate={{ opacity: t === tab ? 1 : 0 }}
            transition={t === tab ? spring.moderate : spring.moderate.exit}
          >
            {renderTab(t)}
          </motion.div>
        ) : null,
      )}
    </div>
  );

  if (isMobile) {
    return (
      <AnimatePresence>
        {open ? (
          <motion.aside
            key="workbench-sheet"
            aria-label="侧边面板"
            className="fixed inset-x-0 top-[var(--vv-offset-top,0px)] z-50 flex h-[var(--vv-height,100dvh)] flex-col bg-background pb-[var(--vv-safe-bottom,env(safe-area-inset-bottom))]"
            initial={{ x: "100%" }}
            animate={{ x: 0 }}
            exit={{ x: "100%", transition: spring.moderate.exit }}
            transition={spring.moderate}
          >
            {header}
            {body}
          </motion.aside>
        ) : null}
      </AnimatePresence>
    );
  }

  const outer = width + EDGE;
  return (
    <AnimatePresence initial={false}>
      {open ? (
        <motion.div
          key="workbench"
          className="relative shrink-0 self-stretch overflow-hidden"
          initial={{ width: 0 }}
          animate={{ width: outer }}
          exit={{ width: 0, transition: reduced ? { duration: 0 } : spring.moderate.exit }}
          transition={dragging || reduced ? { duration: 0 } : spring.moderate}
        >
          {/* Fixed width, pinned right: as the wrapper widens the card slides in from the right edge. */}
          <aside
            aria-label="侧边面板"
            className="absolute top-2 right-2 bottom-2 flex flex-col overflow-hidden rounded-[0.875rem] bg-background shadow-[0_0_0_1px_var(--border),0_1px_2px_oklch(0_0_0/4%)]"
            style={{ width }}
          >
            {header}
            {body}
          </aside>
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整面板宽度"
            aria-valuemin={WORKBENCH_MIN_WIDTH}
            aria-valuemax={maxWidth()}
            aria-valuenow={width}
            tabIndex={0}
            className="absolute top-2 bottom-2 left-0 z-10 w-2 cursor-col-resize outline-none after:absolute after:inset-y-3 after:left-0.5 after:w-px after:rounded-full after:bg-transparent hover:after:bg-border focus-visible:after:bg-foreground/40"
            onPointerDown={(e) => {
              if (e.button !== 0) return;
              e.preventDefault();
              e.currentTarget.setPointerCapture(e.pointerId);
              setDragging(true);
            }}
            onPointerMove={(e) => {
              if (!dragging) return;
              setWidth(clampWidth(window.innerWidth - e.clientX - EDGE));
            }}
            onPointerUp={(e) => {
              if (!dragging) return;
              e.currentTarget.releasePointerCapture(e.pointerId);
              setDragging(false);
              commit(width);
            }}
            onKeyDown={(e) => {
              if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
              e.preventDefault();
              const next = clampWidth(width + (e.key === "ArrowLeft" ? 24 : -24));
              setWidth(next);
              commit(next);
            }}
          />
          {/* While dragging, a cover keeps the desktop canvas and terminal from taking the pointer. */}
          {dragging ? <div className="fixed inset-0 z-[60] cursor-col-resize" /> : null}
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}

function Centered({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 px-6 text-center text-sm text-muted-foreground">
      {children}
    </div>
  );
}

type KnownComputer = Extract<ConversationComputer, { kind: "server" | "remote" }>;

/** Reasons a member can't fix from here: the tab isn't offered at all. */
const STRUCTURAL_REASONS = new Set(["computer_no_display", "computer_no_terminal", "permission_denied"]);
/** Reasons fixed in the Space settings (runtime device chosen or replaced). */
const SETTINGS_REASONS = new Set(["workspace_not_configured", "workspace_node_missing"]);

/**
 * Whether the 电脑 / 终端 tab is offered for this computer: when it can be
 * opened, or when it can't for a reason worth saying (a missing device, no
 * message sent yet). Structural gaps (no display, no terminal, no right) hide it.
 */
export function workbenchChannelOffered(computer: ConversationComputer, channel: "desktop" | "terminal"): boolean {
  if (computer.kind !== "server" && computer.kind !== "remote") return false;
  const { access } = computer;
  const can = channel === "desktop" ? access.canOpenDesktop : access.canOpenTerminal;
  const reason = channel === "desktop" ? access.desktopReason : access.terminalReason;
  return can || !STRUCTURAL_REASONS.has(reason ?? "");
}

/** One sentence and the one useful action for a channel that can't open. */
function Unavailable({
  computer,
  reason,
  spaceId,
  onOpenTerminal,
}: {
  computer: KnownComputer;
  reason: string | undefined;
  spaceId: string | null;
  onOpenTerminal?: () => void;
}) {
  const settings = SETTINGS_REASONS.has(reason ?? "") && computer.access.canManage && spaceId;
  return (
    <Centered>
      <MonitorOff aria-hidden className="size-5" />
      <span>{computerAccessMessage(reason) || "这台电脑暂时无法使用"}。</span>
      {settings ? (
        <Button size="compact" variant="secondary" render={<Link href={`/dashboard/spaces/${encodeURIComponent(spaceId)}`} />}>
          空间设置
        </Button>
      ) : onOpenTerminal && computer.access.canOpenTerminal ? (
        <Button size="compact" variant="secondary" leadingIcon={SquareTerminal} onClick={onOpenTerminal}>
          打开终端
        </Button>
      ) : null}
    </Centered>
  );
}

function useStartWorkspace(spaceId: string | null, refresh: () => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const start = async () => {
    if (!spaceId || busy) return;
    setBusy(true);
    setError("");
    try {
      await api(`/api/spaces/${encodeURIComponent(spaceId)}/computer/start`, { method: "POST", json: {} });
      refresh();
    } catch (err) {
      setError(computerErrorMessage(err, "启动失败，请重试"));
      refresh();
    } finally {
      setBusy(false);
    }
  };
  return { start, busy, error };
}

/** The workspace isn't running: 启动 when this member may start it, else why not. */
function WorkspaceNotRunning({
  computer,
  spaceId,
  refresh,
}: {
  computer: Extract<ConversationComputer, { kind: "server" }>;
  spaceId: string | null;
  refresh: () => void;
}) {
  const { start, busy, error } = useStartWorkspace(spaceId, refresh);
  // While starting, check again until it runs.
  useEffect(() => {
    if (computer.status !== "starting") return;
    const timer = window.setInterval(refresh, 2000);
    return () => window.clearInterval(timer);
  }, [computer.status, refresh]);
  if (computer.status === "starting") {
    return (
      <Centered>
        <Loader2 aria-hidden className="size-4 animate-spin" />
        <span role="status">工作区正在启动…</span>
      </Centered>
    );
  }
  const { access } = computer;
  if (!access.canStart) {
    return <Unavailable computer={computer} reason={access.startReason} spaceId={spaceId} />;
  }
  return (
    <Centered>
      <MonitorOff aria-hidden className="size-5" />
      <span>{computer.status === "error" ? "工作区启动失败。" : "工作区没有运行。"}</span>
      {computer.lastError && computer.status === "error" ? (
        <span className="max-w-sm text-caption text-destructive wrap-anywhere">{computer.lastError}</span>
      ) : null}
      <Button size="compact" variant="secondary" leadingIcon={Play} loading={busy} onClick={() => void start()}>
        启动
      </Button>
      {error ? <span role="alert" className="text-caption text-destructive">{error}</span> : null}
    </Centered>
  );
}

/** Running, or the state couldn't be read (connect anyway and let the connection say). */
const running = (status: string) => status === "running" || status === "";

export function ComputerDesktopPane({
  computer,
  spaceId,
  sessionId,
  refresh,
  onOpenTerminal,
}: {
  computer: ConversationComputer;
  spaceId: string | null;
  sessionId: string | null;
  refresh: () => void;
  onOpenTerminal: () => void;
}) {
  if (computer.kind === "loading") {
    return <Centered><span role="status">正在确认这段对话的电脑…</span></Centered>;
  }
  if (computer.kind === "none") {
    return <Centered><span>这段对话没有可用的电脑。</span></Centered>;
  }
  if (!computer.access.canOpenDesktop) {
    return <Unavailable computer={computer} reason={computer.access.desktopReason} spaceId={spaceId} onOpenTerminal={onOpenTerminal} />;
  }
  if (computer.kind === "remote" && !spaceId) return <Centered>无法确认这台电脑所在的空间。</Centered>;
  if (computer.kind === "server" && !running(computer.status)) {
    return <WorkspaceNotRunning computer={computer} spaceId={spaceId} refresh={refresh} />;
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col p-2">
      <WorkspaceDesktop
        key={computer.computerId}
        ticketPath={computer.kind === "remote" ? `/api/spaces/${encodeURIComponent(spaceId!)}/computers/${encodeURIComponent(computer.computerId)}/desktop-ticket` : undefined}
        sessionId={computer.kind === "remote" ? sessionId ?? undefined : undefined}
        spaceId={spaceId ?? undefined}
        active
        fill
        describeError={(err) => computerErrorMessage(err, "无法打开桌面")}
      />
    </div>
  );
}

export function ComputerTerminalPane({
  computer,
  spaceId,
  sessionId,
  refresh,
}: {
  computer: ConversationComputer;
  spaceId: string | null;
  sessionId: string | null;
  refresh: () => void;
}) {
  if (computer.kind === "loading") {
    return <Centered><span role="status">正在确认这段对话的电脑…</span></Centered>;
  }
  if (computer.kind === "none" || !spaceId) {
    return <Centered><span>这段对话没有可用的电脑。</span></Centered>;
  }
  if (!computer.access.canOpenTerminal) {
    return <Unavailable computer={computer} reason={computer.access.terminalReason} spaceId={spaceId} />;
  }
  if (computer.kind === "server" && !running(computer.status)) {
    return <WorkspaceNotRunning computer={computer} spaceId={spaceId} refresh={refresh} />;
  }
  return (
    <WorkspaceTerminalEmbed
      // The workspace terminal is the same for every conversation on it; a
      // selected computer's terminal is scoped to its conversation.
      key={computer.kind === "server" ? computer.computerId : `${computer.computerId}/${sessionId ?? ""}`}
      className="min-h-0 flex-1"
      ticketPath={`/api/spaces/${encodeURIComponent(spaceId)}/computers/${encodeURIComponent(computer.computerId)}/terminal-ticket`}
      ticketJson={computer.kind === "remote" && sessionId ? { sessionId } : undefined}
      describeError={(err) => computerErrorMessage(err, "无法打开终端")}
    />
  );
}
