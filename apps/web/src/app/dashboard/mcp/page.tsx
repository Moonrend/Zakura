"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { ChevronRight, CloudDownload, RefreshCw, Store } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { statusVariant } from "@/lib/agents";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { SettingsHeader, TableActions } from "@/components/settings-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";
import { NoSearchResult, SearchField } from "@/components/ui/search-field";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

type McpInstanceRow = {
  id: string;
  name: string;
  slug: string;
  providerId: string;
  provider?: { name?: string | null; category?: string | null } | null;
  status: string;
  endpointUrl?: string | null;
  config?: Record<string, unknown>;
  lastError?: string | null;
};

function isMcpInstance(inst: McpInstanceRow): boolean {
  return (
    inst.provider?.category === "mcp" ||
    inst.providerId === "generic-mcp" ||
    inst.providerId === "stdio-mcp" ||
    inst.providerId === "openviking"
  );
}

function providerTypeLabel(inst: McpInstanceRow): string {
  if (inst.providerId === "generic-mcp") return "HTTP";
  if (inst.providerId === "stdio-mcp") return "Stdio";
  if (inst.providerId === "openviking") return "OpenViking";
  return inst.provider?.name || inst.providerId;
}

function instanceStatusLabel(inst: McpInstanceRow): string {
  const remote = inst.providerId !== "stdio-mcp";
  if (inst.status === "running") return remote ? "已启用" : "运行中";
  if (inst.status === "starting") return remote ? "启用中" : "启动中";
  if (inst.status === "stopping") return remote ? "停用中" : "停止中";
  if (inst.status === "stopped") return remote ? "未启用" : "已停止";
  if (inst.status === "error") return "异常";
  return inst.status;
}

function resolveEndpointDisplay(inst: McpInstanceRow): string {
  if (typeof inst.config?.mcpUrl === "string" && inst.config.mcpUrl) {
    return inst.config.mcpUrl;
  }
  if (inst.endpointUrl) return inst.endpointUrl;
  if (typeof inst.config?.command === "string" && inst.config.command) {
    const args = Array.isArray(inst.config.args)
      ? inst.config.args.filter((x): x is string => typeof x === "string").join(" ")
      : "";
    return args ? `${inst.config.command} ${args}` : inst.config.command;
  }
  return "—";
}

const SEARCH_KEYS = [
  { name: "name", weight: 3 },
  { name: "slug", weight: 2 },
  { name: "providerId", weight: 1 },
  { name: "endpointUrl", weight: 1 },
];

export default function GlobalMcpPage() {
  const [instances, setInstances] = useState<McpInstanceRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [q, setQ] = useState("");
  const filtered = useFuzzySearch(instances, q, { keys: SEARCH_KEYS });

  const load = useCallback(async (silent = false) => {
    if (silent) setRefreshing(true);
    else setLoading(true);
    try {
      const list = await api<McpInstanceRow[]>("/api/instances", {
        cacheTtlMs: false,
      });
      setInstances(list.filter(isMcpInstance));
    } catch (err) {
      if (!silent) {
        toast.error(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    return subscribePlatformEvents((ev) => {
      if (ev.type === "mcp_instance") {
        void load(true);
      }
    });
  }, [load]);

  return (
    <div className="settings-page">
      <SettingsHeader
        title="MCP"
        actions={
          <>
            <Button
              size="sm"
              variant="ghost"
              disabled={refreshing || loading}
              onClick={() => void load(true)}
            >
              <RefreshCw className={refreshing ? "animate-spin" : undefined} />
              刷新
            </Button>
            <Button
              size="sm"
              variant="outline"
              nativeButton={false}
              render={<Link href="/dashboard/mcp/import" />}
            >
              <CloudDownload />
              导入
            </Button>
            <Button
              size="sm"
              nativeButton={false}
              render={<Link href="/dashboard/mcp/store" />}
            >
              <Store />
              MCP 商店
            </Button>
          </>
        }
      />

      {loading ? (
        <PageLoading />
      ) : instances.length === 0 ? (
        <div className="rounded-xl border border-dashed py-16 text-center">
          <p className="text-sm font-medium">尚未添加 MCP 服务</p>
          <p className="mx-auto mt-1 max-w-sm text-xs text-muted-foreground">
            从商店一键接入官方或社区 MCP 服务，或直接导入自定义配置。
          </p>
          <div className="mt-5 flex flex-wrap justify-center gap-2">
            <Button
              size="sm"
              nativeButton={false}
              render={<Link href="/dashboard/mcp/store" />}
            >
              <Store />
              MCP 商店
            </Button>
            <Button
              size="sm"
              variant="outline"
              nativeButton={false}
              render={<Link href="/dashboard/mcp/import" />}
            >
              <CloudDownload />
              导入配置
            </Button>
          </div>
        </div>
      ) : (
        <div className="space-y-4">
          {instances.length > 4 ? (
            <SearchField
              value={q}
              onValueChange={setQ}
              placeholder="搜索名称、slug 或地址"
              className="max-w-sm"
            />
          ) : null}

          {filtered.length === 0 ? (
            <NoSearchResult query={q} />
          ) : (
            <div className="rounded-lg bg-card shadow-surface-2">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>名称</TableHead>
                    <TableHead>Slug</TableHead>
                    <TableHead>类型</TableHead>
                    <TableHead>上游地址 / 命令</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead className="w-10 text-right">
                      <span className="sr-only">详情</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filtered.map((inst) => (
                    <TableRow key={inst.id}>
                      <TableCell>
                        <Link
                          href={`/dashboard/mcp/${encodeURIComponent(inst.id)}`}
                          className="font-medium underline-offset-2 hover:underline"
                        >
                          {inst.name}
                        </Link>
                      </TableCell>
                      <TableCell>
                        <code className="text-[11px] text-muted-foreground">
                          {inst.slug}
                        </code>
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">
                        {providerTypeLabel(inst)}
                      </TableCell>
                      <TableCell className="max-w-[260px]">
                        <code
                          className="block truncate font-mono text-[11px] text-muted-foreground"
                          title={resolveEndpointDisplay(inst)}
                        >
                          {resolveEndpointDisplay(inst)}
                        </code>
                      </TableCell>
                      <TableCell>
                        <Badge variant={statusVariant(inst.status)}>
                          {instanceStatusLabel(inst)}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-right">
                        <TableActions>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            nativeButton={false}
                            aria-label={`配置 ${inst.name}`}
                            render={
                              <Link
                                href={`/dashboard/mcp/${encodeURIComponent(inst.id)}`}
                              />
                            }
                          >
                            <ChevronRight className="size-4 text-muted-foreground" />
                          </Button>
                        </TableActions>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
