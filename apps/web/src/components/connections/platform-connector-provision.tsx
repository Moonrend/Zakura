"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Plus } from "lucide-react";
import { toast } from "sonner";
import {
  ConnectorOauthForm,
  type ConnectorOauthField,
} from "@/components/connections/connector-oauth-form";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SearchField } from "@/components/ui/search-field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import {
  EmptyState,
  ListGroup,
  ListRow,
  SettingsLoadError,
  SettingsSection,
} from "@/components/settings-shell";
import { ListSkeleton } from "@/components/space-settings-section";
import { api } from "@/lib/api";

type AuthKind = "none" | "oauth2" | "oauth2_dynamic" | "token" | "custom";

type Profile = {
  key: string;
  label: string;
  kind: AuthKind;
  enabled: boolean;
  custom: boolean;
  fields: ConnectorOauthField[];
  configuredFields: string[];
  docsUrl?: string;
  connectorRefs: string[];
};

const KIND_LABELS: Record<AuthKind, string> = {
  none: "无需认证",
  oauth2: "OAuth 2.0",
  oauth2_dynamic: "动态 OAuth",
  token: "静态令牌",
  custom: "自定义",
};

const KIND_ITEMS = (Object.entries(KIND_LABELS) as Array<[AuthKind, string]>).map(
  ([value, label]) => ({ value, label }),
);

