"use client";
import { useLayoutEffect, useMemo, useRef } from "react";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { ArrowUp, Plus } from "lucide-react";
import type { CloudAgentEvent } from "@zakura/shared";

export function BotThread({ events, value, change, send, attach, attachments, active, pending, openInbox }: {
  events: CloudAgentEvent[]; value: string; change: (value: string) => void; send: () => void;
  attach: (files: File[]) => void; attachments: string[]; active: string | null; pending: boolean; openInbox: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<{x: number; y: number} | null>(null);
  const messages = useMemo(() => events.flatMap(event => {
    const p = event.payload as Record<string, unknown>;
    if (event.type !== "user_message" && !(event.type === "bot_message" && p.toolCallId && !p.sourceMessageId)) return [];
    const files = Array.isArray(p.attachments) ? p.attachments.map(file => String(file.name || "附件")) : [];
    return [{ name: typeof p.botName === "string" ? p.botName : "Bot", sender: p.senderAgentId ?? p.botName, id: event.id, mine: event.type === "user_message", text: [typeof p.content === "string" ? p.content : "", ...files].filter(Boolean).join("\n") }];
  }), [events]);
  const working = new Set<unknown>();
  for (const event of events) {
    if (!active || event.runId !== active) continue;
    const p = event.payload as Record<string, unknown>;
    if (event.type === "tool_call_start") working.add(p.toolCallId);
    if (event.type === "tool_call_result") working.delete(p.toolCallId);
  }
  useLayoutEffect(() => { if (following.current && list.current) list.current.scrollTop = list.current.scrollHeight; }, [messages.length, active]);
  return <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-background" onTouchStart={e => { const t = e.touches[0]; edge.current = {x: t.clientX, y: t.clientY}; }} onTouchEnd={e => { const t = e.changedTouches[0]; if (edge.current && edge.current.x < 32 && t.clientX - edge.current.x > 70 && Math.abs(t.clientY - edge.current.y) < 40) openInbox(); edge.current = null; }} onKeyDown={e => { if (e.key === "Escape") openInbox(); }}>
    <div ref={list} role="log" aria-label="消息" className="min-h-0 flex-1 overflow-y-auto overscroll-contain" onScroll={e => { const el = e.currentTarget; following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      <div className="mx-auto flex max-w-2xl flex-col px-3 py-3">{messages.map((m, i) => {
        const previous = messages[i - 1];
        const grouped = previous && previous.mine === m.mine && previous.sender === m.sender;
        return <div key={m.id} className={`flex items-end gap-2 ${m.mine ? "justify-end" : "justify-start"} ${grouped ? "mt-0.5" : "mt-2"}`}>
          {!m.mine && <Avatar size="sm" aria-label={m.name}><AvatarFallback>{Array.from(m.name)[0]}</AvatarFallback></Avatar>}
          <div className={`max-w-[85%] whitespace-pre-wrap [overflow-wrap:anywhere] rounded-xl px-3 py-1.5 text-[15px] leading-5 ${m.mine ? "rounded-br-sm bg-secondary" : "rounded-bl-sm bg-muted"}`}>{m.text}</div>
        </div>;
      })}</div>
    </div>
    <div className="mx-auto w-full max-w-2xl px-3 pb-3">{active && <p role="status" className="mb-1 text-xs text-muted-foreground">{working.size ? "正在执行…" : "正在思考…"}</p>}
      {attachments.length > 0 && <small>{attachments.join(" · ")}</small>}
      <form className="flex items-end gap-1 rounded-2xl bg-muted p-1" onSubmit={e => { e.preventDefault(); if (!pending) send(); }}>
        <input ref={picker} type="file" multiple hidden onChange={e => { attach(Array.from(e.target.files || [])); e.target.value = ""; }} />
        <Button variant="ghost" size="icon" type="button" aria-label="选择图片或文件" className="size-11 rounded-xl" onClick={() => picker.current?.click()}><Plus size={20}/></Button>
        <textarea aria-label="消息" placeholder="消息" rows={1} value={value} onChange={e => change(e.target.value)} onKeyDown={e => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) { e.preventDefault(); if (!pending && !e.repeat && (value.trim() || attachments.length)) send(); } }} className="field-sizing-content max-h-32 min-h-11 min-w-0 flex-1 resize-none bg-transparent py-2.5 text-base leading-6 outline-none" />
        <Button type="submit" size="icon" aria-label="发送" disabled={pending || (!value.trim() && !attachments.length)} className="size-11 rounded-xl"><ArrowUp size={18}/></Button>
      </form>
    </div>
  </section>;
}
