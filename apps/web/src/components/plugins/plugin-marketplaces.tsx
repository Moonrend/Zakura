"use client";

import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { AnimatePresence, LayoutGroup, motion } from "framer-motion";
import { toast } from "sonner";
import {
  AlertTriangle,
  ArrowRight,
  Brain,
  Cable,
  Globe,
  Loader2,
  RefreshCw,
  Zap,
} from "lucide-react";
import type { AgentListItem } from "@/lib/agents";
import { api } from "@/lib/api";
import {
  CURATED_OAUTH_MCPS,
  type StoreInstallPreview,
  type StoreServerLike,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import {
  isCuratedMcpInstalled,
  type McpInstanceRecord,
  type PluginScope,
} from "@/lib/plugins";
import {
  DEFAULT_SKILL_STORE,
  SKILL_STORES,
  listSkillRepos,
  searchSkills,
  syncSkillRepo,
  type SkillRepoSummary,
  type SkillSearchItem,
  type SkillSearchPage,
  type SkillStoreId,
} from "@/lib/skills";
import type { SpaceProviderOptions } from "@/lib/spaces";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import {
  MarketplacePluginRow,
  PluginIconTile,
  PluginRowSkeleton,
} from "@/components/plugins/plugin-row-card";
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;
const SKILL_PAGE_SIZE = 24;

const EMPTY_SKILL_PAGE: SkillSearchPage = {
  store: DEFAULT_SKILL_STORE,
  items: [],
  total: 0,
  offset: 0,
  limit: SKILL_PAGE_SIZE,
  hasMore: false,
};

export function SkillsMarketplaceSection({
  scope,
  agentSpaceId,
  searchQuery,
  installedNames,
  refreshToken,
  onOpenInstall,
}: {
  scope: PluginScope;
  agentSpaceId?: string;
  searchQuery: string;
  installedNames: Set<string>;
  refreshToken: number;
  onOpenInstall: (spec: string) => void;
}) {
  const pillGroupId = useId();
  const [store, setStore] = useState<SkillStoreId>(DEFAULT_SKILL_STORE);
  const [repoSlug, setRepoSlug] = useState<string | null>(null);
  const [repos, setRepos] = useState<SkillRepoSummary[]>([]);
  const [syncingSlug, setSyncingSlug] = useState<string | null>(null);
  const [page, setPage] = useState<SkillSearchPage>(EMPTY_SKILL_PAGE);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const reqIdRef = useRef(0);

  const repoSpaceId =
    scope.kind === "space"
      ? scope.spaceId
      : scope.kind === "agent"
        ? agentSpaceId
        : undefined;
  const searchSpaceId = scope.kind === "space" ? scope.spaceId : undefined;
  const searchAgentId = scope.kind === "agent" ? scope.agentId : undefined;

  const loadRepos = useCallback(() => {
    void listSkillRepos(repoSpaceId)
      .then(setRepos)
      .catch(() => setRepos([]));
  }, [repoSpaceId]);

  useEffect(() => {
    loadRepos();
  }, [loadRepos, refreshToken]);

  const load = useCallback(async () => {
    const id = ++reqIdRef.current;
    setLoading(true);
    try {
      const res = await searchSkills(searchQuery, store, {
        spaceId: searchSpaceId,
        agentId: searchAgentId,
        ...(store === "curated" && repoSlug ? { repo: repoSlug } : {}),
        limit: SKILL_PAGE_SIZE,
      });
      if (id !== reqIdRef.current) return;
      setPage(res);
    } catch (err) {
      if (id !== reqIdRef.current) return;
      setPage({ ...EMPTY_SKILL_PAGE, store });
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      if (id === reqIdRef.current) setLoading(false);
    }
  }, [searchQuery, store, repoSlug, searchSpaceId, searchAgentId]);

  useEffect(() => {
    void load();
  }, [load, refreshToken]);

  async function loadMore() {
    setLoadingMore(true);
    try {
      const res = await searchSkills(searchQuery, store, {
        spaceId: searchSpaceId,
        agentId: searchAgentId,
        ...(store === "curated" && repoSlug ? { repo: repoSlug } : {}),
        offset: page.items.length,
        limit: SKILL_PAGE_SIZE,
      });
      if (res.store !== store) return;
      setPage((prev) => ({ ...res, items: [...prev.items, ...res.items] }));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingMore(false);
    }
  }

  async function selectRepo(slug: string | null) {
    setRepoSlug(slug);
    const target = slug ? repos.find((r) => r.slug === slug) : null;
    if (target?.pending) {
      setSyncingSlug(target.slug);
      try {
        await syncSkillRepo(target.slug);
        loadRepos();
        void load();
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        setSyncingSlug(null);
      }
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <LayoutGroup id={pillGroupId}>
          <div
            role="tablist"
            aria-label="技能来源"
            className="scrollbar-subtle scrollbar-x-compact inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-xl bg-surface-2 p-1 dark:bg-surface-3"
          >
            {SKILL_STORES.map((s) => {
              const active = store === s.id;
              return (
                <button
                  key={s.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => {
                    setStore(s.id);
                    if (s.id !== "curated") setRepoSlug(null);
                  }}
                  className={cn(
                    "relative shrink-0 rounded-lg px-3 py-1 text-xs font-medium transition-colors",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId="plugins-skill-store-pill"
                      transition={spring.moderate}
                      className="pointer-events-none absolute inset-0 rounded-lg bg-card shadow-surface-2"
                    />
                  ) : null}
                  <span className="relative z-[1]">{s.name}</span>
                </button>
              );
            })}
          </div>
        </LayoutGroup>

        {!loading && page.total > 0 ? (
          <span className="text-xs tabular-nums text-muted-foreground">
            {page.total} 项
          </span>
        ) : null}
      </div>

      {store === "curated" && repos.length > 0 ? (
        <div className="scrollbar-subtle scrollbar-x-compact -mx-1 flex items-center gap-1.5 overflow-x-auto px-1 pb-0.5">
          <button
            type="button"
            onClick={() => void selectRepo(null)}
            className={cn(
              "shrink-0 rounded-lg px-2.5 py-1 text-xs transition-colors",
              repoSlug === null
                ? "bg-selected font-medium text-foreground"
                : "text-muted-foreground hover:bg-surface-2 hover:text-foreground",
            )}
          >
            全部仓库
          </button>
          {repos.map((r) => (
            <button
              key={r.repoKey}
              type="button"
              onClick={() => void selectRepo(r.slug)}
              className={cn(
                "inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs transition-colors",
                repoSlug === r.slug
                  ? "bg-selected font-medium text-foreground"
                  : "text-muted-foreground hover:bg-surface-2 hover:text-foreground",
              )}
            >
              <span className="max-w-44 truncate">{r.name}</span>
              <span className="tabular-nums opacity-60">
                {syncingSlug === r.slug ? (
                  <RefreshCw className="size-3 animate-spin" />
                ) : r.pending ? (
                  "同步"
                ) : (
                  r.skillCount
                )}
              </span>
            </button>
          ))}
        </div>
      ) : null}

      {page.direct && page.store === store ? (
        <button
          type="button"
          onClick={() => onOpenInstall(page.direct!.installSpec)}
          className="flex w-full items-center gap-2.5 rounded-xl bg-surface-2/80 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-2 dark:bg-surface-3"
        >
          <ArrowRight className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1 truncate text-sm font-medium">
            直接解析并安装 {page.direct.source}
          </span>
          <span className="shrink-0 text-xs text-muted-foreground">预览</span>
        </button>
      ) : null}

      <AnimatePresence mode="wait" initial={false}>
        {loading ? (
          <motion.div
            key={`${store}:${repoSlug ?? "all"}:loading`}
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.14, ease: FLUID_EASE }}
          >
            <PluginRowSkeleton count={8} />
          </motion.div>
        ) : page.items.length === 0 ? (
          <motion.div
            key={`${store}:${repoSlug ?? "all"}:empty`}
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.15, ease: FLUID_EASE }}
            className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground"
          >
            {searchQuery
              ? `没有匹配「${searchQuery}」的技能`
              : "当前来源暂无可安装技能"}
          </motion.div>
        ) : (
          <motion.div
            key={`${store}:${repoSlug ?? "all"}`}
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.16, ease: FLUID_EASE }}
            className="space-y-4"
          >
            <div className="grid gap-1.5 sm:grid-cols-2">
              {page.items.map((item: SkillSearchItem) => (
                <MarketplacePluginRow
                  key={item.id}
                  title={item.name}
                  description={item.description || item.source}
                  installed={installedNames.has(item.name.toLowerCase())}
                  fallbackIcon={Zap}
                  onClick={() => onOpenInstall(item.installSpec)}
                />
              ))}
            </div>

            {page.hasMore ? (
              <div className="flex justify-center pt-1">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={loadingMore}
                  onClick={() => void loadMore()}
                >
                  {loadingMore ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : null}
                  加载更多
                </Button>
              </div>
            ) : null}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

