"use client";
import { useLayoutEffect, useMemo, useRef } from "react";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { BotFile } from "./bot-file";
import { BotMessageMenu } from "./bot-message-menu";
import { ArrowUp, Plus, ChevronLeft } from "lucide-react";
import type { CloudAgentEvent } from "@zakura/shared";

export function BotThread({ events, value, change, send, attach, attachments, active, pending, openInbox, group, name, avatar, agentId, viewer }: {
  group: boolean; name: string; avatar?: string | null; agentId: string; viewer?: string;
  events: CloudAgentEvent[]; value: string; change: (value: string) => void; send: () => void;
  attach: (files: File[]) => void; attachments: string[]; active: string | null; pending: boolean; openInbox: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const editor = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<{x: number; y: number} | null>(null);
  const messages = useMemo(() => events.flatMap(event => {
    const p = event.payload as Record<string, unknown>;
    if (event.type !== "user_message" && !(event.type === "bot_message" && p.toolCallId && !p.sourceMessageId)) return [];
    const files = Array.isArray(p.attachments) ? p.attachments.filter(file => file && typeof file.id === "string") : [];
    return [{ files, at: new Date(event.createdAt), name: typeof p.botName === "string" ? p.botName : "Bot", sender: p.senderAgentId ?? p.botName, id: event.id, messageId: String(p.messageId ?? event.id), mine: event.type === "user_message", text: typeof p.content === "string" ? p.content : "" }];
  }), [events]);
  const working = new Set<unknown>();
  for (const event of events) {
    if (!active || event.runId !== active) continue;
    const p = event.payload as Record<string, unknown>;
    if (event.type === "tool_call_start") working.add(p.toolCallId);
    if (event.type === "tool_call_result") working.delete(p.toolCallId);
  }
  useLayoutEffect(() => { if (following.current && list.current) list.current.scrollTop = list.current.scrollHeight; }, [messages.length, active]);
  useLayoutEffect(() => {
    const viewport = list.current;
    if (!viewport || !content.current) return;
    const observer = new ResizeObserver(() => {
      if (following.current) viewport.scrollTop = viewport.scrollHeight;
    });
    observer.observe(content.current);
    return () => observer.disconnect();
  }, []);
  return <section className="relative isolate flex min-h-0 min-w-0 flex-1 flex-col bg-background" onTouchStart={e => { const t = e.touches[0]; edge.current = {x: t.clientX, y: t.clientY}; }} onTouchEnd={e => { const t = e.changedTouches[0]; if (edge.current && edge.current.x < 32 && t.clientX - edge.current.x > 70 && Math.abs(t.clientY - edge.current.y) < 40) openInbox(); edge.current = null; }} onKeyDown={e => { if (e.key === "Escape" && !e.defaultPrevented && e.currentTarget.contains(e.target as Node)) openInbox(); }}>
    <header className="pointer-events-none absolute inset-x-0 top-0 z-10 flex flex-col items-center bg-gradient-to-b from-background via-background/70 to-transparent px-16 pb-3 pt-2">
      <Button variant="ghost" size="icon" aria-label="侧边栏" className="pointer-events-auto absolute left-4 top-3 size-11 rounded-full border border-border/60 bg-background/85 shadow-sm backdrop-blur-xl" onClick={openInbox}><ChevronLeft className="size-6" /></Button>
      <Avatar className="z-10 size-[52px] bg-muted">{avatar && <AvatarImage src={avatar} alt="" />}<AvatarFallback>{Array.from(name)[0]}</AvatarFallback></Avatar>
      <span className="-mt-1 max-w-full truncate rounded-full border border-border/60 bg-background/90 px-3.5 pb-1 pt-1.5 text-[15px] font-semibold leading-5 shadow-sm backdrop-blur-xl">{name}</span>
    </header>
    <div ref={list} role="log" aria-label="消息" className="min-h-0 flex-1 overflow-y-auto overscroll-contain" onScroll={e => { const el = e.currentTarget; following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      <div ref={content} className="mx-auto flex w-full max-w-2xl flex-col px-4 pb-3 pt-[104px]">{messages.map((m, i) => {
        const previous = messages[i - 1];
        const startsPeriod = !previous || m.at.getTime() - previous.at.getTime() > 3600000 || previous.at.toDateString() !== m.at.toDateString();
        const grouped = !startsPeriod && previous && previous.mine === m.mine && previous.sender === m.sender;
        const next = messages[i + 1];
        const tail = !next || next.mine !== m.mine || next.sender !== m.sender || next.at.getTime() - m.at.getTime() > 3600000 || next.at.toDateString() !== m.at.toDateString();
        return <div key={m.id} className="w-full min-w-0">{startsPeriod && <time dateTime={m.at.toISOString()} className="mb-1 mt-4 block text-center text-xs font-medium text-muted-foreground">{m.at.toLocaleString(undefined,{month:"short",day:"numeric",hour:"numeric",minute:"2-digit"})}</time>}<div className={`flex items-end gap-2 ${m.mine ? "justify-end" : "justify-start"} ${grouped ? "mt-0.5" : "mt-2"}`}>
          {group && !m.mine && <Avatar size="sm" aria-label={m.name}><AvatarFallback>{Array.from(m.name)[0]}</AvatarFallback></Avatar>}
          <div className={`flex min-w-0 max-w-[80%] flex-col gap-1 ${m.mine ? "items-end" : "items-start"}`}>{group && !m.mine && !grouped && <span className="ml-3 text-xs font-medium text-muted-foreground">{m.name}</span>}{m.files.map(f => <BotFile key={f.id} agentId={agentId} file={f} />)}
          {m.text && <BotMessageMenu tail={tail} mine={m.mine} text={m.text} viewer={viewer} path={`/api/zakurabot/agents/${encodeURIComponent(agentId)}/messages/${encodeURIComponent(m.messageId)}/reactions`} reply={() => { change(`${m.text.split("\n").map(line => `> ${line}`).join("\n")}\n\n${value}`); editor.current?.focus(); }} />}</div>
        </div></div>;
      })}{(active || pending) && <div role="status" aria-label={working.size ? "正在执行…" : "正在思考…"} className="mt-2 flex h-8 w-fit items-center gap-1 self-start rounded-xl rounded-bl-sm bg-muted px-3">{[0,1,2].map(i => <span key={i} className="size-1.5 rounded-full bg-muted-foreground motion-safe:animate-pulse" style={{animationDelay:`${i*180}ms`}} />)}</div>}</div>
    </div>
    <div className="mx-auto w-full max-w-2xl px-3 pb-3">
      {attachments.length > 0 && <small>{attachments.join(" · ")}</small>}
      <form className="flex items-end gap-2" onSubmit={e => { e.preventDefault(); if (!pending) send(); }}>
        <input ref={picker} type="file" multiple hidden onChange={e => { attach(Array.from(e.target.files || [])); e.target.value = ""; }} />
        <Button variant="ghost" size="icon" type="button" aria-label="选择图片或文件" className="size-11 rounded-full border border-border/70 bg-background shadow-sm" onClick={() => picker.current?.click()}><Plus size={20}/></Button>
        <div className="flex min-w-0 flex-1 items-end rounded-[23px] border border-border/70 bg-background pl-4 shadow-sm focus-within:border-ring">
        <textarea ref={editor} aria-label="消息" placeholder="消息" rows={1} value={value} onChange={e => change(e.target.value)} onKeyDown={e => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) { e.preventDefault(); if (!pending && !e.repeat && (value.trim() || attachments.length)) send(); } }} className="field-sizing-content max-h-32 min-h-11 min-w-0 flex-1 resize-none bg-transparent py-2.5 text-base leading-6 outline-none" />
        <Button type="submit" size="icon" aria-label="发送" disabled={pending || (!value.trim() && !attachments.length)} className="m-1.5 size-8 rounded-full bg-[#0879df] text-white hover:bg-[#006aca] disabled:bg-muted disabled:text-muted-foreground"><ArrowUp size={20} strokeWidth={3}/></Button>
        </div>
      </form>
    </div>
  </section>;
}
