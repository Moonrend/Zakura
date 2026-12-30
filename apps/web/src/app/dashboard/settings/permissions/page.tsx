"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { personName, type TenantMember } from "@/lib/people";
import {
  FALLBACK_CATALOG,
  agentDefault,
  errorText,
  groupCatalog,
  isTeamAdminRole,
  type PermissionCatalogItem,
  type PermissionKey,
} from "@/lib/permissions";
import { usePermissions, refreshPermissions } from "@/hooks/use-permissions";
import { useSaveStatus } from "@/hooks/use-save-status";
import { useMe } from "@/components/me-context";
import {
  EmptyState,
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";

type TeamPermissions = {
  catalog: PermissionCatalogItem[];
  memberDefaults: Record<string, boolean>;
  agentDefaults?: Record<string, boolean>;
};

type DefaultsKind = "memberDefaults" | "agentDefaults";

const DEFAULTS_ENDPOINT: Record<DefaultsKind, string> = {
  memberDefaults: "/api/tenant/permissions/member-defaults",
  agentDefaults: "/api/tenant/permissions/agent-defaults",
};

export default function PermissionsPage() {
  const me = useMe();
  const { isTeamAdmin } = usePermissions();
  const admin = isTeamAdmin || isTeamAdminRole(me.role);

  return admin ? <AdminPermissions /> : <MyPermissions />;
}

function MyPermissions() {
  const { can, ready } = usePermissions();
  if (!ready) return <PageLoading />;
  return (
    <PageShell width="narrow">
      <PageHeader
        title="权限"
        description="你在这个团队里能管理什么。权限由团队管理员设置，需要更多权限请联系他们。"
      />
      {groupCatalog(FALLBACK_CATALOG).map(({ group, items }) => (
        <SettingsSection key={group} title={group}>
          {items.map((item) => (
            <SettingsRow key={item.key} label={item.label} description={item.description}>
              <span className="text-body text-muted-foreground">{can(item.key as PermissionKey) ? "允许" : "不允许"}</span>
            </SettingsRow>
          ))}
        </SettingsSection>
      ))}
    </PageShell>
  );
}

function AdminPermissions() {
  const save = useSaveStatus();
  const [data, setData] = useState<TeamPermissions | null>(null);
  const [members, setMembers] = useState<TenantMember[] | null>(null);
  const [loadError, setLoadError] = useState("");
  const defaultsRef = useRef<Record<DefaultsKind, Record<string, boolean>>>({ memberDefaults: {}, agentDefaults: {} });

  const load = useCallback(async () => {
    setLoadError("");
    try {
      const [permissions, memberRes] = await Promise.all([
        api<TeamPermissions>("/api/tenant/permissions", { cacheTtlMs: false }),
        api<{ members: TenantMember[] }>("/api/tenant/members", { cacheTtlMs: false }).catch(() => null),
      ]);
      defaultsRef.current = { memberDefaults: permissions.memberDefaults, agentDefaults: permissions.agentDefaults ?? {} };
      setData(permissions);
      if (memberRes) setMembers(memberRes.members);
    } catch (err) {
      setLoadError(errorText(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  function toggle(kind: DefaultsKind, key: string, current: boolean) {
    const prev = defaultsRef.current[kind];
    const next = { ...prev, [key]: !current };
    const apply = (value: Record<string, boolean>) => {
      defaultsRef.current = { ...defaultsRef.current, [kind]: value };
      setData((state) => (state ? { ...state, [kind]: value } : state));
    };
    apply(next);
    void save.run(async () => {
      try {
        const res = await api<Partial<Record<DefaultsKind, Record<string, boolean>>>>(DEFAULTS_ENDPOINT[kind], {
          method: "PUT",
          json: { permissions: next },
        });
        const saved = res[kind];
        if (saved && defaultsRef.current[kind] === next) apply(saved);
        if (kind === "memberDefaults") void refreshPermissions();
      } catch (err) {
        if (defaultsRef.current[kind] === next) apply(prev);
        throw new Error(errorText(err));
      }
    });
  }

  function defaultSwitches(kind: DefaultsKind, catalog: PermissionCatalogItem[], fallback: (item: PermissionCatalogItem) => boolean) {
    const values = (data?.[kind] ?? {}) as Record<string, boolean>;
    return (
      <div className="flex flex-col gap-6">
        {groupCatalog(catalog).map(({ group, items }) => (
          <SettingsSection key={group} title={group}>
            {items.map((item) => {
              const on = values[item.key] ?? fallback(item);
              return (
                <SettingsRow key={item.key} label={item.label} description={item.description}>
                  <Switch
                    label={item.label}
                    className={switchLabelHidden}
                    checked={on}
                    onToggle={() => toggle(kind, item.key, on)}
                  />
                </SettingsRow>
              );
            })}
          </SettingsSection>
        ))}
      </div>
    );
  }

  if (loadError && !data) {
    return (
      <PageShell width="narrow">
        <PageHeader title="权限" />
        <SettingsLoadError label="权限" error={loadError} onRetry={() => void load()} />
      </PageShell>
    );
  }
  if (!data) return <PageLoading />;

  const catalog = data.catalog.length ? data.catalog : FALLBACK_CATALOG;
  const people = (members ?? []).filter((member) => !isTeamAdminRole(member.role));
  const admins = (members ?? []).filter((member) => isTeamAdminRole(member.role));

  return (
    <PageShell width="narrow">
      <PageHeader
        title="权限"
        description="成员和 Agent 的 API 密钥默认能做什么。所有者和管理员始终拥有全部权限；成员、权限和登录安全设置只有他们能改。"
        actions={<SettingsSaveIndicator status={save.status} error={save.error} />}
      />

      <SettingsSection plain title="成员默认权限" description="没有单独设置的成员拥有这些权限。">
        {defaultSwitches("memberDefaults", catalog, (item) => item.defaultForMembers)}
      </SettingsSection>

      <SettingsSection
        plain
        title="Agent 的 API 密钥"
        description="只管绑定到 Agent 的 API 密钥能做什么，不影响对话：在对话里，Agent 按发起对话的人的权限做事。每个 Agent 可以在它的设置里单独调整。"
      >
        {defaultSwitches("agentDefaults", catalog, (item) => agentDefault(item.key, catalog))}
      </SettingsSection>

      {members ? (
        <SettingsSection
          plain
          title="单独设置"
          description="给某位成员额外允许或禁止某项权限。打开成员查看和修改。"
        >
          {people.length ? (
            <ListGroup aria-label="成员的单独设置">
              {people.map((member) => {
                const id = member.userId ?? member.user.id;
                const count = Object.keys(member.overrides ?? {}).length;
                return (
                  <ListRow
                    key={member.id}
                    title={personName(member.user)}
                    description={member.user.name ? member.user.email : undefined}
                    meta={count ? `${count} 项单独设置` : "跟随默认"}
                    href={`/dashboard/people/${encodeURIComponent(id)}#permissions`}
                  />
                );
              })}
            </ListGroup>
          ) : (
            <div className="rounded-xl border border-border bg-card">
              <EmptyState title="还没有普通成员" description="邀请成员后，可以在这里给他们单独设置权限。" />
            </div>
          )}
          {admins.length ? (
            <p className="mt-3 text-caption text-muted-foreground">
              {admins.map((member) => personName(member.user)).join("、")} 是所有者或管理员，拥有全部权限。
            </p>
          ) : null}
        </SettingsSection>
      ) : null}
    </PageShell>
  );
}
