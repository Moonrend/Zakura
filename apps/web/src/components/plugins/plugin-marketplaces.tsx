"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion, useReducedMotion } from "framer-motion";
import { toast } from "sonner";
import {
  AlertTriangle,
  ArrowRight,
  Loader2,
  RefreshCw,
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
import { Card } from "@/components/ui/card";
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
  PluginGrid,
  PluginIconTile,
  PluginRowSkeleton,
} from "@/components/plugins/plugin-row-card";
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
      toast.error(safeConnectionText(err));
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
      toast.error(safeConnectionText(err));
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
        toast.error(safeConnectionText(err));
      } finally {
        setSyncingSlug(null);
      }
    }
  }

  const reduceMotion = useReducedMotion();
  return (
    <div className="space-y-4 pb-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
          <div
            role="group"
            aria-label="技能来源"
            className="flex flex-wrap gap-1 rounded-xl bg-muted/60 p-1"
          >
            {SKILL_STORES.map((s) => {
              const active = store === s.id;
              return (
                <button
                  key={s.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => {
                    setStore(s.id);
                    if (s.id !== "curated") setRepoSlug(null);
                  }}
                  className={cn(
                    "min-h-9 rounded-lg px-2 py-2 text-xs transition-colors ease-fluid aria-pressed:bg-card aria-pressed:shadow-surface-1 active:bg-active @md:px-3 @md:text-sm dark:aria-pressed:bg-surface-5",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {s.name}
                </button>
              );
            })}
          </div>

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
            aria-pressed={repoSlug === null}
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
              aria-pressed={repoSlug === r.slug}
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
          className="flex w-full items-center gap-2.5 rounded-lg bg-surface-2/80 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-2 dark:bg-surface-3"
        >
          <ArrowRight className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1 truncate text-sm font-medium">
            直接解析并安装 {safeConnectionText(page.direct.source)}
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
            transition={{ duration: reduceMotion ? 0 : 0.14, ease: FLUID_EASE }}
          >
            <PluginRowSkeleton count={8} />
          </motion.div>
        ) : page.items.length === 0 ? (
          <motion.div
            key={`${store}:${repoSlug ?? "all"}:empty`}
            initial={{ opacity: 0, y: reduceMotion ? 0 : 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0 }}
            transition={{ duration: reduceMotion ? 0 : 0.15, ease: FLUID_EASE }}
            className="py-6 text-sm text-muted-foreground [overflow-wrap:anywhere]"
          >
            {searchQuery
              ? `没有匹配的技能`
              : "当前来源暂无可安装技能"}
          </motion.div>
        ) : (
          <motion.div
            key={`${store}:${repoSlug ?? "all"}`}
            initial={{ opacity: 0, y: reduceMotion ? 0 : 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0 }}
            transition={{ duration: reduceMotion ? 0 : 0.16, ease: FLUID_EASE }}
            className="space-y-4"
          >
            <PluginGrid>
              {page.items.map((item: SkillSearchItem) => (
                <MarketplacePluginRow
                  key={item.id}
                  category="skills"
                  title={item.name}
                  description={item.description || safeConnectionText(item.source)}
                  installed={installedNames.has(item.name.toLowerCase())}
                  onClick={() => onOpenInstall(item.installSpec)}
                />
              ))}
            </PluginGrid>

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
        toast.error(safeConnectionText(err));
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
    <div className="space-y-4 pb-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
          <div
            role="group"
            aria-label="MCP 来源"
            className="flex flex-wrap gap-1 rounded-xl bg-muted/60 p-1"
          >
            {tabs.map((t) => {
              const active = source === t.id;
              return (
                <button
                  key={t.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setSource(t.id)}
                  className={cn(
                    "min-h-9 rounded-lg px-2 py-2 text-xs transition-colors ease-fluid aria-pressed:bg-card aria-pressed:shadow-surface-1 active:bg-active @md:px-3 @md:text-sm dark:aria-pressed:bg-surface-5",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {t.label}
                </button>
              );
            })}
          </div>

        {isTenantScope ? (
          <p className="text-sm text-muted-foreground">安装 Stdio 服务需选择空间或 Agent。</p>
        ) : (
          <div className="flex items-center gap-1">
            {(["all", "http", "stdio"] as const).map((k) => (
              <button
                key={k}
                type="button"
                aria-pressed={effectiveKindFilter === k}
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
          <div className="py-6 text-sm text-muted-foreground [overflow-wrap:anywhere]">
            {effectiveKindFilter === "stdio"
              ? "请切换来源查看 Stdio 服务"
              : `没有匹配的精选 MCP 服务`}
          </div>
        ) : (
          <PluginGrid>
            {filteredCurated.map((mcp) => (
              <MarketplacePluginRow
                key={mcp.id}
                category="mcp"
                homepage={mcp.docsUrl ?? mcp.mcpUrl}
                title={mcp.name}
                description={mcp.description ?? "远程 MCP"}
                installed={isCuratedMcpInstalled(mcp, instances, scope, boundIds)}
                onClick={() => onSelectCurated(mcp)}
              />
            ))}
          </PluginGrid>
        )
      ) : loadingCommunity ? (
        <PluginRowSkeleton count={8} />
      ) : visibleCommunityItems.length === 0 ? (
        <div className="py-6 text-sm text-muted-foreground [overflow-wrap:anywhere]">
          {searchQuery
            ? `没有匹配的社区 MCP 服务`
            : isTenantScope
              ? "此来源暂无 HTTP 服务"
              : "暂无结果，请在插件源设置中同步"}
        </div>
      ) : (
        <div className="space-y-2">
          <PluginGrid>
            {visibleCommunityItems.map((item) => {
              const title = item.title || item.name.split("/").pop() || item.name;
              const installed =
                installedNamesLower.has(title.toLowerCase()) ||
                installedNamesLower.has(item.name.toLowerCase());
              return (
                <MarketplacePluginRow
                  key={`${item.storeId}:${item.name}`}
                  category="mcp"
                  title={title}
                  description={item.description || item.name}
                  installed={installed}
                  onClick={() => onSelectCommunity(item)}
                />
              );
            })}
          </PluginGrid>
          {communityTotal > visibleCommunityItems.length ? (
            <p className="pt-1 text-center text-xs text-muted-foreground">
              已显示前 {visibleCommunityItems.length} 项（共 {communityTotal} 项），可通过搜索精确筛选
            </p>
          ) : null}
        </div>
      )}
    </div>
  );
}

function summarizeSpaceWeb(opts: SpaceProviderOptions | null): string {
  if (!opts) return "未能获取网页检索设置，请刷新重试";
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
  if (!opts?.memory) return "使用团队默认记忆服务";
  if (opts.memory.defaultProviderName) {
    return `默认服务：${opts.memory.defaultProviderName}`;
  }
  return opts.memory.configured === false
    ? "团队尚未配置记忆服务"
    : "使用团队默认记忆服务";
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
    <Card className="items-start px-5">
      <div className="flex w-full items-start gap-3">
        <PluginIconTile title={title} category={kind} />
        <div className="min-w-0 flex-1 space-y-1">
          <h2 className="font-medium">{title}</h2>
          <p className="text-sm text-muted-foreground">{summary}</p>
        </div>
        <Switch checked={enabled} disabled={saving || !providers}
          aria-label={`在 ${spaceName} 启用${title}`} onCheckedChange={onToggle} />
      </div>
      <Button size="sm" variant="outline" onClick={onSwitchToTenant}>团队设置</Button>
    </Card>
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
      toast.error(safeConnectionText(err));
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
        nextId ? "已切换该 Agent 的记忆服务" : "已恢复跟随团队默认记忆服务",
      );
      onChanged?.();
    } catch (err) {
      setMemoryProviderId(prev);
      toast.error(safeConnectionText(err));
    } finally {
      setSavingProvider(false);
    }
  }

  if (loading) {
    return <PluginRowSkeleton count={2} />;
  }

  return (
    <Card className="agent-memory px-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <PluginIconTile title="长期记忆" category="memory" />
        <div className="min-w-0 flex-1 basis-40">
          <h2 className="font-medium">{agentName}的长期记忆</h2>
          {!defaultProvider && <p className="mt-1 text-sm text-muted-foreground">请先配置团队记忆服务。</p>}
          {resolvedSpaceId && !spaceProviders && (
            <p className="mt-1 text-sm text-muted-foreground">无法确认空间「{spaceName}」的记忆状态，请检查空间设置。</p>
          )}
        </div>
        <div className="shrink-0">
          <Switch
            checked={enableMemory}
            disabled={savingToggle}
            aria-label={`为 ${agentName} 启用长期记忆`}
            onCheckedChange={(next) => void handleToggle(next)}
          />
        </div>
      </div>

      {resolvedSpaceId && !spaceMemoryEnabled ? (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-foreground">
          <span className="inline-flex min-w-0 items-start gap-2">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <span>
              空间「{spaceName}」已关闭长期记忆。请先在空间中开启，Agent 才能读写记忆。
            </span>
          </span>
          {onSwitchToSpace ? (
            <Button
              size="xs"
              variant="outline"
              onClick={() => onSwitchToSpace(resolvedSpaceId)}
            >
              空间记忆设置
            </Button>
          ) : null}
        </div>
      ) : null}

      <div className="max-w-lg space-y-2">
        <div className="flex items-center justify-between">
          <Label>记忆服务</Label>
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
          <SelectTrigger aria-label="记忆服务" className="w-full min-w-0 bg-background">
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
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {resolvedSpaceId && spaceMemoryEnabled && onSwitchToSpace ? (
            <Button
              size="xs"
              variant="ghost"
              onClick={() => onSwitchToSpace(resolvedSpaceId)}
            >
              空间记忆设置
            </Button>
          ) : null}
          <Button size="xs" variant="outline" onClick={onSwitchToTenant}>
            管理团队记忆服务
          </Button>
        </div>
      </div>
    </Card>
  );
}
