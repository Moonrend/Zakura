"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Terminal as WTermTerminal, useTerminal } from "@wterm/react";
import "@wterm/dom/css";
import { ExternalLink, Maximize2, Minimize2, RotateCcw, Unplug, X } from "lucide-react";
import { acpAdapterLoginBootScript } from "@zakura/shared";
import { api } from "@/lib/api";
import { safeConnectionText } from "@/lib/connection-text";
import { cancelAcpTerminalTicket } from "@/lib/acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, classifyAcpAuthError } from "@/lib/acp-auth-errors";
import { workspaceSocketUrl } from "@/lib/workspace-socket-url";
import { createTerminalOutput, piLoginInput, terminalHref } from "@/lib/terminal-links";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Tooltip } from "@/components/ui/tooltip";
import type { WorkspaceTerminalDialogProps, WorkspaceTerminalEmbedProps } from "./workspace-terminal-dialog";
import styles from "./workspace-terminal.module.css";

type State = "idle" | "connecting" | "connected" | "error" | "closed";
type Ticket = { url: string; ticket: string };

function runtimeSocketUrl(url: string): string {
  return workspaceSocketUrl(url, window.location.href);
}

type TerminalSessionOptions = Pick<
  WorkspaceTerminalDialogProps,
  "agentId" | "request" | "loginMode" | "ticketPath" | "ticketBody" | "ticketJson" | "onExit" | "describeError"
> & {
  /** Connects while true (the dialog is open, the embedded terminal is mounted). */
  open: boolean;
};

/**
 * The terminal connection shared by the dialog and the embedded panel: one
 * ticket, one socket, output into a WTerm, resize and input back. Mounting it
 * once and keeping it mounted keeps the shell; unmounting closes it.
 */