export type CommunityStoreServer = StoreServerLike & {
  version?: string;
  installKinds?: string[];
  storeId: string;
  preview?: StoreInstallPreview[];
};

type McpRegistrySource = {
  id: string;
  name: string;
  url: string;
  description: string;
};

const STORE_SHORT_LABEL: Record<string, string> = {
  "github-mcp": "GitHub MCP",
  "official-registry": "Official",
  "mcpservers-org": "中文站",
  "awesome-mcp": "Awesome",
};

export function McpMarketplaceSection({
  scope,
  searchQuery,
  instances,
  boundIds,
  refreshToken,
  onSelectCurated,
  onSelectCommunity,
}: {
  scope: PluginScope;
  searchQuery: string;
  instances: McpInstanceRecord[];
  boundIds: Set<string>;
  refreshToken: number;
  onSelectCurated: (mcp: UnifiedMcpConfig) => void;
  onSelectCommunity: (item: CommunityStoreServer) => void;
}) {
  const pillGroupId = useId();
  const [source, setSource] = useState<string>("curated");
  const [kindFilter, setKindFilter] = useState<"all" | "http" | "stdio">("all");
  const isTenantScope = scope.kind === "tenant";
  const effectiveKindFilter: "all" | "http" | "stdio" = isTenantScope
    ? "http"
    : kindFilter;
  const [sources, setSources] = useState<McpRegistrySource[]>([
    { id: "github-mcp", name: "GitHub MCP", url: "", description: "" },
    { id: "official-registry", name: "Official", url: "", description: "" },
    { id: "mcpservers-org", name: "中文站", url: "", description: "" },
    { id: "awesome-mcp", name: "Awesome", url: "", description: "" },
  ]);
  const [communityItems, setCommunityItems] = useState<CommunityStoreServer[]>([]);
  const [communityTotal, setCommunityTotal] = useState(0);
  const [loadingCommunity, setLoadingCommunity] = useState(false);

  const loadCommunity = useCallback(
    async (targetStore: string) => {
      setLoadingCommunity(true);
      try {
        const res = await api<{
          total: number;
          items: CommunityStoreServer[];
          sources?: McpRegistrySource[];
        }>(
          `/api/mcp/store/search?q=${encodeURIComponent(searchQuery)}&kind=${effectiveKindFilter}&store=${encodeURIComponent(targetStore)}&limit=48`,
        );
        setCommunityItems(res.items ?? []);
        setCommunityTotal(res.total ?? 0);
        if (res.sources?.length) setSources(res.sources);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        setLoadingCommunity(false);
      }
    },
    [searchQuery, effectiveKindFilter],
  );

  useEffect(() => {
    if (source === "curated") return;
    void loadCommunity(source);
  }, [source, loadCommunity, refreshToken]);

  const filteredCurated = useMemo(() => {
    if (effectiveKindFilter === "stdio") return [];
    const q = searchQuery.trim().toLowerCase();
    const httpOnly = CURATED_OAUTH_MCPS.filter((m) => m.kind === "http");
    if (!q) return httpOnly;
    return httpOnly.filter(
      (m) =>
        m.name.toLowerCase().includes(q) ||
        m.id.toLowerCase().includes(q) ||
        (m.description ?? "").toLowerCase().includes(q) ||
        (m.mcpUrl ?? "").toLowerCase().includes(q),
    );
  }, [searchQuery, effectiveKindFilter]);

  const visibleCommunityItems = useMemo(() => {
    if (!isTenantScope) return communityItems;
    return communityItems.filter((item) => {
      if (item.preview && item.preview.length > 0) {
        return item.preview.some((p) => p.prefer === "http");
      }
      if (item.installKinds && item.installKinds.length > 0) {
        return item.installKinds.some(
          (k) => k === "http" || k.includes("http") || k === "sse",
        );
      }
      return true;
    });
  }, [communityItems, isTenantScope]);

  const installedNamesLower = useMemo(
    () =>
      new Set(
        instances.flatMap((i) => [
          i.name.toLowerCase(),
          i.slug.toLowerCase(),
        ]),
      ),
    [instances],
  );

  const tabs = [
    { id: "curated", label: "官方精选" },
    ...sources.map((s) => ({
      id: s.id,
      label: STORE_SHORT_LABEL[s.id] ?? s.name,
    })),
  ];

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <LayoutGroup id={pillGroupId}>
          <div
            role="tablist"
            aria-label="MCP 来源"
            className="scrollbar-subtle scrollbar-x-compact inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-xl bg-surface-2 p-1 dark:bg-surface-3"
          >
            {tabs.map((t) => {
              const active = source === t.id;
              return (
                <button
                  key={t.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setSource(t.id)}
                  className={cn(
                    "relative shrink-0 rounded-lg px-3 py-1 text-xs font-medium transition-colors",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId="plugins-mcp-source-pill"
                      transition={spring.moderate}
                      className="pointer-events-none absolute inset-0 rounded-lg bg-card shadow-surface-2"
                    />
                  ) : null}
                  <span className="relative z-[1]">{t.label}</span>
                </button>
              );
            })}
          </div>
        </LayoutGroup>

        {isTenantScope ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="rounded-lg bg-selected px-2.5 py-1 text-xs font-medium text-foreground">
              HTTP
            </span>
            <button
              type="button"
              disabled
              title="Stdio 本地容器服务需切换至具体 Space 或 Agent 安装"
              className="cursor-not-allowed rounded-lg px-2 py-1 text-xs text-muted-foreground/45"
            >
              Stdio
            </button>
            <span className="text-[11px] text-muted-foreground">
              Stdio 本地容器服务需切换至具体 Space 或 Agent 安装
            </span>
          </div>
        ) : (
          <div className="flex items-center gap-1">
            {(["all", "http", "stdio"] as const).map((k) => (
              <button
                key={k}
                type="button"
                onClick={() => setKindFilter(k)}
                className={cn(
                  "rounded-lg px-2.5 py-1 text-xs transition-colors",
                  effectiveKindFilter === k
                    ? "bg-selected font-medium text-foreground"
                    : "text-muted-foreground hover:bg-surface-2 hover:text-foreground",
                )}
              >
                {k === "all" ? "全部" : k === "http" ? "HTTP" : "Stdio"}
              </button>
            ))}
          </div>
        )}
      </div>

      {source === "curated" ? (
        filteredCurated.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground">
            {effectiveKindFilter === "stdio"
              ? "官方精选均为远程 HTTP MCP 服务，可切换至社区源浏览 Stdio 服务"
              : `没有匹配「${searchQuery}」的精选 MCP 服务`}
          </div>
        ) : (
          <div className="grid gap-1.5 sm:grid-cols-2">
            {filteredCurated.map((mcp) => (
              <MarketplacePluginRow
                key={mcp.id}
                title={mcp.name}
                description={mcp.description ?? mcp.mcpUrl ?? "官方远程 MCP 服务"}
                installed={isCuratedMcpInstalled(mcp, instances, scope, boundIds)}
                brandId={mcp.oauth?.providerId ?? mcp.id}
                mcpUrl={mcp.mcpUrl}
                homepage={mcp.docsUrl}
                fallbackIcon={Cable}
                onClick={() => onSelectCurated(mcp)}
              />
            ))}
          </div>
        )
      ) : loadingCommunity ? (
        <PluginRowSkeleton count={8} />
      ) : visibleCommunityItems.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground">
          {searchQuery
            ? `没有匹配「${searchQuery}」的社区 MCP 服务`
            : isTenantScope
              ? "当前社区源暂无可全局安装的远程 HTTP MCP 服务，切换至具体 Space 或 Agent 可安装 Stdio 服务"
              : "当前社区源暂无结果，可在右上角设置中同步注册表"}
        </div>
      ) : (
        <div className="space-y-2">
          <div className="grid gap-1.5 sm:grid-cols-2">
            {visibleCommunityItems.map((item) => {
              const title = item.title || item.name.split("/").pop() || item.name;
              const installed =
                installedNamesLower.has(title.toLowerCase()) ||
                installedNamesLower.has(item.name.toLowerCase());
              return (
                <MarketplacePluginRow
                  key={`${item.storeId}:${item.name}`}
                  title={title}
                  description={item.description || item.name}
                  installed={installed}
                  homepage={item.repository?.url}
                  fallbackIcon={Cable}
                  onClick={() => onSelectCommunity(item)}
                />
              );
            })}
          </div>
          {communityTotal > visibleCommunityItems.length ? (
            <p className="pt-1 text-center text-[11px] text-muted-foreground">
              已显示前 {visibleCommunityItems.length} 项（共 {communityTotal} 项），可通过搜索精确筛选
            </p>
          ) : null}
        </div>
      )}
    </div>
  );
}

