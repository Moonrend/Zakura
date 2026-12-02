"use client";
import { ContextMenu } from "@base-ui/react/context-menu";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { api } from "@/lib/api";

type Reaction = { userId: string; emoji: string };
export function BotMessageMenu({ text, mine, tail, path, viewer, reply }: {
  text: string; mine: boolean; tail: boolean; path: string; viewer?: string; reply: () => void;
}) {
  const [reactions, setReactions] = useState<Reaction[]>([]);
  const mouseHold = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const cancelHold = () => clearTimeout(mouseHold.current);
  useEffect(() => cancelHold, []);
  const refresh = async () => {
    const result = await api<{reactions: Reaction[]}>(path, { cacheTtlMs: false });
    setReactions(result.reactions);
  };
  async function react(emoji: string) {
    try {
      const remove = reactions.some(r => r.userId === viewer && r.emoji === emoji);
      await api(remove ? `${path}?emoji=${encodeURIComponent(emoji)}` : path, remove ? { method: "DELETE" } : { method: "POST", json: {emoji} });
      await refresh();
    } catch { toast.error("未能保存反应"); }
  }
  const item = "cursor-default rounded-md px-3 py-2 text-sm outline-none data-highlighted:bg-muted";
  return <div className="w-fit min-w-0 max-w-full select-none [-webkit-touch-callout:none]">
    <ContextMenu.Root onOpenChange={open => { if (open) void refresh().catch(() => toast.error("未能读取反应")); }}>
      <ContextMenu.Trigger tabIndex={0}
        onPointerDown={event => {
          if (event.pointerType !== "mouse" || event.button !== 0) return;
          const target = event.currentTarget;
          const {clientX, clientY} = event;
          cancelHold();
          mouseHold.current = setTimeout(() => target.dispatchEvent(new MouseEvent("contextmenu", {bubbles:true, cancelable:true, clientX, clientY, button:2})), 450);
        }} onPointerMove={event => { if (event.movementX || event.movementY) cancelHold(); }} onPointerUp={cancelHold} onPointerCancel={cancelHold} onPointerLeave={cancelHold} className={`relative block max-w-full select-none motion-safe:transition-transform motion-safe:duration-200 motion-safe:active:scale-[.96] whitespace-pre-wrap break-normal [overflow-wrap:break-word] [line-break:auto] rounded-[20px] px-3.5 py-2 text-[17px] leading-[22px] ${mine ? "bg-[#0874d3] text-white" : "bg-[#e9e9eb] text-black dark:bg-[#29292d] dark:text-white"} ${tail ? "before:absolute before:bottom-0 before:h-3 before:w-3 before:bg-inherit after:absolute after:bottom-0 after:h-4 after:w-2 after:bg-background" : ""} ${mine ? "before:-right-1 before:rounded-bl-full after:-right-2 after:rounded-bl-full" : "before:-left-1 before:rounded-br-full after:-left-2 after:rounded-br-full"}`}>{text}</ContextMenu.Trigger>
      <ContextMenu.Portal><ContextMenu.Positioner className="z-50"><ContextMenu.Popup className="min-w-48 origin-[var(--transform-origin)] rounded-2xl border border-border/60 bg-popover/95 p-1.5 text-popover-foreground shadow-surface-5 backdrop-blur-xl outline-none motion-safe:duration-150 motion-safe:data-open:animate-in motion-safe:data-open:zoom-in-95">
        <div className="flex">{["👍","❤️","😂","😮","🎉"].map(emoji => <ContextMenu.Item key={emoji} aria-label={`反应 ${emoji}`} className={item} onClick={() => void react(emoji)}>{emoji}</ContextMenu.Item>)}</div>
        <ContextMenu.Item className={item} onClick={() => { if (navigator.clipboard) void navigator.clipboard.writeText(text).catch(() => toast.error("未能复制消息")); else toast.error("当前浏览器不支持剪贴板"); }}>复制</ContextMenu.Item>
        <ContextMenu.Item className={item} onClick={reply}>回复</ContextMenu.Item>
      </ContextMenu.Popup></ContextMenu.Positioner></ContextMenu.Portal>
    </ContextMenu.Root>
    {reactions.length > 0 && <small className="flex gap-2 px-1">{Array.from(new Set(reactions.map(r=>r.emoji)), emoji => <span key={emoji}>{emoji} {reactions.filter(r=>r.emoji===emoji).length}</span>)}</small>}
  </div>;
}
