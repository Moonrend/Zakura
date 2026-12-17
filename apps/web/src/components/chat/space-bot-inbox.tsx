"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { api } from "@/lib/api";
import { Dialog, DialogContent, DialogTitle, DialogDescription } from "@/components/ui/dialog";
import { labels, type Mood } from "./agent-character/state";
import { useBotInboxActivity } from "./use-bot-inbox-activity";
import { AgentCharacter } from "./agent-character";
import { BotAvatar } from "./bot-avatar";
import { Plus, Search, ChevronDown, ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";

export type SpaceBot = { id: string; name: string; description?: string; spaceId: string; spaceName: string; avatarUrl?:string; avatarColor?:string; avatarShape?:string; status?:string; preview?:string };

export function SpaceBotInbox({ space, selected, preferred, selectedMood, open, mobileAccount }: {
  mobileAccount: ReactNode;
  space: string;
  selected: string | null;
  preferred?: string | null;
  selectedMood: Mood;
  open: (bot: SpaceBot, options?: { auto?: boolean }) => Promise<void>;
}) {
  const activity = useBotInboxActivity(space);
  const [searching,setSearching] = useState(false);
  const [query,setQuery] = useState("");
  const [collapsed,setCollapsed] = useState(false);
  const [bots, setBots] = useState<SpaceBot[] | null>(null);
  const [opening, setOpening] = useState<string | null>(null);
  const [canManage, setCanManage] = useState(false);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [members, setMembers] = useState<string[]>([]);
  const [error, setError] = useState("");
  const selectedRef = useRef(selected);
  selectedRef.current = selected;
  const preferredRef = useRef(preferred);
  preferredRef.current = preferred;
  const openRef = useRef(open);
  openRef.current = open;
  const autoOpenedRef = useRef(false);
  useEffect(() => {
    autoOpenedRef.current = false;
    const controller = new AbortController();
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      pending = true;
      try {
        const result = await api<{ bots: SpaceBot[]; canManage: boolean }>(`/api/zakurabot/bots?spaceId=${encodeURIComponent(space)}`, { cacheTtlMs: false, signal: controller.signal });
        if (!controller.signal.aborted) {
          setBots(result.bots);
          setCanManage(result.canManage);
          setError("");
          if (!autoOpenedRef.current) {
            autoOpenedRef.current = true;
            const alreadySelected = selectedRef.current && result.bots.some(bot => bot.id === selectedRef.current);
            if (!alreadySelected) {
              const target = (preferredRef.current ? result.bots.find(bot => bot.id === preferredRef.current) : undefined) ?? result.bots[0];
              if (target) {
                void openRef.current(target, { auto: true }).catch(cause => {
                  if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
                });
              }
            }
          }
        }
      } catch (cause) {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      } finally { pending = false; }
    }
    void refresh();
    const timer = window.setInterval(refresh, 10000);
    document.addEventListener("visibilitychange", refresh);
    return () => { controller.abort(); window.clearInterval(timer); document.removeEventListener("visibilitychange", refresh); };
  }, [space]);
  return <div className="min-h-0 flex-1 overflow-auto px-2 py-1" aria-label="当前 Space 的 Bots">
    <div className="flex items-center justify-end gap-2 px-2 py-3 md:justify-between"><div className="mr-auto md:hidden">{mobileAccount}</div><span className="mr-auto hidden font-semibold md:inline md:text-sm">Bots</span>
      <button type="button" aria-label="搜索 Bot" aria-expanded={searching} className="bot-round" onClick={() => {setSearching(!searching);setQuery("");}}><Search size={20}/></button>
      {canManage && bots && bots.length >= 2 && <button type="button" aria-label="发起群聊" className="bot-round" onClick={() => {setError("");setCreating(true);}}><Plus size={22}/></button>}
    </div>
    {searching && <input autoFocus aria-label="搜索 Bot 名称" placeholder="搜索" value={query} onChange={e => setQuery(e.target.value)} className="mb-2 w-full rounded-xl bg-muted px-3 py-2 text-sm"/>}
    <Dialog open={creating} onOpenChange={value => {if (!opening) setCreating(value);}}><DialogContent className="max-h-[88dvh] overflow-auto rounded-3xl p-6"><DialogTitle>发起群聊</DialogTitle><DialogDescription>选择同一 Space 中的 2–8 位成员</DialogDescription><form className="grid min-h-0 gap-2" onSubmit={async event => {
      event.preventDefault(); setOpening("group");
      try {
        const group = await api<{id: string; name: string}>("/api/zakurabot/groups", { method: "POST", json: { spaceId: space, name, members } });
        const bot = { ...group, spaceId: space, spaceName: bots?.[0]?.spaceName || "", description: "Bot group" };
        setBots(rows => [...(rows || []).filter(row => row.id !== bot.id), bot]); setCreating(false); setMembers([]); setName(""); await open(bot);
      } catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      finally { setOpening(null); }
    }}>
      <input aria-label="群聊名称" placeholder="群聊名称" className="w-full rounded-md border bg-background px-2 py-1.5 text-sm" maxLength={100} required value={name} onChange={e => setName(e.target.value)} />
      <span className="mt-2 text-xs text-muted-foreground">已选 {members.length} / 8</span>
      {bots?.map(bot => <label key={bot.id} className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg px-2 text-sm hover:bg-muted"><input type="checkbox" checked={members.includes(bot.id)} disabled={!members.includes(bot.id) && members.length >= 8} onChange={e => setMembers(e.target.checked ? [...members, bot.id] : members.filter(id => id !== bot.id))}/><BotAvatar name={bot.name} url={bot.avatarUrl} color={bot.avatarColor} shape={bot.avatarShape}/>{bot.name}</label>)}
      <button disabled={opening !== null || members.length < 2 || !name.trim()} className="rounded-md bg-primary px-3 py-1.5 text-sm text-primary-foreground disabled:opacity-50">创建群聊</button>
      {error && <p role="alert" className="text-destructive">{error}</p>}
    </form></DialogContent></Dialog>
    {error && !creating && <p role="alert" className="px-2 py-3 text-sm text-destructive">{error}</p>}
    {!error && !bots?.length && <p role="status" className="px-2 py-3 text-sm text-muted-foreground">{bots ? "这个 Space 还没有 Bot" : "正在载入 Bots…"}</p>}
    {!!bots?.length && <button type="button" aria-expanded={!collapsed} onClick={() => setCollapsed(!collapsed)} className="flex min-h-11 items-center gap-1.5 px-3 text-sm text-muted-foreground">{bots[0].spaceName || "当前 Space"}{collapsed ? <ChevronRight size={14}/> : <ChevronDown size={14}/>}</button>}
    {!!query && bots?.every(bot => !bot.name.toLocaleLowerCase().includes(query.toLocaleLowerCase())) && <p role="status" className="px-3 text-sm text-muted-foreground">没有匹配的 Bot</p>}
    {!creating && !collapsed && bots?.filter(bot => bot.name.toLocaleLowerCase().includes(query.toLocaleLowerCase())).map(bot => {
      const mood = selected === bot.id && selectedMood !== "idle" ? selectedMood : activity ? activity[bot.id] ?? "idle" : bot.status === "busy" ? "working" : "idle";
      const subtitle = mood === "idle" || mood === "sending" ? bot.preview || bot.description : labels[mood];
      return <button type="button" key={bot.id} disabled={opening !== null} aria-busy={opening === bot.id} aria-pressed={selected === bot.id} className={cn("flex min-h-20 w-full items-center gap-4 rounded-lg px-3 py-2 md:min-h-[58px] md:gap-[9px] md:px-2 text-left hover:bg-muted", selected === bot.id && "bg-muted")} onClick={async () => {
      autoOpenedRef.current = true;
      setOpening(bot.id);
      try { await open(bot); }
      catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      finally { setOpening(null); }
    }}>{mood === "idle" ? <BotAvatar name={bot.name} color={bot.avatarColor} url={bot.avatarUrl} shape={bot.avatarShape} className="size-11 md:size-[34px]"/> : <span className="grid size-11 shrink-0 place-items-center md:size-[34px]"><AgentCharacter mood={mood}/></span>}<span className="min-w-0"><span className="block truncate text-[17px] font-medium md:text-[13px]">{bot.name}</span>{subtitle && <span className="mt-1 block truncate text-[15px] text-muted-foreground md:text-xs">{subtitle}</span>}</span></button>})}
  </div>;
}