function useWorkspaceTerminalSession({
  agentId = "",
  open,
  request,
  loginMode,
  ticketPath,
  ticketBody,
  ticketJson,
  onExit,
  describeError,
}: TerminalSessionOptions) {
  const describeErrorRef = useRef(describeError);
  describeErrorRef.current = describeError;
  const { ref, write, focus } = useTerminal();
  const [ready, setReady] = useState(false);
  const [loginHref, setLoginHref] = useState<string>();
  const outputRef = useRef<ReturnType<typeof createTerminalOutput> | null>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const sizeRef = useRef({ cols: 80, rows: 24 });
  const resizeTimer = useRef<number | undefined>(undefined);
  const generationRef = useRef(0);
  const onExitRef = useRef(onExit);
  onExitRef.current = onExit;
  const ticketMethodId = ticketBody?.methodId;
  // Serialized so a new object with the same content doesn't reconnect.
  const ticketJsonText = ticketJson ? JSON.stringify(ticketJson) : "";
  // An issued ACP auth ticket holds the profile lock until it attaches or its
  // TTL ends. Track it so closing/reconnecting releases the lock right away.
  const pendingTicketRef = useRef<{ path: string; ticket: string } | null>(null);
  const releasePendingTicket = useCallback(() => {
    const pending = pendingTicketRef.current;
    pendingTicketRef.current = null;
    if (pending) void cancelAcpTerminalTicket(pending.path, pending.ticket).catch(() => {});
  }, []);
  const [state, setState] = useState<State>("idle");
  const [detail, setDetail] = useState("正在连接…");
  // The server's own text behind a generic login error, for a tooltip only.
  const [detailTip, setDetailTip] = useState<string>();
  const profileId = request?.profileId;

  function resize(cols: number, rows: number) {
    sizeRef.current = { cols, rows };
    // WTerm fits locally every frame. Each remote resize costs a Runner RPC.
    window.clearTimeout(resizeTimer.current);
    const socket = socketRef.current;
    if (socket?.readyState !== WebSocket.OPEN) return;
    resizeTimer.current = window.setTimeout(() => {
      if (socketRef.current === socket && socket.readyState === WebSocket.OPEN) {
        socket.send(JSON.stringify({ type: "resize", cols, rows }));
      }
    }, 60);
  }

  const sendInput = useCallback((data: string) => {
    const socket = socketRef.current;
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: "input", data }));
    }
  }, []);

  const disconnect = useCallback((next: State = "closed") => {
    generationRef.current += 1;
    window.clearTimeout(resizeTimer.current);
    outputRef.current?.dispose();
    setLoginHref(undefined);
    releasePendingTicket();
    const socket = socketRef.current;
    socketRef.current = null;
    if (socket && socket.readyState < WebSocket.CLOSING) socket.close(1000, "client closed");
    setState(next);
    setDetail(next === "closed" ? "会话已关闭" : "连接已断开");
  }, [releasePendingTicket]);

  const connect = useCallback(async () => {
    disconnect("idle");
    if (outputRef.current) {
      outputRef.current.reset();
      outputRef.current = null;
    }
    const generation = generationRef.current;
    setState("connecting");
    setDetail("正在连接…");
    setDetailTip(undefined);
    try {
      // An ACP login must land *inside that adapter's container*: the CLI and
      // the credential volume live there, and the workspace container has
      // neither. Passing the profile id routes the bridge to a docker exec in
      // the adapter; omitting it keeps the plain workspace shell. A dedicated
      // computer supplies its own ticket endpoint instead.
      const path = ticketPath
        ? ticketPath
        : profileId
          ? `/api/agents/${encodeURIComponent(agentId)}/terminal-ticket?adapterId=${encodeURIComponent(profileId)}`
          : `/api/agents/${encodeURIComponent(agentId)}/terminal-ticket`;
      const ticket = await api<Ticket>(path, {
        method: "POST",
        timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS,
        ...(ticketMethodId ? { json: { methodId: ticketMethodId } } : ticketJsonText ? { json: JSON.parse(ticketJsonText) as Record<string, unknown> } : {}),
      });
      // Only ACP session auth tickets (methodId) support explicit release.
      const cancellable = ticketPath && ticketMethodId ? { path: ticketPath, ticket: ticket.ticket } : null;
      if (generation !== generationRef.current) {
        if (cancellable) void cancelAcpTerminalTicket(cancellable.path, cancellable.ticket).catch(() => {});
        return;
      }
      pendingTicketRef.current = cancellable;
      const socket = new WebSocket(runtimeSocketUrl(ticket.url));
      socketRef.current = socket;
      const output = createTerminalOutput(write, loginMode ? setLoginHref : undefined);
      outputRef.current = output;
      let reportedExit = false;
      let interactiveInput: ReturnType<typeof piLoginInput> | undefined;
      socket.onopen = () => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        // The upgrade consumed the ticket; the server bridge now owns the lock.
        pendingTicketRef.current = null;
        setDetail("正在启动终端…");
        socket.send(JSON.stringify({ type: "resize", ...sizeRef.current }));
      };
      socket.onmessage = (event) => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        // `code` is the exit code of exit frames; error frames carry theirs in `errorCode`.
        let message: { type?: string; data?: string; message?: string; errorCode?: string; command?: string; code?: number | null; autoBoot?: boolean; interactiveLogin?: string };
        try {
          message = JSON.parse(String(event.data));
        } catch {
          output.push(String(event.data));
          return;
        }
        if (message.type === "ready") {
          setState("connected");
          const boot = profileId && !ticketMethodId && message.autoBoot !== false ? acpAdapterLoginBootScript(profileId) : null;
          setDetail(boot ? `正在运行 ${boot.display}` : "已连接");
          socket.send(JSON.stringify({ type: "resize", ...sizeRef.current }));
          focus();
          // The adapter already has HOME set to its credential volume.
          if (!ticketMethodId && (message.interactiveLogin === "pi" || boot?.initialInput?.trim() === "/login")) {
            interactiveInput = piLoginInput(sendInput);
          }
          if (boot) sendInput(`${boot.commandLine}\n`);
        } else if (message.type === "output" && message.data) {
          output.push(message.data);
          interactiveInput?.(message.data);
        } else if (message.type === "reset") {
          // The server only asks for a reset if its bounded raw PTY backlog
          // rolled over while this browser was disconnected or stalled.
          output.reset();
        } else if (message.type === "error") {
          setState("error");
          if (message.message || message.errorCode) {
            const failure = classifyAcpAuthError({ message: message.message ?? "", body: { code: message.errorCode } });
            setDetail(failure.message);
            setDetailTip(failure.detail);
          } else {
            setDetail("终端连接失败");
          }
        } else if (message.type === "exit" && !reportedExit) {
          output.flush();
          reportedExit = true;
          const code = typeof message.code === "number" && Number.isInteger(message.code) ? message.code : null;
          setState("closed");
          setDetail(code === null ? "终端已退出，未收到退出状态" : `终端已退出（退出码 ${code}）`);
          onExitRef.current?.(code);
        }
      };
      socket.onerror = () => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        releasePendingTicket();
        setState("error");
        setDetail("无法连接到服务器");
      };
      socket.onclose = (event) => {
        if (socketRef.current !== socket) return;
        socketRef.current = null;
        output.flush();
        releasePendingTicket();
        setState((current) => (current === "error" ? current : "closed"));
        if (event.reason) setDetail(event.reason);
        if (!reportedExit) {
          reportedExit = true;
          onExitRef.current?.(null);
        }
      };
    } catch (error) {
      if (generation !== generationRef.current) return;
      releasePendingTicket();
      setState("error");
      if (ticketMethodId) {
        const failure = classifyAcpAuthError(error);
        setDetail(failure.message);
        setDetailTip(failure.detail);
      } else if (describeErrorRef.current) {
        setDetail(describeErrorRef.current(error));
        setDetailTip(classifyAcpAuthError(error).detail);
      } else {
        setDetail(error instanceof Error ? error.message : String(error));
      }
    }
  }, [agentId, disconnect, focus, loginMode, profileId, releasePendingTicket, sendInput, ticketJsonText, ticketMethodId, ticketPath, write]);

  useEffect(() => {
    // Wait for the portal and the WASM core before requesting a single-use ticket.
    if (!open || !ready) return;
    void connect();
    return () => disconnect("idle");
  }, [connect, disconnect, open, ready]);

  function handleConnection() {
    if (state === "connected") return disconnect();
    if (ready) void connect();
    else setState("idle");
  }

  function resolveLink(event: { target: EventTarget }) {
    const link = (event.target as Element).closest<HTMLAnchorElement>("a.term-link");
    if (link && outputRef.current) {
      const href = outputRef.current.resolve(link.href);
      if (href !== link.href) link.href = href;
    }
    return link;
  }

  return {
    ref, focus, ready, setReady, state, setState, detail, detailTip, setDetail, loginHref,
    sizeRef, sendInput, resize, handleConnection, resolveLink,
    connected: state === "connected",
    connecting: state === "connecting" || state === "idle",
  };
}

