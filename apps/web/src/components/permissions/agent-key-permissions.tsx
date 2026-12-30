"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import {
  FALLBACK_CATALOG,
  agentDefault,
  errorText,
  type PermissionCatalogItem,
  type PermissionOverride,
} from "@/lib/permissions";
import { usePermissions } from "@/hooks/use-permissions";
import { useSaveStatus } from "@/hooks/use-save-status";
import { PermissionOverrideRows, type OverrideChoice } from "@/components/permissions/override-rows";
import { SettingsLoadError, SettingsSaveIndicator } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";

type AgentPermissions = {
  permissions: Record<string, boolean>;
  overrides: Record<string, PermissionOverride>;
};

/**
 * What API keys bound to this Agent may do. Admins choose 跟随默认 / 允许 /
 * 禁止 per permission; everyone else sees the result.
 */
export function AgentKeyPermissions({ agentId }: { agentId: string }) {
  const { isTeamAdmin } = usePermissions();
  const save = useSaveStatus();
  const [data, setData] = useState<AgentPermissions | null>(null);
  const [catalog, setCatalog] = useState<PermissionCatalogItem[]>(FALLBACK_CATALOG);
  const [defaults, setDefaults] = useState<Record<string, boolean> | null>(null);
  const [loadError, setLoadError] = useState("");
  const overridesRef = useRef<Record<string, PermissionOverride>>({});

  const load = useCallback(async () => {
    setLoadError("");
    try {
      const [own, team] = await Promise.all([
        api<AgentPermissions>(`/api/agents/${encodeURIComponent(agentId)}/permissions`, { cacheTtlMs: false }),
        // Only admins may read the team defaults; others see the effective result.
        isTeamAdmin
          ? api<{ catalog: PermissionCatalogItem[]; agentDefaults?: Record<string, boolean> }>("/api/tenant/permissions", {
              cacheTtlMs: false,
            }).catch(() => null)
          : null,
      ]);
      overridesRef.current = own.overrides ?? {};
      setData({ permissions: own.permissions ?? {}, overrides: own.overrides ?? {} });
      if (team?.catalog.length) setCatalog(team.catalog);
      if (team) setDefaults(team.agentDefaults ?? {});
    } catch (err) {
      setLoadError(errorText(err));
    }
  }, [agentId, isTeamAdmin]);

  useEffect(() => {
    void load();
  }, [load]);

  function choose(key: string, choice: OverrideChoice) {
    if (!data || !isTeamAdmin) return;
    const prev = overridesRef.current;
    const next = { ...prev };
    if (choice === "inherit") delete next[key];
    else next[key] = choice;
    overridesRef.current = next;
    setData({ ...data, overrides: next });
    void save.run(async () => {
      try {
        const res = await api<AgentPermissions>(`/api/agents/${encodeURIComponent(agentId)}/permissions`, {
          method: "PUT",
          json: { overrides: { [key]: choice === "inherit" ? null : choice } },
        });
        if (overridesRef.current === next) {
          overridesRef.current = res.overrides ?? next;
          setData({ permissions: res.permissions ?? {}, overrides: res.overrides ?? next });
        }
      } catch (err) {
        if (overridesRef.current === next) {
          overridesRef.current = prev;
          setData((current) => (current ? { ...current, overrides: prev } : current));
        }
        throw new Error(errorText(err));
      }
    });
  }

  if (loadError && !data) {
    return <SettingsLoadError label="Agent 权限" error={loadError} onRetry={() => void load()} />;
  }
  if (!data) return <PageLoading rows={4} />;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <p className="min-w-0 flex-1 basis-56 text-caption text-pretty text-muted-foreground">
          只管绑定到这个 Agent 的 API 密钥能做什么。在对话里，Agent 按发起对话的人的权限做事。
          {isTeamAdmin ? null : " 只有团队管理员可以修改。"}
        </p>
        <SettingsSaveIndicator status={save.status} error={save.error} />
      </div>
      <PermissionOverrideRows
        catalog={catalog}
        defaults={defaults ? (key) => defaults[key] ?? agentDefault(key, catalog) : null}
        overrides={data.overrides}
        effective={data.permissions}
        editable={isTeamAdmin}
        onChoose={choose}
      />
    </div>
  );
}
