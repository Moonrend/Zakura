"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Terminal as WTermTerminal, useTerminal } from "@wterm/react";
import "@wterm/dom/css";
import { ExternalLink, Loader2, Maximize2, Minimize2, RotateCcw, Unplug, X } from "lucide-react";
import { acpAdapterLoginBootScript } from "@zakura/shared";
import { api } from "@/lib/api";
import { cancelAcpTerminalTicket } from "@/lib/acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, describeAcpAuthError } from "@/lib/acp-auth-errors";
import { workspaceSocketUrl } from "@/lib/workspace-socket-url";
import { createTerminalOutput, terminalHref } from "@/lib/terminal-links";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet";
import type { WorkspaceTerminalDialogProps } from "./workspace-terminal-dialog";
import styles from "./workspace-terminal.module.css";

type State = "idle" | "connecting" | "connected" | "error" | "closed";
type Ticket = { url: string; ticket: string };

function runtimeSocketUrl(url: string): string {
  return workspaceSocketUrl(url, window.location.href);
}

export function WorkspaceTerminalDialogInner({
  agentId = "",
  open,
  request,
  loginWindow,
  ticketPath,
  ticketBody,
  onExit,
  onOpenChange,
}: WorkspaceTerminalDialogProps) {
  const { ref, write, focus } = useTerminal();
  const [expanded, setExpanded] = useState(false);
  const [ready, setReady] = useState(false);
  const [loginHref, setLoginHref] = useState<string>();
  const outputRef = useRef<ReturnType<typeof createTerminalOutput> | null>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const sizeRef = useRef({ cols: 80, rows: 24 });
  const resizeTimer = useRef<number | undefined>(undefined);
  const generationRef = useRef(0);
  const bootTimerRef = useRef<number | null>(null);
  const onExitRef = useRef(onExit);
  onExitRef.current = onExit;
  const ticketMethodId = ticketBody?.methodId;
  // An issued ACP auth ticket holds the profile lock until it attaches or its
  // TTL ends. Track it so closing/reconnecting releases the lock right away.
  const pendingTicketRef = useRef<{ path: string; ticket: string } | null>(null);
  const releasePendingTicket = useCallback(() => {
    const pending = pendingTicketRef.current;
    pendingTicketRef.current = null;
    if (pending) void cancelAcpTerminalTicket(pending.path, pending.ticket).catch(() => {});
  }, []);
  const [state, setState] = useState<State>("idle");
  const [detail, setDetail] = useState("等待建立动态会话");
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
    if (bootTimerRef.current !== null) window.clearTimeout(bootTimerRef.current);
    bootTimerRef.current = null;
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
    setDetail("正在向平台申请一次性连接凭据…");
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
        ...(ticketMethodId ? { json: { methodId: ticketMethodId } } : {}),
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
      const output = createTerminalOutput(write, loginWindow && (href => {
        setLoginHref(href);
        loginWindow.navigate(href);
      }));
      outputRef.current = output;
      let reportedExit = false;
      socket.onopen = () => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        // The upgrade consumed the ticket; the server bridge now owns the lock.
        pendingTicketRef.current = null;
        setDetail("凭据已验证，正在启动容器 PTY…");
        socket.send(JSON.stringify({ type: "resize", ...sizeRef.current }));
      };
      socket.onmessage = (event) => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        let message: { type?: string; data?: string; message?: string; command?: string; code?: number | null; autoBoot?: boolean };
        try {
          message = JSON.parse(String(event.data));
        } catch {
          output.push(String(event.data));
          return;
        }
        if (message.type === "ready") {
          setState("connected");
          const boot = profileId && !ticketMethodId && message.autoBoot !== false ? acpAdapterLoginBootScript(profileId) : null;
          setDetail(boot ? `登录命令：${boot.display}` : message.command || "bash -l");
          socket.send(JSON.stringify({ type: "resize", ...sizeRef.current }));
          focus();
          // The adapter already has HOME set to its credential volume.
          if (boot) {
            sendInput(`${boot.commandLine}\n`);
            if (boot.initialInput) {
              bootTimerRef.current = window.setTimeout(() => {
                if (generation === generationRef.current && socketRef.current === socket) sendInput(boot.initialInput!);
                bootTimerRef.current = null;
              }, 1500);
            }
          }
        } else if (message.type === "output" && message.data) {
          output.push(message.data);
        } else if (message.type === "reset") {
          // The server only asks for a reset if its bounded raw PTY backlog
          // rolled over while this browser was disconnected or stalled.
          output.reset();
        } else if (message.type === "error") {
          setState("error");
          setDetail(message.message ? describeAcpAuthError(new Error(message.message)) : "终端连接失败");
        } else if (message.type === "exit" && !reportedExit) {
          output.flush();
          reportedExit = true;
          const code = typeof message.code === "number" && Number.isInteger(message.code) ? message.code : null;
          setState("closed");
          setDetail(code === null ? "PTY 已退出 · 未收到退出状态" : `PTY 已退出 · code ${code}`);
          onExitRef.current?.(code);
        }
      };
      socket.onerror = () => {
        if (generation !== generationRef.current || socketRef.current !== socket) return;
        releasePendingTicket();
        setState("error");
        setDetail("WebSocket 无法连接到 reCloud Server");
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
      setDetail(ticketMethodId ? describeAcpAuthError(error) : error instanceof Error ? error.message : String(error));
    }
  }, [agentId, disconnect, focus, loginWindow, profileId, releasePendingTicket, sendInput, ticketMethodId, ticketPath, write]);

  useEffect(() => {
    // Wait for the portal and the WASM core before requesting a single-use ticket.
    if (!open || !ready) return;
    void connect();
    return () => disconnect("idle");
  }, [connect, disconnect, open, ready]);

  useEffect(() => {
    if (state === "closed" || state === "error") loginWindow?.cancel();
  }, [state, loginWindow]);

  function handleConnection() {
    if (state === "connected") return disconnect();
    loginWindow?.prepare();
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

  const connected = state === "connected";
  const connecting = state === "connecting" || state === "idle";
  const status = connected ? "已连接" : connecting ? "连接中" : state === "error" ? "连接失败" : "已断开";
  const toggleLabel = expanded ? "退出全屏" : "全屏";
  const actionLabel = connected ? "断开" : "重连";

  return (
    <Sheet open={open} onOpenChange={(next, details) => {
      // Full-screen terminal applications need Escape themselves.
      if (details.reason === "escape-key" && ref.current?.instance?.element.contains(document.activeElement)) {
        details.cancel();
        return;
      }
      onOpenChange(next);
    }}>
      <SheetContent
        showCloseButton={false}
        initialFocus={false}
        className={cn(
          "dark max-w-full gap-0 overflow-hidden bg-[#121317] p-0 text-zinc-100 outline-none transition-[width,translate,opacity] data-[side=right]:w-full",
          !expanded && "md:data-[side=right]:w-[clamp(44rem,56vw,64rem)]",
        )}
      >
        <header className="flex shrink-0 items-center gap-1 bg-[#1e2026] px-3 py-2.5 sm:gap-2">
          <Button type="button" variant="ghost" size="icon" className="hidden md:inline-flex"
            aria-label={toggleLabel} title={toggleLabel} aria-pressed={expanded}
            onClick={() => { setExpanded(value => !value); focus(); }}>
            {expanded ? <Minimize2 /> : <Maximize2 />}
          </Button>
          <div className="min-w-0 flex-1">
            <SheetTitle className="truncate text-sm">平台代理终端{request?.profileName ? ` · ${request.profileName}` : ""}</SheetTitle>
            <SheetDescription role="status" title={detail} className={cn("mt-0.5 text-xs text-zinc-400", state === "error" ? "max-h-24 overflow-y-auto wrap-anywhere text-red-300" : "truncate")}>
              {status} · {detail}
            </SheetDescription>
          </div>
          {loginHref && connected && (
            <a href={loginHref} target="_blank" rel="noopener noreferrer" aria-label="打开登录页" title={new URL(loginHref).hostname}
              className="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg px-2 text-xs text-blue-300 hover:bg-white/10 focus-visible:ring-2">
              <ExternalLink className="size-4" /><span className="hidden sm:inline">打开登录页</span>
            </a>
          )}
          {connecting ? <Loader2 className="mx-2 size-4 shrink-0 animate-spin text-zinc-400" /> : (
            <Button type="button" variant="ghost" size="sm" title={actionLabel} aria-label={actionLabel} onClick={handleConnection}>
              {connected ? <Unplug /> : <RotateCcw />}<span className="hidden sm:inline">{actionLabel}</span>
            </Button>
          )}
          <SheetClose render={<Button type="button" variant="ghost" size="icon" />} aria-label="关闭终端" title="关闭终端"><X /></SheetClose>
        </header>
        {(!ready && state === "error") ? null : <WTermTerminal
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
          className={cn(styles.terminal, "min-h-0 w-full min-w-0 flex-1")}
          aria-label="平台代理实时终端"
        />}
      </SheetContent>
    </Sheet>
  );
}