type TerminalSession = ReturnType<typeof useWorkspaceTerminalSession>;

/** The WTerm surface of a session; fills its parent and fits itself on resize. */
function TerminalSurface({ session, className }: { session: TerminalSession; className?: string }) {
  const { ref, ready, state, sizeRef, setReady, setState, setDetail, sendInput, resize, resolveLink } = session;
  if (!ready && state === "error") return null;
  return (
    <WTermTerminal
      ref={ref}
      autoResize
      cursorBlink
      onReady={(terminal) => {
        terminal.fit();
        sizeRef.current = { cols: terminal.cols, rows: terminal.rows };
        setReady(true);
      }}
      onError={() => { setState("error"); setDetail("终端初始化失败，请重试"); }}
      onData={sendInput}
      onResize={resize}
      onPointerOverCapture={resolveLink}
      onFocusCapture={resolveLink}
      onContextMenuCapture={resolveLink}
      onClickCapture={(event) => {
        const link = resolveLink(event);
        if (!link) return;
        // Keep native target/rel and keyboard activation. WTerm otherwise cancels unmodified clicks.
        event.stopPropagation();
        if (!terminalHref(link.href) || (event.detail > 0 && window.getSelection()?.isCollapsed === false)) event.preventDefault();
      }}
      className={cn(styles.terminal, "min-h-0 w-full min-w-0 flex-1", className)}
      aria-label="终端"
    />
  );
}

/**
 * A terminal embedded in a page region (the chat side panel). Connects on
 * mount, keeps the shell while mounted, and offers 重连 when it ends.
 */
export function WorkspaceTerminalEmbedInner({ className, ...options }: WorkspaceTerminalEmbedProps) {
  const session = useWorkspaceTerminalSession({ ...options, open: true });
  const { state, detail, detailTip, connected, connecting, handleConnection } = session;
  return (
    <div className={cn("flex min-h-0 flex-col", className)}>
      <div className="flex shrink-0 items-center gap-2 border-b border-border px-3 py-1.5">
        <span
          role="status"
          title={detailTip ?? detail}
          className={cn("min-w-0 flex-1 truncate text-caption", state === "error" ? "text-destructive" : "text-muted-foreground")}
        >
          {detail}
        </span>
        <Button
          variant="ghost"
          size="compact"
          leadingIcon={connected ? Unplug : RotateCcw}
          loading={connecting}
          onClick={handleConnection}
        >
          {connected ? "断开" : "重连"}
        </Button>
      </div>
      <div
        className="flex min-h-0 flex-1 bg-[#121317]"
        onKeyDown={(event) => {
          // Full-screen terminal applications need Escape themselves.
          if (event.key === "Escape") event.stopPropagation();
        }}
      >
        <TerminalSurface session={session} />
      </div>
    </div>
  );
}

