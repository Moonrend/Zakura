"use client";

import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { ApiError, api } from "@/lib/api";
import { safeConnectionText } from "@/lib/connection-text";
import {
  isMcpEffectiveEnabled,
  isMcpScopeBound,
  listAgentMcpInstances,
  listSpaceMcpInstances,
  listTenantMcpInstances,
  parsePluginScope,
  pluginScopeKey,
  resolveMcpInstallScope,
  resolveMcpOwnerAgentId,
  resolveMcpOwnerSpaceId,
  type McpInstanceRecord,
  type PluginScope,
} from "@/lib/plugins";
import { isSafeInternalPath } from "@/lib/safe-url";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { McpManagePanel } from "@/components/plugins/plugin-manage-dialogs";
import { EmptyState, ListGroup, PageHeader, PageShell, SettingsLoadError } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";

type Context = {
  scope: PluginScope;
  /** The scope's own record of the instance; it carries scope-specific enabled/bound flags. */
  instance: McpInstanceRecord;
  boundInSpace?: boolean;
  enabledInAgent?: boolean;
  agentSpaceId?: string;
};

function pluginsHref(scope: PluginScope, agentSpaceId?: string): string {
  if (scope.kind === "space") {
    return `/dashboard/spaces/${encodeURIComponent(scope.spaceId)}/settings/plugins?category=mcp`;
  }
  if (scope.kind === "agent" && agentSpaceId) {
    return `/dashboard/spaces/${encodeURIComponent(agentSpaceId)}/settings/plugins?scope=agent:${encodeURIComponent(scope.agentId)}&category=mcp`;
  }
  if (scope.kind === "agent") {
    return `/dashboard/plugins?scope=agent:${encodeURIComponent(scope.agentId)}&category=mcp`;
  }
  return "/dashboard/plugins?category=mcp";
}

function McpDetailPageInner() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();
  const scopeParam = searchParams.get("scope");
  const fromParam = searchParams.get("from");
  const autoOauth = searchParams.get("oauth") === "1";
  const [context, setContext] = useState<Context | null>(null);
  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [error, setError] = useState("");
  const [missing, setMissing] = useState(false);
  const [reload, setReload] = useState(0);

  const load = useCallback(async () => {
    setError("");
    try {
      const raw = await api<McpInstanceRecord>(`/api/instances/${encodeURIComponent(id)}`, { cacheTtlMs: false });
      // Without an explicit scope, open the instance where it is installed.
      let scope: PluginScope = scopeParam ? parsePluginScope(scopeParam) : { kind: "tenant" };
      if (!scopeParam) {
        const installScope = resolveMcpInstallScope(raw);
        const ownerSpace = resolveMcpOwnerSpaceId(raw);
        const ownerAgent = resolveMcpOwnerAgentId(raw);
        if (installScope === "agent" && ownerAgent) scope = { kind: "agent", agentId: ownerAgent };
        else if (installScope === "space" && ownerSpace) scope = { kind: "space", spaceId: ownerSpace };
      }
      if (scope.kind === "tenant") {
        const list = await listTenantMcpInstances().catch(() => []);
        setContext({ scope, instance: list.find((i) => i.id === id) ?? raw });
      } else if (scope.kind === "space") {
        const list = await listSpaceMcpInstances(scope.spaceId).catch(() => []);
        const bound = new Set<string>();
        for (const inst of list) {
          if (resolveMcpInstallScope(inst) !== "space") continue;
          if (isMcpScopeBound(inst, scope)) bound.add(inst.id);
        }
        const found = list.find((i) => i.id === id);
        setContext({
          scope,
          instance: found ?? raw,
          boundInSpace: found ? isMcpEffectiveEnabled(found, scope, bound) : false,
        });
      } else {
        const res = await listAgentMcpInstances(scope.agentId).catch(() => null);
        const found = res?.instances.find((i) => i.id === id);
        setContext({
          scope,
          instance: found ?? raw,
          enabledInAgent: found ? isMcpEffectiveEnabled(found, scope) : undefined,
          agentSpaceId: res?.spaceId || undefined,
        });
      }
      setMissing(false);
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) setMissing(true);
      else setError(safeConnectionText(err) || "无法加载服务");
    }
  }, [id, scopeParam]);

  useEffect(() => {
    void load();
  }, [load, reload]);

  useEffect(() => {
    void fetchSpaces().then(setSpaces).catch(() => setSpaces([]));
  }, []);

  const back = useMemo(() => {
    if (fromParam && isSafeInternalPath(fromParam)) return { href: fromParam, label: "插件" };
    return { href: context ? pluginsHref(context.scope, context.agentSpaceId) : "/dashboard/plugins?category=mcp", label: "插件" };
  }, [fromParam, context]);

  if (missing || (error && !context)) {
    return (
      <PageShell width="narrow">
        <PageHeader back={back} title="MCP 服务" />
        {missing ? (
          <ListGroup>
            <EmptyState title="找不到这个服务" description="它可能已被卸载。" />
          </ListGroup>
        ) : (
          <SettingsLoadError label="MCP 服务" error={error} onRetry={() => setReload((v) => v + 1)} />
        )}
      </PageShell>
    );
  }
  if (!context) return <PageLoading />;

  const { scope } = context;
  const spaceId =
    scope.kind === "space" ? scope.spaceId : scope.kind === "agent" ? context.agentSpaceId : undefined;
  const spaceName = (spaceId && spaces.find((s) => s.id === spaceId)?.name) || undefined;

  return (
    <PageShell width="narrow">
      <McpManagePanel
        key={`${pluginScopeKey(scope)}:${id}`}
        instance={context.instance}
        back={back}
        autoStartOauth={autoOauth}
        onUninstalled={() => router.replace(back.href)}
        scope={scope}
        spaceName={spaceName}
        agentSpaceId={scope.kind === "agent" ? context.agentSpaceId : undefined}
        boundInSpace={context.boundInSpace}
        enabledInAgent={context.enabledInAgent}
        onChanged={() => setReload((v) => v + 1)}
        onSwitchToTenant={() => router.push("/dashboard/plugins?category=mcp")}
        onSwitchToSpace={(sid) => router.push(`/dashboard/spaces/${encodeURIComponent(sid)}/settings/plugins?category=mcp`)}
      />
    </PageShell>
  );
}

export default function McpServerDetailPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <McpDetailPageInner />
    </Suspense>
  );
}
