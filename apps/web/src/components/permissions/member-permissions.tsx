"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import type { TenantMember } from "@/lib/people";
import {
  FALLBACK_CATALOG,
  errorText,
  isTeamAdminRole,
  type PermissionCatalogItem,
  type PermissionOverride,
} from "@/lib/permissions";
import { refreshPermissions } from "@/hooks/use-permissions";
import { useSaveStatus } from "@/hooks/use-save-status";
import { SettingsLoadError, SettingsRow, SettingsSaveIndicator, SettingsSection } from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { PermissionOverrideRows, type OverrideChoice } from "@/components/permissions/override-rows";


/**
 * One member's permissions on their detail page, for team admins: each
 * permission follows the team default or is allowed or denied for them alone.
 */
export function MemberPermissionsSection({ userId }: { userId: string }) {
  const save = useSaveStatus();
  const [member, setMember] = useState<TenantMember | null | undefined>(undefined);
  const [catalog, setCatalog] = useState<PermissionCatalogItem[]>(FALLBACK_CATALOG);
  const [defaults, setDefaults] = useState<Record<string, boolean>>({});
  const [loadError, setLoadError] = useState("");
  const overridesRef = useRef<Record<string, PermissionOverride>>({});

  const load = useCallback(async () => {
    setLoadError("");
    try {
      const [team, members] = await Promise.all([
        api<{ catalog: PermissionCatalogItem[]; memberDefaults: Record<string, boolean> }>("/api/tenant/permissions", {
          cacheTtlMs: false,
        }),
        api<{ members: TenantMember[] }>("/api/tenant/members", { cacheTtlMs: false }),
      ]);
      if (team.catalog.length) setCatalog(team.catalog);
      setDefaults(team.memberDefaults);
      const found = members.members.find((row) => (row.userId ?? row.user.id) === userId) ?? null;
      overridesRef.current = found?.overrides ?? {};
      setMember(found);
    } catch (err) {
      setLoadError(errorText(err));
      setMember((current) => (current === undefined ? null : current));
    }
  }, [userId]);

  useEffect(() => {
    void load();
  }, [load]);

  function choose(key: string, choice: OverrideChoice) {
    if (!member) return;
    const prev = overridesRef.current;
    const next = { ...prev };
    if (choice === "inherit") delete next[key];
    else next[key] = choice;
    overridesRef.current = next;
    setMember({ ...member, overrides: next });
    void save.run(async () => {
      try {
        const res = await api<{ permissions?: Record<string, boolean>; overrides?: Record<string, PermissionOverride> }>(
          `/api/tenant/members/${encodeURIComponent(member.id)}/permissions`,
          { method: "PUT", json: { overrides: { [key]: choice === "inherit" ? null : choice } } },
        );
        if (overridesRef.current === next) {
          if (res.overrides) overridesRef.current = res.overrides;
          setMember((current) =>
            current
              ? {
                  ...current,
                  overrides: res.overrides ?? current.overrides,
                  permissions: res.permissions ?? current.permissions,
                }
              : current,
          );
        }
        void refreshPermissions();
      } catch (err) {
        if (overridesRef.current === next) {
          overridesRef.current = prev;
          setMember((current) => (current ? { ...current, overrides: prev } : current));
        }
        // Promoted to admin meanwhile: reload to show 「拥有全部权限」.
        if ((err as { body?: { code?: unknown } }).body?.code === "role_has_all_permissions") void load();
        throw new Error(errorText(err));
      }
    });
  }

  const header = (
    <SettingsSaveIndicator status={save.status} error={save.error} />
  );

  if (member === undefined) {
    return (
      <SettingsSection id="permissions" title="权限">
        <PageLoading rows={4} className="py-3" />
      </SettingsSection>
    );
  }
  if (loadError && !member) {
    return (
      <SettingsSection id="permissions" title="权限" plain>
        <SettingsLoadError label="成员权限" error={loadError} onRetry={() => void load()} />
      </SettingsSection>
    );
  }
  if (!member) return null;

  if (isTeamAdminRole(member.role)) {
    return (
      <SettingsSection id="permissions" title="权限">
        <SettingsRow label="拥有全部权限" description="所有者和管理员可以管理团队里的一切，不能单独限制。" />
      </SettingsSection>
    );
  }

  const overrides = member.overrides ?? {};

  return (
    <SettingsSection
      id="permissions"
      plain
      title="权限"
      description="每项权限跟随团队默认，或只对这位成员允许、禁止。"
      action={header}
    >
      <PermissionOverrideRows
        catalog={catalog}
        defaults={(key) => defaults[key] ?? catalog.find((item) => item.key === key)?.defaultForMembers ?? false}
        overrides={overrides}
        effective={member.permissions}
        editable
        onChoose={choose}
      />
    </SettingsSection>
  );
}
