"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { permissionNeededText } from "@/lib/permissions";
import { safeConnectionText } from "@/lib/connection-text";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { ChevronDown, Plus, Settings2 } from "lucide-react";
import { api } from "@/lib/api";
import { fetchAgents, type AgentListItem } from "@/lib/agents";
import {
  CURATED_OAUTH_MCPS,
  fromStorePreview,
  pickPreferredInstallPreview,
  type StoreInstallPreview,
  type StoreServerLike,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { channelCountsByPlatform } from "@/lib/remote-channels";
import {
  CATEGORY_ALLOWED_SCOPES,
  coerceScopeForCategory,
  deleteMcpInstance,
  fetchAgentRemoteChannels,
  fetchSpaceRemoteChannels,
  hasMcpError,
  isCuratedMcpInstalled,
  isMcpEffectiveEnabled,
  isMcpRuntimeActive,
  isMcpScopeBound,
  isStdioMcp,
  listAgentMcpInstances,
  listSpaceMcpInstances,
  listTenantMcpInstances,
  matchCuratedMcp,
  mcpStatusLabel,
  MESSAGING_PLATFORM_CATALOG,
  MESSAGING_PLATFORM_LABELS,
  PLUGIN_CATEGORIES,
  pluginScopeKey,
  resolveMcpInstallScope,
  setRemoteChannelEnabled,
  toggleMcpInstanceInScope,
  type AgentMcpInstanceRecord,
  type McpInstanceRecord,
  type PluginCategory,
  type PluginScope,
  type RemoteChannelBinding,
  type SpaceMcpInstanceRecord,
} from "@/lib/plugins";
import {
  deleteAgentSkill,
  deleteSkill,
  listAgentSkills,
  listGlobalSkills,
  listSpaceSkills,
  searchSkills,
  setAgentSkillEnabled,
  setGlobalSkillEnabled,
  setSpaceSkillEnabled,
  type SkillRecord,
  type SkillSearchItem,
} from "@/lib/skills";
import {
  fetchSpaceProviders,
  fetchSpaces,
  saveSpaceProviders,
  type SpaceItem,
  type SpaceProviderOptions,
} from "@/lib/spaces";
import { useMeOptional } from "@/components/me-context";
import { AgentPlatformsPanel } from "@/components/agent-platforms-panel";
import { McpInstallDialog } from "@/components/mcp/install-dialog";
import type { McpTargetScope } from "@/components/mcp/install-flow";
import {
  SkillInstallDialog,
  type SkillTargetScope,
} from "@/components/skills/skill-install-dialog";
import { GlobalMemoryPanel } from "@/components/plugins/global-memory-panel";
import { GlobalWebPanel } from "@/components/plugins/global-web-panel";
import {
  PluginsCustomAddDialog,
  PluginsSettingsDialog,
} from "@/components/plugins/plugin-auxiliary-dialogs";
import { SkillManageDialog } from "@/components/plugins/plugin-manage-dialogs";
import {
  AgentMemoryCapabilityPanel,
  McpMarketplaceSection,
  SkillsMarketplaceSection,
  SpaceCapabilityPanel,
  type CommunityStoreServer,
} from "@/components/plugins/plugin-marketplaces";
import {
  InstalledPluginRow,
  ListSkeleton,
  MarketplacePluginRow,
} from "@/components/plugins/plugin-row-card";
import {
  EmptyState,
  ListGroup,
  PageHeader,
  PageShell,
  SettingsSection,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  DropdownContent,
  DropdownLabel,
  DropdownMenu,
  DropdownTrigger,
} from "@/components/ui/dropdown";
import { Input } from "@/components/ui/input";
import { MenuItem } from "@/components/ui/menu-item";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tabs, TabsItem } from "@/components/ui/tabs";
import { Tooltip } from "@/components/ui/tooltip";

export type { PluginCategory, PluginScope };

export type PluginsScopeNavigateMeta = {
  agentSpaceId?: string;
};

export type PluginsStudioProps = {
  /** Legacy fixed Space prop or fallback Space ID when rendered inside /dashboard/spaces/[id]/settings/plugins */
  fixedSpaceId?: string;
  fallbackSpaceId?: string;
  /** Controlled/initial scope (e.g. from /dashboard/plugins?scope=...) */
  scope?: PluginScope;
  /** Controlled/initial category (e.g. from /dashboard/plugins?category=...) */
  category?: PluginCategory;
  /** Optional flag to open the Custom Add dialog on mount (e.g. ?add=1) */
  defaultAddOpen?: boolean;
  /** Optional MCP instance ID to open on its detail page (e.g. ?mcp=<id>) */
  defaultManageMcpId?: string | null;
  defaultManageMcpOauth?: boolean;
  onScopeNavigate?: (
    nextScope: PluginScope,
    category: PluginCategory,
    meta?: PluginsScopeNavigateMeta,
  ) => void;
  onCategoryChange?: (
    nextCategory: PluginCategory,
    scope: PluginScope,
    meta?: PluginsScopeNavigateMeta,
  ) => void;
};

const CATEGORY_TAB_LABEL: Partial<Record<PluginCategory, string>> = {
  all: "全部",
  mcp: "MCP",
  connectors: "消息连接",
};

const VISIBLE_CATEGORIES = PLUGIN_CATEGORIES.filter((c) => c.id !== "acp");

/** Where an MCP opens: its detail page, which returns to `from`. */
export function mcpDetailHref(
  instanceId: string,
  opts: { scope?: PluginScope; from?: string; oauth?: boolean } = {},
): string {
  const qs = new URLSearchParams();
  if (opts.scope) qs.set("scope", pluginScopeKey(opts.scope));
  if (opts.from) qs.set("from", opts.from);
  if (opts.oauth) qs.set("oauth", "1");
  const query = qs.toString();
  return `/dashboard/mcp/${encodeURIComponent(instanceId)}${query ? `?${query}` : ""}`;
}

function installedMcpHomepage(instance: McpInstanceRecord) {
  const curated = matchCuratedMcp(instance);
  return curated?.docsUrl ?? curated?.mcpUrl;
}

type InstalledDisplayEntry = {
  key: string;
  category: Exclude<PluginCategory, "all">;
  title: string;
  homepage?: string;
  iconUrl?: string;
  description: string;
  status?: string;
  error?: boolean;
  checked?: boolean;
  switchDisabled?: boolean;
  onToggle?: (next: boolean) => void;
  href?: string;
  onOpen?: () => void;
  menu: Array<{ label: string; onSelect: () => void; destructive?: boolean }>;
};

function resolveSpaceWebEnabled(p: SpaceProviderOptions | null): boolean {
  if (!p) return true;
  if (typeof p.web?.enabled === "boolean") return p.web.enabled;
  if (typeof p.webSearch?.space?.enabled === "boolean") {
    return p.webSearch.space.enabled;
  }
  return true;
}

function resolveSpaceMemoryEnabled(p: SpaceProviderOptions | null): boolean {
  if (!p) return true;
  return p.memory?.enabled !== false;
}

function isScopeComplete(s: PluginScope): boolean {
  if (s.kind === "tenant") return true;
  if (s.kind === "space") return Boolean(s.spaceId);
  return Boolean(s.agentId);
}

