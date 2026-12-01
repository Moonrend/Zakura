"use client";
import { useEffect, useRef } from "react";
import { ArrowUp, Plus } from "lucide-react";
import type { CloudAgentEvent } from "@zakura/shared";

export function BotThread({ events, value, change, send, attach, attachments, active, pending, openInbox }: {
  events: CloudAgentEvent[]; value: string; change: (value: string) => void; send: () => void;
  attach: (files: File[]) => void; attachments: string[]; active: string | null; pending: boolean; openInbox: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const picker = useRef<HTMLInputElement>(null);
  const edge = useRef<number | null>(null);
  const messages = events.flatMap(event => {
    const p = event.payload as Record<string, unknown>;
    if (event.type !== "user_message" && !(event.type === "bot_message" && p.toolCallId && !p.sourceMessageId)) return [];
    const files = Array.isArray(p.attachments) ? p.attachments.map(file => String(file.name || "附件")) : [];
    return [{ id: event.id, mine: event.type === "user_message", text: [typeof p.content === "string" ? p.content : "", ...files].filter(Boolean).join("\n") }];
  });
  const working = new Set<unknown>();
  for (const event of events) {
    if (!active || event.runId !== active) continue;
    const p = event.payload as Record<string, unknown>;
    if (event.type === "tool_call_start") working.add(p.toolCallId);
    if (event.type === "tool_call_result") working.delete(p.toolCallId);
  }
  useEffect(() => { if (following.current && list.current) list.current.scrollTop = list.current.scrollHeight; }, [messages.length, active]);
  return <section className="flex min-w-0 flex-1 flex-col" onTouchStart={e => { edge.current = e.touches[0]?.clientX ?? null; }} onTouchEnd={e => { if (edge.current !== null && edge.current < 32 && e.changedTouches[0].clientX - edge.current > 70) openInbox(); }} onKeyDown={e => { if (e.key === "Escape") openInbox(); }}>
    <div ref={list} role="log" aria-label="消息" className="flex-1 overflow-y-auto" onScroll={e => { const el = e.currentTarget; following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      <div className="mx-auto flex max-w-2xl flex-col gap-1 px-3 py-3">{messages.map(m => <div key={m.id} className={`max-w-[85%] whitespace-pre-wrap break-words rounded-2xl px-3 py-1.5 text-[15px] leading-5 ${m.mine ? "self-end rounded-br-sm bg-primary text-primary-foreground" : "self-start rounded-bl-sm bg-muted"}`}>{m.text}</div>)}</div>
    </div>
    <div className="mx-auto w-full max-w-2xl px-3 pb-3">{active && <p role="status" className="mb-1 text-xs text-muted-foreground">{working.size ? "正在执行…" : "正在思考…"}</p>}
      {attachments.length > 0 && <small>{attachments.join(" · ")}</small>}
      <form className="flex items-end gap-1 rounded-3xl bg-muted p-1" onSubmit={e => { e.preventDefault(); if (!pending) send(); }}>
        <input ref={picker} type="file" multiple hidden onChange={e => { attach(Array.from(e.target.files || [])); e.target.value = ""; }} />
        <button type="button" aria-label="选择图片或文件" className="grid size-10 place-items-center" onClick={() => picker.current?.click()}><Plus size={20}/></button>
        <textarea aria-label="消息" placeholder="消息" rows={1} value={value} onChange={e => change(e.target.value)} onKeyDown={e => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); if (!pending) send(); } }} className="min-w-0 flex-1 resize-none bg-transparent py-2 text-base" />
        <button aria-label="发送" disabled={pending || (!value.trim() && !attachments.length)} className="grid size-10 place-items-center rounded-full bg-primary text-primary-foreground disabled:opacity-40"><ArrowUp size={18}/></button>
      </form>
    </div>
  </section>;
}
