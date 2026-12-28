"use client";

import { SettingsSection } from "@/components/settings-shell";
import { AgentSelect } from "@/components/agent-select";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { ChevronDown, ChevronRight, Search } from "lucide-react";
import { safeConnectionText, safeToolPayload } from "@/lib/connection-text";
import { api } from "@/lib/api";
import { fetchAgents } from "@/lib/agents";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { builtinToolLabel } from "@/lib/builtin-tool-label";
import { BuiltinToolDetail, toolFields } from "@/components/chat/builtin-tool-detail";

export type ToolCallItem = {
  id: string;
  apiKeyId: string | null;
  agentId: string | null;
  qualifiedName: string;
  localName: string;
  providerId: string;
  instanceId: string | null;
  argsJson: string;
  resultJson: string;
  isError: boolean;
  durationMs: number;
  createdAt: string;
  agentName?: string | null;
  agentSlug?: string | null;
  apiKeyName?: string | null;
  apiKeyPrefix?: string | null;
};

export type ToolCallStats = {
  total: number;
  errors: number;
  avgDurationMs: number;
  last24h: number;
  byAgent: Array<{ agentId: string | null; agentName: string | null; count: number }>;
  byApiKey: Array<{
    apiKeyId: string | null;
    apiKeyName: string | null;
    keyPrefix: string | null;
    count: number;
  }>;
  byTool: Array<{ qualifiedName: string; count: number; errors: number }>;
};

type KeyOption = { id: string; name: string; keyPrefix: string; agentId?: string | null };
function formatDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`;
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${Math.round(ms / 1000)}s`;
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  const now = Date.now();
  const diff = now - d.getTime();
  if (diff < 60_000) return "刚刚";
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`;
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`;
  return d.toLocaleString();
}

/** 展开历史 { isError, text } 包装，并美化内层 JSON */
function prettyResultJson(raw: string): string {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      const record = parsed as Record<string, unknown>;
      if (
        "isError" in record &&
        typeof record.text === "string" &&
        Object.keys(record).every((k) => k === "isError" || k === "text")
      ) {
        const text = record.text;
        try {
          return JSON.stringify(JSON.parse(text), null, 2);
        } catch {
          return text;
        }
      }
    }
    if (typeof parsed === "string") return parsed;
    return JSON.stringify(parsed, null, 2);
  } catch {
    return raw;
  }
}

function CallRow({
  item,
  showAgent,
  spaceId,
}: {
  item: ToolCallItem;
  showAgent: boolean;
  spaceId?: string;
}) {
  const [open, setOpen] = useState(false);
  const label = builtinToolLabel(item.qualifiedName);

  const agent = item.agentName || item.agentSlug || (item.agentId ? "Agent" : "团队");
  return (
    <li className="py-1">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}
        className="flex min-h-10 w-full items-center gap-2 rounded-lg text-left text-sm transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring active:bg-selected">
        <span className="min-w-0 flex-1 font-medium">{label ?? item.qualifiedName}</span>
        <span className={item.isError ? "text-destructive" : "text-muted-foreground"}>
          {item.isError ? "失败" : "成功"}
        </span>
        {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
      </button>
      <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-[13px] text-muted-foreground">
        <time dateTime={item.createdAt} title={new Date(item.createdAt).toLocaleString()}>{formatTime(item.createdAt)}</time>
        <span>{formatDuration(item.durationMs)}</span>
        {showAgent && (item.agentId && spaceId ? (
          <Link href={`/dashboard/spaces/${encodeURIComponent(spaceId)}?agent=${encodeURIComponent(item.agentId)}`}
            className="underline underline-offset-2 hover:text-foreground">{agent}</Link>
        ) : <span>{agent}</span>)}
        {item.apiKeyName && <span>{item.apiKeyName}</span>}
      </div>
      {open && (
        <div className="mt-3 min-w-0 rounded-xl bg-surface-2 p-3 text-sm">
          {label ? (
            <BuiltinToolDetail name={item.qualifiedName.replace(/^re_/, "")}
              args={toolFields(safeToolPayload(item.argsJson))}
              result={safeToolPayload(prettyResultJson(item.resultJson))} failed={item.isError} />
          ) : (
            <dl className="grid gap-4 md:grid-cols-2">
              {[["参数", item.argsJson], ["结果", prettyResultJson(item.resultJson)]].map(([name, value]) => (
                <div className="min-w-0" key={name}>
                  <dt className="text-muted-foreground">{name}</dt>
                  <dd><pre className="mt-1 max-h-64 overflow-auto whitespace-pre-wrap text-[13px]">{safeToolPayload(value)}</pre></dd>
                </div>
              ))}
            </dl>
          )}
        </div>
      )}
    </li>
  );
}