export function WorkspaceTerminalDialogInner({ onOpenChange, ...props }: WorkspaceTerminalDialogProps) {
  const session = useWorkspaceTerminalSession(props);
  const { state, detail, detailTip, loginHref, connected, connecting, handleConnection, focus } = session;
  const request = props.request;
  const open = props.open;
  const [expanded, setExpanded] = useState(false);
  const toggleLabel = expanded ? "退出全屏" : "全屏";
  const actionLabel = connected ? "断开" : "重连";
  const loginError = props.loginMode && state === "error";

  return (
    <Dialog open={open} onOpenChange={onOpenChange} disablePointerDismissal>
      <DialogContent
        size="xl"
        showCloseButton={false}
        className={cn(
          "flex flex-col gap-0 overflow-hidden p-0",
          expanded ? "h-[calc(100dvh-2rem)] max-w-[calc(100vw-2rem)]" : "h-[min(40rem,calc(100dvh-2rem))]",
        )}
      >
        <header className="flex shrink-0 items-center gap-2 border-b border-border py-2.5 pr-2.5 pl-4">
          <div className="min-w-0 flex-1">
            <DialogTitle className="truncate text-subtitle font-medium">
              {props.loginMode ? "终端登录" : "终端"}
              {request?.profileName ? <span className="ml-2 font-normal text-muted-foreground">{request.profileName}</span> : null}
            </DialogTitle>
            <DialogDescription
              role="status"
              title={loginError ? undefined : safeConnectionText(detailTip ?? detail)}
              className={cn(
                "mt-0.5 text-caption",
                state === "error" ? "max-h-24 overflow-y-auto wrap-anywhere text-destructive" : "truncate",
              )}
            >
              {loginError ? "登录未完成" : safeConnectionText(detail)}
            </DialogDescription>
          </div>
          {!loginError && <Button
            variant="ghost"
            size="compact"
            leadingIcon={connected ? Unplug : RotateCcw}
            loading={connecting}
            onClick={handleConnection}
          >
            {actionLabel}
          </Button>}
          <Tooltip content={toggleLabel}>
            <Button
              variant="ghost"
              size="icon-compact"
              className="hidden md:inline-flex"
              aria-label={toggleLabel}
              aria-pressed={expanded}
              onClick={() => { setExpanded(value => !value); focus(); }}
            >
              {expanded ? <Minimize2 /> : <Maximize2 />}
            </Button>
          </Tooltip>
          <Tooltip content="关闭终端">
            <DialogClose render={<Button variant="ghost" size="icon-compact" aria-label="关闭终端"><X /></Button>} />
          </Tooltip>
        </header>
        {loginHref && connected && <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-body">
          <span className="min-w-0 wrap-anywhere">前往 <bdi dir="ltr">{new URL(loginHref).hostname}</bdi> 完成授权</span>
          <Button trailingIcon={ExternalLink} render={<a href={loginHref} target="_blank" rel="noopener noreferrer" />}>打开授权页</Button>
        </div>}
        {loginError && <div className="flex flex-col items-start gap-3 overflow-y-auto p-4 text-body">
          <p role="alert" className="wrap-anywhere">{safeConnectionText(detail)}</p>
          {detailTip && <details className="min-w-0 max-w-full text-muted-foreground">
            <summary className="cursor-pointer">错误详情</summary>
            <pre className="mt-2 max-h-32 overflow-auto text-caption whitespace-pre-wrap wrap-anywhere">{safeConnectionText(detailTip)}</pre>
          </details>}
          <Button onClick={handleConnection}>重新连接终端</Button>
        </div>}
        <div
          className="flex min-h-0 flex-1 bg-[#121317]"
          onKeyDown={(event) => {
            // Full-screen terminal applications need Escape themselves; the
            // dialog closes on an Escape that reaches the document.
            if (event.key === "Escape") event.stopPropagation();
          }}
        >
        <TerminalSurface session={session} />
        </div>
      </DialogContent>
    </Dialog>
  );
}