function summarizeSpaceWeb(opts: SpaceProviderOptions | null): string {
  if (!opts) return "使用团队全局配置的搜索引擎与网页抓取服务";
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
  const s = searchReady ? `搜索：${searchName || "已就绪"}` : "搜索：未配置";
  const f = fetchReady ? `抓取：${fetchName || "已就绪"}` : "抓取：未配置";
  return `${s} · ${f}`;
}

function summarizeSpaceMemory(opts: SpaceProviderOptions | null): string {
  if (!opts?.memory) return "使用团队全局默认的长期记忆后端";
  if (opts.memory.defaultProviderName) {
    return `默认后端：${opts.memory.defaultProviderName}`;
  }
  return opts.memory.configured === false
    ? "团队全局尚未配置记忆后端"
    : "使用团队全局默认的长期记忆后端";
}

export function SpaceCapabilityPanel({
  kind,
  spaceName,
  providers,
  enabled,
  saving,
  onToggle,
  onSwitchToTenant,
}: {
  kind: "web" | "memory";
  spaceName: string;
  providers: SpaceProviderOptions | null;
  enabled: boolean;
  saving?: boolean;
  onToggle: (next: boolean) => void;
  onSwitchToTenant: () => void;
}) {
  const isWeb = kind === "web";
  const title = isWeb ? "网页检索与正文抓取" : "长期记忆";
  const summary = isWeb
    ? summarizeSpaceWeb(providers)
    : summarizeSpaceMemory(providers);

  return (
    <div className="rounded-2xl bg-card p-5 shadow-surface-2">
      <div className="flex items-start justify-between gap-4">
        <div className="flex min-w-0 items-start gap-3.5">
          <PluginIconTile
            name={title}
            fallbackIcon={isWeb ? Globe : Brain}
          />
          <div className="min-w-0 space-y-1">
            <h3 className="text-sm font-medium text-foreground">{title}</h3>
            <p className="text-xs text-success">已在团队全局配置</p>
            <p className="text-xs text-muted-foreground">{summary}</p>
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2 pt-1">
          <span className="text-xs text-muted-foreground">
            {enabled ? "已开启" : "已关闭"}
          </span>
          <Switch
            checked={enabled}
            disabled={saving}
            aria-label={`在 ${spaceName} 启用${title}`}
            onCheckedChange={onToggle}
          />
        </div>
      </div>

      <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3.5">
        <p className="text-xs text-muted-foreground">
          {isWeb
            ? `控制「${spaceName}」内的会话与 Agent 是否允许访问互联网搜索与抓取。`
            : `控制「${spaceName}」内的会话与 Agent 是否读写长期记忆。`}
        </p>
        <Button size="xs" variant="outline" onClick={onSwitchToTenant}>
          {isWeb ? "切换至团队全局配置引擎" : "切换至团队全局管理后端"}
        </Button>
      </div>
    </div>
  );
}