export function ToolCallsPanel({
  title = "工具调用",
  agentId,
  showAgentFilter = true,
}: {
  title?: string;
  agentId?: string;
  showAgentFilter?: boolean;
}) {
  const [stats, setStats] = useState<ToolCallStats | null>(null);
  const [items, setItems] = useState<ToolCallItem[]>([]);
  const [total, setTotal] = useState(0);
  const [q, setQ] = useState("");
  const [draftQ, setDraftQ] = useState("");
  const [apiKeyId, setApiKeyId] = useState("all");
  const [filterAgentId, setFilterAgentId] = useState(agentId ?? "all");
  const [status, setStatus] = useState<"all" | "ok" | "error">("all");
  const [keys, setKeys] = useState<KeyOption[]>([]);
  const [agents, setAgents] = useState<Awaited<ReturnType<typeof fetchAgents>>>([]);
  const agentSpaceIds = useMemo(() => new Map(agents.map(a => [a.id, a.spaceId])), [agents]);
  const [loadError, setLoadError] = useState("");
  const [retry, setRetry] = useState(0);
  const [loading, setLoading] = useState(true);
  const [offset, setOffset] = useState(0);
  const limit = 40;

  const listUrl = useMemo(() => {
    const base = agentId ? `/api/agents/${agentId}/tool-calls` : "/api/tool-calls";
    const params = new URLSearchParams();
    if (q.trim()) params.set("q", q.trim());
    if (apiKeyId !== "all") params.set("apiKeyId", apiKeyId);
    if (!agentId && filterAgentId !== "all") params.set("agentId", filterAgentId);
    if (status === "error") params.set("isError", "1");
    if (status === "ok") params.set("isError", "0");
    params.set("limit", String(limit));
    params.set("offset", String(offset));
    return `${base}?${params}`;
  }, [agentId, q, apiKeyId, filterAgentId, status, offset]);

  const statsUrl = agentId
    ? `/api/agents/${agentId}/tool-calls/stats`
    : filterAgentId !== "all"
      ? `/api/tool-calls/stats?agentId=${encodeURIComponent(filterAgentId)}`
      : "/api/tool-calls/stats";

  useEffect(() => {
    const report = (err: unknown) => toast.error(safeConnectionText(err));
    void api<KeyOption[]>("/api/api-keys").then(setKeys).catch(report);
    void fetchAgents().then(setAgents).catch(report);
  }, [retry]);

  useEffect(() => {
    let current = true;
    setLoading(true);
    setLoadError("");
    void api<{ items: ToolCallItem[]; total: number }>(listUrl).then((res) => {
      if (!current) return;
      setItems(res.items);
      setTotal(res.total);
    }).catch((err) => {
      if (current) setLoadError(safeConnectionText(err));
    }).finally(() => {
      if (current) setLoading(false);
    });
    return () => { current = false; };
  }, [listUrl, retry]);

  useEffect(() => {
    let current = true;
    setStats(null);
    void api<ToolCallStats>(statsUrl).then((res) => {
      if (current) setStats(res);
    }).catch((err) => {
      if (current) toast.error(safeConnectionText(err));
    });
    return () => { current = false; };
  }, [statsUrl, retry]);

  const keyOptions = agentId
    ? keys.filter((k) => k.agentId === agentId || !k.agentId)
    : keys;

  return (
    <div className="space-y-5 [overflow-wrap:anywhere]">
      <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">{title}</h1>
      <SettingsSection aria-label="调用筛选">
        <div className="grid min-w-0 grid-cols-2 items-center gap-2 sm:flex sm:flex-wrap">
          <form className="col-span-2 flex min-w-0 flex-1 basis-52 gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              setQ(draftQ);
              setOffset(0);
            }}
          >
            <Input
              value={draftQ}
              onChange={(e) => setDraftQ(e.target.value)}
              aria-label="工具名" list="recent-tools" placeholder="搜索工具名"
              className="h-9 min-w-0"
            />
            <datalist id="recent-tools">
              {stats?.byTool.map(t => (
                <option key={t.qualifiedName} value={t.qualifiedName}>{builtinToolLabel(t.qualifiedName)} · {t.count} 次，失败 {t.errors} 次</option>
              ))}
            </datalist>
            <Button type="submit" aria-label="搜索" variant="outline">
              <Search className="h-3.5 w-3.5" />
            </Button>
          </form>

          {showAgentFilter && !agentId ? (
            <AgentSelect label="筛选 Agent" agents={agents} value={filterAgentId} className="min-w-0 sm:w-36"
              extraOption={{ value: "all", label: "全部 Agent" }} onChange={id => {
                setFilterAgentId(id);
                setOffset(0);
              }} />
          ) : null}

          <Select
            value={apiKeyId}
            onValueChange={(v) => {
              if (v == null) return;
              setApiKeyId(v);
              setOffset(0);
            }}
            items={[
              { value: "all", label: "全部密钥" },
              ...keyOptions.map((k) => ({
                value: k.id,
                label: k.name,
              })),
            ]}
          >
            <SelectTrigger aria-label="筛选密钥" className="w-full min-w-0 sm:w-36">
              <SelectValue placeholder="API Key" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部密钥</SelectItem>
              {keyOptions.map((k) => (
                <SelectItem key={k.id} value={k.id}>
                  {k.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select
            value={status}
            onValueChange={(v) => {
              if (v == null) return;
              setStatus(v as "all" | "ok" | "error");
              setOffset(0);
            }}
            items={[
              { value: "all", label: "全部状态" },
              { value: "ok", label: "仅成功" },
              { value: "error", label: "仅失败" },
            ]}
          >
            <SelectTrigger aria-label="调用状态" className="w-full min-w-0 sm:w-32">
              <SelectValue placeholder="状态" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部状态</SelectItem>
              <SelectItem value="ok">仅成功</SelectItem>
              <SelectItem value="error">仅失败</SelectItem>
            </SelectContent>
          </Select>
        </div>

        {stats && stats.total > 0 && !q && apiKeyId === "all" && status === "all" && (
          <p className="text-sm text-muted-foreground tabular-nums">
            共 {stats.total} 次，失败 {stats.errors} 次，平均耗时 {formatDuration(stats.avgDurationMs)}
          </p>
        )}
      </SettingsSection>
      {loadError ? (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm">
          {loadError}<Button size="sm" variant="outline" onClick={() => setRetry(v => v + 1)}>重试</Button>
        </div>
      ) : loading || !items.length ? (
        <p role="status" className="text-sm text-muted-foreground">{loading ? "加载中…" : "暂无调用记录"}</p>
      ) : (
        <SettingsSection>
          <ul className="space-y-1">
            {items.map((item) => (
              <CallRow
                key={item.id}
                item={item}
                showAgent={!agentId}
                spaceId={item.agentId ? agentSpaceIds.get(item.agentId) ?? undefined : undefined}
              />
            ))}
          </ul>
        </SettingsSection>
      )}
      {!loadError && (offset > 0 || total > limit) && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
          <span>第 {Math.floor(offset / limit) + 1} 页，共 {total} 条</span>
          <div className="flex gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={offset <= 0 || loading}
              onClick={() => setOffset((o) => Math.max(0, o - limit))}
            >
              上一页
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={offset + limit >= total || loading}
              onClick={() => setOffset((o) => o + limit)}
            >
              下一页
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
