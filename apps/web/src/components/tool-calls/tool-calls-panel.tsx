"use client";

import { Fragment, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { ChevronDown, ChevronRight } from "lucide-react";
import { safeConnectionText, safeToolPayload } from "@/lib/connection-text";
import { api } from "@/lib/api";
import { fetchAgents } from "@/lib/agents";
import { builtinToolLabel } from "@/lib/builtin-tool-label";
import { BuiltinToolDetail, toolFields } from "@/components/chat/builtin-tool-detail";
import { PageHeader, PageShell, SettingsLoadError, tableGroupClass } from "@/components/settings-shell";
import { DataTablePagination, ListToolbar } from "@/components/ui/data-table";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";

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

const tableBox =
  tableGroupClass;

const STATUS_OPTIONS = [
  { value: "all", label: "全部状态" },
  { value: "ok", label: "仅成功" },
  { value: "error", label: "仅失败" },
] as const;

function CallRow({
  item,
  index,
  showAgent,
  spaceId,
}: {
  item: ToolCallItem;
  index: number;
  showAgent: boolean;
  spaceId?: string;
}) {
  const [open, setOpen] = useState(false);
  const label = builtinToolLabel(item.qualifiedName);
  const agent = item.agentName || item.agentSlug || (item.agentId ? "Agent" : "团队");
  const columns = showAgent ? 6 : 5;

  return (
    <Fragment>
      <TableRow index={index} className="cursor-pointer" onClick={() => setOpen(!open)}>
        <TableCell>
          <button
            type="button"
            aria-expanded={open}
            className="flex min-w-0 items-center gap-1.5 text-left font-medium text-foreground outline-none focus-visible:underline"
            onClick={(e) => {
              e.stopPropagation();
              setOpen(!open);
            }}
          >
            {open ? <ChevronDown aria-hidden className="size-3.5 shrink-0" /> : <ChevronRight aria-hidden className="size-3.5 shrink-0" />}
            <span className="min-w-0 wrap-anywhere">{label ?? item.qualifiedName}</span>
          </button>
        </TableCell>
        <TableCell className={item.isError ? "text-destructive group-[.is-active]/row:text-destructive" : undefined}>
          {item.isError ? "失败" : "成功"}
        </TableCell>
        {showAgent ? (
          <TableCell>
            {item.agentId && spaceId ? (
              <Link
                href={`/dashboard/spaces/${encodeURIComponent(spaceId)}?agent=${encodeURIComponent(item.agentId)}`}
                className="underline decoration-foreground/25 underline-offset-[3px] hover:text-foreground hover:decoration-foreground"
                onClick={(e) => e.stopPropagation()}
              >
                {agent}
              </Link>
            ) : (
              agent
            )}
          </TableCell>
        ) : null}
        <TableCell>{item.apiKeyName || "—"}</TableCell>
        <TableCell className="text-right tabular-nums">{formatDuration(item.durationMs)}</TableCell>
        <TableCell>
          <time dateTime={item.createdAt} title={new Date(item.createdAt).toLocaleString()}>
            {formatTime(item.createdAt)}
          </time>
        </TableCell>
      </TableRow>
      {open ? (
        <tr>
          <td colSpan={columns} className="border-b border-accent/40 px-3 pt-1 pb-4 text-body">
            {label ? (
              <BuiltinToolDetail
                name={item.qualifiedName.replace(/^re_/, "")}
                args={toolFields(safeToolPayload(item.argsJson))}
                result={safeToolPayload(prettyResultJson(item.resultJson))}
                failed={item.isError}
              />
            ) : (
              <dl className="grid gap-4 md:grid-cols-2">
                {[["参数", item.argsJson], ["结果", prettyResultJson(item.resultJson)]].map(([name, value]) => (
                  <div className="min-w-0" key={name}>
                    <dt className="text-caption text-muted-foreground">{name}</dt>
                    <dd>
                      <pre className="mt-1 max-h-64 overflow-auto font-mono text-caption whitespace-pre-wrap">{safeToolPayload(value)}</pre>
                    </dd>
                  </div>
                ))}
              </dl>
            )}
          </td>
        </tr>
      ) : null}
    </Fragment>
  );
}

export function ToolCallsPanel({
  title = "调用分析",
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
  const agentOptions = [{ value: "all", label: "全部 Agent" }, ...agents.map((a) => ({ value: a.id, label: a.name }))];
  const keySelectOptions = [{ value: "all", label: "全部密钥" }, ...keyOptions.map((k) => ({ value: k.id, label: k.name }))];
  const filtered = Boolean(q) || apiKeyId !== "all" || status !== "all";
  const showAgent = !agentId;
  const columns = showAgent ? 6 : 5;

  return (
    <PageShell>
      <PageHeader title={title} description="Agent 和 API 密钥调用工具的记录。点一行查看参数和结果。" />

      <div className="flex flex-col gap-3">
        <ListToolbar>
          <form
            className="min-w-0"
            onSubmit={(e) => {
              e.preventDefault();
              setQ(draftQ);
              setOffset(0);
            }}
          >
            <SearchField
              size="compact"
              className="w-60"
              aria-label="搜索工具名，按回车搜索"
              placeholder="搜索工具名"
              value={draftQ}
              onValueChange={(value) => {
                setDraftQ(value);
                if (!value && q) {
                  setQ("");
                  setOffset(0);
                }
              }}
            />
          </form>

          {showAgentFilter && !agentId ? (
            <Select
              size="compact"
              value={filterAgentId}
              disabled={!agents.length}
              onValueChange={(v) => {
                setFilterAgentId(v);
                setOffset(0);
              }}
            >
              <SelectTrigger aria-label="筛选 Agent" className="w-40" />
              <SelectContent>
                {agentOptions.map((option, index) => (
                  <SelectItem key={option.value} index={index} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}

          <Select
            size="compact"
            value={apiKeyId}
            onValueChange={(v) => {
              setApiKeyId(v);
              setOffset(0);
            }}
          >
            <SelectTrigger aria-label="筛选密钥" className="w-40" />
            <SelectContent>
              {keySelectOptions.map((option, index) => (
                <SelectItem key={option.value} index={index} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select
            size="compact"
            value={status}
            onValueChange={(v) => {
              if (v === "all" || v === "ok" || v === "error") setStatus(v);
              setOffset(0);
            }}
          >
            <SelectTrigger aria-label="调用状态" className="w-32" />
            <SelectContent>
              {STATUS_OPTIONS.map((option, index) => (
                <SelectItem key={option.value} index={index} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </ListToolbar>

        {loadError ? (
          <SettingsLoadError label="调用记录" error={loadError} onRetry={() => setRetry((v) => v + 1)} />
        ) : loading && !items.length ? (
          <PageLoading rows={6} />
        ) : (
          <div className={tableBox}>
            <Table size="compact">
              <TableHeader>
                <TableRow>
                  <TableHead>工具</TableHead>
                  <TableHead className="w-16">状态</TableHead>
                  {showAgent ? <TableHead className="w-36">Agent</TableHead> : null}
                  <TableHead className="w-36">密钥</TableHead>
                  <TableHead className="w-20 text-right">耗时</TableHead>
                  <TableHead className="w-32">时间</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((item, index) => (
                  <CallRow
                    key={item.id}
                    item={item}
                    index={index}
                    showAgent={showAgent}
                    spaceId={item.agentId ? agentSpaceIds.get(item.agentId) ?? undefined : undefined}
                  />
                ))}
                {!items.length ? (
                  <TableEmpty
                    columns={columns}
                    title={filtered ? "没有符合条件的调用" : "还没有调用记录"}
                    description={filtered ? undefined : "Agent 或 API 密钥调用工具后，记录会出现在这里。"}
                  />
                ) : null}
              </TableBody>
            </Table>
          </div>
        )}

        {!loadError && items.length ? (
          <div className="flex flex-col gap-2">
            {stats && stats.total > 0 && !filtered ? (
              <p className="text-caption text-muted-foreground tabular-nums">
                共 {stats.total} 次调用，失败 {stats.errors} 次，平均耗时 {formatDuration(stats.avgDurationMs)}。
              </p>
            ) : null}
            {offset > 0 || total > limit ? (
              <DataTablePagination
                page={Math.floor(offset / limit) + 1}
                pageSize={limit}
                total={total}
                loading={loading}
                onPageChange={(page) => setOffset((page - 1) * limit)}
              />
            ) : null}
          </div>
        ) : null}
      </div>
    </PageShell>
  );
}
