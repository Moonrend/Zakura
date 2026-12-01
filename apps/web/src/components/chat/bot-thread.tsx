"use client";
import { useLayoutEffect, useMemo, useRef } from "react";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { BotMessageMenu } from "./bot-message-menu";
import { ArrowUp, Plus, PanelLeft } from "lucide-react";
import type { CloudAgentEvent } from "@zakura/shared";

export function BotThread({ events, value, change, send, attach, attachments, active, pending, openInbox, group, name, avatar, agentId, viewer }: {
  group: boolean; name: string; avatar?: string | null; agentId: string; viewer?: string;
  events: CloudAgentEvent[]; value: string; change: (value: string) => void; send: () => void;
  attach: (files: File[]) => void; attachments: string[]; active: string | null; pending: boolean; openInbox: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const editor = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<{x: number; y: number} | null>(null);
  const messages = useMemo(() => events.flatMap(event => {
    const p = event.payload as Record<string, unknown>;
    if (event.type !== "user_message" && !(event.type === "bot_message" && p.toolCallId && !p.sourceMessageId)) return [];
    const files = Array.isArray(p.attachments) ? p.attachments.map(file => String(file.name || "附件")) : [];
    return [{ name: typeof p.botName === "string" ? p.botName : "Bot", sender: p.senderAgentId ?? p.botName, id: event.id, messageId: String(p.messageId ?? event.id), mine: event.type === "user_message", text: [typeof p.content === "string" ? p.content : "", ...files].filter(Boolean).join("\n") }];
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
    <header className="relative flex shrink-0 flex-col items-center gap-1 border-b border-border/50 py-2">
      <Button variant="ghost" size="icon" aria-label="侧边栏" className="absolute left-2 top-1/2 -translate-y-1/2" onClick={openInbox}><PanelLeft /></Button>
      <Avatar>{avatar && <AvatarImage src={avatar} alt="" />}<AvatarFallback>{Array.from(name)[0]}</AvatarFallback></Avatar>
      <span className="max-w-[65%] truncate text-xs font-medium">{name}</span>
    </header>
    <div ref={list} role="log" aria-label="消息" className="min-h-0 flex-1 overflow-y-auto overscroll-contain" onScroll={e => { const el = e.currentTarget; following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      <div className="mx-auto flex max-w-2xl flex-col px-3 py-3">{messages.map((m, i) => {
        const previous = messages[i - 1];
        const grouped = previous && previous.mine === m.mine && previous.sender === m.sender;
        return <div key={m.id} className={`flex items-end gap-2 ${m.mine ? "justify-end" : "justify-start"} ${grouped ? "mt-0.5" : "mt-2"}`}>
          {group && !m.mine && <Avatar size="sm" aria-label={m.name}><AvatarFallback>{Array.from(m.name)[0]}</AvatarFallback></Avatar>}
          <BotMessageMenu mine={m.mine} text={m.text} viewer={viewer} path={`/api/zakurabot/agents/${encodeURIComponent(agentId)}/messages/${encodeURIComponent(m.messageId)}/reactions`} reply={() => { change(`${m.text.split("\n").map(line => `> ${line}`).join("\n")}\n\n${value}`); editor.current?.focus(); }} />
        </div>;
      })}{(active || pending) && <div role="status" aria-label={working.size ? "正在执行…" : "正在思考…"} className="mt-2 flex h-8 w-fit items-center gap-1 self-start rounded-xl rounded-bl-sm bg-muted px-3">{[0,1,2].map(i => <span key={i} className="size-1.5 rounded-full bg-muted-foreground motion-safe:animate-pulse" style={{animationDelay:`${i*180}ms`}} />)}</div>}</div>
    </div>
    <div className="mx-auto w-full max-w-2xl px-3 pb-3">
      {attachments.length > 0 && <small>{attachments.join(" · ")}</small>}
      <form className="flex items-end gap-1 rounded-2xl bg-muted p-1" onSubmit={e => { e.preventDefault(); if (!pending) send(); }}>
        <input ref={picker} type="file" multiple hidden onChange={e => { attach(Array.from(e.target.files || [])); e.target.value = ""; }} />
        <Button variant="ghost" size="icon" type="button" aria-label="选择图片或文件" className="size-11 rounded-xl" onClick={() => picker.current?.click()}><Plus size={20}/></Button>
        <textarea ref={editor} aria-label="消息" placeholder="消息" rows={1} value={value} onChange={e => change(e.target.value)} onKeyDown={e => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) { e.preventDefault(); if (!pending && !e.repeat && (value.trim() || attachments.length)) send(); } }} className="field-sizing-content max-h-32 min-h-11 min-w-0 flex-1 resize-none bg-transparent py-2.5 text-base leading-6 outline-none" />
        <Button type="submit" size="icon" aria-label="发送" disabled={pending || (!value.trim() && !attachments.length)} className="size-11 rounded-xl"><ArrowUp size={18}/></Button>
      </form>
    </div>
  </section>;
}
