"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { Dialog, DialogContent, DialogTitle, DialogDescription } from "@/components/ui/dialog";
import { UsersRound } from "lucide-react";
import { cn } from "@/lib/utils";

export type SpaceBot = { id: string; name: string; description?: string; spaceId: string; spaceName: string };

export function SpaceBotInbox({ space, selected, open }: {
  space: string;
  selected: string | null;
  open: (bot: SpaceBot) => Promise<void>;
}) {
  const [bots, setBots] = useState<SpaceBot[] | null>(null);
  const [opening, setOpening] = useState<string | null>(null);
  const [canManage, setCanManage] = useState(false);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [members, setMembers] = useState<string[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      pending = true;
      try {
        const result = await api<{ bots: SpaceBot[]; canManage: boolean }>(`/api/zakurabot/bots?spaceId=${encodeURIComponent(space)}`, { cacheTtlMs: false, signal: controller.signal });
        if (!controller.signal.aborted) { setBots(result.bots); setCanManage(result.canManage); setError(""); }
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
    {canManage && bots && bots.length >= 2 && <button type="button" className="w-full rounded-lg px-2 py-2 text-left text-sm font-medium hover:bg-muted" onClick={() => {setError("");setCreating(true);}}><UsersRound className="mr-2 inline size-4"/>发起群聊</button>}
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
      {bots?.map(bot => <label key={bot.id} className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg px-2 text-sm hover:bg-muted"><input type="checkbox" checked={members.includes(bot.id)} disabled={!members.includes(bot.id) && members.length >= 8} onChange={e => setMembers(e.target.checked ? [...members, bot.id] : members.filter(id => id !== bot.id))}/><span className="grid size-8 place-items-center rounded-full bg-primary/10 font-semibold text-primary">{Array.from(bot.name)[0]}</span>{bot.name}</label>)}
      <button disabled={opening !== null || members.length < 2 || !name.trim()} className="rounded-md bg-primary px-3 py-1.5 text-sm text-primary-foreground disabled:opacity-50">创建群聊</button>
      {error && <p role="alert" className="text-destructive">{error}</p>}
    </form></DialogContent></Dialog>
    {error && !creating && <p role="alert" className="px-2 py-3 text-sm text-destructive">{error}</p>}
    {!error && !bots?.length && <p role="status" className="px-2 py-3 text-sm text-muted-foreground">{bots ? "这个 Space 还没有 Bot" : "正在载入 Bots…"}</p>}
    {!creating && bots?.map(bot => <button type="button" key={bot.id} disabled={opening !== null} aria-busy={opening === bot.id} aria-pressed={selected === bot.id} className={cn("flex w-full items-center gap-3 rounded-lg px-2 py-3 text-left hover:bg-muted", selected === bot.id && "bg-muted")} onClick={async () => {
      setOpening(bot.id);
      try { await open(bot); }
      catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      finally { setOpening(null); }
    }}><span aria-hidden="true" className="grid size-9 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">{Array.from(bot.name)[0]}</span><span className="min-w-0"><span className="block truncate text-sm font-medium">{bot.name}</span>{bot.description && <span className="block truncate text-xs text-muted-foreground">{bot.description}</span>}</span></button>)}
  </div>;
}
