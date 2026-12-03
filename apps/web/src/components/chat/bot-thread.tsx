"use client";
import { useLayoutEffect, useMemo, useRef } from "react";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { AgentCharacter } from "./agent-character";
import { labels, type Mood } from "./agent-character/state";
import { BotAvatar } from "./bot-avatar";
import { BotFile } from "./bot-file";
import { BotMessageMenu } from "./bot-message-menu";
import { ArrowUp, Plus, ChevronLeft, X, Paperclip } from "lucide-react";
import type { CloudAgentAttachment, CloudAgentEvent } from "@zakura/shared";

export function BotThread({ mood, events, value, change, send, attach, attachments, removeAttachment, active, pending, openInbox, group, name, avatar, agentId, viewer }: {
  mood: Mood; group: boolean; name: string; avatar?: string | null; agentId: string; viewer?: string;
  events: CloudAgentEvent[]; value: string; change: (value: string) => void; send: () => void;
  attach: (files: File[]) => void; attachments: CloudAgentAttachment[]; removeAttachment: (path: string) => void; active: string | null; pending: boolean; openInbox: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const mountedAt = useRef(Date.now());
  const following = useRef(true);
  const dock = useRef<HTMLDivElement>(null);
  const editor = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<{x: number; y: number} | null>(null);
  const messages = useMemo(() => [...events].sort((a,b) => a.seq-b.seq).flatMap(event => {
    const p = event.payload as Record<string, unknown>;
    if (event.type !== "user_message" && !(event.type === "bot_message" && p.toolCallId && !p.sourceMessageId)) return [];
    const files = Array.isArray(p.attachments) ? p.attachments.filter(file => file && typeof file.id === "string") : [];
    return [{ files, at: new Date(event.createdAt), name: typeof p.botName === "string" ? p.botName : "Bot", sender: p.senderAgentId ?? p.botName, id: event.id, runId: event.runId, messageId: String(p.messageId ?? event.id), mine: event.type === "user_message", text: typeof p.content === "string" ? p.content : "" }];
  }), [events]);
  const working = new Set<unknown>();
  for (const event of events) {
    if (!active || event.runId !== active) continue;
    const p = event.payload as Record<string, unknown>;
    if (event.type === "tool_call_start") working.add(p.toolCallId);
    if (event.type === "tool_call_result") working.delete(p.toolCallId);
  }
  const waiting = Boolean(active || pending) && (working.size > 0 || !messages.some(m => !m.mine && active && m.runId === active));
  const previous = useRef<{ids: Set<string>; last?: string; waitingHeight: number} | null>(null);
  useLayoutEffect(() => {
    const container = content.current;
    if (!container) return;
    const prior = previous.current;
    const indicator = container.querySelector<HTMLElement>("[data-waiting]");
    previous.current = {ids: new Set(messages.map(m => m.id)), last: messages.at(-1)?.id, waitingHeight: indicator?.offsetHeight ?? 0};
    if (!prior || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const anchor = messages.findIndex(m => m.id === prior.last);
    const pop = (row: HTMLElement, startHeight: number, mine: boolean) => {
      const opts = {duration: 240, easing: "cubic-bezier(.2,.75,.25,1)"};
      row.animate([{height: `${startHeight}px`, overflow: "clip"}, {height: `${row.offsetHeight}px`, overflow: "clip"}], opts);
      const bubble = row.querySelector<HTMLElement>("[data-bubble]");
      if (bubble) bubble.animate([{opacity: .25, transform: `translateY(5px) scale(${startHeight ? .94 : .8})`, transformOrigin: mine ? "bottom right" : "bottom left"}, {opacity: 1, transform: "none", transformOrigin: mine ? "bottom right" : "bottom left"}], opts);
    };
    let handoff = prior.waitingHeight;
    for (const row of container.querySelectorAll<HTMLElement>("[data-message-index]")) {
      const index = Number(row.dataset.messageIndex);
      const message = messages[index];
      if (index <= anchor || prior.ids.has(message.id) || (anchor < 0 && !prior.waitingHeight && message.at.getTime() < mountedAt.current)) continue;
      pop(row, message.mine ? 0 : handoff, message.mine);
      if (!message.mine) handoff = 0;
    }
    if (indicator && !prior.waitingHeight) pop(indicator, 0, false);
  }, [messages, waiting]);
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
  useLayoutEffect(() => {
    const bar = dock.current;
    const body = content.current;
    const viewport = window.visualViewport;
    if (!bar || !body) return;
    const sync = () => {
      const parent = bar.parentElement;
      if (!parent) return;
      const keyboard = viewport && document.activeElement === editor.current && viewport.scale === 1
        ? Math.max(0, parent.getBoundingClientRect().bottom - viewport.offsetTop - viewport.height) : 0;
      bar.style.bottom = `${keyboard}px`;
      body.style.paddingBottom = `${Math.ceil(bar.getBoundingClientRect().height + keyboard) + 12}px`;
      if (following.current && list.current) list.current.scrollTop = list.current.scrollHeight;
    };
    const observer = new ResizeObserver(sync);
    observer.observe(bar);
    sync();
    viewport?.addEventListener("resize", sync);
    viewport?.addEventListener("scroll", sync);
    bar.addEventListener("focusin", sync);
    bar.addEventListener("focusout", sync);
    return () => {
      observer.disconnect();
      viewport?.removeEventListener("resize", sync);
      viewport?.removeEventListener("scroll", sync);
      bar.removeEventListener("focusin", sync);
      bar.removeEventListener("focusout", sync);
    };
  }, []);
  return <section className="relative isolate flex min-h-0 min-w-0 flex-1 flex-col bg-background dark:bg-[#141414] md:dark:bg-[#181818]" onTouchStart={e => { const t = e.touches[0]; edge.current = {x: t.clientX, y: t.clientY}; }} onTouchEnd={e => { const t = e.changedTouches[0]; if (edge.current && edge.current.x < 32 && t.clientX - edge.current.x > 70 && Math.abs(t.clientY - edge.current.y) < 40) openInbox(); edge.current = null; }} onKeyDown={e => { if (e.key === "Escape" && !e.defaultPrevented && e.currentTarget.contains(e.target as Node)) openInbox(); }}>
    <header className="pointer-events-none absolute inset-x-0 top-0 z-10 flex items-center gap-2 px-4 py-2 md:pointer-events-auto md:static md:min-h-[51px] md:border-b md:py-0">
      <Button variant="ghost" size="icon" aria-label="侧边栏" className="bot-round pointer-events-auto" onClick={openInbox}><ChevronLeft size={22}/></Button>
      <span className="flex min-h-11 min-w-0 items-center gap-2 rounded-full border border-border/60 bg-muted/95 px-3 backdrop-blur-lg md:min-h-0 md:border-0 md:bg-transparent md:px-0">{avatar && mood === "idle" ? <BotAvatar name={name} url={avatar} className="size-[26px] md:size-7"/> : <AgentCharacter mood={mood}/>}<span className="truncate text-base md:text-sm">{name}</span></span>
    </header>
    <div ref={list} role="log" aria-label="消息" className="min-h-0 flex-1 overflow-y-auto overscroll-contain" onScroll={e => { const el = e.currentTarget; following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      <div ref={content} className="mx-auto flex w-full max-w-2xl flex-col px-4 pb-3 pt-[64px] md:pt-7">{messages.map((m, i) => {
        const previous = messages[i - 1];
        const startsPeriod = !previous || m.at.getTime() - previous.at.getTime() > 3600000 || previous.at.toDateString() !== m.at.toDateString();
        const grouped = !startsPeriod && previous && previous.mine === m.mine && previous.sender === m.sender;
        return <div key={m.id} data-message-index={i} className="flow-root w-full min-w-0">{startsPeriod && <time dateTime={m.at.toISOString()} className="mb-1 mt-4 block text-center text-xs font-medium text-muted-foreground">{m.at.toLocaleString(undefined,{month:"short",day:"numeric",hour:"numeric",minute:"2-digit"})}</time>}<div className={`flex items-end gap-2 ${m.mine ? "justify-end" : "justify-start"} ${grouped ? "mt-0.5" : "mt-2"}`}>
          {group && !m.mine && <Avatar size="sm" aria-label={m.name}><AvatarFallback>{Array.from(m.name)[0]}</AvatarFallback></Avatar>}
          <div data-bubble className={`flex min-w-0 max-w-[88%] flex-col gap-1 ${m.mine ? "items-end" : "items-start"}`}>{group && !m.mine && !grouped && <span className="ml-3 text-xs font-medium text-muted-foreground">{m.name}</span>}
          {m.text && !(m.mine && m.files.length && m.text === `📎 ${m.files.map(f => f.name ?? "File").join(", ")}`) && <BotMessageMenu mine={m.mine} text={m.text} viewer={viewer} path={`/api/zakurabot/agents/${encodeURIComponent(agentId)}/messages/${encodeURIComponent(m.messageId)}/reactions`} reply={() => { change(`${m.text.split("\n").map(line => `> ${line}`).join("\n")}\n\n${value}`); editor.current?.focus(); }} />}
          {m.files.map((file,index) => <BotFile key={`${file.id}:${index}`} agentId={agentId} file={file} />)}</div>
        </div></div>;
      })}{waiting && <div data-waiting className="flow-root"><div data-bubble role="status" aria-label={labels[mood]} className="mt-2 flex h-9 w-fit items-center gap-1 rounded-[18px] bg-neutral-100 px-3.5 dark:bg-[#212121]">{mood !== "thinking" && mood !== "sending" && <span className="mr-1 text-xs text-muted-foreground">{labels[mood]}</span>}{[0,1,2].map(i => <span key={i} aria-hidden className="size-1.5 rounded-full bg-muted-foreground motion-safe:animate-pulse" style={{animationDelay:`${i*140}ms`}}/>)}</div></div>}</div>
    </div>
    <div ref={dock} className="pointer-events-none absolute inset-x-0 bottom-0 z-10 mx-auto w-full max-w-2xl px-3 pb-[max(.75rem,env(safe-area-inset-bottom))]">
      <form className="pointer-events-auto relative flex items-end gap-2 md:rounded-2xl md:border md:bg-background/95 md:p-2 md:shadow-md md:backdrop-blur-xl" onSubmit={e => { e.preventDefault(); if (!pending) send(); }}>
        <input ref={picker} type="file" multiple hidden onChange={e => { attach(Array.from(e.target.files || [])); e.target.value = ""; }} />
        <Button variant="ghost" size="icon" type="button" aria-label="选择图片或文件" className="bot-round md:absolute md:bottom-2 md:left-2" onClick={() => picker.current?.click()}><Plus size={20}/></Button>
        <div className="min-w-0 flex-1 rounded-[23px] border border-border/70 bg-muted focus-within:border-ring md:rounded-none md:border-0 md:bg-transparent">
        {attachments.length > 0 && <ul aria-label="待发送附件" className="flex gap-2 overflow-x-auto p-2">{attachments.map(file => <li key={file.path} className="flex max-w-48 shrink-0 items-center gap-1 rounded-xl border bg-background px-2 py-1 text-xs"><Paperclip size={14}/><span className="truncate">{file.name}</span><button type="button" aria-label={`移除 ${file.name}`} className="p-2" onClick={() => removeAttachment(file.path)}><X size={14}/></button></li>)}</ul>}
        <div className="flex items-end pl-4 md:flex-col md:items-stretch md:pl-0">
        <textarea ref={editor} aria-label="消息" placeholder={`向 ${name} 提问`} rows={1} value={value} onChange={e => change(e.target.value)} onKeyDown={e => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) { e.preventDefault(); if (!pending && !e.repeat && (value.trim() || attachments.length)) send(); } }} className="field-sizing-content max-h-32 min-h-11 min-w-0 flex-1 resize-none md:min-h-12 md:px-2 bg-transparent py-2.5 text-base leading-6 outline-none" />
        <Button type="submit" size="icon" aria-label="发送" disabled={pending || (!value.trim() && !attachments.length)} className="m-1.5 size-8 rounded-full bg-foreground text-background hover:bg-foreground/85 md:self-end disabled:bg-muted disabled:text-muted-foreground"><ArrowUp size={20} strokeWidth={3}/></Button>
        </div></div>
      </form>
    </div>
  </section>;
}
