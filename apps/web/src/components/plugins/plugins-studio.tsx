"use client";

import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ComponentType,
} from "react";
import { useRouter } from "next/navigation";
import { AnimatePresence, LayoutGroup, motion } from "framer-motion";
import { toast } from "sonner";
import {
  Brain,
  Cable,
  Check,
  ChevronDown,
  Globe,
  Plug,
  Plus,
  Puzzle,
  Search,
  Settings2,
  Terminal,
  Zap,
} from "lucide-react";
import type { AcpAgentConfig, AcpPublicProfile } from "@zakura/shared";
import { api } from "@/lib/api";
import { fetchAcpConfig } from "@/lib/acp";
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
import {
  acpHomepageForId,
  CATEGORY_ALLOWED_SCOPES,
  coerceScopeForCategory,
  fetchAcpCatalog,
  fetchAgentRemoteChannels,
  fetchSpaceRemoteChannels,
  hasMcpError,
  isCuratedMcpInstalled,
  isMcpEffectiveEnabled,
  isMcpScopeBound,
  isStdioMcp,
  listAgentMcpInstances,
  listSpaceMcpInstances,
  listTenantMcpInstances,
  matchCuratedMcp,
  mcpStatusLabel,
  MESSAGING_PLATFORM_CATALOG,
  MESSAGING_PLATFORM_HOMEPAGES,
  MESSAGING_PLATFORM_LABELS,
  PLUGIN_CATEGORIES,
  pluginScopeKey,
  resolveMcpEndpoint,
  resolveMcpInstallScope,
  resolveMcpOwnerAgentId,
  resolveMcpOwnerSpaceId,
  setRemoteChannelEnabled,
  toggleMcpInstanceInScope,
  type AcpCatalogItem,
  type AgentMcpInstanceRecord,
  type McpInstanceRecord,
  type PluginCategory,
  type PluginScope,
  type RemoteChannelBinding,
  type SpaceMcpInstanceRecord,
} from "@/lib/plugins";
import {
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
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";
import { useMeOptional } from "@/components/me-context";
import { AgentPlatformsPanel } from "@/components/agent-platforms-panel";
import { SpaceAcpPanel } from "@/components/space-acp-panel";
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
import {
  McpManageDialog,
  SkillManageDialog,
} from "@/components/plugins/plugin-manage-dialogs";
import {
  AgentMemoryCapabilityPanel,
  McpMarketplaceSection,
  SkillsMarketplaceSection,
  SpaceCapabilityPanel,
  type CommunityStoreServer,
} from "@/components/plugins/plugin-marketplaces";
import {
  InstalledPluginRow,
  MarketplacePluginRow,
  PluginRowSkeleton,
} from "@/components/plugins/plugin-row-card";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SearchField } from "@/components/ui/search-field";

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
  /** Optional MCP instance ID to open directly in McpManageDialog (e.g. ?mcp=<id>) */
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

type IconComponent = ComponentType<{ className?: string }>;

const CATEGORY_ICON: Record<PluginCategory, IconComponent> = {
  all: Puzzle,
  skills: Zap,
  mcp: Cable,
  acp: Terminal,
  connectors: Plug,
  web: Globe,
  memory: Brain,
};

const FLUID_EASE = [0.32, 0.72, 0, 1] as const;

