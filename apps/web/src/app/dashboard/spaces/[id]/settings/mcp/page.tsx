"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { CloudDownload, RefreshCw, Store } from "lucide-react";
import { statusVariant } from "@/lib/agents";
import { fetchSpaceMcpCapabilities, type SpaceMcpCapabilities } from "@/lib/mcp-space";
import {
  fetchSpaceProviders,
  saveSpaceProviders,
  type SpaceProviderOptions,
} from "@/lib/spaces";
import { useSpaceSettings } from "@/components/space-settings-layout";
import {
  McpPromptsExplorer,
  McpResourcesExplorer,
  McpToolsExplorer,
} from "@/components/mcp/capability-explorers";
import {
  SettingsHeader,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { useAutoSave } from "@/hooks/use-auto-save";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

function providerLabel(id: string) {
  switch (id) {
    case "generic-mcp":
      return "HTTP";
    case "stdio-mcp":
      return "Stdio";
    case "openviking":
      return "OpenViking";
    default:
      return id;
  }
}

type BuiltinAndMcpState = {
  webEnabled: boolean;
  mode: "all" | "selected";
  selected: string[];
  exposeFs: boolean;
};

function resolveWebEnabled(p: SpaceProviderOptions): boolean {
  if (typeof p.web?.enabled === "boolean") return p.web.enabled;
  if (typeof p.webSearch?.space?.enabled === "boolean") {
    return p.webSearch.space.enabled;
  }
  return true;
}

function formatGlobalWebSummary(opts: SpaceProviderOptions): string {
  const web = opts.web;
  const searchReady =
    web?.searchConfigured ?? opts.webSearch?.status === "ready";
  const fetchReady =
    web?.fetchConfigured ?? opts.webFetch?.status === "ready";

  const searchName =
    opts.webSearch?.tenantDefaultEngineName ||
    web?.defaultEngine ||
    opts.webSearch?.tenantDefaultEngine;
  const fetchName =
    opts.webFetch?.tenantDefaultBackendName ||
    web?.defaultBackend ||
    opts.webFetch?.tenantDefaultBackend;

  const searchPart = searchReady
    ? `搜索：${searchName || "已就绪"}`
    : "搜索：未配置";
  const fetchPart = fetchReady
    ? `抓取：${fetchName || "已就绪"}`
    : "抓取：未配置";

  return `${searchPart} · ${fetchPart}`;
}

export default function SpaceMcpPage() {
  const { spaceId } = useSpaceSettings();
  const [opts, setOpts] = useState<SpaceProviderOptions | null>(null);
  const [detail, setDetail] = useState<SpaceMcpCapabilities | null>(null);
  const [state, setState] = useState<BuiltinAndMcpState | null>(null);
  const [capsBusy, setCapsBusy] = useState(false);
  const [tab, setTab] = useState("bindings");
  const selectedRef = useRef<string[]>([]);

  const loadBindings = useCallback(async () => {
    try {
      const p = await fetchSpaceProviders(spaceId);
      setOpts(p);
      const selected = p.mcp.instances.filter((i) => i.bound).map((i) => i.id);
      selectedRef.current = selected;
      setState({
        webEnabled: resolveWebEnabled(p),
        mode: p.mcp.mode,
        selected,
        exposeFs: p.mcp.exposeWorkspaceFs !== false,
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }, [spaceId]);

  const loadCapabilities = useCallback(async () => {
    setCapsBusy(true);
    try {
      const d = await fetchSpaceMcpCapabilities(spaceId);
      setDetail(d);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCapsBusy(false);
    }
  }, [spaceId]);

  useEffect(() => {
    void loadBindings();
  }, [loadBindings]);

  useEffect(() => {
    if (tab !== "bindings" && !detail) {
      void loadCapabilities();
    }
  }, [tab, detail, loadCapabilities]);

  const persist = useCallback(
    async (patch: Partial<BuiltinAndMcpState>) => {
      const body: Parameters<typeof saveSpaceProviders>[1] = {};

      if (patch.webEnabled !== undefined) {
        body.web = { enabled: patch.webEnabled };
      }

      if (
        patch.mode !== undefined ||
        patch.selected !== undefined ||
        patch.exposeFs !== undefined
      ) {
        const mode = patch.mode ?? state?.mode ?? "selected";
        const selected = patch.selected ?? selectedRef.current;
        const exposeFs = patch.exposeFs ?? state?.exposeFs ?? true;
        body.mcp = {
          mode,
          instanceIds: mode === "selected" ? selected : undefined,
          exposeWorkspaceFs: exposeFs,
        };
      }

      const res = await saveSpaceProviders(spaceId, body);
      setOpts(res);
      const nextSelected = res.mcp.instances
        .filter((i) => i.bound)
        .map((i) => i.id);
      selectedRef.current = nextSelected;
      setState({
        webEnabled: resolveWebEnabled(res),
        mode: res.mcp.mode,
        selected: nextSelected,
        exposeFs: res.mcp.exposeWorkspaceFs !== false,
      });
      setDetail(null);
    },
    [spaceId, state?.mode, state?.exposeFs],
  );

  const { status, error, saveNow } = useAutoSave(persist);

  function setWebEnabled(webEnabled: boolean) {
    setState((prev) => (prev ? { ...prev, webEnabled } : prev));
    saveNow({ webEnabled });
  }

  function setMode(mode: "all" | "selected") {
    setState((prev) => (prev ? { ...prev, mode } : prev));
    saveNow({ mode });
  }

  function setExposeFs(exposeFs: boolean) {
    setState((prev) => (prev ? { ...prev, exposeFs } : prev));
    saveNow({ exposeFs });
  }

  function toggleInstance(instanceId: string, on: boolean) {
    setState((prev) => {
      if (!prev) return prev;
      const set = new Set(prev.selected);
      if (on) set.add(instanceId);
      else set.delete(instanceId);
      const selected = [...set];
      selectedRef.current = selected;
      saveNow({ selected, mode: "selected" });
      return { ...prev, selected, mode: "selected" };
    });
  }

  if (!opts || !state) {
    return <PageLoading />;
  }

  const instances = opts.mcp.instances;
  const selectedSet = new Set(state.selected);
  const tools = detail?.tools ?? [];
  const resources = detail?.resources ?? [];
  const prompts = detail?.prompts ?? [];
  const templates = detail?.resourceTemplates ?? [];

  return (
    <div className="settings-page">
      <SettingsHeader
        title="工具"
        actions={
          tab === "bindings" ? (
            <SettingsSaveIndicator status={status} error={error} />
          ) : (
            <Button
              size="sm"
              variant="outline"
              disabled={capsBusy}
              onClick={() => void loadCapabilities()}
            >
              <RefreshCw className={capsBusy ? "animate-spin" : undefined} />
              刷新
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onValueChange={(v) => {
          if (v) setTab(v);
        }}
      >
        <TabsList variant="line" className="w-full justify-start overflow-x-auto">
          <TabsTrigger value="bindings">配置与绑定</TabsTrigger>
          <TabsTrigger value="tools">
            工具{detail ? ` · ${tools.length}` : ""}
          </TabsTrigger>
          <TabsTrigger value="resources">
            资源
            {detail
              ? ` · ${resources.length}${templates.length ? ` / 模板 ${templates.length}` : ""}`
              : ""}
          </TabsTrigger>
          <TabsTrigger value="prompts">
            Prompts{detail ? ` · ${prompts.length}` : ""}
          </TabsTrigger>
        </TabsList>

        <TabsContent value="bindings" className="mt-4 space-y-4">
          <SettingsSection title="内置能力">
            <SettingsRow
              label="网页访问"
              htmlFor="space-web-enabled"
              description={
                <>
                  {formatGlobalWebSummary(opts)}
                  {" · "}
                  <Link
                    href="/dashboard/web"
                    className="text-foreground underline underline-offset-4 hover:opacity-80"
                  >
                    全局网页配置
                  </Link>
                </>
              }
            >
              <Switch
                id="space-web-enabled"
                checked={state.webEnabled}
                onCheckedChange={(v) => setWebEnabled(Boolean(v))}
              />
            </SettingsRow>

            <div className="border-t border-border/60 pt-2.5">
              <SettingsRow
                label="暴露工作区文件"
                htmlFor="mcp-expose-fs"
                description="允许外部客户端通过 MCP Resources 访问本空间工作区文件。"
              >
                <Switch
                  id="mcp-expose-fs"
                  checked={state.exposeFs}
                  onCheckedChange={(v) => setExposeFs(Boolean(v))}
                />
              </SettingsRow>
            </div>
          </SettingsSection>

          <SettingsSection
            title="MCP 服务绑定"
            description="选择挂载到本空间的全局 MCP 服务实例。"
            action={
              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  size="sm"
                  variant="outline"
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
                  导入
                </Button>
              </div>
            }
          >
            <SettingsRow label="挂载模式">
              <Select
                value={state.mode}
                onValueChange={(v) => {
                  if (v === "all" || v === "selected") setMode(v);
                }}
                items={[
                  { value: "all", label: "全部" },
                  { value: "selected", label: "仅所选" },
                ]}
              >
                <SelectTrigger className="h-8 w-28">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">全部</SelectItem>
                  <SelectItem value="selected">仅所选</SelectItem>
                </SelectContent>
              </Select>
            </SettingsRow>

            {instances.length === 0 ? (
              <div className="rounded-lg border border-dashed py-10 text-center">
                <p className="mb-3 text-sm text-muted-foreground">
                  暂无全局 MCP 服务实例
                </p>
                <div className="flex flex-wrap justify-center gap-2">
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
                    导入
                  </Button>
                </div>
              </div>
            ) : (
              <div className="border-t border-border/60 pt-2">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>名称</TableHead>
                      <TableHead>Slug</TableHead>
                      <TableHead>类型</TableHead>
                      <TableHead>状态</TableHead>
                      <TableHead className="text-right">绑定</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {instances.map((inst) => {
                      const bound =
                        state.mode === "all" ? true : selectedSet.has(inst.id);
                      return (
                        <TableRow key={inst.id}>
                          <TableCell>
                            <Link
                              href={`/dashboard/mcp/${inst.id}`}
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
                            {providerLabel(inst.providerId)}
                          </TableCell>
                          <TableCell>
                            <Badge variant={statusVariant(inst.status)}>
                              {inst.status}
                            </Badge>
                          </TableCell>
                          <TableCell className="text-right">
                            <Switch
                              checked={bound}
                              disabled={state.mode === "all"}
                              onCheckedChange={(v) =>
                                toggleInstance(inst.id, Boolean(v))
                              }
                            />
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </SettingsSection>
        </TabsContent>

        <TabsContent value="tools" className="mt-4">
          {capsBusy && !detail ? (
            <PageLoading />
          ) : (
            <McpToolsExplorer
              spaceId={spaceId}
              tools={tools}
              emptyHint="当前绑定下暂无聚合工具（请确认实例运行中）"
            />
          )}
        </TabsContent>

        <TabsContent value="resources" className="mt-4">
          {capsBusy && !detail ? (
            <PageLoading />
          ) : (
            <McpResourcesExplorer
              spaceId={spaceId}
              resources={resources}
              templates={templates}
              emptyHint="当前绑定下暂无资源"
            />
          )}
        </TabsContent>

        <TabsContent value="prompts" className="mt-4">
          {capsBusy && !detail ? (
            <PageLoading />
          ) : (
            <McpPromptsExplorer
              spaceId={spaceId}
              prompts={prompts}
              emptyHint="当前绑定下暂无 Prompts"
            />
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
