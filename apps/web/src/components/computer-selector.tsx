"use client";

import { useEffect, useRef, useState } from "react";
import { Check, ChevronDown, Loader2, Monitor } from "lucide-react";
import { api } from "@/lib/api";
import { toast } from "sonner";
import { announceComputerSelection, COMPUTER_SELECTION_EVENT, computerErrorMessage, sessionFromSelectionUrl, type ComputerSelectionDetail } from "@/lib/session-resources";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

type ComputerOption = { id: string; name: string; provider: string; role?: string; directOnline?: boolean };
type Selection = { computerId: string | null; serverComputerId?: string };

// The selector remounts for every conversation. Starting from the last answer
// keeps the trigger from flashing a spinner and a placeholder on each switch;
// the request still runs and corrects it. The catalog is the agent's, so it is
// cached per agent; the selection is cached per conversation.
const catalogCache = new Map<string, ComputerOption[]>();
const selectionCache = new Map<string, string>();
const catalogScope = (url: string) => url.replace(/\/sessions\/[^/]+\/computers$/, "/computers");

// The empty value means "follow the Space server computer"; the server computer
// itself is never listed separately because choosing it means the same thing.
// Mount with an identity key: pending requests must never update another chat.
// open/onOpenChange let the conversation's resource notice open this menu.
export function ComputerSelector({ selectionUrl, draft, catalogUrl, label, hint, open, onOpenChange, refreshKey, workbench }: {
  catalogUrl: string;
  label: string;
  hint?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  refreshKey?: number;
} & (
  | { selectionUrl: string; draft?: never; workbench?: never }
  | { selectionUrl?: never; draft: { value: string; select: (id: string) => void; sending: boolean }; workbench?: never }
  | { selectionUrl?: never; draft?: never; workbench: { selectedId: string | null; select: (id: string) => void } }
)) {
  const scope = catalogScope(catalogUrl);
  const [items, setItems] = useState<ComputerOption[]>(() => catalogCache.get(scope) ?? []);
  const [savedValue, setValue] = useState(() => selectionUrl ? selectionCache.get(selectionUrl) ?? "" : "");
  const value = workbench ? workbench.selectedId : draft?.value ?? savedValue;
  const [loading, setLoading] = useState(true);
  // A first load with nothing cached shows its spinner only once it is slow.
  const [slow, setSlow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const generation = useRef(0);
  const saving = useRef(false);
  const cached = catalogCache.has(scope);
  useEffect(() => {
    if (open) setRetry(n => n + 1);
  }, [open]);
  useEffect(() => {
    if (!loading) {
      setSlow(false);
      return;
    }
    const timer = setTimeout(() => setSlow(true), 300);
    return () => clearTimeout(timer);
  }, [loading]);
  useEffect(() => {
    const current = ++generation.current;
    const controller = new AbortController();
    setLoading(true); setError("");
    Promise.all([
      api<ComputerOption[]>(catalogUrl, { cacheTtlMs: false }),
      selectionUrl ? api<Selection>(selectionUrl, { cacheTtlMs: false, signal: controller.signal }) : null,
    ]).then(([computers, selection]) => {
      if (current !== generation.current) return;
      catalogCache.set(catalogScope(catalogUrl), computers);
      setItems(computers);
      if (selectionUrl && selection) {
        selectionCache.set(selectionUrl, selection.computerId ?? "");
        setValue(selection.computerId ?? "");
      }
    }).catch(e => {
      if (current === generation.current) setError(computerErrorMessage(e, "加载电脑选择失败"));
    }).finally(() => {
      if (current === generation.current) setLoading(false);
    });
    return () => { generation.current++; controller.abort(); };
  }, [selectionUrl, catalogUrl, retry, refreshKey]);

  // The resource notice can switch this conversation to the workspace.
  useEffect(() => {
    if (!selectionUrl) return;
    const session = sessionFromSelectionUrl(selectionUrl);
    if (!session || typeof window === "undefined") return;
    const onSelection = (event: Event) => {
      const detail = (event as CustomEvent<ComputerSelectionDetail>).detail;
      if (!detail || detail.agentId !== session.agentId || detail.sessionId !== session.sessionId || saving.current) return;
      selectionCache.set(selectionUrl, detail.computerId ?? "");
      setValue(detail.computerId ?? "");
      setRetry(n => n + 1);
    };
    window.addEventListener(COMPUTER_SELECTION_EVENT, onSelection);
    return () => window.removeEventListener(COMPUTER_SELECTION_EVENT, onSelection);
  }, [selectionUrl]);

  async function select(computerId: string) {
    if (workbench) {
      workbench.select(computerId);
      return;
    }
    if (draft) {
      if (!draft.sending) draft.select(computerId);
      return;
    }
    if (saving.current) return;
    saving.current = true; setBusy(true);
    const current = generation.current;
    try {
      const result = await api<Selection>(selectionUrl, { method: "PUT", json: { computerId: computerId || null } });
      // Notify the conversation even if its selector has since unmounted.
      selectionCache.set(selectionUrl, result.computerId ?? "");
      setValue(result.computerId ?? "");
      const session = sessionFromSelectionUrl(selectionUrl);
      if (session) announceComputerSelection({ ...session, computerId: result.computerId ?? null });
    } catch (e) {
      if (current === generation.current) toast.error(computerErrorMessage(e, "切换电脑失败"));
    } finally {
      saving.current = false;
      setBusy(false);
    }
  }
  const server = items.find(c => c.role === "server");
  const attached = items.filter(c => c.role !== "server");
  // Viewing the server is an explicit target even when execution is remote.
  const serverValue = workbench ? server?.id : "";
  const selected = items.find(c => c.id === value);
  if (workbench && items.length < 2 && (!value || selected)) return null;
  const selectedName = value === null ? "选择电脑" : value === serverValue ? server?.name ?? "工作区" : selected?.name ?? "当前电脑不可用";

  return (
    <DropdownMenu open={open} onOpenChange={next => {
      if (open === undefined && next && !saving.current) setRetry(n => n + 1);
      onOpenChange?.(next);
    }}>
      <DropdownMenuTrigger
        disabled={(loading && !cached) || busy || draft?.sending}
        render={
          <button
            type="button"
            aria-label={label}
            aria-busy={loading || busy}
            title={workbench ? undefined : error || selectedName}
            className={`inline-flex h-7 min-w-0 items-center gap-1.5 rounded-[4px] px-1.5 text-caption text-muted-foreground outline-none hover:bg-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-default disabled:opacity-60 ${workbench ? "max-w-[min(34%,12rem)]" : "max-w-[min(14rem,60vw)]"}`}
          />
        }
      >
        {busy || (loading && !cached && slow) ? <Loader2 className="size-3.5 shrink-0 animate-spin" /> : workbench ? null : <Monitor className="size-3.5 shrink-0" />}
        <span className="min-w-0 truncate">{error ? "电脑不可用" : selectedName}</span>
        <ChevronDown className="size-3 shrink-0 opacity-45" />
      </DropdownMenuTrigger>
      <DropdownMenuContent side={workbench ? "bottom" : "top"} align="start" sideOffset={6} className="w-64 max-w-[calc(100vw-2rem)]">
        {error ? (
          <>
            <p role="alert" className="px-2 py-1.5 text-caption text-destructive">{error}</p>
            <DropdownMenuItem onClick={() => setRetry(n => n + 1)}>重试</DropdownMenuItem>
          </>
        ) : (
          <>
            <DropdownMenuItem disabled={loading || busy || serverValue === undefined} onClick={() => { if (serverValue !== undefined) void select(serverValue); }}>
              <Monitor className="size-3.5" />
              <span className="min-w-0 flex-1 truncate">{server?.name ?? "工作区"}</span>
              {!workbench && <span className="text-caption text-muted-foreground">服务器电脑</span>}
              {value === serverValue ? <Check className="size-3.5" /> : null}
            </DropdownMenuItem>
            {value && !selected ? (
              <DropdownMenuItem disabled>当前电脑不可用</DropdownMenuItem>
            ) : null}
            {attached.map(c => (
              <DropdownMenuItem key={c.id} disabled={loading || busy || c.directOnline === false} onClick={() => void select(c.id)}>
                <Monitor className="size-3.5" />
                <span className="min-w-0 flex-1 truncate">{c.name}</span>
                {!workbench && <span className="text-caption text-muted-foreground">{c.provider === "remote_agent" ? c.directOnline === false ? "直连 · 离线" : "直连电脑" : c.provider}</span>}
                {value === c.id ? <Check className="size-3.5" /> : null}
              </DropdownMenuItem>
            ))}
            {hint && <p className="px-2 py-1.5 text-caption text-muted-foreground">{hint}</p>}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