/** SaaS 平台管理员：管理命名认证档案，并向引用它的连接器提供整站配置。 */
export function PlatformConnectorProvisionPanel() {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [redirectUri] = useState(() =>
    typeof window === "undefined" ? "" : window.location.origin + "/console/connectors/oauth/callback",
  );
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [q, setQ] = useState("");
  const [openKey, setOpenKey] = useState<string | null>(null);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [enabled, setEnabled] = useState(false);
  const [saving, setSaving] = useState(false);
  const [newKey, setNewKey] = useState("");
  const [newLabel, setNewLabel] = useState("");
  const [newKind, setNewKind] = useState<AuthKind>("oauth2");
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");

  const load = useCallback(async (selectKey?: string) => {
    setLoading(true);
    setLoadError("");
    try {
      const profileRes = await api<{ profiles?: Array<Profile & { profileKey?: string }> }>(
        "/api/connectors/profiles?scope=platform",
      );
      setProfiles(
        (profileRes.profiles ?? []).map((p) => ({
          ...p,
          key: (p as { profileKey?: string }).profileKey ?? p.key,
        })),
      );
      if (selectKey) setOpenKey(selectKey);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filtered = useMemo(() => {
    const value = q.trim().toLowerCase();
    if (!value) return profiles;
    return profiles.filter((profile) =>
      [profile.key, profile.label, profile.kind, ...profile.connectorRefs]
        .some((item) => item.toLowerCase().includes(value)),
    );
  }, [profiles, q]);

  const selected = profiles.find((profile) => profile.key === openKey) ?? null;

  useEffect(() => {
    setDraft({});
    setEnabled(selected?.enabled ?? false);
  }, [selected]);

  async function createProfile() {
    const key = newKey.trim();
    if (!key) return;
    setCreating(true);
    setCreateError("");
    try {
      await api(`/api/connectors/profiles/${encodeURIComponent(key)}?scope=platform`, {
        method: "PUT",
        json: { kind: newKind, label: newLabel.trim() || key, enabled: false, config: {} },
      });
      setNewKey("");
      setNewLabel("");
      setCreateOpen(false);
      await load(key);
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : String(err));
    } finally {
      setCreating(false);
    }
  }

  async function save() {
    if (!selected) return;
    setSaving(true);
    try {
      await api(
        `/api/connectors/profiles/${encodeURIComponent(selected.key)}?scope=platform`,
        { method: "PUT", json: { kind: selected.kind, label: selected.label, enabled, config: draft } },
      );
      setDraft({});
      setOpenKey(null);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  if (loadError) return <SettingsLoadError label="认证档案" error={loadError} onRetry={() => void load()} />;

  return (
    <SettingsSection
      id="connector-oauth"
      title="连接器认证档案"
      description="启用后，所有团队都会使用该档案，且不能覆盖同名配置。"
      plain
      action={
        <Button size="compact" variant="secondary" leadingIcon={Plus} onClick={() => { setCreateError(""); setCreateOpen(true); }}>
          新建档案
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        {profiles.length > 8 || q ? (
          <SearchField value={q} onValueChange={setQ} placeholder="搜索档案或连接器" className="max-w-64" />
        ) : null}

        {loading && !profiles.length ? (
          <ListSkeleton rows={3} />
        ) : (
          <ListGroup aria-label="认证档案">
            {filtered.map((profile) => (
              <ListRow
                key={profile.key}
                aria-haspopup="dialog"
                onClick={() => setOpenKey(profile.key)}
                title={profile.label}
                description={profile.connectorRefs.length ? `${KIND_LABELS[profile.kind]}，${profile.connectorRefs.length} 个连接器` : KIND_LABELS[profile.kind]}
                meta={profile.enabled ? "已启用" : "未启用"}
              />
            ))}
            {!filtered.length ? (
              <EmptyState title={q ? "没有匹配的认证档案" : "暂无认证档案"} />
            ) : null}
          </ListGroup>
        )}
      </div>

      <Dialog open={createOpen} onOpenChange={(open) => { if (!creating) setCreateOpen(open); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>新建认证档案</DialogTitle>
            <DialogDescription className="sr-only">
              创建整站连接器认证档案并设置认证类型
            </DialogDescription>
          </DialogHeader>
          <form
            className="flex flex-col gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              void createProfile();
            }}
          >
            <Field>
              <FieldLabel htmlFor="new-connector-profile-key">档案名称</FieldLabel>
              <Input
                id="new-connector-profile-key"
                value={newKey}
                onChange={(event) => setNewKey(event.target.value)}
                placeholder="例如 github-oauth"
                autoComplete="off"
                className="font-mono"
                autoFocus
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="new-connector-profile-label">显示名称（可选）</FieldLabel>
              <Input
                id="new-connector-profile-label"
                value={newLabel}
                onChange={(event) => setNewLabel(event.target.value)}
                placeholder="例如 GitHub 企业认证"
                autoComplete="off"
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="new-connector-profile-kind">认证方式</FieldLabel>
              <Select value={newKind} onValueChange={(value) => setNewKind(value as AuthKind)}>
                <SelectTrigger id="new-connector-profile-kind" className="w-full" />
                <SelectContent>
                  {KIND_ITEMS.map((item, index) => (
                    <SelectItem key={item.value} index={index} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {createError ? <p role="alert" className="text-caption text-destructive">{createError}</p> : null}
            <DialogFooter className="mt-2">
              <Button type="button" variant="secondary" disabled={creating} onClick={() => setCreateOpen(false)}>
                取消
              </Button>
              <Button type="submit" loading={creating} disabled={!newKey.trim()}>
                新建档案
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(openKey)}
        onOpenChange={(o) => {
          if (!o && !saving) setOpenKey(null);
        }}
      >
        <DialogContent size="lg" className="max-h-[calc(100dvh-2rem)] overflow-y-auto wrap-anywhere">
          <DialogHeader>
            <DialogTitle className="pr-8">
              {selected ? `${selected.label}的整站配置` : "认证档案配置"}
            </DialogTitle>
            <DialogDescription>
              引用此档案的连接器共用这套认证。
            </DialogDescription>
          </DialogHeader>
          {selected ? (
            <ConnectorOauthForm
              plain
              fields={selected.fields}
              configuredFields={selected.configuredFields}
              draft={draft}
              onDraftChange={setDraft}
              enabled={enabled}
              onEnabledChange={setEnabled}
              redirectUri={
                selected.kind === "oauth2" || selected.kind === "oauth2_dynamic"
                  ? redirectUri
                  : undefined
              }
              docsUrl={selected.docsUrl}
              canManage
              saving={saving}
              onSave={() => void save()}
              enableLabel="启用整站档案"
              enableHint="团队侧将锁定同名档案"
            />
          ) : null}
        </DialogContent>
      </Dialog>
    </SettingsSection>
  );
}