export function PluginsStudio({
  fixedSpaceId,
  fallbackSpaceId,
  scope: scopeProp,
  category: categoryProp,
  defaultAddOpen = false,
  defaultManageMcpId = null,
  defaultManageMcpOauth = false,
  onScopeNavigate,
  onCategoryChange,
}: PluginsStudioProps) {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const { confirm } = useConfirmDialog();
  const me = useMeOptional();
  const canManagePlugins = usePermissions().can("plugins.manage");
  const tenantName = me?.tenant?.name?.trim() || "团队全局";

  const initialFallbackSpace = fixedSpaceId || fallbackSpaceId;
  const lastSpaceIdRef = useRef<string | undefined>(
    initialFallbackSpace ||
      (scopeProp?.kind === "space" ? scopeProp.spaceId : undefined),
  );

  const [internalScope, setInternalScope] = useState<PluginScope>(() =>
    scopeProp ??
      (fixedSpaceId
        ? { kind: "space", spaceId: fixedSpaceId }
        : { kind: "tenant" }),
  );
  const [internalCategory, setInternalCategory] = useState<PluginCategory>(
    categoryProp ?? "all",
  );

  useEffect(() => {
    if (scopeProp) {
      setInternalScope(scopeProp);
    } else if (fixedSpaceId) {
      setInternalScope({ kind: "space", spaceId: fixedSpaceId });
    }
  }, [fixedSpaceId, scopeProp]);

  useEffect(() => {
    if (categoryProp) setInternalCategory(categoryProp);
  }, [categoryProp]);

  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [spacesLoaded, setSpacesLoaded] = useState(false);
  const [allAgents, setAllAgents] = useState<AgentListItem[]>([]);
  const [agentsLoaded, setAgentsLoaded] = useState(false);

  const [searchQuery, setSearchQuery] = useState("");
  const [debouncedSearch, setDebouncedSearch] = useState("");

  useEffect(() => {
    const t = setTimeout(() => setDebouncedSearch(searchQuery.trim()), 200);
    return () => clearTimeout(t);
  }, [searchQuery]);

  useEffect(() => {
    let alive = true;
    void fetchSpaces()
      .then((list) => {
        if (!alive) return;
        setSpaces(list);
      })
      .catch(() => {
        if (!alive) return;
        setSpaces([]);
      })
      .finally(() => {
        if (alive) setSpacesLoaded(true);
      });

    void fetchAgents()
      .then((list) => {
        if (!alive) return;
        setAllAgents(list);
      })
      .catch(() => {
        if (!alive) return;
        setAllAgents([]);
      })
      .finally(() => {
        if (alive) setAgentsLoaded(true);
      });

    return () => {
      alive = false;
    };
  }, []);

  const category = internalCategory;
  const allowedScopes = CATEGORY_ALLOWED_SCOPES[category];

  const defaultSpaceId = useMemo(
    () =>
      initialFallbackSpace ||
      spaces.find((s) => s.isDefault)?.id ||
      spaces[0]?.id,
    [initialFallbackSpace, spaces],
  );

  const scope: PluginScope = useMemo(() => {
    const coerced = coerceScopeForCategory(
      internalScope,
      category,
      spaces,
      allAgents,
      lastSpaceIdRef.current || defaultSpaceId,
    );
    if (
      coerced.kind === "agent" &&
      agentsLoaded &&
      allAgents.length === 0
    ) {
      const targetSpace = lastSpaceIdRef.current || defaultSpaceId;
      if (allowedScopes.includes("space") && targetSpace) {
        return { kind: "space", spaceId: targetSpace };
      }
      if (allowedScopes.includes("tenant")) {
        return { kind: "tenant" };
      }
    }
    return coerced;
  }, [
    internalScope,
    category,
    spaces,
    allAgents,
    defaultSpaceId,
    agentsLoaded,
    allowedScopes,
  ]);

  const resolveAgentSpaceId = useCallback(
    (target: PluginScope): string | undefined => {
      if (target.kind !== "agent") return undefined;
      return (
        allAgents.find((a) => a.id === target.agentId)?.spaceId ||
        lastSpaceIdRef.current ||
        defaultSpaceId
      );
    },
    [allAgents, defaultSpaceId],
  );

  useEffect(() => {
    if (scope.kind === "space" && scope.spaceId) {
      lastSpaceIdRef.current = scope.spaceId;
      return;
    }
    if (scope.kind === "agent") {
      const ag = allAgents.find((a) => a.id === scope.agentId);
      if (ag?.spaceId) {
        lastSpaceIdRef.current = ag.spaceId;
        return;
      }
    }
    if (!lastSpaceIdRef.current && defaultSpaceId) {
      lastSpaceIdRef.current = defaultSpaceId;
    }
  }, [scope, allAgents, defaultSpaceId]);

  // Keep internalScope & URL in sync when coercion adjusts an invalid initial scope
  useEffect(() => {
    if (!isScopeComplete(scope)) return;
    if (pluginScopeKey(scope) === pluginScopeKey(internalScope)) return;
    setInternalScope(scope);
    onScopeNavigate?.(scope, category, {
      agentSpaceId: resolveAgentSpaceId(scope),
    });
  }, [scope, internalScope, category, onScopeNavigate, resolveAgentSpaceId]);

  /* ── Shared & Scoped Data State ── */
  const [tenantMcpInstances, setTenantMcpInstances] = useState<
    McpInstanceRecord[]
  >([]);
  const [spaceMcpInstances, setSpaceMcpInstances] = useState<
    SpaceMcpInstanceRecord[]
  >([]);
  const [agentMcpInstances, setAgentMcpInstances] = useState<
    AgentMcpInstanceRecord[]
  >([]);
  const [agentMcpSpaceId, setAgentMcpSpaceId] = useState<string>("");
  const [popularSkills, setPopularSkills] = useState<SkillSearchItem[]>([]);

  const [globalSkills, setGlobalSkills] = useState<SkillRecord[]>([]);

  const [spaceSkills, setSpaceSkills] = useState<SkillRecord[]>([]);
  const [unregisteredDirs, setUnregisteredDirs] = useState<string[]>([]);
  const [spaceProviders, setSpaceProviders] =
    useState<SpaceProviderOptions | null>(null);
  const [spaceChannels, setSpaceChannels] = useState<RemoteChannelBinding[]>([]);

  const [agentSkills, setAgentSkills] = useState<SkillRecord[]>([]);
  const [agentChannels, setAgentChannels] = useState<RemoteChannelBinding[]>([]);
  const [resolvedAgent, setResolvedAgent] = useState<AgentListItem | null>(null);

  const [loadingInstalled, setLoadingInstalled] = useState(true);
  const [loadingMarketplaceAll, setLoadingMarketplaceAll] = useState(true);
  const [busyToggleKey, setBusyToggleKey] = useState<string | null>(null);
  const [refreshToken, setRefreshToken] = useState(0);

  /* ── Dialog States ── */
  const [customAddOpen, setCustomAddOpen] = useState(defaultAddOpen);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [pendingChannelTarget, setPendingChannelTarget] = useState<{
    platform?: string;
    bindingId?: string;
  } | null>(null);
  const [skillInstallSource, setSkillInstallSource] = useState<string | null>(
    null,
  );
  const [mcpDialogOpen, setMcpDialogOpen] = useState(false);
  const [mcpDialogLoading, setMcpDialogLoading] = useState(false);
  const [mcpDialogConfig, setMcpDialogConfig] =
    useState<UnifiedMcpConfig | null>(null);
  const [mcpPreviewOptions, setMcpPreviewOptions] = useState<
    StoreInstallPreview[]
  >([]);
  const [mcpStoreServer, setMcpStoreServer] = useState<StoreServerLike | null>(
    null,
  );

  const [manageSkillId, setManageSkillId] = useState<string | null>(null);

  useEffect(() => {
    if (defaultAddOpen) setCustomAddOpen(true);
  }, [defaultAddOpen]);

  const currentHref = useMemo(() => {
    const params = new URLSearchParams(searchParams.toString());
    params.delete("add");
    params.delete("mcp");
    params.delete("oauth");
    const qs = params.toString();
    return qs ? `${pathname}?${qs}` : pathname;
  }, [pathname, searchParams]);

  // Old deep links (?mcp=<id>) open the MCP detail page instead of a dialog.
  useEffect(() => {
    if (!defaultManageMcpId) return;
    router.replace(
      mcpDetailHref(defaultManageMcpId, { from: currentHref, oauth: defaultManageMcpOauth }),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [defaultManageMcpId, defaultManageMcpOauth]);

  const spaceNameById = useMemo(
    () => new Map(spaces.map((s) => [s.id, s.name])),
    [spaces],
  );

  const visibleAgents = useMemo(() => {
    const spaceOrder = new Map(spaces.map((s, idx) => [s.id, idx]));
    return [...allAgents].sort((a, b) => {
      const oa = a.spaceId ? (spaceOrder.get(a.spaceId) ?? 9999) : 9999;
      const ob = b.spaceId ? (spaceOrder.get(b.spaceId) ?? 9999) : 9999;
      if (oa !== ob) return oa - ob;
      return a.name.localeCompare(b.name, "zh");
    });
  }, [allAgents, spaces]);

  const currentSpace = useMemo(
    () =>
      scope.kind === "space"
        ? (spaces.find((s) => s.id === scope.spaceId) ?? null)
        : null,
    [scope, spaces],
  );

  const currentAgent = useMemo(
    () =>
      scope.kind === "agent"
        ? (allAgents.find((a) => a.id === scope.agentId) ?? null)
        : null,
    [scope, allAgents],
  );

  const effectiveAgentSpaceId = useMemo(() => {
    if (scope.kind !== "agent") return "";
    return (
      agentMcpSpaceId ||
      currentAgent?.spaceId ||
      resolvedAgent?.spaceId ||
      lastSpaceIdRef.current ||
      defaultSpaceId ||
      ""
    );
  }, [
    scope,
    agentMcpSpaceId,
    currentAgent?.spaceId,
    resolvedAgent?.spaceId,
    defaultSpaceId,
  ]);

  const effectiveAgentSpaceName = useMemo(() => {
    if (scope.kind !== "agent") return "";
    return (
      (effectiveAgentSpaceId && spaceNameById.get(effectiveAgentSpaceId)) ||
      currentAgent?.spaceName ||
      resolvedAgent?.spaceName ||
      "默认空间"
    );
  }, [
    scope,
    effectiveAgentSpaceId,
    spaceNameById,
    currentAgent?.spaceName,
    resolvedAgent?.spaceName,
  ]);

  const spaceAgents = useMemo(() => {
    if (scope.kind !== "space") return [];
    return visibleAgents.filter((a) => a.spaceId === scope.spaceId);
  }, [scope, visibleAgents]);

  const scopeDisplayName =
    scope.kind === "tenant"
      ? tenantName
      : scope.kind === "space"
        ? (currentSpace?.name ?? "当前空间")
        : (currentAgent?.name ?? resolvedAgent?.name ?? "当前 Agent");

  const activeCategoryMeta = useMemo(
    () =>
      PLUGIN_CATEGORIES.find((c) => c.id === category) ?? PLUGIN_CATEGORIES[0]!,
    [category],
  );

  const mcpTargetScope: McpTargetScope = useMemo(() => {
    if (scope.kind === "tenant") {
      return { kind: "tenant", label: tenantName };
    }
    if (scope.kind === "space") {
      return {
        kind: "space",
        spaceId: scope.spaceId,
        label: currentSpace?.name ?? "当前空间",
      };
    }
    return {
      kind: "agent",
      agentId: scope.agentId,
      spaceId: effectiveAgentSpaceId,
      label: currentAgent?.name ?? resolvedAgent?.name ?? "当前 Agent",
    };
  }, [
    scope,
    tenantName,
    currentSpace?.name,
    effectiveAgentSpaceId,
    currentAgent?.name,
    resolvedAgent?.name,
  ]);

  const skillTargetScope: SkillTargetScope = useMemo(() => {
    if (scope.kind === "tenant") {
      return { kind: "tenant", label: tenantName };
    }
    if (scope.kind === "space") {
      return {
        kind: "space",
        spaceId: scope.spaceId,
        label: currentSpace?.name ?? "当前空间",
      };
    }
    return {
      kind: "agent",
      agentId: scope.agentId,
      spaceId: effectiveAgentSpaceId || undefined,
      spaceName: effectiveAgentSpaceName,
      label: currentAgent?.name ?? resolvedAgent?.name ?? "当前 Agent",
    };
  }, [
    scope,
    tenantName,
    currentSpace?.name,
    effectiveAgentSpaceId,
    effectiveAgentSpaceName,
    currentAgent?.name,
    resolvedAgent?.name,
  ]);

  /* ── Load Installed & Scope State ── */
  const scopeKey = pluginScopeKey(scope);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const allAgentsRef = useRef(allAgents);
  allAgentsRef.current = allAgents;

  const loadReqIdRef = useRef(0);
  const loadScopeState = useCallback(
    async (silent = false) => {
      const currentScope = scopeRef.current;
      if (!isScopeComplete(currentScope)) return;
      const reqId = ++loadReqIdRef.current;
      if (!silent) setLoadingInstalled(true);
      try {
        if (currentScope.kind === "tenant") {
          const [insts, skills] = await Promise.all([
            listTenantMcpInstances().catch(() => []),
            listGlobalSkills().catch(() => []),
          ]);
          if (reqId !== loadReqIdRef.current) return;
          setTenantMcpInstances(insts);
          setGlobalSkills(skills);
        } else if (currentScope.kind === "space") {
          const sid = currentScope.spaceId;
          const [insts, spSkills, providers, channels, latestAgents] =
            await Promise.all([
              listSpaceMcpInstances(sid).catch(() => []),
              listSpaceSkills(sid).catch(() => ({
                skills: [],
                unregistered: [],
              })),
              fetchSpaceProviders(sid).catch(() => null),
              fetchSpaceRemoteChannels(sid),
              allAgentsRef.current.length === 0 || silent
                ? fetchAgents().catch(() => null)
                : Promise.resolve(null),
            ]);
          if (reqId !== loadReqIdRef.current) return;
          setSpaceMcpInstances(insts);
          setSpaceSkills(spSkills.skills);
          setUnregisteredDirs(spSkills.unregistered);
          setSpaceProviders(providers);
          setSpaceChannels(channels);
          if (latestAgents) setAllAgents(latestAgents);
        } else {
          const aid = currentScope.agentId;
          let knownAgent =
            allAgentsRef.current.find((a) => a.id === aid) ?? null;
          const initialSid = knownAgent?.spaceId || "";

          const [agMcp, agSkills, fetchedAgents, initialChannels] =
            await Promise.all([
              listAgentMcpInstances(aid).catch(() => ({
                agentId: aid,
                spaceId: "",
                instances: [] as AgentMcpInstanceRecord[],
              })),
              listAgentSkills(aid).catch(() => []),
              !knownAgent || silent
                ? fetchAgents().catch(() => null)
                : Promise.resolve(null),
              initialSid
                ? fetchAgentRemoteChannels(aid, initialSid)
                : Promise.resolve<RemoteChannelBinding[] | null>(null),
            ]);
          if (reqId !== loadReqIdRef.current) return;

          if (fetchedAgents) {
            setAllAgents(fetchedAgents);
            knownAgent =
              fetchedAgents.find((a) => a.id === aid) ?? knownAgent;
          }

          const parentSid =
            agMcp.spaceId || knownAgent?.spaceId || initialSid || "";

          let channels = initialChannels;
          if (parentSid !== initialSid || channels === null) {
            channels = await fetchAgentRemoteChannels(
              aid,
              parentSid || undefined,
            );
            if (reqId !== loadReqIdRef.current) return;
          }

          setAgentMcpInstances(agMcp.instances);
          setAgentMcpSpaceId(parentSid);
          setAgentSkills(agSkills);
          setResolvedAgent(knownAgent);
          setAgentChannels(channels);
        }
      } finally {
        if (reqId === loadReqIdRef.current) setLoadingInstalled(false);
      }
    },
    [scopeKey],
  );

  useEffect(() => {
    void loadScopeState(false);
  }, [loadScopeState]);

  useEffect(() => {
    return subscribePlatformEvents((ev) => {
      if (ev.type === "mcp_instance" || ev.type === "connector_notice") {
        void loadScopeState(true);
      }
    });
  }, [loadScopeState]);

  /* ── Load Popular Skills for Unified "All" Marketplace ── */
  useEffect(() => {
    if (category !== "all") return;
    let cancelled = false;
    setLoadingMarketplaceAll(true);
    const currentScope = scopeRef.current;
    const sid =
      currentScope.kind === "space" ? currentScope.spaceId : undefined;
    const aid =
      currentScope.kind === "agent" ? currentScope.agentId : undefined;
    void searchSkills(debouncedSearch, "curated", {
      limit: 12,
      spaceId: sid,
      agentId: aid,
    })
      .then((res) => {
        if (!cancelled) setPopularSkills(res.items ?? []);
      })
      .catch(() => {
        if (!cancelled) setPopularSkills([]);
      })
      .finally(() => {
        if (!cancelled) setLoadingMarketplaceAll(false);
      });
    return () => {
      cancelled = true;
    };
  }, [category, debouncedSearch, scopeKey, refreshToken]);

  function triggerRefresh() {
    setRefreshToken((v) => v + 1);
    void loadScopeState(true);
  }

  /* ── Navigation Handlers ── */
  function selectScope(nextRaw: PluginScope) {
    const next = coerceScopeForCategory(
      nextRaw,
      category,
      spaces,
      allAgents,
      lastSpaceIdRef.current || defaultSpaceId,
    );
    if (pluginScopeKey(next) === pluginScopeKey(scope)) return;
    const meta: PluginsScopeNavigateMeta = {
      agentSpaceId: resolveAgentSpaceId(next),
    };
    if (fixedSpaceId && !onScopeNavigate) {
      const qs = new URLSearchParams();
      if (next.kind !== "tenant") {
        qs.set("scope", pluginScopeKey(next));
      }
      if (category !== "all") {
        qs.set("category", category);
      }
      router.push(`/dashboard/plugins?${qs.toString()}`);
      return;
    }
    setInternalScope(next);
    onScopeNavigate?.(next, category, meta);
  }

  function selectCategory(next: PluginCategory) {
    if (next === category) return;
    setSearchQuery("");
    setDebouncedSearch("");
    const nextScope = coerceScopeForCategory(
      scope,
      next,
      spaces,
      allAgents,
      lastSpaceIdRef.current || defaultSpaceId,
    );
    const meta: PluginsScopeNavigateMeta = {
      agentSpaceId: resolveAgentSpaceId(nextScope),
    };
    setInternalCategory(next);
    setInternalScope(nextScope);
    if (pluginScopeKey(nextScope) !== pluginScopeKey(scope) && onScopeNavigate) {
      onScopeNavigate(nextScope, next, meta);
    } else if (onCategoryChange) {
      onCategoryChange(next, nextScope, meta);
    } else {
      onScopeNavigate?.(nextScope, next, meta);
    }
  }

  /* ── MCP Install Openers ── */
  function openCuratedOrCustomMcp(cfg: UnifiedMcpConfig) {
    if (scope.kind === "tenant" && cfg.kind === "stdio") {
      toast.error("Stdio 本地容器服务需切换至具体 Space 或 Agent 安装");
      return;
    }
    setMcpStoreServer(null);
    setMcpPreviewOptions([]);
    setMcpDialogLoading(false);
    setMcpDialogConfig(cfg);
    setMcpDialogOpen(true);
  }

  async function openCommunityMcp(item: CommunityStoreServer) {
    setMcpDialogOpen(true);
    setMcpDialogLoading(true);
    setMcpDialogConfig(null);
    try {
      const enriched = await api<CommunityStoreServer>(
        `/api/mcp/store/servers/${encodeURIComponent(item.name)}?store=${encodeURIComponent(item.storeId)}`,
      );
      const rawOpts = enriched.preview?.length ? enriched.preview : [];
      const opts =
        scope.kind === "tenant"
          ? rawOpts.filter((o) => o.prefer === "http")
          : rawOpts;
      if (scope.kind === "tenant" && opts.length === 0) {
        setMcpDialogOpen(false);
        toast.error(
          "该服务仅提供 Stdio 本地容器方案，请先切换至具体 Space 或 Agent 安装",
        );
        return;
      }
      const preferred = pickPreferredInstallPreview(opts) ?? opts[0];
      const like: StoreServerLike = {
        name: enriched.name,
        title: enriched.title,
        description: enriched.description,
        storeId: enriched.storeId,
        repository: enriched.repository,
        preview: opts,
      };
      setMcpStoreServer(like);
      setMcpPreviewOptions(opts);
      if (preferred) {
        setMcpDialogConfig(fromStorePreview(like, preferred));
      }
    } catch (err) {
      toast.error(safeConnectionText(err));
      const rawOpts = item.preview ?? [];
      const opts =
        scope.kind === "tenant"
          ? rawOpts.filter((o) => o.prefer === "http")
          : rawOpts;
      if (scope.kind === "tenant" && opts.length === 0) {
        setMcpDialogOpen(false);
        return;
      }
      const preferred = pickPreferredInstallPreview(opts) ?? opts[0];
      const like: StoreServerLike = {
        name: item.name,
        title: item.title,
        description: item.description,
        storeId: item.storeId,
        repository: item.repository,
        preview: opts,
      };
      setMcpStoreServer(like);
      setMcpPreviewOptions(opts);
      if (preferred) setMcpDialogConfig(fromStorePreview(like, preferred));
    } finally {
      setMcpDialogLoading(false);
    }
  }

  /* ── Toggle Mutations ── */
  const boundMcpIds = useMemo(() => {
    const ids = new Set<string>();
    if (scope.kind !== "space") return ids;
    for (const inst of spaceMcpInstances) {
      if (resolveMcpInstallScope(inst) !== "space") continue;
      if (isMcpScopeBound(inst, scope)) ids.add(inst.id);
    }
    return ids;
  }, [scope, spaceMcpInstances]);

  async function handleToggleMcpInScope(
    inst: McpInstanceRecord,
    next: boolean,
  ) {
    const key = `mcp:${inst.id}`;
    setBusyToggleKey(key);
    try {
      await toggleMcpInstanceInScope(inst, scope, next);
      await loadScopeState(true);
    } catch (err) {
      toast.error(safeConnectionText(err));
      await loadScopeState(true);
    } finally {
      setBusyToggleKey(null);
    }
  }

  async function handleToggleSkillInScope(skill: SkillRecord, next: boolean) {
    const key = `skill:${skill.id}`;
    setBusyToggleKey(key);
    if (scope.kind === "tenant") {
      setGlobalSkills((prev) =>
        prev.map((s) => (s.id === skill.id ? { ...s, enabled: next } : s)),
      );
    } else if (scope.kind === "space") {
      setSpaceSkills((prev) =>
        prev.map((s) => (s.id === skill.id ? { ...s, enabled: next } : s)),
      );
    } else {
      setAgentSkills((prev) =>
        prev.map((s) => (s.id === skill.id ? { ...s, enabled: next } : s)),
      );
    }
    try {
      if (scope.kind === "tenant") {
        await setGlobalSkillEnabled(skill.id, next);
      } else if (scope.kind === "space") {
        await setSpaceSkillEnabled(scope.spaceId, skill.id, next);
      } else {
        await setAgentSkillEnabled(scope.agentId, skill.id, next);
      }
    } catch (err) {
      toast.error(safeConnectionText(err));
      await loadScopeState(true);
    } finally {
      setBusyToggleKey(null);
    }
  }

  async function handleToggleSpaceCapability(
    cap: "web" | "memory",
    next: boolean,
  ) {
    if (scope.kind !== "space") return;
    const key = `cap:${cap}`;
    setBusyToggleKey(key);
    try {
      const updated = await saveSpaceProviders(
        scope.spaceId,
        cap === "web"
          ? { web: { enabled: next } }
          : { memory: { enabled: next } },
      );
      setSpaceProviders(updated);
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusyToggleKey(null);
    }
  }

  async function handleToggleChannel(
    binding: RemoteChannelBinding,
    next: boolean,
  ) {
    const key = `ch:${binding.id}`;
    setBusyToggleKey(key);
    if (scope.kind === "agent") {
      setAgentChannels((prev) =>
        prev.map((b) => (b.id === binding.id ? { ...b, enabled: next } : b)),
      );
    } else {
      setSpaceChannels((prev) =>
        prev.map((b) => (b.id === binding.id ? { ...b, enabled: next } : b)),
      );
    }
    try {
      await setRemoteChannelEnabled(binding.id, next);
    } catch (err) {
      toast.error(safeConnectionText(err));
      await loadScopeState(true);
    } finally {
      setBusyToggleKey(null);
    }
  }

  async function handleRemoveMcp(inst: McpInstanceRecord) {
    const installScope = resolveMcpInstallScope(inst);
    const ok = await confirm({
      title: `卸载 ${inst.name}？`,
      description:
        installScope === "tenant"
          ? "将从团队及所有关联空间与 Agent 中移除该 MCP 服务。"
          : installScope === "agent"
            ? "将从当前 Agent 移除该专属 MCP 服务及其运行实例。"
            : "将从当前空间移除该 MCP 服务及其运行实例。",
      confirmLabel: "卸载",
      destructive: true,
    });
    if (!ok) return;
    try {
      await deleteMcpInstance(inst.id);
      triggerRefresh();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  async function handleRemoveSkill(skill: SkillRecord) {
    const ok = await confirm({
      title:
        scope.kind === "tenant"
          ? `从团队移除 ${skill.name}？`
          : scope.kind === "agent"
            ? `从本 Agent 移除 ${skill.name}？`
            : `从本空间移除 ${skill.name}？`,
      description:
        scope.kind === "tenant"
          ? "移除后，团队与所有关联空间和 Agent 都将卸载该技能。"
          : scope.kind === "agent"
            ? "将移除该 Agent 的专属技能，不影响团队或其他 Agent。"
            : "将移除本空间工作区中的技能文件，空间内 Agent 将不再使用该技能。",
      confirmLabel: "移除",
      destructive: true,
    });
    if (!ok) return;
    try {
      if (scope.kind === "agent") {
        await deleteAgentSkill(scope.agentId, skill.id);
      } else {
        await deleteSkill(skill.id, scope.kind === "space" ? scope.spaceId : undefined);
      }
      triggerRefresh();
    } catch (err) {
      toast.error(safeConnectionText(err));
    }
  }

  /* ── Build Strictly Scope-Owned Installed Items for Current Scope ── */
  const allInstalledEntries: InstalledDisplayEntry[] = useMemo(() => {
    const entries: InstalledDisplayEntry[] = [];

    const mcpEntry = (
      inst: McpInstanceRecord,
      kindLabel: string,
      enabled: boolean,
    ): InstalledDisplayEntry => {
      const isErr = hasMcpError(inst);
      const href = mcpDetailHref(inst.id, { scope, from: currentHref });
      return {
        key: `mcp:${inst.id}`,
        category: "mcp",
        title: inst.name,
        homepage: installedMcpHomepage(inst),
        description: kindLabel,
        // The switch already says on/off; only show states it can't.
        status: isErr || !isMcpRuntimeActive(inst) ? mcpStatusLabel(inst) : undefined,
        error: isErr,
        checked: enabled,
        switchDisabled: busyToggleKey === `mcp:${inst.id}`,
        onToggle: (next) => void handleToggleMcpInScope(inst, next),
        href,
        menu: [
          { label: "设置", onSelect: () => router.push(href) },
          { label: "卸载", destructive: true, onSelect: () => void handleRemoveMcp(inst) },
        ],
      };
    };

    const skillEntry = (skill: SkillRecord, kindLabel: string): InstalledDisplayEntry => {
      const enabled = skill.enabled !== false;
      return {
        key: `skill:${skill.id}`,
        category: "skills",
        title: skill.title || skill.name,
        description: skill.description?.trim() || kindLabel,
        checked: enabled,
        switchDisabled: busyToggleKey === `skill:${skill.id}`,
        onToggle: (next) => void handleToggleSkillInScope(skill, next),
        onOpen: () => setManageSkillId(skill.id),
        menu: [
          { label: "设置", onSelect: () => setManageSkillId(skill.id) },
          ...(skill.builtin
            ? []
            : [{ label: "移除", destructive: true, onSelect: () => void handleRemoveSkill(skill) }]),
        ],
      };
    };

    const channelEntry = (binding: RemoteChannelBinding, kindLabel: string): InstalledDisplayEntry => {
      const platLabel =
        MESSAGING_PLATFORM_LABELS[binding.platform] || binding.platform;
      const open = () => {
        setPendingChannelTarget({ bindingId: binding.id });
        selectCategory("connectors");
      };
      return {
        key: `ch:${binding.id}`,
        category: "connectors",
        title: binding.label || platLabel,
        description: kindLabel || platLabel,
        checked: binding.enabled,
        switchDisabled: busyToggleKey === `ch:${binding.id}`,
        onToggle: (next) => void handleToggleChannel(binding, next),
        onOpen: open,
        menu: [{ label: "设置", onSelect: open }],
      };
    };

    if (scope.kind === "tenant") {
      for (const inst of tenantMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "tenant") continue;
        entries.push(mcpEntry(inst, "MCP 服务", isMcpEffectiveEnabled(inst, scope)));
      }

      for (const skill of globalSkills) {
        if (
          skill.installScope === "space" ||
          skill.installScope === "agent" ||
          Boolean(skill.ownerAgentId)
        ) {
          continue;
        }
        entries.push(skillEntry(skill, skill.builtin ? "内置技能" : "技能"));
      }
    } else if (scope.kind === "space") {
      for (const inst of spaceMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "space") continue;
        entries.push(mcpEntry(
          inst,
          isStdioMcp(inst) ? "Stdio MCP 服务" : "MCP 服务",
          isMcpEffectiveEnabled(inst, scope, boundMcpIds),
        ));
      }

      for (const skill of spaceSkills) {
        if (
          skill.installScope === "tenant" ||
          Boolean(skill.globalInstalled) ||
          skill.installScope === "agent" ||
          Boolean(skill.ownerAgentId)
        ) {
          continue;
        }
        entries.push(skillEntry(skill, skill.builtin ? "内置技能" : "技能"));
      }

      for (const binding of spaceChannels) {
        entries.push(channelEntry(binding, ""));
      }
    } else {
      for (const inst of agentMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "agent") continue;
        entries.push(mcpEntry(inst, "专属 MCP 服务", isMcpEffectiveEnabled(inst, scope)));
      }

      for (const skill of agentSkills) {
        const isAgentOwned =
          skill.installScope === "agent" || Boolean(skill.ownerAgentId);
        if (!isAgentOwned) continue;
        entries.push(skillEntry(skill, "专属技能"));
      }

      for (const binding of agentChannels) {
        if (binding.agentId && binding.agentId !== scope.agentId) continue;
        entries.push(channelEntry(binding, "专属渠道"));
      }
    }

    return entries;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    scope,
    tenantMcpInstances,
    spaceMcpInstances,
    agentMcpInstances,
    globalSkills,
    spaceSkills,
    agentSkills,
    spaceChannels,
    agentChannels,
    boundMcpIds,
    busyToggleKey,
    currentHref,
  ]);

  const visibleInstalledEntries = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return allInstalledEntries.filter((entry) => {
      if (category !== "all" && entry.category !== category) return false;
      if (!q) return true;
      return (
        entry.title.toLowerCase().includes(q) ||
        entry.description.toLowerCase().includes(q)
      );
    });
  }, [allInstalledEntries, category, searchQuery]);

  const showInstalledBlock =
    category === "all" || category === "skills" || category === "mcp";

  const installedSkillNamesLower = useMemo(() => {
    const list =
      scope.kind === "tenant"
        ? globalSkills
        : scope.kind === "space"
          ? spaceSkills
          : agentSkills;
    return new Set(list.map((s) => s.name.toLowerCase()));
  }, [scope.kind, globalSkills, spaceSkills, agentSkills]);

  const channelCounts = useMemo(
    () =>
      channelCountsByPlatform(
        scope.kind === "space" ? spaceChannels : scope.kind === "agent" ? agentChannels : [],
      ),
    [scope.kind, spaceChannels, agentChannels],
  );

  /* ── Unified "All" Marketplace Items (Strictly Filtered by Scope!) ── */
  const unifiedCuratedMcps = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const base =
      scope.kind === "tenant"
        ? CURATED_OAUTH_MCPS.filter((m) => m.kind === "http")
        : CURATED_OAUTH_MCPS;
    if (!q) return base;
    return base.filter(
      (m) =>
        m.name.toLowerCase().includes(q) ||
        m.id.toLowerCase().includes(q) ||
        (m.description ?? "").toLowerCase().includes(q),
    );
  }, [searchQuery, scope.kind]);

  const filteredMessagingCatalog = useMemo(() => {
    if (scope.kind === "tenant") return [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return MESSAGING_PLATFORM_CATALOG;
    return MESSAGING_PLATFORM_CATALOG.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.id.toLowerCase().includes(q) ||
        p.description.toLowerCase().includes(q),
    );
  }, [searchQuery, scope.kind]);

  const activeMcpPool: McpInstanceRecord[] =
    scope.kind === "tenant"
      ? tenantMcpInstances
      : scope.kind === "space"
        ? spaceMcpInstances
        : agentMcpInstances;

  const managedSkill = useMemo(() => {
    const list =
      scope.kind === "tenant"
        ? globalSkills
        : scope.kind === "space"
          ? spaceSkills
          : agentSkills;
    return list.find((s) => s.id === manageSkillId) ?? null;
  }, [scope.kind, globalSkills, spaceSkills, agentSkills, manageSkillId]);

  // ACP agents live in Space settings → 智能体 now; old links land there.
  const acpTargetSpaceId =
    category === "acp"
      ? scope.kind === "space"
        ? scope.spaceId
        : resolveAgentSpaceId(scope) || defaultSpaceId
      : undefined;
  useEffect(() => {
    if (category !== "acp") return;
    if (acpTargetSpaceId) {
      router.replace(`/dashboard/spaces/${encodeURIComponent(acpTargetSpaceId)}/settings/agents`);
    } else if (spacesLoaded) {
      selectCategory("all");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [category, acpTargetSpaceId, spacesLoaded]);

  const showTenantGroup = allowedScopes.includes("tenant");
  const showSpacesGroup = allowedScopes.includes("space") && spaces.length > 0;
  const showAgentsGroup =
    allowedScopes.includes("agent") && visibleAgents.length > 0;

  if (category === "acp") return <PageLoading />;

  const categoryIndex = Math.max(0, VISIBLE_CATEGORIES.findIndex((c) => c.id === category));
  const showSearch = category === "all" || category === "skills" || category === "mcp";
  const pageDescription = !canManagePlugins
    ? permissionNeededText("plugins.manage")
    : scope.kind === "tenant"
      ? activeCategoryMeta.tenantSubtitle
      : scope.kind === "space"
        ? activeCategoryMeta.spaceSubtitle
        : activeCategoryMeta.agentSubtitle;

  // Scope menu items share one index sequence across the groups.
  const scopeOptions: Array<{ group: "tenant" | "space" | "agent"; scope: PluginScope; label: string }> = [
    ...(showTenantGroup ? [{ group: "tenant" as const, scope: { kind: "tenant" } as PluginScope, label: tenantName }] : []),
    ...(showSpacesGroup
      ? spaces.map((sp) => ({ group: "space" as const, scope: { kind: "space", spaceId: sp.id } as PluginScope, label: sp.name }))
      : []),
    ...(showAgentsGroup
      ? visibleAgents.map((ag) => {
          const agSpaceLabel =
            (ag.spaceId && spaceNameById.get(ag.spaceId)) || ag.spaceName || "默认空间";
          return {
            group: "agent" as const,
            scope: { kind: "agent", agentId: ag.id } as PluginScope,
            label: `${ag.name}（${agSpaceLabel}）`,
          };
        })
      : []),
  ];
  const selectedScopeIndex = scopeOptions.findIndex(
    (option) => pluginScopeKey(option.scope) === pluginScopeKey(scope),
  );

  const renderInstalledRow = ({ key, ...entry }: InstalledDisplayEntry) => (
    <InstalledPluginRow key={key} {...entry} />
  );

  return (
    <PageShell width="narrow">
      <PageHeader
        title="插件"
        description={pageDescription}
        actions={
          <>
            <DropdownMenu size="compact">
              <DropdownTrigger
                render={
                  <Button
                    variant="secondary"
                    trailingIcon={ChevronDown}
                    aria-label={`插件范围：${scopeDisplayName}`}
                  >
                    <span className="max-w-44 truncate">{scopeDisplayName}</span>
                  </Button>
                }
              />
              <DropdownContent
                align="end"
                className="max-h-96 overflow-y-auto"
                checkedIndex={selectedScopeIndex < 0 ? undefined : selectedScopeIndex}
              >
                {scopeOptions.length === 0 ? (
                  <DropdownLabel>{spacesLoaded ? "暂无可选空间" : "正在加载范围…"}</DropdownLabel>
                ) : (
                  scopeOptions.map((option, index) => (
                    <div key={pluginScopeKey(option.scope)} className="contents">
                      {option.group !== "tenant" && scopeOptions[index - 1]?.group !== option.group ? (
                        <DropdownLabel>{option.group === "space" ? "空间" : "Agent"}</DropdownLabel>
                      ) : null}
                      <MenuItem
                        index={index}
                        label={option.label}
                        checked={index === selectedScopeIndex}
                        onSelect={() => selectScope(option.scope)}
                      />
                    </div>
                  ))
                )}
              </DropdownContent>
            </DropdownMenu>
            {canManagePlugins ? (
              <>
                <Tooltip content="插件源设置">
                  <Button variant="ghost" size="icon" aria-label="插件源设置" onClick={() => setSettingsOpen(true)}>
                    <Settings2 />
                  </Button>
                </Tooltip>
                <Button leadingIcon={Plus} onClick={() => setCustomAddOpen(true)}>添加插件</Button>
              </>
            ) : null}
          </>
        }
      />

      <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <Tabs
          size="compact"
          aria-label="插件分类"
          selectedIndex={categoryIndex}
          onSelect={(index) => {
            const next = VISIBLE_CATEGORIES[index];
            if (next) selectCategory(next.id);
          }}
        >
          {VISIBLE_CATEGORIES.map((cat, index) => (
            <TabsItem key={cat.id} index={index} label={CATEGORY_TAB_LABEL[cat.id] ?? cat.label} />
          ))}
        </Tabs>
        {showSearch ? (
          <Input
            size="compact"
            type="search"
            className="w-48"
            aria-label="搜索插件"
            placeholder={`搜索${activeCategoryMeta.label}`}
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape" && searchQuery) {
                e.preventDefault();
                setSearchQuery("");
              }
            }}
          />
        ) : null}
      </div>

      {showInstalledBlock ? (
        <SettingsSection
          title="已安装"
          plain
          action={scope.kind === "space" && unregisteredDirs.length > 0 &&
            (category === "all" || category === "skills") ? (
              <Button variant="tertiary" size="compact" onClick={() => setCustomAddOpen(true)}>
                登记 {unregisteredDirs.length} 个工作区技能目录
              </Button>
            ) : undefined}
        >
          {loadingInstalled ? (
            <ListSkeleton rows={2} label="正在加载已安装的插件" />
          ) : visibleInstalledEntries.length === 0 ? (
            <ListGroup>
              <EmptyState
                title={searchQuery ? "没有匹配的已安装插件" : "还没有安装插件"}
                description={searchQuery ? undefined : "从下面的列表安装，或添加自定义插件。"}
              />
            </ListGroup>
          ) : (
            <ListGroup aria-label="已安装的插件">
              {visibleInstalledEntries.map(renderInstalledRow)}
            </ListGroup>
          )}
        </SettingsSection>
      ) : null}

      {category === "all" ? (
        <SettingsSection
          title="推荐"
          plain
          action={
            <>
              <Button variant="tertiary" size="compact" onClick={() => selectCategory("mcp")}>全部 MCP</Button>
              <Button variant="tertiary" size="compact" onClick={() => selectCategory("skills")}>全部技能</Button>
            </>
          }
        >
          {unifiedCuratedMcps.length === 0 &&
          popularSkills.length === 0 &&
          filteredMessagingCatalog.length === 0 &&
          !loadingMarketplaceAll ? (
            <ListGroup>
              <EmptyState title="没有匹配的插件" />
            </ListGroup>
          ) : (
            <div className="flex flex-col gap-2">
              <ListGroup aria-label="推荐插件">
                {unifiedCuratedMcps.map((mcp) => (
                  <MarketplacePluginRow
                    key={`mcp:${mcp.id}`}
                    category="mcp"
                    homepage={mcp.docsUrl ?? mcp.mcpUrl}
                    title={mcp.name}
                    description={mcp.description ?? "远程 MCP"}
                    installed={isCuratedMcpInstalled(mcp, activeMcpPool, scope, boundMcpIds)}
                    onClick={() => openCuratedOrCustomMcp(mcp)}
                  />
                ))}
                {!loadingMarketplaceAll &&
                  popularSkills.map((skill) => (
                    <MarketplacePluginRow
                      key={`skill:${skill.id}`}
                      category="skills"
                      title={skill.name}
                      description={skill.description || safeConnectionText(skill.source)}
                      installed={installedSkillNamesLower.has(skill.name.toLowerCase())}
                      onClick={() => setSkillInstallSource(skill.installSpec)}
                    />
                  ))}
                {scope.kind !== "tenant" &&
                  filteredMessagingCatalog.slice(0, 8).map((plat) => (
                    <MarketplacePluginRow
                      key={`conn:${plat.id}`}
                      category="connectors"
                      title={plat.name}
                      description={plat.description}
                      meta={channelCounts.get(plat.id.toLowerCase()) ? `已添加 ${channelCounts.get(plat.id.toLowerCase())} 个` : undefined}
                      actionLabel="添加"
                      onClick={() => {
                        setPendingChannelTarget({ platform: plat.id });
                        selectCategory("connectors");
                      }}
                    />
                  ))}
              </ListGroup>
              {loadingMarketplaceAll ? <ListSkeleton rows={2} label="正在加载技能" /> : null}
            </div>
          )}
        </SettingsSection>
      ) : category === "skills" ? (
        <SettingsSection title="技能市场" plain>
          <SkillsMarketplaceSection
            scope={scope}
            agentSpaceId={effectiveAgentSpaceId || undefined}
            searchQuery={debouncedSearch}
            installedNames={installedSkillNamesLower}
            refreshToken={refreshToken}
            onOpenInstall={(spec) => setSkillInstallSource(spec)}
          />
        </SettingsSection>
      ) : category === "mcp" ? (
        <SettingsSection title="MCP 服务市场" plain>
          <McpMarketplaceSection
            scope={scope}
            searchQuery={debouncedSearch}
            instances={activeMcpPool}
            boundIds={boundMcpIds}
            refreshToken={refreshToken}
            onSelectCurated={(mcp) => openCuratedOrCustomMcp(mcp)}
            onSelectCommunity={(item) => void openCommunityMcp(item)}
          />
        </SettingsSection>
      ) : category === "connectors" ? (
        scope.kind === "agent" && scope.agentId ? (
          <AgentPlatformsPanel
            key={`agent:${scope.agentId}`}
            agentId={scope.agentId}
            spaceId={effectiveAgentSpaceId || undefined}
            memberAgents={[
              {
                id: scope.agentId,
                name:
                  currentAgent?.name ?? resolvedAgent?.name ?? "当前 Agent",
              },
            ]}
            initialPlatform={pendingChannelTarget?.platform}
            initialBindingId={pendingChannelTarget?.bindingId}
            onInitialHandled={() => setPendingChannelTarget(null)}
            onChanged={() => void loadScopeState(true)}
          />
        ) : scope.kind === "space" && scope.spaceId ? (
          <AgentPlatformsPanel
            key={`space:${scope.spaceId}`}
            spaceId={scope.spaceId}
            memberAgents={spaceAgents.map((a) => ({
              id: a.id,
              name: a.name,
            }))}
            initialPlatform={pendingChannelTarget?.platform}
            initialBindingId={pendingChannelTarget?.bindingId}
            onInitialHandled={() => setPendingChannelTarget(null)}
            onChanged={() => void loadScopeState(true)}
          />
        ) : !spacesLoaded ? (
          <ListSkeleton rows={4} />
        ) : (
          <ListGroup>
            <EmptyState title="还没有空间" description="创建空间后，才能连接消息平台。" />
          </ListGroup>
        )
      ) : category === "web" ? (
        scope.kind === "tenant" ? (
          <GlobalWebPanel
            onChanged={() => void loadScopeState(true)}
          />
        ) : scope.kind === "space" && scope.spaceId ? (
          <SpaceCapabilityPanel
            kind="web"
            spaceName={scopeDisplayName}
            providers={spaceProviders}
            enabled={resolveSpaceWebEnabled(spaceProviders)}
            saving={busyToggleKey === "cap:web"}
            onToggle={(next) => void handleToggleSpaceCapability("web", next)}
            onSwitchToTenant={() => selectScope({ kind: "tenant" })}
          />
        ) : (
          <PageLoading rows={2} />
        )
      ) : scope.kind === "tenant" ? (
        <GlobalMemoryPanel
          onChanged={() => void loadScopeState(true)}
        />
      ) : scope.kind === "agent" && scope.agentId ? (
        <AgentMemoryCapabilityPanel
          key={scope.agentId}
          agent={currentAgent ?? resolvedAgent}
          agentId={scope.agentId}
          spaceId={effectiveAgentSpaceId || undefined}
          spaceName={effectiveAgentSpaceName}
          onChanged={() => void loadScopeState(true)}
          onSwitchToTenant={() => selectScope({ kind: "tenant" })}
          onSwitchToSpace={(sid) =>
            selectScope({ kind: "space", spaceId: sid })
          }
        />
      ) : (
        <SpaceCapabilityPanel
          kind="memory"
          spaceName={scopeDisplayName}
          providers={spaceProviders}
          enabled={resolveSpaceMemoryEnabled(spaceProviders)}
          saving={busyToggleKey === "cap:memory"}
          onToggle={(next) =>
            void handleToggleSpaceCapability("memory", next)
          }
          onSwitchToTenant={() => selectScope({ kind: "tenant" })}
        />
      )}

      <SkillInstallDialog
        open={Boolean(skillInstallSource)}
        onOpenChange={(open) => {
          if (!open) setSkillInstallSource(null);
        }}
        source={skillInstallSource ?? ""}
        targetScope={skillTargetScope}
        onInstalled={() => triggerRefresh()}
      />

      <McpInstallDialog
        open={mcpDialogOpen}
        onOpenChange={setMcpDialogOpen}
        config={mcpDialogConfig}
        previewOptions={mcpPreviewOptions}
        storeServer={mcpStoreServer}
        loading={mcpDialogLoading}
        targetScope={mcpTargetScope}
        spaces={spaces}
        onSelectPreview={(opt) => {
          if (!mcpStoreServer) return;
          setMcpDialogConfig(fromStorePreview(mcpStoreServer, opt));
        }}
        onComplete={() => triggerRefresh()}
      />

      <SkillManageDialog
        skill={managedSkill}
        open={Boolean(managedSkill)}
        onOpenChange={(open) => {
          if (!open) setManageSkillId(null);
        }}
        scope={scope}
        spaceName={
          scope.kind === "agent" ? effectiveAgentSpaceName : scopeDisplayName
        }
        agentSpaceId={
          scope.kind === "agent" ? effectiveAgentSpaceId || undefined : undefined
        }
        onChanged={() => triggerRefresh()}
        onSwitchToTenant={() => selectScope({ kind: "tenant" })}
        onSwitchToSpace={(sid) => selectScope({ kind: "space", spaceId: sid })}
      />

      <PluginsCustomAddDialog
        open={customAddOpen}
        onOpenChange={setCustomAddOpen}
        scope={scope}
        scopeLabel={
          scope.kind === "agent"
            ? `Agent「${scopeDisplayName}」`
            : scopeDisplayName
        }
        defaultTab={category === "skills" ? "skill" : "mcp"}
        unregisteredSkillDirs={unregisteredDirs}
        onStartMcpInstall={(cfg) => openCuratedOrCustomMcp(cfg)}
        onStartSkillInstall={(src) => setSkillInstallSource(src)}
        onRegisteredWorkspaceSkill={() => triggerRefresh()}
      />

      <PluginsSettingsDialog
        open={settingsOpen}
        onOpenChange={setSettingsOpen}
        onSynced={() => triggerRefresh()}
      />
    </PageShell>
  );
}
