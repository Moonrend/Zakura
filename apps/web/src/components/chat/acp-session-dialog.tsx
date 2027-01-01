"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import type { AcpSessionOption } from "@zakura/shared";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { prepareAcpDraft } from "@/lib/acp";
import { api } from "@/lib/api";
import { apiErrorCode } from "@/lib/session-resources";
import type { CloudSession } from "@/lib/cloud-agent";

type Remote = { sessionId: string; title: string; updatedAt?: string; current: boolean; token?: string };
type Page = { sessions: Remote[]; nextCursor?: string | null };

export function AcpSessionDialog({ mode, agentId, sessionId, profile, projects, primary, onClose, onCreated, options, onOptionChange, readOnly, deviceHref }: {
  mode: "remote" | "projects" | "options";
  options?: AcpSessionOption[];
  readOnly: boolean;
  deviceHref?: string | null;
  onOptionChange: (id: string, value: boolean | string) => Promise<void>;
  agentId: string;
  sessionId: string;
  profile: string;
  projects: Array<{ slug: string; name: string; hasWorkspace?: boolean }>;
  primary: string | null;
  onClose: () => void;
  onCreated: (session: CloudSession) => Promise<void>;
}) {
  const { confirm } = useConfirmDialog();
  const [rows, setRows] = useState<Remote[]>([]);
  const [cursor, setCursor] = useState<string | null>();
  const [main, setMain] = useState(primary || projects[0]?.slug || "");
  const [extra, setExtra] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; offline: boolean } | null>(null);
  const base = `/api/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/acp/remote`;
  async function run(work: () => Promise<void>) {
    setBusy(true); setError(null);
    try { await work(); } catch (e) {
      setError({ message: e instanceof Error ? e.message : "操作失败，请重试", offline: apiErrorCode(e) === "node_offline" });
    }
    finally { setBusy(false); }
  }
  function load(next?: string) {
    return run(async () => {
      const page = await api<Page>(`${base}/list`, { method: "POST", json: { cursor: next } });
      setRows(old => Array.from(new Map([...(next === undefined ? [] : old), ...page.sessions].map(row => [row.sessionId, row])).values()));
      setCursor(page.nextCursor ?? null);
    });
  }
  useEffect(() => { if (mode === "remote") void load(); }, [mode, base]);
  async function remove(row: Remote) {
    if (!row.token || !await confirm({ title: "删除远端会话？", description: `将从 ${profile} 永久删除「${row.title || row.sessionId}」。本地记录会保留，之后可能无法恢复远端上下文。`, confirmLabel: "删除远端会话", destructive: true })) return;
    await run(async () => {
      await api(`${base}/delete`, { method: "POST", json: { token: row.token, confirm: true } });
      setRows(old => old.filter(item => item.sessionId !== row.sessionId));
    });
  }
  return <Dialog open onOpenChange={open => { if (!open) onClose(); }}>
    <DialogContent size="sm" className="max-h-[80dvh] overflow-y-auto">
      <DialogHeader><DialogTitle>{{ options: "会话选项", remote: "远端会话", projects: "新建多项目对话" }[mode]}</DialogTitle></DialogHeader>
      {mode === "options" ? <div aria-busy={busy} className="divide-y divide-border/60">
        {options?.map(option => <div key={option.id} className="space-y-1 py-3 first:pt-0">
          {option.type === "boolean" ? <Switch label={option.name} checked={option.currentValue} disabled={busy || readOnly}
            onToggle={() => void run(() => onOptionChange(option.id, !option.currentValue))} /> : (
            <label className="grid min-w-0 gap-2 text-sm">
              <span className="break-words font-medium">{option.name}</span>
              <select className="w-full min-w-0 rounded-lg border border-border bg-background p-2 disabled:opacity-60" disabled={busy || readOnly}
                value={option.currentValue} onChange={e => {
                  const value = e.currentTarget.value;
                  void run(() => onOptionChange(option.id, value));
                }}>
                {!option.groups.some(group => group.options.some(o => o.id === option.currentValue)) && <option disabled value={option.currentValue}>{option.currentValue}</option>}
                {option.groups.map((group, i) => {
                  const choices = group.options.map(o => <option key={o.id} value={o.id}>{o.name}</option>);
                  return group.name ? <optgroup key={i} label={group.name}>{choices}</optgroup> : choices;
                })}
              </select>
            </label>
          )}
          {option.description && <p className="break-words text-xs text-muted-foreground">{option.description}</p>}
        </div>)}
        <p role="status" className="pt-2 text-xs text-muted-foreground">{busy ? "正在应用…" : !options?.length ? "当前会话没有可用选项" : readOnly ? "会话空闲后可修改选项" : "更改会立即应用于当前会话"}</p>
      </div> : mode === "remote" ? <>
        <p className="text-sm text-muted-foreground">{profile} · {primary || "工作区"}</p>
        <ul className="divide-y divide-border/60">{rows.map(row => <li key={row.sessionId} className="flex items-center gap-3 py-2.5">
          <div className="min-w-0 flex-1"><p className="break-all text-sm">{row.title || row.sessionId}</p>
            {row.updatedAt && <time className="text-xs text-muted-foreground" dateTime={row.updatedAt}>{new Date(row.updatedAt).toLocaleString()}</time>}
          </div>
          {row.current ? <span className="text-xs text-muted-foreground">当前会话</span> : row.token && <Button variant="ghost" size="compact" className="text-destructive" disabled={busy} onClick={() => void remove(row)}>删除</Button>}
        </li>)}</ul>
        {!busy && !error && !rows.length && <p className="text-sm">此目录下没有远端会话。</p>}
        {busy ? <p role="status">正在处理…</p> : cursor != null ? <Button variant="secondary" onClick={() => void load(cursor)}>加载更多</Button> : error && <Button onClick={() => void load()}>刷新列表</Button>}
      </> : <>
        <label className="grid gap-2 text-sm">主项目<select className="rounded-lg border border-border bg-background p-2" value={main} onChange={e => { setMain(e.target.value); setExtra([]); }}>
          {projects.map(p => <option key={p.slug} value={p.slug}>{p.name || p.slug}</option>)}
        </select></label>
        <fieldset><legend className="pb-2 text-sm">允许 {profile} 读写的其他项目（最多两个）</legend>
          {projects.filter(p => p.slug !== main).map(p => <label key={p.slug} className="flex items-center gap-2 py-2 text-sm">
            <input type="checkbox" checked={extra.includes(p.slug)} disabled={p.hasWorkspace === false || (!extra.includes(p.slug) && extra.length >= 2)} onChange={e => setExtra(e.target.checked ? [...extra, p.slug] : extra.filter(x => x !== p.slug))} />
            {p.name} <span className="text-xs text-muted-foreground">{p.slug}</span>
          </label>)}
        </fieldset>
        <Button loading={busy} disabled={!main || !extra.length || busy} onClick={() => void run(async () => {
          const result = await prepareAcpDraft(agentId, profile, main, crypto.randomUUID(), { additionalProjects: extra });
          await onCreated(result.session); onClose();
        })}>授权并新建对话</Button>
      </>}
      {error && <p role="alert" className="text-sm text-destructive">{error.message}
        {error.offline && deviceHref && <Link href={deviceHref} className="ml-2 text-foreground underline">查看设备</Link>}
      </p>}
    </DialogContent>
  </Dialog>;
}
