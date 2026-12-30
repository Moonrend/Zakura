"use client";

import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  PluginsStudio,
  type PluginsScopeNavigateMeta,
} from "@/components/plugins/plugins-studio";
import { fetchAgents, type AgentListItem } from "@/lib/agents";
import {
  isPluginCategory,
  parsePluginScope,
  type PluginCategory,
  type PluginScope,
} from "@/lib/plugins";

function buildSpacePluginsHref(
  spaceId: string,
  agentId: string | null,
  category: PluginCategory,
): string {
  const base = `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/plugins`;
  const parts: string[] = [];
  if (agentId) {
    parts.push(`scope=agent:${encodeURIComponent(agentId)}`);
  }
  if (category !== "all") {
    parts.push(`category=${encodeURIComponent(category)}`);
  }
  return parts.length > 0 ? `${base}?${parts.join("&")}` : base;
}

function SpacePluginsPageInner() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();

  const [agents, setAgents] = useState<AgentListItem[]>([]);
  const [agentsLoaded, setAgentsLoaded] = useState(false);

  useEffect(() => {
    let alive = true;
    void fetchAgents()
      .then((list) => {
        if (alive) setAgents(list);
      })
      .catch(() => {
        if (alive) setAgents([]);
      })
      .finally(() => {
        if (alive) setAgentsLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, []);

  const category: PluginCategory = useMemo(() => {
    const raw = searchParams.get("category");
    return isPluginCategory(raw) ? raw : "all";
  }, [searchParams]);

  // ACP agents moved to Space settings → 智能体.
  useEffect(() => {
    if (searchParams.get("category") === "acp") {
      router.replace(`/dashboard/spaces/${encodeURIComponent(id)}/settings/agents`);
    }
  }, [id, router, searchParams]);

  const defaultAddOpen = searchParams.get("add") === "1";
  const defaultManageMcpId = searchParams.get("mcp");
  const defaultManageMcpOauth = searchParams.get("oauth") === "1";

  const scope = useMemo<PluginScope>(() => {
    const parsed = parsePluginScope(searchParams.get("scope"));
    if (parsed.kind === "agent") {
      if (!agentsLoaded) {
        return { kind: "agent", agentId: parsed.agentId };
      }
      const matched = agents.find((a) => a.id === parsed.agentId);
      if (matched && (!matched.spaceId || matched.spaceId === id)) {
        return { kind: "agent", agentId: parsed.agentId };
      }
    }
    return { kind: "space", spaceId: id };
  }, [searchParams, id, agents, agentsLoaded]);

  const handleScopeNavigate = useCallback(
    (
      nextScope: PluginScope,
      nextCategory: PluginCategory,
      meta?: PluginsScopeNavigateMeta,
    ) => {
      const catQs =
        nextCategory !== "all"
          ? `?category=${encodeURIComponent(nextCategory)}`
          : "";

      if (nextScope.kind === "tenant") {
        router.push(`/dashboard/plugins${catQs}`);
        return;
      }

      if (nextScope.kind === "space") {
        if (!nextScope.spaceId || nextScope.spaceId === id) {
          router.replace(buildSpacePluginsHref(id, null, nextCategory), {
            scroll: false,
          });
          return;
        }
        router.push(
          buildSpacePluginsHref(nextScope.spaceId, null, nextCategory),
        );
        return;
      }

      const agentSpaceId =
        meta?.agentSpaceId ||
        agents.find((a) => a.id === nextScope.agentId)?.spaceId;
      if (agentSpaceId && agentSpaceId !== id) {
        router.push(
          buildSpacePluginsHref(agentSpaceId, nextScope.agentId, nextCategory),
        );
        return;
      }
      router.replace(
        buildSpacePluginsHref(id, nextScope.agentId, nextCategory),
        { scroll: false },
      );
    },
    [id, router, agents],
  );

  const handleCategoryChange = useCallback(
    (
      nextCategory: PluginCategory,
      currentScope: PluginScope,
      meta?: PluginsScopeNavigateMeta,
    ) => {
      handleScopeNavigate(currentScope, nextCategory, meta);
    },
    [handleScopeNavigate],
  );

  return (
    <PluginsStudio
      fallbackSpaceId={id}
      scope={scope}
      category={category}
      defaultAddOpen={defaultAddOpen}
      defaultManageMcpId={defaultManageMcpId}
      defaultManageMcpOauth={defaultManageMcpOauth}
      onScopeNavigate={handleScopeNavigate}
      onCategoryChange={handleCategoryChange}
    />
  );
}

export default function SpacePluginsPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpacePluginsPageInner />
    </Suspense>
  );
}
