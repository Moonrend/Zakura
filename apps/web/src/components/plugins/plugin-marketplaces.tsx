"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { AlertTriangle } from "lucide-react";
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
import {
  EmptyState,
  ListGroup,
  SettingsRow,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { ListSkeleton, MarketplacePluginRow } from "@/components/plugins/plugin-row-card";

const SKILL_PAGE_SIZE = 24;
const ALL_REPOS = "__all__";

const EMPTY_SKILL_PAGE: SkillSearchPage = {
  store: DEFAULT_SKILL_STORE,
  items: [],
  total: 0,
  offset: 0,
  limit: SKILL_PAGE_SIZE,
  hasMore: false,
};

function Toolbar({ children, trailing }: { children: React.ReactNode; trailing?: React.ReactNode }) {
  return (
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2">{children}</div>
      {trailing ? <span className="text-caption text-muted-foreground tabular-nums">{trailing}</span> : null}
    </div>
  );
}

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
  const [error, setError] = useState("");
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
    setError("");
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
      setError(safeConnectionText(err));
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

  const repoItems = [
    { value: ALL_REPOS, label: "全部仓库" },
    ...repos.map((r) => ({
      value: r.slug,
      label: syncingSlug === r.slug ? `${r.name}（同步中）` : r.pending ? `${r.name}（待同步）` : r.name,
    })),
  ];

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <Toolbar trailing={!loading && page.total > 0 ? `${page.total} 项` : undefined}>
        <Select
          size="compact"
          value={store}
          onValueChange={(value) => {
            setStore(value as SkillStoreId);
            if (value !== "curated") setRepoSlug(null);
          }}
        >
          <SelectTrigger aria-label="技能来源" className="w-40" placeholder="技能来源" />
          <SelectContent>
            {SKILL_STORES.map((s, index) => (
              <SelectItem key={s.id} index={index} value={s.id}>{s.name}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        {store === "curated" && repos.length > 0 ? (
          <Select
            size="compact"
            value={repoSlug ?? ALL_REPOS}
            onValueChange={(value) => void selectRepo(value === ALL_REPOS ? null : value)}
          >
            <SelectTrigger aria-label="技能仓库" className="w-48" placeholder="全部仓库" />
            <SelectContent>
              {repoItems.map((item, index) => (
                <SelectItem key={item.value} index={index} value={item.value}>{item.label}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
      </Toolbar>

      {page.direct && page.store === store ? (
        <ListGroup>
          <MarketplacePluginRow
            category="skills"
            title={`安装 ${safeConnectionText(page.direct.source)}`}
            description="直接从这个地址解析技能。"
            onClick={() => onOpenInstall(page.direct!.installSpec)}
          />
        </ListGroup>
      ) : null}

      {loading ? (
        <ListSkeleton rows={6} label="正在加载技能" />
      ) : error ? (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-body">
          <span className="min-w-0 text-destructive wrap-anywhere">{error}</span>
          <Button variant="secondary" size="compact" onClick={() => void load()}>重试</Button>
        </div>
      ) : page.items.length === 0 ? (
        <ListGroup>
          <EmptyState title={searchQuery ? "没有匹配的技能" : "这个来源暂无可安装的技能"} />
        </ListGroup>
      ) : (
        <>
          <ListGroup aria-label="可安装的技能">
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
          </ListGroup>
          {page.hasMore ? (
            <div className="flex justify-center">
              <Button variant="secondary" size="compact" loading={loadingMore} onClick={() => void loadMore()}>
                加载更多
              </Button>
            </div>
          ) : null}
        </>
      )}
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

const KIND_ITEMS = [
  { value: "all", label: "全部类型" },
  { value: "http", label: "HTTP" },
  { value: "stdio", label: "Stdio" },
] as const;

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
  const [communityError, setCommunityError] = useState("");

  const loadCommunity = useCallback(
    async (targetStore: string) => {
      setLoadingCommunity(true);
      setCommunityError("");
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
        setCommunityError(safeConnectionText(err));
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

  const sourceItems = [
    { value: "curated", label: "官方精选" },
    ...sources.map((s) => ({
      value: s.id,
      label: STORE_SHORT_LABEL[s.id] ?? s.name,
    })),
  ];

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <Toolbar
        trailing={
          isTenantScope
            ? "团队只能安装 HTTP 服务。Stdio 服务请在空间或 Agent 中安装。"
            : source !== "curated" && !loadingCommunity && communityTotal > 0
              ? `${communityTotal} 项`
              : undefined
        }
      >
        <Select size="compact" value={source} onValueChange={setSource}>
          <SelectTrigger aria-label="MCP 来源" className="w-40" placeholder="MCP 来源" />
          <SelectContent>
            {sourceItems.map((item, index) => (
              <SelectItem key={item.value} index={index} value={item.value}>{item.label}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        {!isTenantScope ? (
          <Select
            size="compact"
            value={kindFilter}
            onValueChange={(value) => setKindFilter(value as "all" | "http" | "stdio")}
          >
            <SelectTrigger aria-label="服务类型" className="w-32" placeholder="全部类型" />
            <SelectContent>
              {KIND_ITEMS.map((item, index) => (
                <SelectItem key={item.value} index={index} value={item.value}>{item.label}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
      </Toolbar>

      {source === "curated" ? (
        filteredCurated.length === 0 ? (
          <ListGroup>
            <EmptyState
              title={effectiveKindFilter === "stdio" ? "官方精选只有 HTTP 服务" : "没有匹配的精选服务"}
              description={effectiveKindFilter === "stdio" ? "切换到其他来源查看 Stdio 服务。" : undefined}
            />
          </ListGroup>
        ) : (
          <ListGroup aria-label="官方精选 MCP 服务">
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
          </ListGroup>
        )
      ) : loadingCommunity ? (
        <ListSkeleton rows={6} label="正在加载 MCP 服务" />
      ) : communityError ? (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-body">
          <span className="min-w-0 text-destructive wrap-anywhere">{communityError}</span>
          <Button variant="secondary" size="compact" onClick={() => void loadCommunity(source)}>重试</Button>
        </div>
      ) : visibleCommunityItems.length === 0 ? (
        <ListGroup>
          <EmptyState
            title={searchQuery ? "没有匹配的服务" : isTenantScope ? "这个来源暂无 HTTP 服务" : "这个来源暂无结果"}
            description={searchQuery || isTenantScope ? undefined : "在插件源设置中同步后再试。"}
          />
        </ListGroup>
      ) : (
        <>
          <ListGroup aria-label="社区 MCP 服务">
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
          </ListGroup>
          {communityTotal > visibleCommunityItems.length ? (
            <p className="text-caption text-muted-foreground">
              显示前 {visibleCommunityItems.length} 项，共 {communityTotal} 项。搜索可以缩小范围。
            </p>
          ) : null}
        </>
      )}
    </div>
  );
}

function summarizeSpaceWeb(opts: SpaceProviderOptions | null): string {
  if (!opts) return "无法读取网页检索设置，请刷新重试。";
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
  const s = searchReady ? `搜索使用 ${searchName || "团队默认"}` : "团队尚未配置搜索";
  const f = fetchReady ? `抓取使用 ${fetchName || "团队默认"}` : "团队尚未配置抓取";
  return `${s}，${f}。`;
}

function summarizeSpaceMemory(opts: SpaceProviderOptions | null): string {
  if (!opts?.memory) return "使用团队默认记忆服务。";
  if (opts.memory.defaultProviderName) {
    return `使用团队默认记忆服务 ${opts.memory.defaultProviderName}。`;
  }
  return opts.memory.configured === false
    ? "团队尚未配置记忆服务。"
    : "使用团队默认记忆服务。";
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
  const title = isWeb ? "网页检索" : "长期记忆";
  const summary = isWeb
    ? summarizeSpaceWeb(providers)
    : summarizeSpaceMemory(providers);

  return (
    <SettingsSection title={title}>
      <SettingsRow
        label={isWeb ? "允许网页检索" : "启用长期记忆"}
        description={isWeb ? "本空间的 Agent 可以搜索网页并读取正文。" : "本空间的 Agent 可以读写长期记忆。"}
      >
        <Switch
          label={`在 ${spaceName} ${isWeb ? "允许网页检索" : "启用长期记忆"}`}
          className={switchLabelHidden}
          checked={enabled}
          disabled={saving || !providers}
          onToggle={() => onToggle(!enabled)}
        />
      </SettingsRow>
      <SettingsRow label={isWeb ? "搜索与抓取服务" : "记忆服务"} description={summary}>
        <Button variant="secondary" size="compact" onClick={onSwitchToTenant}>团队设置</Button>
      </SettingsRow>
    </SettingsSection>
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
      onChanged?.();
    } catch (err) {
      setMemoryProviderId(prev);
      toast.error(safeConnectionText(err));
    } finally {
      setSavingProvider(false);
    }
  }

  if (loading) {
    return <PageLoading rows={3} />;
  }

  return (
    <SettingsSection title="长期记忆">
      <SettingsRow
        label="启用长期记忆"
        description={
          resolvedSpaceId && !spaceMemoryEnabled ? (
            <span className="inline-flex items-start gap-1.5">
              <AlertTriangle aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
              空间「{spaceName}」已关闭长期记忆，开启后 {agentName} 才能读写记忆。
            </span>
          ) : resolvedSpaceId && !spaceProviders ? (
            `无法确认空间「${spaceName}」的记忆状态。`
          ) : (
            `${agentName} 可以在对话之间记住信息。`
          )
        }
      >
        <Switch
          label={`为 ${agentName} 启用长期记忆`}
          className={switchLabelHidden}
          checked={enableMemory}
          disabled={savingToggle}
          onToggle={() => void handleToggle(!enableMemory)}
        />
      </SettingsRow>
      <SettingsRow
        label="记忆服务"
        description={defaultProvider ? "默认跟随团队设置。" : "团队尚未配置记忆服务。"}
      >
        <Select
          value={memoryProviderId || FOLLOW_TEAM_DEFAULT_MEMORY}
          onValueChange={(v) => void handleProviderChange(v)}
          disabled={savingProvider || memoryProviders.length === 0}
        >
          <SelectTrigger aria-label="记忆服务" className="w-56" placeholder="跟随团队默认" />
          <SelectContent>
            {selectItems.map((item, index) => (
              <SelectItem key={item.value} index={index} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow label="更多设置" description="空间开关和团队记忆服务在各自的设置中。">
        {resolvedSpaceId && onSwitchToSpace ? (
          <Button variant="secondary" size="compact" onClick={() => onSwitchToSpace(resolvedSpaceId)}>
            空间设置
          </Button>
        ) : null}
        <Button variant="secondary" size="compact" onClick={onSwitchToTenant}>团队设置</Button>
      </SettingsRow>
    </SettingsSection>
  );
}
