"use client";

import { Suspense, useCallback, useMemo } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";
import { PluginsStudio } from "@/components/plugins/plugins-studio";
import {
  isPluginCategory,
  parsePluginScope,
  serializePluginScope,
  type PluginCategory,
  type PluginScope,
} from "@/lib/plugins";

function PluginsPageInner() {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();

  const scope = useMemo(
    () => parsePluginScope(searchParams.get("scope")),
    [searchParams],
  );

  const category: PluginCategory = useMemo(() => {
    const raw = searchParams.get("category");
    return isPluginCategory(raw) ? raw : "all";
  }, [searchParams]);

  const defaultAddOpen = searchParams.get("add") === "1";
  const defaultManageMcpId = searchParams.get("mcp");
  const defaultManageMcpOauth = searchParams.get("oauth") === "1";

  const syncUrl = useCallback(
    (nextScope: PluginScope, nextCategory: PluginCategory) => {
      const params = new URLSearchParams(searchParams.toString());
      params.delete("add");
      params.delete("mcp");
      params.delete("oauth");

      if (
        (nextScope.kind === "space" && !nextScope.spaceId) ||
        (nextScope.kind === "agent" && !nextScope.agentId)
      ) {
        return;
      }

      const scopeValue = serializePluginScope(nextScope);
      if (scopeValue === "tenant") {
        params.delete("scope");
      } else {
        params.set("scope", scopeValue);
      }

      if (nextCategory === "all") {
        params.delete("category");
      } else {
        params.set("category", nextCategory);
      }

      const qs = params.toString();
      router.replace(qs ? `${pathname}?${qs}` : pathname, { scroll: false });
    },
    [pathname, router, searchParams],
  );

  return (
    <PluginsStudio
      scope={scope}
      category={category}
      defaultAddOpen={defaultAddOpen}
      defaultManageMcpId={defaultManageMcpId}
      defaultManageMcpOauth={defaultManageMcpOauth}
      onScopeNavigate={(nextScope, nextCategory) =>
        syncUrl(nextScope, nextCategory)
      }
      onCategoryChange={(nextCategory, currentScope) =>
        syncUrl(currentScope, nextCategory)
      }
    />
  );
}

export default function GlobalPluginsPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <PluginsPageInner />
    </Suspense>
  );
}
