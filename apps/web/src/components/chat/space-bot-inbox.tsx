"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { cn } from "@/lib/utils";

export type SpaceBot = { id: string; name: string; description?: string; spaceId: string; spaceName: string };

export function SpaceBotInbox({ space, selected, open }: {
  space: string;
  selected: string | null;
  open: (bot: SpaceBot) => Promise<void>;
}) {
  const [bots, setBots] = useState<SpaceBot[] | null>(null);
  const [opening, setOpening] = useState<string | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      pending = true;
      try {
        const result = await api<{ bots: SpaceBot[] }>(`/api/zakurabot/bots?spaceId=${encodeURIComponent(space)}`, { cacheTtlMs: false, signal: controller.signal });
        if (!controller.signal.aborted) { setBots(result.bots); setError(""); }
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
    {error && <p role="alert" className="px-2 py-3 text-sm text-destructive">{error}</p>}
    {!error && !bots?.length && <p role="status" className="px-2 py-3 text-sm text-muted-foreground">{bots ? "这个 Space 还没有 Bot" : "正在载入 Bots…"}</p>}
    {bots?.map(bot => <button type="button" key={bot.id} disabled={opening !== null} aria-busy={opening === bot.id} aria-pressed={selected === bot.id} className={cn("flex w-full items-center gap-3 rounded-lg px-2 py-3 text-left hover:bg-muted", selected === bot.id && "bg-muted")} onClick={async () => {
      setOpening(bot.id);
      try { await open(bot); }
      catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)); }
      finally { setOpening(null); }
    }}><span aria-hidden="true" className="grid size-9 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">{Array.from(bot.name)[0]}</span><span className="min-w-0"><span className="block truncate text-sm font-medium">{bot.name}</span>{bot.description && <span className="block truncate text-xs text-muted-foreground">{bot.description}</span>}</span></button>)}
  </div>;
}
