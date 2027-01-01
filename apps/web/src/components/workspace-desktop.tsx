"use client";

import { useEffect, useRef, useState } from "react";
import { Expand, MonitorOff, RefreshCw, Unplug } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Tooltip, TooltipGroup } from "@/components/ui/tooltip";
import { workspaceSocketUrl } from "@/lib/workspace-socket-url";
import { connectHostDesktop } from "@/lib/host-desktop";

type Ticket = { url: string; ticket: string; vncPassword?: string; hostDesktop?: boolean };

export function WorkspaceDesktop({ agentId, spaceId, ticketPath, sessionId, active, fill = false, idleMessage = "工作区未运行", describeError }: {
  agentId?: string;
  spaceId?: string;
  ticketPath?: string;
  sessionId?: string;
  active: boolean;
  /** Fill the parent's height (a side panel) instead of the fixed settings-page frame. */
  fill?: boolean;
  /** Shown while not active. */
  idleMessage?: string;
  /** Plain sentence for a failed ticket request (coded server errors). */
  describeError?: (error: unknown) => string;
}) {
  const describeRef = useRef(describeError);
  describeRef.current = describeError;
  const path = ticketPath ?? (spaceId
    ? `/api/spaces/${encodeURIComponent(spaceId)}/desktop-ticket`
    : agentId ? `/api/agents/${encodeURIComponent(agentId)}/desktop-ticket` : "");
  const hostRef = useRef<HTMLDivElement>(null);
  const rfbRef = useRef<{ disconnect: () => void } | null>(null);
  const [state, setState] = useState<"idle" | "connecting" | "connected" | "error">("idle");
  const [attempt, setAttempt] = useState(0);
  const [message, setMessage] = useState("等待连接");
  const retries = useRef(0);
  const manualDisconnect = useRef(false);
  useEffect(() => { retries.current = 0; }, [path, active]);

  const reconnect = () => {
    retries.current = 0;
    manualDisconnect.current = false;
    setAttempt((value) => value + 1);
  };

  useEffect(() => {
    if (!active || !path || !hostRef.current) {
      setState("idle");
      setMessage(idleMessage);
      return;
    }
    let disposed = false;
    let retryScheduled = false;
    let rfb: NonNullable<typeof rfbRef.current> | undefined;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;
    const controller = new AbortController();
    manualDisconnect.current = false;
    setState("connecting");
    setMessage("正在准备桌面…");
    const failed = (reason: string) => {
      if (disposed || retryScheduled || manualDisconnect.current) return;
      retryScheduled = true;
      clearTimeout(connectTimer);
      controller.abort();
      rfb?.disconnect();
      setState("error");
      if (retries.current < 3) {
        const count = ++retries.current;
        const delay = 1000 * 2 ** (count - 1);
        setMessage(`${reason}；${delay / 1000} 秒后重试（${count}/3）`);
        retryTimer = setTimeout(() => setAttempt((value) => value + 1), delay);
      } else setMessage(`${reason}；请查看工作区启动日志后重新连接。`);
    };
    let connectTimer = setTimeout(() => failed("桌面准备超时"), 50_000);
    void api<Ticket>(path, { method: "POST", json: sessionId ? { sessionId } : undefined, signal: controller.signal }).then(async (ticket) => {
      if (disposed || retryScheduled || !hostRef.current) return;
      clearTimeout(connectTimer);
      setMessage("正在连接桌面…");
      if (ticket.hostDesktop) {
        connectTimer = setTimeout(() => failed("直连电脑未返回画面"), 15_000);
        rfb = connectHostDesktop(hostRef.current, workspaceSocketUrl(ticket.url, window.location.href), () => {
          clearTimeout(connectTimer);
          retries.current = 0;
          setState("connected");
          setMessage("正在控制直连电脑的主屏幕");
        }, () => {
          if (disposed || retryScheduled) return;
          clearTimeout(connectTimer);
          setState(manualDisconnect.current ? "idle" : "error");
          setMessage(manualDisconnect.current ? "已断开直连桌面" : "直连已断开，请检查电脑在线状态和桌面授权。");
        });
        rfbRef.current = rfb;
        return;
      }
      connectTimer = setTimeout(() => failed("桌面组件加载超时"), 15_000);
      const { default: RFB } = await import("@novnc/novnc");
      if (disposed || retryScheduled || !hostRef.current) return;
      clearTimeout(connectTimer);
      const connection = new RFB(
        hostRef.current,
        workspaceSocketUrl(ticket.url, window.location.href),
        ticket.vncPassword ? { credentials: { password: ticket.vncPassword } } : undefined,
      );
      rfb = connection;
      connection.scaleViewport = true;
      // Only scale the viewer. The X server owns computer_* pixel coordinates.
      connection.resizeSession = false;
      connectTimer = setTimeout(() => failed("桌面连接超时"), 15_000);
      connection.addEventListener("connect", () => {
        if (disposed || retryScheduled) return;
        clearTimeout(connectTimer);
        retries.current = 0;
        setState("connected");
        setMessage("桌面已连接");
      });
      connection.addEventListener("disconnect", () => {
        if (disposed) return;
        clearTimeout(connectTimer);
        if (manualDisconnect.current) { setState("idle"); setMessage("桌面会话已断开"); }
        else failed("桌面连接已断开");
      });
      connection.addEventListener("securityfailure", () => failed("桌面安全协商失败"));
      rfbRef.current = connection;
    }).catch((error) => failed(describeRef.current?.(error) ?? (error instanceof Error ? error.message : "桌面连接失败")));
    return () => {
      disposed = true;
      controller.abort();
      clearTimeout(connectTimer);
      clearTimeout(retryTimer);
      rfb?.disconnect();
      if (rfbRef.current === rfb) rfbRef.current = null;
    };
  }, [active, path, sessionId, attempt, idleMessage]);

  return <div className={fill ? "flex h-full min-h-0 flex-col gap-2" : "flex flex-col gap-2"}>
    <div className="flex items-center gap-1">
      <span role="status" className="min-w-0 flex-1 truncate text-caption text-muted-foreground">{message}</span>
      <TooltipGroup>
        <Tooltip content="全屏">
          <Button type="button" variant="ghost" size="icon-compact" aria-label="全屏" onClick={() => { void hostRef.current?.requestFullscreen().catch(() => setMessage("无法进入全屏")); }}>
            <Expand />
          </Button>
        </Tooltip>
        {state === "connected" ? (
          <Tooltip content="断开">
            <Button type="button" variant="ghost" size="icon-compact" aria-label="断开" onClick={() => { manualDisconnect.current = true; rfbRef.current?.disconnect(); }}>
              <Unplug />
            </Button>
          </Tooltip>
        ) : (
          <Tooltip content="重新连接">
            <Button type="button" variant="ghost" size="icon-compact" aria-label="重新连接" disabled={!active} onClick={reconnect}>
              <RefreshCw />
            </Button>
          </Tooltip>
        )}
      </TooltipGroup>
    </div>
    <div className={fill ? "relative min-h-0 flex-1 overflow-hidden rounded-[4px] bg-black" : "relative min-h-[360px] overflow-hidden rounded-[4px] bg-black"}>
      <div ref={hostRef} className={fill ? "h-full w-full" : "h-[min(70vh,720px)] w-full"} />
      {state !== "connected" ? <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-neutral-950 text-caption text-neutral-400">
        {state === "connecting" ? null : <MonitorOff aria-hidden="true" className="size-5" />}
        <span className="max-w-xl whitespace-pre-wrap px-4 text-center">{message}</span>
        {state === "error" ? <Button size="compact" variant="secondary" leadingIcon={RefreshCw} onClick={reconnect}>重新连接</Button> : null}
      </div> : null}
    </div>
  </div>;
}
