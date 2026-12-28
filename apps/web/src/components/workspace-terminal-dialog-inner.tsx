"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Terminal as WTermTerminal, useTerminal } from "@wterm/react";
import "@wterm/react/css";
import { Loader2, Maximize2, RotateCcw, Unplug } from "lucide-react";
import { acpAdapterLoginBootScript } from "@zakura/shared";
import { api } from "@/lib/api";
import { cancelAcpTerminalTicket } from "@/lib/acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, describeAcpAuthError } from "@/lib/acp-auth-errors";
import { workspaceSocketUrl } from "@/lib/workspace-socket-url";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { WorkspaceTerminalDialogProps } from "./workspace-terminal-dialog";

type State = "idle" | "connecting" | "connected" | "error" | "closed";
type Ticket = { url: string; ticket: string };

function runtimeSocketUrl(url: string): string {
  return workspaceSocketUrl(url, window.location.href);
}

export function WorkspaceTerminalDialogInner({
  agentId = "",
  open,
  request,
  ticketPath,
  ticketBody,
  onExit,
  onOpenChange,
}: WorkspaceTerminalDialogProps) {
  const { ref, write, focus } = useTerminal();
  const socketRef = useRef<WebSocket | null>(null);
  const sizeRef = useRef({ cols: 80, rows: 24 });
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
  // Which boot script applies depends on where the shell lands. A profile id
  // routes the bridge into that adapter's container (HOME already points at
  // the credential volume), so the login must NOT re-export a workspace HOME.
  const bootRef = useRef(request?.profileId ? acpAdapterLoginBootScript(request.profileId) : null);

  useEffect(() => {
    bootRef.current = request?.profileId ? acpAdapterLoginBootScript(request.profileId) : null;
  }, [request?.profileId]);

  const sendInput = useCallback((data: string) => {
    const socket = socketRef.current;
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({ type: "input", data }));
    }
  }, []);

  const disconnect = useCallback((next: State = "closed") => {
    generationRef.current += 1;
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
        : request?.profileId
          ? `/api/agents/${encodeURIComponent(agentId)}/terminal-ticket?adapterId=${encodeURIComponent(request.profileId)}`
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
          write(String(event.data));
          return;
        }
        if (message.type === "ready") {
          setState("connected");
          const boot = ticketMethodId || message.autoBoot === false ? undefined : bootRef.current;
          setDetail(boot ? `登录命令：${boot.display}` : message.command || "bash -l");
          socket.send(JSON.stringify({ type: "resize", ...sizeRef.current }));
          focus();
          // ACP 登录态写入 durable home：先导出与 ACP 运行时一致的 HOME
          // 再启动官方登录命令，否则登录成功 agent 进程也读不到。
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
          write(message.data);
        } else if (message.type === "reset") {
          // The server only asks for a reset if its bounded raw PTY backlog
          // rolled over while this browser was disconnected or stalled.
          write("\x1bc");
        } else if (message.type === "error") {
          setState("error");
          setDetail(message.message ? describeAcpAuthError(new Error(message.message)) : "终端连接失败");
        } else if (message.type === "exit" && !reportedExit) {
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
  }, [agentId, disconnect, focus, releasePendingTicket, request?.profileId, sendInput, ticketMethodId, ticketPath, write]);

  useEffect(() => {
    if (open) void connect();
    else disconnect("idle");
    return () => disconnect("idle");
  }, [connect, disconnect, open]);

  const handleData = useCallback((data: string) => {
    sendInput(data);
  }, [sendInput]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[calc(100vw-1rem)] gap-0 overflow-hidden p-0 sm:max-w-6xl">
        <DialogHeader className="flex-row items-center gap-3 border-b px-4 py-3">
          <div className="min-w-0 flex-1 space-y-1">
            <DialogTitle className="text-sm">平台代理终端{request?.profileName ? ` · ${request.profileName}` : ""}</DialogTitle>
            <DialogDescription className="truncate text-xs">
              {state === "connected" ? "已连接" : state === "connecting" ? "连接中" : state === "error" ? "连接失败" : "已断开"} · {detail}
            </DialogDescription>
          </div>
          {state === "connecting" ? <Loader2 className="size-4 animate-spin text-muted-foreground" /> : null}
          <Button type="button" variant="ghost" size="icon-sm" onClick={() => focus()}>
            <Maximize2 /><span className="sr-only">聚焦终端</span>
          </Button>
          {state === "connected" ? (
            <Button type="button" variant="ghost" size="sm" onClick={() => disconnect()}>
              <Unplug />断开
            </Button>
          ) : (
            <Button type="button" variant="ghost" size="sm" onClick={() => void connect()}>
              <RotateCcw />重连
            </Button>
          )}
        </DialogHeader>
        <div className="min-h-[420px] bg-[#090b0d] p-3 sm:min-h-[620px]">
          <WTermTerminal
            ref={ref}
            wasmUrl="/wterm.wasm"
            autoResize
            cursorBlink
            onData={handleData}
            onResize={(cols, rows) => {
              sizeRef.current = { cols, rows };
              const socket = socketRef.current;
              if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "resize", cols, rows }));
            }}
            className="h-[min(72vh,680px)] w-full rounded-sm bg-[#090b0d]"
            aria-label="平台代理实时终端"
          />
        </div>
      </DialogContent>
    </Dialog>
  );
}
