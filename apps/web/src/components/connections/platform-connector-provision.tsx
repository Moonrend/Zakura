"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Loader2, Plus } from "lucide-react";
import { toast } from "sonner";
import {
  ConnectorOauthForm,
  type ConnectorOauthField,
} from "@/components/connections/connector-oauth-form";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { SearchField } from "@/components/ui/search-field";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { SettingsLoadError, SettingsSection } from "@/components/settings-shell";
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
    if (!key) {
      toast.error("请输入认证档案名称");
      return;
    }
    setCreating(true);
    try {
      await api(`/api/connectors/profiles/${encodeURIComponent(key)}?scope=platform`, {
        method: "PUT",
        json: { kind: newKind, label: newLabel.trim() || key, enabled: false, config: {} },
      });
      setNewKey("");
      setNewLabel("");
      setCreateOpen(false);
      toast.success("认证档案已创建");
      await load(key);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.success(`${selected.label} 已保存`);
      await load(selected.key);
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
      action={
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <Plus className="size-3.5" />
          新建档案
        </Button>
      }
    >
      <div className="space-y-4">
        {profiles.length > 5 || q ? (
          <SearchField value={q} onValueChange={setQ} placeholder="搜索档案或连接器" />
        ) : null}

        {loading ? (
          <div className="flex items-center gap-2 py-8 text-xs text-muted-foreground">
            <Loader2 className="size-3.5 animate-spin" />
            加载中…
          </div>
        ) : (
          <div className="space-y-1">
            {filtered.map((profile) => (
              <div
                key={profile.key}
                className="flex items-center justify-between gap-3 py-3"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-medium">{profile.label}</span>
                    <code className="text-xs text-muted-foreground">{profile.key}</code>
                    <span className="text-[13px] text-muted-foreground">{profile.enabled ? "已启用" : "未启用"}</span>
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">
                    {KIND_LABELS[profile.kind]}
                    {profile.connectorRefs.length ? ` · ${profile.connectorRefs.length} 个连接器` : null}
                  </p>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setOpenKey(profile.key)}
                >
                  配置
                </Button>
              </div>
            ))}
            {!filtered.length ? (
              <p className="text-sm text-muted-foreground">{q ? "没有匹配的认证档案" : "暂无认证档案"}</p>
            ) : null}
          </div>
        )}
      </div>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <SettingsDialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>新建认证档案</DialogTitle>
            <DialogDescription className="sr-only">
              创建整站连接器认证档案并设置认证类型
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="new-connector-profile-key">档案名称</Label>
              <Input
                id="new-connector-profile-key"
                value={newKey}
                onChange={(event) => setNewKey(event.target.value)}
                placeholder="例如 github-oauth"
                autoComplete="off"
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="new-connector-profile-label">显示名称（可选）</Label>
              <Input
                id="new-connector-profile-label"
                value={newLabel}
                onChange={(event) => setNewLabel(event.target.value)}
                placeholder="例如 GitHub 企业认证"
                autoComplete="off"
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="new-connector-profile-kind">认证方式</Label>
              <Select
                value={newKind}
                onValueChange={(value) => {
                  if (value) setNewKind(value as AuthKind);
                }}
                items={KIND_ITEMS}
              >
                <SelectTrigger id="new-connector-profile-kind" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {KIND_ITEMS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button onClick={() => void createProfile()} disabled={creating || !newKey.trim()}>
              {creating ? <Loader2 className="animate-spin" /> : null}
              创建
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>

      <Sheet
        open={Boolean(openKey)}
        onOpenChange={(o) => {
          if (!o) setOpenKey(null);
        }}
      >
        <SheetContent className="overflow-y-auto p-4 wrap-anywhere data-[side=right]:w-full sm:p-5 [&_[data-slot=input]]:rounded-[6px] sm:max-w-lg">
          <SheetHeader className="p-0 pr-8">
            <SheetTitle>
              {selected ? `${selected.label} · 整站配置` : "认证档案配置"}
            </SheetTitle>
            <SheetDescription>
              引用此档案的连接器共用这套认证。
            </SheetDescription>
          </SheetHeader>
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
        </SheetContent>
      </Sheet>
    </SettingsSection>
  );
}
