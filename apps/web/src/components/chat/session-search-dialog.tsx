"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { Loader2, Search, X } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  searchCloudSessions,
  type CloudSearchHit,
  type CloudSession,
} from "@/lib/cloud-agent";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { cn } from "@/lib/utils";
import { resolveSessionKindBadge } from "./chat-helpers";
import { SessionKindPill } from "./chat-session-row";

const KBD = "rounded-md bg-background px-1.5 py-0.5 font-sans text-[10px] leading-none text-muted-foreground shadow-[0_0_0_1px_var(--border)]";

export function SessionSearchDialog({
  open,
  onOpenChange,
  agentId,
  agentName,
  sessions,
  onPick,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  agentId: string | null;
  agentName?: string | null;
  sessions: CloudSession[];
  onPick: (hit: CloudSearchHit) => void;
}) {
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<CloudSearchHit[] | null>(null);
  const [activeIndex, setActiveIndex] = useState(0);
  const listRef = useRef<HTMLDivElement | null>(null);
  const searching = q.trim().length > 0;
  const localHits = useFuzzySearch(sessions, q, {
    keys: ["title"],
    emptyReturnsAll: false,
    limit: 20,
  });

  useEffect(() => {
    if (!open) return;
    const query = q.trim();
    if (!query || !agentId) {
      setHits(null);
      return;
    }
    let active = true;
    setHits(null);
    const timer = setTimeout(() => {
      void searchCloudSessions(query, agentId ?? undefined, 80)
        .then((r) => { if (active) setHits(r.results); })
        .catch(() => { if (active) setHits([]); });
    }, 200);
    return () => { active = false; clearTimeout(timer); };
  }, [open, q, agentId]);

  const merged = useMemo<CloudSearchHit[] | null>(() => {
    if (!searching) return null;
    const local: CloudSearchHit[] = localHits.map((s) => ({
      ...s,
      snippet: null,
      agentName: agentName ?? null,
      agentSlug: null,
    }));
    if (hits === null) return local;
    const seen = new Set(hits.map((h) => h.id));
    return [...hits, ...local.filter((h) => !seen.has(h.id))];
  }, [searching, localHits, hits, agentName]);

  useEffect(() => {
    setActiveIndex(0);
  }, [merged]);

  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-index="${activeIndex}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [activeIndex]);

  const pick = (hit: CloudSearchHit) => {
    onPick(hit);
    onOpenChange(false);
  };

  const count = merged?.length ?? 0;
  const remoteLoading = searching && hits === null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="chat-layer-2 top-[calc(var(--vv-offset-top,0px)+min(18vh,8rem))] flex max-h-[min(calc(var(--vv-height,100dvh)-2rem),34rem)] w-full min-w-0 translate-y-0 flex-col gap-0 overflow-hidden p-0 data-starting-style:translate-y-2 data-ending-style:translate-y-1.5 sm:max-w-xl"
        showCloseButton={false}
      >
        <DialogTitle className="sr-only">搜索对话</DialogTitle>
        <DialogDescription className="sr-only">匹配当前 Agent 的对话标题和消息内容</DialogDescription>
        <div className="flex shrink-0 items-center gap-2.5 border-b border-border px-4">
          <Search className="size-4 shrink-0 text-muted-foreground" aria-hidden />
          <input
            type="text"
            value={q}
            autoFocus
            name="session-search"
            autoComplete="off"
            spellCheck={false}
            role="combobox"
            aria-expanded={count > 0}
            aria-controls="session-search-results"
            aria-activedescendant={count > 0 ? `session-search-hit-${activeIndex}` : undefined}
            aria-label="搜索对话"
            placeholder="搜索标题或消息内容…"
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" && count > 0) {
                e.preventDefault();
                setActiveIndex((i) => (i + 1) % count);
              } else if (e.key === "ArrowUp" && count > 0) {
                e.preventDefault();
                setActiveIndex((i) => (i - 1 + count) % count);
              } else if (e.key === "Enter" && merged?.[activeIndex]) {
                e.preventDefault();
                pick(merged[activeIndex]);
              } else if (e.key === "Escape" && q) {
                e.preventDefault();
                e.stopPropagation();
                setQ("");
              }
            }}
            className="h-12 min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground md:text-[15px]"
          />
          {remoteLoading ? (
            <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" aria-label="搜索中" />
          ) : null}
          {q ? (
            <button
              type="button"
              aria-label="清空搜索"
              onClick={() => setQ("")}
              className="shrink-0 rounded-md p-1 text-muted-foreground transition-colors duration-150 ease-fluid hover:bg-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
            >
              <X className="size-3.5" />
            </button>
          ) : (
            <button
              type="button"
              onClick={() => onOpenChange(false)}
              className="shrink-0 rounded-md px-1 py-1 text-xs text-muted-foreground transition-colors duration-150 ease-fluid hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
            >
              <kbd className={cn(KBD, "max-md:hidden")}>Esc</kbd>
              <span className="md:hidden">取消</span>
            </button>
          )}
        </div>

        <div
          ref={listRef}
          id="session-search-results"
          role="listbox"
          aria-label="搜索结果"
          className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain p-1.5"
        >
          {!searching ? (
            <p className="px-3 py-8 text-center text-sm text-muted-foreground">
              输入关键词，搜索当前 Agent 的对话标题和正文。
            </p>
          ) : merged === null || (merged.length === 0 && hits === null) ? (
            <div className="flex items-center justify-center gap-2 py-8 text-sm text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden />
              搜索中…
            </div>
          ) : merged.length === 0 ? (
            <p className="px-3 py-8 text-center text-sm text-muted-foreground">
              没有匹配「{q.trim()}」的对话
            </p>
          ) : (
            merged.map((hit, index) => {
              const badge = resolveSessionKindBadge(hit);
              const active = index === activeIndex;
              return (
                <button
                  key={hit.id}
                  id={`session-search-hit-${index}`}
                  data-index={index}
                  type="button"
                  role="option"
                  aria-selected={active}
                  tabIndex={-1}
                  onMouseMove={() => { if (!active) setActiveIndex(index); }}
                  onClick={() => pick(hit)}
                  className={cn(
                    "flex w-full min-w-0 flex-col gap-1 rounded-lg px-3 py-2 text-left transition-colors duration-100 ease-fluid",
                    active ? "bg-hover text-foreground" : "text-foreground/85",
                  )}
                >
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span className="min-w-0 flex-1 truncate text-sm">{hit.title}</span>
                    {badge ? <SessionKindPill badge={badge} /> : null}
                    {hit.project ? (
                      <span className="max-w-[7rem] shrink-0 truncate text-[11px] text-muted-foreground">
                        {hit.project}
                      </span>
                    ) : null}
                    {hit.agentName && hit.agentId !== agentId ? (
                      <span className="max-w-[6rem] shrink-0 truncate text-[11px] text-muted-foreground">
                        {hit.agentName}
                      </span>
                    ) : null}
                  </span>
                  {hit.snippet ? (
                    <span className="line-clamp-2 break-words whitespace-pre-wrap text-xs text-muted-foreground">
                      {hit.snippet}
                    </span>
                  ) : null}
                </button>
              );
            })
          )}
        </div>

        {count > 0 ? (
          <div className="flex shrink-0 items-center gap-3 border-t border-border bg-[var(--chat-sidebar)] px-4 py-2 text-[11px] text-muted-foreground max-md:hidden">
            <span className="flex items-center gap-1"><kbd className={KBD}>↑</kbd><kbd className={KBD}>↓</kbd>选择</span>
            <span className="flex items-center gap-1"><kbd className={KBD}>↵</kbd>打开</span>
            <span className="ml-auto tabular-nums">{count} 条结果</span>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