type MemoryProviderSummaryItem = {
  id: string;
  name: string;
  kind: string;
  isDefault: boolean;
};

const FOLLOW_TEAM_DEFAULT_MEMORY = "__follow_team_default__";

export function AgentMemoryCapabilityPanel({
  agent,
  agentId,
  spaceId: spaceIdProp,
  spaceName,
  onChanged,
  onSwitchToTenant,
  onSwitchToSpace,
}: {
  agent?: AgentListItem | null;
  agentId: string;
  spaceId?: string;
  spaceName: string;
  onChanged?: () => void;
  onSwitchToTenant: () => void;
  onSwitchToSpace?: (spaceId: string) => void;
}) {
  const [loading, setLoading] = useState(true);
  const [savingToggle, setSavingToggle] = useState(false);
  const [savingProvider, setSavingProvider] = useState(false);
  const [agentName, setAgentName] = useState(agent?.name ?? "当前 Agent");
  const [resolvedSpaceId, setResolvedSpaceId] = useState(
    spaceIdProp || agent?.spaceId || "",
  );
  const [enableMemory, setEnableMemory] = useState(
    agent?.enableMemory !== false,
  );
  const [memoryProviderId, setMemoryProviderId] = useState<string | null>(
    agent?.memoryProviderId ?? null,
  );
  const [spaceProviders, setSpaceProviders] =
    useState<SpaceProviderOptions | null>(null);
  const [memoryProviders, setMemoryProviders] = useState<
    MemoryProviderSummaryItem[]
  >([]);

  const agentRef = useRef(agent);
  agentRef.current = agent;

  useEffect(() => {
    if (!agent) return;
    if (agent.name) setAgentName(agent.name);
    setEnableMemory(Boolean(agent.enableMemory));
    setMemoryProviderId(agent.memoryProviderId ?? null);
    if (spaceIdProp || agent.spaceId) {
      setResolvedSpaceId(spaceIdProp || agent.spaceId || "");
    }
  }, [
    agent,
    agent?.name,
    agent?.enableMemory,
    agent?.memoryProviderId,
    agent?.spaceId,
    spaceIdProp,
  ]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);

    async function load() {
      try {
        const known = agentRef.current;
        const initialSid = spaceIdProp || known?.spaceId || "";

        const [agList, memRes, initialSp] = await Promise.all([
          known
            ? Promise.resolve<AgentListItem[] | null>(null)
            : api<AgentListItem[]>("/api/agents").catch(() => null),
          api<{ providers?: MemoryProviderSummaryItem[] }>(
            "/api/memory-providers",
            { cacheTtlMs: false },
          ).catch(() => ({ providers: [] })),
          initialSid
            ? api<SpaceProviderOptions>(
                `/api/spaces/${encodeURIComponent(initialSid)}/providers`,
                { cacheTtlMs: false },
              ).catch(() => null)
            : Promise.resolve<SpaceProviderOptions | null>(null),
        ]);
        if (cancelled) return;

        const matched =
          known ?? agList?.find((a) => a.id === agentId) ?? null;
        if (matched) {
          setAgentName(matched.name || "当前 Agent");
          setEnableMemory(Boolean(matched.enableMemory));
          setMemoryProviderId(matched.memoryProviderId ?? null);
        }
        setMemoryProviders(memRes.providers ?? []);

        const sid = initialSid || matched?.spaceId || "";
        setResolvedSpaceId(sid);
        if (sid) {
          if (sid === initialSid) {
            setSpaceProviders(initialSp);
          } else {
            const sp = await api<SpaceProviderOptions>(
              `/api/spaces/${encodeURIComponent(sid)}/providers`,
              { cacheTtlMs: false },
            ).catch(() => null);
            if (!cancelled) setSpaceProviders(sp);
          }
        } else {
          setSpaceProviders(null);
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }

    void load();
    return () => {
      cancelled = true;
    };
  }, [agentId, spaceIdProp]);

  const defaultProvider = useMemo(
    () =>
      memoryProviders.find((p) => p.isDefault) ?? memoryProviders[0] ?? null,
    [memoryProviders],
  );

  const spaceMemoryEnabled =
    !spaceProviders || spaceProviders.memory?.enabled !== false;

  const selectItems = useMemo(() => {
    const items: Array<{ value: string; label: string }> = [
      {
        value: FOLLOW_TEAM_DEFAULT_MEMORY,
        label: defaultProvider
          ? `跟随团队默认（${defaultProvider.name}）`
          : "跟随团队默认",
      },
      ...memoryProviders.map((p) => ({
        value: p.id,
        label: p.isDefault ? `${p.name}（默认）` : p.name,
      })),
    ];
    if (
      memoryProviderId &&
      !items.some((item) => item.value === memoryProviderId)
    ) {
      items.push({ value: memoryProviderId, label: memoryProviderId });
    }
    return items;
  }, [defaultProvider, memoryProviders, memoryProviderId]);

  async function handleToggle(next: boolean) {
    setEnableMemory(next);
    setSavingToggle(true);
    try {
      await api(`/api/agents/${encodeURIComponent(agentId)}`, {
        method: "PATCH",
        json: { enableMemory: next },
      });
      toast.success(`已为「${agentName}」${next ? "启用" : "停用"}长期记忆`);
      onChanged?.();
    } catch (err) {
      setEnableMemory(!next);
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingToggle(false);
    }
  }

  async function handleProviderChange(val: string | null) {
    if (!val) return;
    const nextId = val === FOLLOW_TEAM_DEFAULT_MEMORY ? null : val;
    if (nextId === memoryProviderId) return;
    const prev = memoryProviderId;
    setMemoryProviderId(nextId);
    setSavingProvider(true);
    try {
      await api(`/api/agents/${encodeURIComponent(agentId)}`, {
        method: "PATCH",
        json: { memoryProviderId: nextId },
      });
      toast.success(
        nextId ? "已切换该 Agent 的记忆后端" : "已恢复跟随团队默认记忆后端",
      );
      onChanged?.();
    } catch (err) {
      setMemoryProviderId(prev);
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingProvider(false);
    }
  }

  if (loading) {
    return <PluginRowSkeleton count={2} />;
  }

  return (
    <div className="space-y-4 rounded-2xl bg-card p-5 shadow-surface-2">
      <div className="flex items-start justify-between gap-4">
        <div className="flex min-w-0 items-start gap-3.5">
          <PluginIconTile name="长期记忆" fallbackIcon={Brain} />
          <div className="min-w-0 space-y-1">
            <h3 className="text-sm font-medium text-foreground">长期记忆</h3>
            <p className="text-xs">
              {defaultProvider ? (
                <span className="text-success">
                  已在团队全局配置默认引擎（{defaultProvider.name}）
                </span>
              ) : (
                <span className="text-muted-foreground">
                  团队全局尚未配置长期记忆引擎
                </span>
              )}
            </p>
            {resolvedSpaceId ? (
              <p
                className={cn(
                  "text-xs",
                  spaceMemoryEnabled
                    ? "text-success"
                    : "text-warning-foreground",
                )}
              >
                {spaceMemoryEnabled
                  ? `所属空间「${spaceName}」已启用长期记忆`
                  : `所属空间「${spaceName}」已关闭长期记忆`}
              </p>
            ) : null}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2 pt-1">
          <span className="text-xs text-muted-foreground">
            {enableMemory ? "已开启" : "已关闭"}
          </span>
          <Switch
            checked={enableMemory}
            disabled={savingToggle}
            aria-label={`为 ${agentName} 启用长期记忆`}
            onCheckedChange={(next) => void handleToggle(next)}
          />
        </div>
      </div>

      {resolvedSpaceId && !spaceMemoryEnabled ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-warning/30 bg-warning/10 px-3.5 py-2.5 text-xs text-warning-foreground">
          <span className="inline-flex items-center gap-1.5">
            <AlertTriangle className="size-3.5 shrink-0" />
            <span>
              所属空间「{spaceName}」当前已关闭长期记忆，需在空间级别开启后该 Agent 才能读写记忆。
            </span>
          </span>
          {onSwitchToSpace ? (
            <Button
              size="xs"
              variant="outline"
              onClick={() => onSwitchToSpace(resolvedSpaceId)}
            >
              切换至空间开启
            </Button>
          ) : null}
        </div>
      ) : null}

      <div className="space-y-1.5 rounded-xl bg-surface-2/65 p-3.5 dark:bg-surface-3/50">
        <div className="flex items-center justify-between">
          <Label className="text-xs">该 Agent 使用的记忆后端</Label>
          {savingProvider ? (
            <Loader2 className="size-3.5 animate-spin text-muted-foreground" />
          ) : null}
        </div>
        <Select
          value={memoryProviderId || FOLLOW_TEAM_DEFAULT_MEMORY}
          onValueChange={(v) => void handleProviderChange(v)}
          disabled={savingProvider || memoryProviders.length === 0}
          items={selectItems}
        >
          <SelectTrigger className="w-full bg-background">
            <SelectValue placeholder="跟随团队默认" />
          </SelectTrigger>
          <SelectContent>
            {selectItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <p className="text-[11px] text-muted-foreground">
          可为「{agentName}」单独指定记忆存储引擎，或默认跟随团队全局配置。
        </p>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3.5">
        <p className="text-xs text-muted-foreground">
          控制 Agent「{agentName}」在对话中是否检索与沉淀跨会话长期记忆。
        </p>
        <div className="flex flex-wrap items-center gap-2">
          {resolvedSpaceId && onSwitchToSpace ? (
            <Button
              size="xs"
              variant="ghost"
              onClick={() => onSwitchToSpace(resolvedSpaceId)}
            >
              切换至空间「{spaceName}」
            </Button>
          ) : null}
          <Button size="xs" variant="outline" onClick={onSwitchToTenant}>
            切换至团队全局管理后端
          </Button>
        </div>
      </div>
    </div>
  );
}