type InstalledDisplayEntry = {
  key: string;
  category: Exclude<PluginCategory, "all">;
  title: string;
  provenance: string;
  provenanceTone: "inherited" | "muted" | "error";
  statusSuffix?: string | null;
  brandId?: string | null;
  homepage?: string | null;
  mcpUrl?: string | null;
  iconUrl?: string | null;
  fallbackIcon: IconComponent;
  railIcon: IconComponent;
  checked?: boolean;
  switchDisabled?: boolean;
  onToggle?: (next: boolean) => void;
  onOpen: () => void;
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
  const me = useMeOptional();
  const tenantName = me?.tenant?.name?.trim() || "团队全局";
  const railNavId = useId();
  const mobileNavId = useId();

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

  const [searchOpen, setSearchOpen] = useState(false);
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

    void fetchAcpCatalog()
      .then((list) => {
        if (alive) setAcpCatalog(list);
      })
      .catch(() => {
        if (alive) setAcpCatalog([]);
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
  const [acpCatalog, setAcpCatalog] = useState<AcpCatalogItem[]>([]);
  const [popularSkills, setPopularSkills] = useState<SkillSearchItem[]>([]);

  const [globalSkills, setGlobalSkills] = useState<SkillRecord[]>([]);

  const [spaceSkills, setSpaceSkills] = useState<SkillRecord[]>([]);
  const [unregisteredDirs, setUnregisteredDirs] = useState<string[]>([]);
  const [spaceProviders, setSpaceProviders] =
    useState<SpaceProviderOptions | null>(null);
  const [spaceAcp, setSpaceAcp] = useState<{
    config: AcpAgentConfig;
    profiles: AcpPublicProfile[];
  } | null>(null);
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

  const [manageMcpId, setManageMcpId] = useState<string | null>(
    defaultManageMcpId,
  );
  const [manageMcpAutoOauth, setManageMcpAutoOauth] = useState<boolean>(
    defaultManageMcpOauth,
  );
  const [fallbackManagedMcp, setFallbackManagedMcp] =
    useState<McpInstanceRecord | null>(null);
  const [manageSkillId, setManageSkillId] = useState<string | null>(null);

  useEffect(() => {
    if (defaultAddOpen) setCustomAddOpen(true);
  }, [defaultAddOpen]);

  useEffect(() => {
    if (!defaultManageMcpId) return;
    setManageMcpId(defaultManageMcpId);
    setManageMcpAutoOauth(defaultManageMcpOauth);
    let cancelled = false;
    void api<McpInstanceRecord>(
      `/api/instances/${encodeURIComponent(defaultManageMcpId)}`,
      { cacheTtlMs: false },
    )
      .then((inst) => {
        if (cancelled) return;
        setFallbackManagedMcp(inst);
        const instScope = resolveMcpInstallScope(inst);
        const ownerSpace = resolveMcpOwnerSpaceId(inst);
        const ownerAgent = resolveMcpOwnerAgentId(inst);
        if (instScope === "agent" && ownerAgent) {
          selectScope({ kind: "agent", agentId: ownerAgent });
        } else if (instScope === "space" && ownerSpace) {
          selectScope({ kind: "space", spaceId: ownerSpace });
        } else if (instScope === "tenant") {
          selectScope({ kind: "tenant" });
        }
      })
      .catch(() => {
        /* fallback handled by dialog if not found */
      });
    return () => {
      cancelled = true;
    };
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
          const [insts, spSkills, providers, acpRes, channels, latestAgents] =
            await Promise.all([
              listSpaceMcpInstances(sid).catch(() => []),
              listSpaceSkills(sid).catch(() => ({
                skills: [],
                unregistered: [],
              })),
              fetchSpaceProviders(sid).catch(() => null),
              fetchAcpConfig({ spaceId: sid }).catch(() => null),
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
          setSpaceAcp(
            acpRes
              ? { config: acpRes.config, profiles: acpRes.profiles }
              : null,
          );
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.success(
        scope.kind === "tenant"
          ? next
            ? `已启用 ${inst.name}`
            : `已停用 ${inst.name}`
          : scope.kind === "space"
            ? next
              ? `已在本空间启用 ${inst.name}`
              : `已在本空间停用 ${inst.name}`
            : next
              ? `已在本 Agent 启用 ${inst.name}`
              : `已在本 Agent 停用 ${inst.name}`,
      );
      await loadScopeState(true);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.success(
        `${cap === "web" ? "网页检索" : "长期记忆"}已${next ? "开启" : "关闭"}`,
      );
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.error(err instanceof Error ? err.message : String(err));
      await loadScopeState(true);
    } finally {
      setBusyToggleKey(null);
    }
  }

  /* ── Build Strictly Scope-Owned Installed Items for Current Scope ── */
  const allInstalledEntries: InstalledDisplayEntry[] = useMemo(() => {
    const entries: InstalledDisplayEntry[] = [];

    if (scope.kind === "tenant") {
      for (const inst of tenantMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "tenant") continue;
        const curated = matchCuratedMcp(inst);
        const endpoint = resolveMcpEndpoint(inst);
        const isRemote = !isStdioMcp(inst);
        const isErr = hasMcpError(inst);
        const enabled = isMcpEffectiveEnabled(inst, scope);
        entries.push({
          key: `mcp:${inst.id}`,
          category: "mcp",
          title: inst.name,
          provenance: `${mcpStatusLabel(inst)} · MCP 服务`,
          provenanceTone: isErr ? "error" : "muted",
          brandId: curated?.oauth?.providerId ?? curated?.id,
          homepage: curated?.docsUrl,
          mcpUrl: isRemote ? endpoint : undefined,
          fallbackIcon: Cable,
          railIcon: Cable,
          checked: enabled,
          switchDisabled: busyToggleKey === `mcp:${inst.id}`,
          onToggle: (next) => void handleToggleMcpInScope(inst, next),
          onOpen: () => setManageMcpId(inst.id),
        });
      }

      for (const skill of globalSkills) {
        if (
          skill.installScope === "space" ||
          skill.installScope === "agent" ||
          Boolean(skill.ownerAgentId)
        ) {
          continue;
        }
        const enabled = skill.enabled !== false;
        const isBuiltin = Boolean(skill.builtin);
        entries.push({
          key: `skill:${skill.id}`,
          category: "skills",
          title: skill.title || skill.name,
          provenance: isBuiltin ? "内置系统技能" : "已安装 · 技能",
          provenanceTone: "muted",
          statusSuffix: enabled ? null : " · 已停用",
          fallbackIcon: Zap,
          railIcon: Zap,
          checked: enabled,
          switchDisabled: busyToggleKey === `skill:${skill.id}`,
          onToggle: (next) => void handleToggleSkillInScope(skill, next),
          onOpen: () => setManageSkillId(skill.id),
        });
      }
    } else if (scope.kind === "space") {
      for (const inst of spaceMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "space") continue;
        const bound = isMcpScopeBound(inst, scope, boundMcpIds);
        const enabled = isMcpEffectiveEnabled(inst, scope, boundMcpIds);
        const isErr = hasMcpError(inst);

        const curated = matchCuratedMcp(inst);
        const endpoint = resolveMcpEndpoint(inst);
        const isRemote = !isStdioMcp(inst);

        entries.push({
          key: `mcp:${inst.id}`,
          category: "mcp",
          title: inst.name,
          provenance: `${mcpStatusLabel(inst)} · ${isRemote ? "MCP" : "Stdio MCP"}`,
          provenanceTone: isErr ? "error" : "muted",
          statusSuffix: enabled || isErr || bound ? null : " · 本空间已停用",
          brandId: curated?.oauth?.providerId ?? curated?.id,
          homepage: curated?.docsUrl,
          mcpUrl: isRemote ? endpoint : undefined,
          fallbackIcon: Cable,
          railIcon: Cable,
          checked: enabled,
          switchDisabled: busyToggleKey === `mcp:${inst.id}`,
          onToggle: (next) => void handleToggleMcpInScope(inst, next),
          onOpen: () => setManageMcpId(inst.id),
        });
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
        const enabled = skill.enabled !== false;
        const isBuiltin = Boolean(skill.builtin);

        entries.push({
          key: `skill:${skill.id}`,
          category: "skills",
          title: skill.title || skill.name,
          provenance: isBuiltin ? "内置系统技能" : "已安装 · 技能",
          provenanceTone: "muted",
          statusSuffix: enabled ? null : " · 本空间已停用",
          fallbackIcon: Zap,
          railIcon: Zap,
          checked: enabled,
          switchDisabled: busyToggleKey === `skill:${skill.id}`,
          onToggle: (next) => void handleToggleSkillInScope(skill, next),
          onOpen: () => setManageSkillId(skill.id),
        });
      }

      if (spaceAcp) {
        const profileMap = new Map(
          spaceAcp.profiles.map((p) => [p.id, p]),
        );
        for (const [profileId, setup] of Object.entries(
          spaceAcp.config.agents ?? {},
        )) {
          if (!setup || setup.enabled === false) continue;
          const profile = profileMap.get(profileId);
          const displayName = profile?.displayName || profileId;
          entries.push({
            key: `acp:${profileId}`,
            category: "acp",
            title: displayName,
            provenance: "已配置 · ACP 代理",
            provenanceTone: "muted",
            homepage: acpHomepageForId(profileId),
            fallbackIcon: Terminal,
            railIcon: Terminal,
            onOpen: () => selectCategory("acp"),
          });
        }
      }

      for (const binding of spaceChannels) {
        const platLabel =
          MESSAGING_PLATFORM_LABELS[binding.platform] || binding.platform;
        entries.push({
          key: `ch:${binding.id}`,
          category: "connectors",
          title: binding.label || platLabel,
          provenance: `已接入 · ${platLabel}`,
          provenanceTone: "muted",
          statusSuffix: binding.enabled ? null : " · 已停用",
          brandId: binding.platform,
          homepage: MESSAGING_PLATFORM_HOMEPAGES[binding.platform],
          fallbackIcon: Plug,
          railIcon: Plug,
          checked: binding.enabled,
          switchDisabled: busyToggleKey === `ch:${binding.id}`,
          onToggle: (next) => void handleToggleChannel(binding, next),
          onOpen: () => {
            setPendingChannelTarget({ bindingId: binding.id });
            selectCategory("connectors");
          },
        });
      }
    } else {
      for (const inst of agentMcpInstances) {
        if (resolveMcpInstallScope(inst) !== "agent") continue;
        const enabled = isMcpEffectiveEnabled(inst, scope);
        const isErr = hasMcpError(inst);
        const curated = matchCuratedMcp(inst);
        const endpoint = resolveMcpEndpoint(inst);
        const isRemote = !isStdioMcp(inst);

        entries.push({
          key: `mcp:${inst.id}`,
          category: "mcp",
          title: inst.name,
          provenance: `${mcpStatusLabel(inst)} · 专属 MCP`,
          provenanceTone: isErr ? "error" : "muted",
          statusSuffix:
            enabled || isErr || !inst.agentDisabled ? null : " · 本 Agent 已停用",
          brandId: curated?.oauth?.providerId ?? curated?.id,
          homepage: curated?.docsUrl,
          mcpUrl: isRemote ? endpoint : undefined,
          fallbackIcon: Cable,
          railIcon: Cable,
          checked: enabled,
          switchDisabled: busyToggleKey === `mcp:${inst.id}`,
          onToggle: (next) => void handleToggleMcpInScope(inst, next),
          onOpen: () => setManageMcpId(inst.id),
        });
      }

      for (const skill of agentSkills) {
        const isAgentOwned =
          skill.installScope === "agent" || Boolean(skill.ownerAgentId);
        if (!isAgentOwned) continue;
        const enabled = skill.enabled !== false;

        entries.push({
          key: `skill:${skill.id}`,
          category: "skills",
          title: skill.title || skill.name,
          provenance: "已安装 · 专属技能",
          provenanceTone: "muted",
          statusSuffix: enabled ? null : " · 本 Agent 已停用",
          fallbackIcon: Zap,
          railIcon: Zap,
          checked: enabled,
          switchDisabled: busyToggleKey === `skill:${skill.id}`,
          onToggle: (next) => void handleToggleSkillInScope(skill, next),
          onOpen: () => setManageSkillId(skill.id),
        });
      }

      for (const binding of agentChannels) {
        if (binding.agentId && binding.agentId !== scope.agentId) continue;
        const platLabel =
          MESSAGING_PLATFORM_LABELS[binding.platform] || binding.platform;
        entries.push({
          key: `ch:${binding.id}`,
          category: "connectors",
          title: binding.label || platLabel,
          provenance: "已接入 · 专属渠道",
          provenanceTone: "muted",
          statusSuffix: binding.enabled ? null : " · 已停用",
          brandId: binding.platform,
          homepage: MESSAGING_PLATFORM_HOMEPAGES[binding.platform],
          fallbackIcon: Plug,
          railIcon: Plug,
          checked: binding.enabled,
          switchDisabled: busyToggleKey === `ch:${binding.id}`,
          onToggle: (next) => void handleToggleChannel(binding, next),
          onOpen: () => {
            setPendingChannelTarget({ bindingId: binding.id });
            selectCategory("connectors");
          },
        });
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
    spaceAcp,
    spaceChannels,
    agentChannels,
    boundMcpIds,
    busyToggleKey,
  ]);

  const visibleInstalledEntries = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return allInstalledEntries.filter((entry) => {
      if (category !== "all" && entry.category !== category) return false;
      if (!q) return true;
      return (
        entry.title.toLowerCase().includes(q) ||
        entry.provenance.toLowerCase().includes(q)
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

  const configuredAcpIds = useMemo(() => {
    const set = new Set<string>();
    if (scope.kind !== "space" || !spaceAcp) return set;
    for (const [k, v] of Object.entries(spaceAcp.config.agents ?? {})) {
      if (v && v.enabled !== false) set.add(k.toLowerCase());
    }
    return set;
  }, [scope.kind, spaceAcp]);

  const boundChannelPlatforms = useMemo(() => {
    const set = new Set<string>();
    const list =
      scope.kind === "space"
        ? spaceChannels
        : scope.kind === "agent"
          ? agentChannels
          : [];
    for (const b of list) {
      set.add(b.platform.toLowerCase());
    }
    return set;
  }, [scope.kind, spaceChannels, agentChannels]);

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

  const filteredAcpCatalog = useMemo(() => {
    if (scope.kind !== "space") return [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return acpCatalog;
    return acpCatalog.filter(
      (a) =>
        a.name.toLowerCase().includes(q) ||
        a.id.toLowerCase().includes(q) ||
        a.description.toLowerCase().includes(q),
    );
  }, [acpCatalog, searchQuery, scope.kind]);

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

  const managedMcp = useMemo(() => {
    if (!manageMcpId) return null;
    return (
      activeMcpPool.find((i) => i.id === manageMcpId) ??
      (fallbackManagedMcp?.id === manageMcpId ? fallbackManagedMcp : null)
    );
  }, [activeMcpPool, manageMcpId, fallbackManagedMcp]);

  const managedSpaceMcpEnabled = useMemo(() => {
    if (scope.kind !== "space" || !manageMcpId) return undefined;
    const found =
      spaceMcpInstances.find((i) => i.id === manageMcpId) ??
      (fallbackManagedMcp?.id === manageMcpId ? fallbackManagedMcp : null);
    if (!found) return false;
    return isMcpEffectiveEnabled(found, scope, boundMcpIds);
  }, [scope, manageMcpId, spaceMcpInstances, fallbackManagedMcp, boundMcpIds]);

  const managedAgentMcpEnabled = useMemo(() => {
    if (scope.kind !== "agent" || !manageMcpId) return undefined;
    const found =
      agentMcpInstances.find((i) => i.id === manageMcpId) ??
      (fallbackManagedMcp?.id === manageMcpId ? fallbackManagedMcp : null);
    if (!found) return undefined;
    return isMcpEffectiveEnabled(found, scope);
  }, [scope, manageMcpId, agentMcpInstances, fallbackManagedMcp]);

  const managedSkill = useMemo(() => {
    const list =
      scope.kind === "tenant"
        ? globalSkills
        : scope.kind === "space"
          ? spaceSkills
          : agentSkills;
    return list.find((s) => s.id === manageSkillId) ?? null;
  }, [scope.kind, globalSkills, spaceSkills, agentSkills, manageSkillId]);

  const scopeAnimKey = `${pluginScopeKey(scope)}:${category}`;
  const showTenantGroup = allowedScopes.includes("tenant");
  const showSpacesGroup = allowedScopes.includes("space") && spaces.length > 0;
  const showAgentsGroup =
    allowedScopes.includes("agent") && visibleAgents.length > 0;

  return (
    <div className="flex flex-col gap-6 lg:flex-row lg:items-start lg:gap-8">
      {/* ── Mobile / Tablet Horizontal Category Pills ── */}
      <div className="lg:hidden">
        <LayoutGroup id={mobileNavId}>
          <div
            role="tablist"
            aria-label="插件与扩展分类"
            className="scrollbar-subtle scrollbar-x-compact -mx-1 flex items-center gap-1 overflow-x-auto px-1 pb-1"
          >
            {PLUGIN_CATEGORIES.map((cat) => {
              const Icon = CATEGORY_ICON[cat.id];
              const active = category === cat.id;
              return (
                <button
                  key={cat.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => selectCategory(cat.id)}
                  className={cn(
                    "relative inline-flex shrink-0 items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium transition-colors",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId="plugins-mobile-cat-pill"
                      transition={spring.moderate}
                      className="pointer-events-none absolute inset-0 rounded-xl bg-selected/80 dark:bg-surface-3"
                    />
                  ) : null}
                  <Icon className="relative z-[1] size-3.5 shrink-0" />
                  <span className="relative z-[1]">{cat.label}</span>
                </button>
              );
            })}
          </div>
        </LayoutGroup>
      </div>

      {/* ── Desktop Left Customizations Rail ── */}
      <aside className="hidden w-52 shrink-0 select-none lg:sticky lg:top-4 lg:block">
        <div className="px-2.5 pb-1.5 text-xs font-medium text-muted-foreground">
          插件与扩展
        </div>
        <LayoutGroup id={railNavId}>
          <nav aria-label="插件与扩展分类" className="space-y-0.5">
            {PLUGIN_CATEGORIES.map((cat) => {
              const Icon = CATEGORY_ICON[cat.id];
              const active = category === cat.id;
              return (
                <button
                  key={cat.id}
                  type="button"
                  onClick={() => selectCategory(cat.id)}
                  className={cn(
                    "relative flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-left text-sm transition-colors",
                    active
                      ? "font-medium text-foreground"
                      : "text-muted-foreground hover:bg-hover hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId="plugins-rail-active-pill"
                      transition={spring.moderate}
                      className="pointer-events-none absolute inset-0 rounded-xl bg-selected/75 dark:bg-surface-3"
                    />
                  ) : null}
                  <Icon className="relative z-[1] size-4 shrink-0 opacity-85" />
                  <span className="relative z-[1] truncate">{cat.label}</span>
                </button>
              );
            })}
          </nav>
        </LayoutGroup>

        <div className="mt-6 border-t border-border/60 pt-4">
          <div className="mb-1.5 flex items-center justify-between px-2.5">
            <span className="inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
              <span>已安装</span>
              {!loadingInstalled && allInstalledEntries.length > 0 ? (
                <span className="tabular-nums text-[11px] opacity-75">
                  {allInstalledEntries.length}
                </span>
              ) : null}
            </span>
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label="添加自定义插件"
              title="添加自定义插件"
              onClick={() => setCustomAddOpen(true)}
            >
              <Plus className="size-3.5 text-muted-foreground" />
            </Button>
          </div>

          {allInstalledEntries.length === 0 ? (
            <p className="px-2.5 py-1 text-xs text-muted-foreground/65">
              {loadingInstalled ? "加载中…" : "暂无已安装项"}
            </p>
          ) : (
            <div className="scrollbar-subtle max-h-60 space-y-0.5 overflow-y-auto pr-0.5">
              {allInstalledEntries.map((entry) => {
                const RailIcon = entry.railIcon;
                return (
                  <button
                    key={entry.key}
                    type="button"
                    onClick={entry.onOpen}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs text-muted-foreground transition-colors hover:bg-hover hover:text-foreground"
                  >
                    <RailIcon className="size-3.5 shrink-0 opacity-75" />
                    <span className="truncate">{entry.title}</span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </aside>

      {/* ── Right Main Canvas ── */}
      <div className="min-w-0 max-w-4xl flex-1 space-y-7">
        {/* Devin-Style Header */}
        <header className="space-y-2.5">
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0 flex-1">
              <h1 className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xl font-semibold tracking-tight text-foreground">
                <span>为</span>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    className="inline-flex cursor-pointer items-center gap-1 rounded-lg bg-surface-2/80 px-2 py-0.5 text-[#2563eb] transition-colors hover:bg-[#2563eb]/10 focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none dark:bg-white/[0.06] dark:text-[#6b97ff] dark:hover:bg-[#6b97ff]/15"
                  >
                    <span className="max-w-52 truncate">{scopeDisplayName}</span>
                    <ChevronDown className="size-4 shrink-0 opacity-80" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent
                    align="start"
                    sideOffset={6}
                    className="max-h-96 w-72 min-w-72 overflow-y-auto p-1.5"
                  >
                    {showTenantGroup ? (
                      <DropdownMenuGroup>
                        <DropdownMenuItem
                          className="items-center justify-between gap-2 rounded-lg px-2.5 py-2"
                          onClick={() => selectScope({ kind: "tenant" })}
                        >
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-sm font-medium">
                              {tenantName}
                            </div>
                            <div className="truncate text-xs text-muted-foreground">
                              团队内所有 Space 与 Agent 共享
                            </div>
                          </div>
                          {scope.kind === "tenant" ? (
                            <Check className="size-4 shrink-0 text-foreground" />
                          ) : null}
                        </DropdownMenuItem>
                      </DropdownMenuGroup>
                    ) : null}

                    {showSpacesGroup ? (
                      <>
                        {showTenantGroup ? <DropdownMenuSeparator /> : null}
                        <DropdownMenuGroup>
                          <DropdownMenuLabel className="px-2.5 pt-1.5 pb-1">
                            Spaces
                          </DropdownMenuLabel>
                          {spaces.map((sp) => {
                            const selected =
                              scope.kind === "space" && scope.spaceId === sp.id;
                            return (
                              <DropdownMenuItem
                                key={sp.id}
                                className="items-center justify-between gap-2 rounded-lg px-2.5 py-2"
                                onClick={() =>
                                  selectScope({ kind: "space", spaceId: sp.id })
                                }
                              >
                                <div className="min-w-0 flex-1">
                                  <div className="truncate text-sm font-medium">
                                    {sp.name}
                                  </div>
                                  <div className="truncate text-xs text-muted-foreground">
                                    该空间内的工作区与 Agent 共享
                                  </div>
                                </div>
                                {selected ? (
                                  <Check className="size-4 shrink-0 text-foreground" />
                                ) : null}
                              </DropdownMenuItem>
                            );
                          })}
                        </DropdownMenuGroup>
                      </>
                    ) : null}

                    {showAgentsGroup ? (
                      <>
                        {showTenantGroup || showSpacesGroup ? (
                          <DropdownMenuSeparator />
                        ) : null}
                        <DropdownMenuGroup>
                          <DropdownMenuLabel className="px-2.5 pt-1.5 pb-1">
                            Agents
                          </DropdownMenuLabel>
                          {visibleAgents.map((ag) => {
                            const selected =
                              scope.kind === "agent" && scope.agentId === ag.id;
                            const agSpaceLabel =
                              (ag.spaceId && spaceNameById.get(ag.spaceId)) ||
                              ag.spaceName ||
                              "默认空间";
                            return (
                              <DropdownMenuItem
                                key={ag.id}
                                className="items-center justify-between gap-2 rounded-lg px-2.5 py-2"
                                onClick={() =>
                                  selectScope({ kind: "agent", agentId: ag.id })
                                }
                              >
                                <div className="min-w-0 flex-1">
                                  <div className="truncate text-sm font-medium">
                                    {ag.name}
                                  </div>
                                  <div className="truncate text-xs text-muted-foreground">
                                    仅该 Agent 生效 · {agSpaceLabel}
                                  </div>
                                </div>
                                {selected ? (
                                  <Check className="size-4 shrink-0 text-foreground" />
                                ) : null}
                              </DropdownMenuItem>
                            );
                          })}
                        </DropdownMenuGroup>
                      </>
                    ) : null}

                    {!showTenantGroup && !showSpacesGroup && !showAgentsGroup ? (
                      <div className="px-2.5 py-3 text-xs text-muted-foreground">
                        {spacesLoaded ? "暂无可选空间" : "加载范围中…"}
                      </div>
                    ) : null}
                  </DropdownMenuContent>
                </DropdownMenu>

                <span>
                  {activeCategoryMeta.actionVerb}
                  {activeCategoryMeta.actionNoun}
                </span>

                {scope.kind === "space" && tenantName ? (
                  <span className="font-normal text-muted-foreground">
                    in {tenantName}
                  </span>
                ) : scope.kind === "agent" && effectiveAgentSpaceName ? (
                  <span className="font-normal text-muted-foreground">
                    in {effectiveAgentSpaceName}
                  </span>
                ) : null}
              </h1>

              <p className="mt-1 text-xs text-muted-foreground">
                {scope.kind === "tenant"
                  ? activeCategoryMeta.tenantSubtitle
                  : scope.kind === "space"
                    ? activeCategoryMeta.spaceSubtitle
                    : activeCategoryMeta.agentSubtitle}
              </p>
            </div>

            <div className="flex shrink-0 items-center gap-1 pt-0.5">
              <Button
                size="icon-sm"
                variant={searchOpen || Boolean(searchQuery) ? "secondary" : "ghost"}
                aria-label="搜索插件"
                title="搜索插件"
                onClick={() => {
                  if (searchOpen && !searchQuery) {
                    setSearchOpen(false);
                  } else {
                    setSearchOpen(true);
                  }
                }}
              >
                <Search className="size-4" />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="插件源设置"
                title="插件源设置"
                onClick={() => setSettingsOpen(true)}
              >
                <Settings2 className="size-4" />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="添加自定义插件"
                title="添加自定义插件"
                onClick={() => setCustomAddOpen(true)}
              >
                <Plus className="size-4" />
              </Button>
            </div>
          </div>

          <AnimatePresence initial={false}>
            {searchOpen || Boolean(searchQuery) ? (
              <motion.div
                key="plugins-search-bar"
                initial={{ opacity: 0, height: 0 }}
                animate={{ opacity: 1, height: "auto" }}
                exit={{ opacity: 0, height: 0 }}
                transition={{ duration: 0.18, ease: FLUID_EASE }}
                className="overflow-hidden pt-0.5"
              >
                <SearchField
                  autoFocus
                  value={searchQuery}
                  onValueChange={setSearchQuery}
                  placeholder={`在${activeCategoryMeta.label}中搜索已安装项或插件市场…`}
                />
              </motion.div>
            ) : null}
          </AnimatePresence>
        </header>

        {/* ── Dynamic Installed Section (by Scope & Category) ── */}
        {showInstalledBlock ? (
          <section className="space-y-2.5">
            <div className="flex items-center justify-between">
              <h2 className="inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
                <span>已安装</span>
                {!loadingInstalled ? (
                  <span className="tabular-nums opacity-80">
                    {visibleInstalledEntries.length}
                  </span>
                ) : null}
              </h2>

              {scope.kind === "space" &&
              unregisteredDirs.length > 0 &&
              (category === "all" || category === "skills") ? (
                <button
                  type="button"
                  onClick={() => setCustomAddOpen(true)}
                  className="text-xs text-[#2563eb] hover:underline dark:text-[#6b97ff]"
                >
                  发现 {unregisteredDirs.length} 个未登记工作区技能目录
                </button>
              ) : null}
            </div>

            <AnimatePresence mode="wait" initial={false}>
              {loadingInstalled ? (
                <motion.div
                  key={`${scopeAnimKey}:installed-loading`}
                  initial={{ opacity: 0 }}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: 0.14, ease: FLUID_EASE }}
                >
                  <PluginRowSkeleton count={2} />
                </motion.div>
              ) : visibleInstalledEntries.length === 0 ? (
                <motion.div
                  key={`${scopeAnimKey}:installed-empty`}
                  initial={{ opacity: 0, y: 3 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: 0.15, ease: FLUID_EASE }}
                  className="rounded-xl bg-surface-2/50 px-4 py-3.5 text-xs text-muted-foreground dark:bg-surface-3/40"
                >
                  {searchQuery
                    ? `已安装项中没有匹配「${searchQuery}」的条目`
                    : `当前范围尚未安装${category === "all" ? "自定义插件" : activeCategoryMeta.label}，可从下方插件市场直接接入。`}
                </motion.div>
              ) : (
                <motion.div
                  key={scopeAnimKey}
                  initial={{ opacity: 0, y: 4 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -3 }}
                  transition={{ duration: 0.16, ease: FLUID_EASE }}
                  className="grid gap-1.5 sm:grid-cols-2"
                >
                  {visibleInstalledEntries.map((entry) => (
                    <InstalledPluginRow
                      key={entry.key}
                      title={entry.title}
                      provenance={entry.provenance}
                      provenanceTone={entry.provenanceTone}
                      statusSuffix={entry.statusSuffix}
                      brandId={entry.brandId}
                      homepage={entry.homepage}
                      mcpUrl={entry.mcpUrl}
                      iconUrl={entry.iconUrl}
                      fallbackIcon={entry.fallbackIcon}
                      checked={entry.checked}
                      switchDisabled={entry.switchDisabled}
                      onToggle={entry.onToggle}
                      onOpen={entry.onOpen}
                    />
                  ))}
                </motion.div>
              )}
            </AnimatePresence>
          </section>
        ) : null}

        {/* ── Category Views / Marketplace ── */}
        {category === "all" ? (
          <section className="space-y-3">
            <div className="flex items-center justify-between">
              <h2 className="text-xs font-medium text-muted-foreground">
                插件市场
              </h2>
              <div className="flex items-center gap-3 text-xs text-muted-foreground">
                <button
                  type="button"
                  onClick={() => selectCategory("mcp")}
                  className="hover:text-foreground"
                >
                  全部 MCP
                </button>
                <button
                  type="button"
                  onClick={() => selectCategory("skills")}
                  className="hover:text-foreground"
                >
                  全部技能
                </button>
              </div>
            </div>

            <div className="grid gap-1.5 sm:grid-cols-2">
              {unifiedCuratedMcps.map((mcp) => (
                <MarketplacePluginRow
                  key={`mcp:${mcp.id}`}
                  title={mcp.name}
                  description={mcp.description ?? mcp.mcpUrl ?? "官方远程 MCP 服务"}
                  installed={isCuratedMcpInstalled(
                    mcp,
                    activeMcpPool,
                    scope,
                    boundMcpIds,
                  )}
                  brandId={mcp.oauth?.providerId ?? mcp.id}
                  mcpUrl={mcp.mcpUrl}
                  homepage={mcp.docsUrl}
                  fallbackIcon={Cable}
                  onClick={() => openCuratedOrCustomMcp(mcp)}
                />
              ))}

              {!loadingMarketplaceAll &&
                popularSkills.map((skill) => (
                  <MarketplacePluginRow
                    key={`skill:${skill.id}`}
                    title={skill.name}
                    description={skill.description || skill.source}
                    installed={installedSkillNamesLower.has(
                      skill.name.toLowerCase(),
                    )}
                    fallbackIcon={Zap}
                    onClick={() => setSkillInstallSource(skill.installSpec)}
                  />
                ))}

              {scope.kind === "space" &&
                filteredAcpCatalog.slice(0, 8).map((agent) => (
                  <MarketplacePluginRow
                    key={`acp:${agent.id}`}
                    title={agent.name}
                    description={agent.description}
                    installed={configuredAcpIds.has(agent.id.toLowerCase())}
                    homepage={agent.homepage}
                    iconUrl={agent.iconUrl}
                    fallbackIcon={Terminal}
                    onClick={() => selectCategory("acp")}
                  />
                ))}

              {scope.kind !== "tenant" &&
                filteredMessagingCatalog.slice(0, 8).map((plat) => (
                  <MarketplacePluginRow
                    key={`conn:${plat.id}`}
                    title={plat.name}
                    description={plat.description}
                    installed={boundChannelPlatforms.has(plat.id.toLowerCase())}
                    brandId={plat.id}
                    homepage={plat.homepage}
                    fallbackIcon={Plug}
                    onClick={() => {
                      setPendingChannelTarget({ platform: plat.id });
                      selectCategory("connectors");
                    }}
                  />
                ))}
            </div>

            {unifiedCuratedMcps.length === 0 &&
            popularSkills.length === 0 &&
            filteredAcpCatalog.length === 0 &&
            filteredMessagingCatalog.length === 0 &&
            !loadingMarketplaceAll ? (
              <div className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground">
                没有匹配「{searchQuery}」的市场插件
              </div>
            ) : null}
          </section>
        ) : category === "skills" ? (
          <section className="space-y-3">
            <h2 className="text-xs font-medium text-muted-foreground">
              技能市场
            </h2>
            <SkillsMarketplaceSection
              scope={scope}
              agentSpaceId={effectiveAgentSpaceId || undefined}
              searchQuery={debouncedSearch}
              installedNames={installedSkillNamesLower}
              refreshToken={refreshToken}
              onOpenInstall={(spec) => setSkillInstallSource(spec)}
            />
          </section>
        ) : category === "mcp" ? (
          <section className="space-y-3">
            <h2 className="text-xs font-medium text-muted-foreground">
              MCP 服务市场
            </h2>
            <McpMarketplaceSection
              scope={scope}
              searchQuery={debouncedSearch}
              instances={activeMcpPool}
              boundIds={boundMcpIds}
              refreshToken={refreshToken}
              onSelectCurated={(mcp) => openCuratedOrCustomMcp(mcp)}
              onSelectCommunity={(item) => void openCommunityMcp(item)}
            />
          </section>
        ) : category === "acp" ? (
          scope.kind === "space" && scope.spaceId ? (
            <SpaceAcpPanel key={scope.spaceId} spaceId={scope.spaceId} />
          ) : !spacesLoaded ? (
            <PluginRowSkeleton count={4} />
          ) : (
            <div className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground">
              当前团队还没有 Space，请先创建一个工作空间后再配置 ACP 代理。
            </div>
          )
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
            <PluginRowSkeleton count={4} />
          ) : (
            <div className="rounded-2xl border border-dashed border-border/80 py-12 text-center text-xs text-muted-foreground">
              当前团队还没有 Space 或 Agent，请先创建一个工作空间后再配置消息连接。
            </div>
          )
        ) : category === "web" ? (
          scope.kind === "tenant" ? (
            <GlobalWebPanel
              embedded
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
            <PluginRowSkeleton count={2} />
          )
        ) : scope.kind === "tenant" ? (
          <GlobalMemoryPanel
            embedded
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
      </div>

      {/* ── Modals & Dialogs ── */}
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

      <McpManageDialog
        instance={managedMcp}
        open={Boolean(managedMcp)}
        autoStartOauth={manageMcpAutoOauth}
        onOpenChange={(open) => {
          if (!open) {
            setManageMcpId(null);
            setManageMcpAutoOauth(false);
            setFallbackManagedMcp(null);
          }
        }}
        scope={scope}
        spaceName={
          scope.kind === "agent" ? effectiveAgentSpaceName : scopeDisplayName
        }
        agentSpaceId={
          scope.kind === "agent" ? effectiveAgentSpaceId || undefined : undefined
        }
        boundInSpace={managedSpaceMcpEnabled}
        enabledInAgent={managedAgentMcpEnabled}
        onChanged={() => triggerRefresh()}
        onSwitchToTenant={() => selectScope({ kind: "tenant" })}
        onSwitchToSpace={(sid) => selectScope({ kind: "space", spaceId: sid })}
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
    </div>
  );
}
