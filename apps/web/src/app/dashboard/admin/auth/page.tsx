"use client";

import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { ChevronRight, Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import { SettingsHeader, SettingsSection, SettingsRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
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
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";

type ProviderConfig = {
  id: string;
  name: string;
  enabled: boolean;
  ready: boolean;
  clientId: string;
  hasClientSecret: boolean;
  authorizeUrl: string;
  tokenUrl: string;
  userinfoUrl: string;
  scope: string;
  allowRegistration: boolean;
  redirectUri: string;
};

type ProvidersResponse = {
  providers: ProviderConfig[];
  disablePasswordLogin: boolean;
  passwordLoginEnabled: boolean;
  anyOauthReady: boolean;
  highlightedMethod: string;
  highlightedMethodEffective?: string;
};

type Draft = {
  enabled: boolean;
  clientId: string;
  clientSecret: string;
  authorizeUrl: string;
  tokenUrl: string;
  userinfoUrl: string;
  scope: string;
  allowRegistration: boolean;
};

function emptyDraft(): Draft {
  return {
    enabled: false,
    clientId: "",
    clientSecret: "",
    authorizeUrl: "",
    tokenUrl: "",
    userinfoUrl: "",
    scope: "",
    allowRegistration: true,
  };
}

function draftFrom(config: ProviderConfig): Draft {
  return {
    enabled: config.enabled,
    clientId: config.clientId,
    clientSecret: "",
    authorizeUrl: config.authorizeUrl,
    tokenUrl: config.tokenUrl,
    userinfoUrl: config.userinfoUrl,
    scope: config.scope,
    allowRegistration: config.allowRegistration,
  };
}

function protocolLabel(provider: ProviderConfig): string {
  return provider.scope.toLowerCase().includes("openid") ? "OIDC" : "OAuth 2.0";
}

/** SaaS-only — stripped from OSS builds. */
export default function AdminAuthPage() {
  const [providers, setProviders] = useState<ProviderConfig[]>([]);
  const [selectedOpen, setSelectedOpen] = useState<string | null>(null);
  const [draft, setDraft] = useState<Draft>(emptyDraft());
  const [disablePasswordLogin, setDisablePasswordLogin] = useState(false);
  const [highlightedMethod, setHighlightedMethod] = useState("auto");
  const [passwordLoginEnabled, setPasswordLoginEnabled] = useState(true);
  const [anyOauthReady, setAnyOauthReady] = useState(false);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [savingPolicy, setSavingPolicy] = useState(false);

  const selected = useMemo(
    () => providers.find((p) => p.id === selectedOpen) ?? null,
    [providers, selectedOpen],
  );

  function applyList(res: ProvidersResponse, keepOpenId?: string | null) {
    setProviders(res.providers);
    setDisablePasswordLogin(res.disablePasswordLogin);
    setHighlightedMethod(res.highlightedMethod || "auto");
    setPasswordLoginEnabled(res.passwordLoginEnabled !== false);
    setAnyOauthReady(res.anyOauthReady);

    const nextOpen =
      keepOpenId && res.providers.some((p) => p.id === keepOpenId)
        ? keepOpenId
        : null;
    setSelectedOpen(nextOpen);
    const cfg = nextOpen
      ? res.providers.find((p) => p.id === nextOpen)
      : undefined;
    setDraft(cfg ? draftFrom(cfg) : emptyDraft());
  }

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const res = await api<ProvidersResponse>("/api/admin/oauth/providers");
        if (!cancelled) applyList(res, null);
      } catch (err) {
        if (!cancelled) {
          toast.error(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- mount only
  }, []);

  function openProvider(id: string) {
    const cfg = providers.find((p) => p.id === id);
    setSelectedOpen(id);
    setDraft(cfg ? draftFrom(cfg) : emptyDraft());
  }

  async function saveProvider() {
    if (!selectedOpen) return;
    const currentId = selectedOpen;
    setSaving(true);
    try {
      const body: Record<string, unknown> = {
        enabled: draft.enabled,
        clientId: draft.clientId,
        authorizeUrl: draft.authorizeUrl,
        tokenUrl: draft.tokenUrl,
        userinfoUrl: draft.userinfoUrl,
        scope: draft.scope,
        allowRegistration: draft.allowRegistration,
      };
      if (draft.clientSecret.trim()) body.clientSecret = draft.clientSecret.trim();

      await api(`/api/admin/oauth/${currentId}`, { method: "PUT", json: body });
      const res = await api<ProvidersResponse>("/api/admin/oauth/providers");
      const saved = res.providers.find((p) => p.id === currentId);
      const keepOpen = Boolean(draft.enabled && !saved?.ready);
      applyList(res, keepOpen ? currentId : null);
      toast.success(
        saved?.ready
          ? `${saved.name} 已保存并启用`
          : draft.enabled
            ? "已保存（请补全 Client ID 与 Secret）"
            : "已保存",
      );
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function savePolicy(patch: {
    disablePasswordLogin?: boolean;
    highlightedMethod?: string;
  }) {
    setSavingPolicy(true);
    try {
      const res = await api<{
        disablePasswordLogin: boolean;
        passwordLoginEnabled: boolean;
        anyOauthReady: boolean;
        highlightedMethod: string;
      }>("/api/admin/oauth/login-policy", {
        method: "PUT",
        json: patch,
      });
      setDisablePasswordLogin(res.disablePasswordLogin);
      setPasswordLoginEnabled(res.passwordLoginEnabled !== false);
      setAnyOauthReady(res.anyOauthReady);
      setHighlightedMethod(res.highlightedMethod || "auto");
      toast.success("登录策略已更新");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingPolicy(false);
    }
  }

  const highlightOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: "auto", label: "自动（默认）" },
    ];
    if (passwordLoginEnabled) {
      opts.push({ value: "password", label: "邮箱密码" });
    }
    for (const p of providers) {
      if (p.ready) {
        opts.push({ value: p.id, label: p.name });
      }
    }
    if (!opts.some((o) => o.value === highlightedMethod)) {
      const fallbackProvider = providers.find((p) => p.id === highlightedMethod);
      opts.push({
        value: highlightedMethod,
        label:
          highlightedMethod === "password"
            ? "邮箱密码"
            : (fallbackProvider?.name ?? highlightedMethod),
      });
    }
    return opts;
  }, [passwordLoginEnabled, providers, highlightedMethod]);

  if (loading) {
    return <PageLoading />;
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="登录与认证"
        description="配置 OAuth 登录；相同邮箱自动合并账号"
      />

      <SettingsSection title="登录策略">
        <div className="divide-y divide-border/60">
          <SettingsRow label="禁止邮箱密码登录（仅 OAuth）">
            <Switch
              checked={disablePasswordLogin}
              disabled={savingPolicy || (!anyOauthReady && !disablePasswordLogin)}
              onCheckedChange={(v) => void savePolicy({ disablePasswordLogin: v })}
            />
          </SettingsRow>
          <SettingsRow label="高亮登录方式">
            <Select
              value={highlightedMethod}
              items={highlightOptions}
              disabled={savingPolicy}
              onValueChange={(value) => {
                if (value && value !== highlightedMethod) {
                  void savePolicy({ highlightedMethod: value });
                }
              }}
            >
              <SelectTrigger aria-label="高亮登录方式" className="min-w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {highlightOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </SettingsRow>
        </div>
        <p className="text-xs text-muted-foreground">
          高亮项在登录页使用主按钮样式并排在首位。
        </p>
      </SettingsSection>

      <SettingsSection
        title="身份提供商"
        description="点击提供商配置协议端点、应用凭据与同步策略"
      >
        <div className="-mx-2 divide-y divide-border/60">
          {providers.map((p) => {
            const statusText = p.ready
              ? "已启用"
              : p.enabled
                ? "待补全凭据"
                : "未启用";
            const credText =
              p.clientId && p.hasClientSecret ? "凭据已配置" : "凭据未配置";

            return (
              <button
                key={p.id}
                type="button"
                onClick={() => openProvider(p.id)}
                className="flex w-full items-center justify-between gap-3 rounded-xl px-3 py-3 text-left transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="text-sm font-medium">{p.name}</div>
                  <div className="text-xs text-muted-foreground">
                    内置 / 自定义协议（{protocolLabel(p)}） · {credText}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <span
                    className={
                      p.ready
                        ? "text-xs font-medium text-foreground"
                        : "text-xs text-muted-foreground"
                    }
                  >
                    {statusText}
                  </span>
                  <ChevronRight className="size-4 text-muted-foreground" />
                </div>
              </button>
            );
          })}
        </div>
      </SettingsSection>

      <Sheet
        open={Boolean(selectedOpen)}
        onOpenChange={(open) => {
          if (!open && !saving) setSelectedOpen(null);
        }}
      >
        <SheetContent className="w-full overflow-y-auto p-5 sm:max-w-xl">
          <SheetHeader className="p-0 pr-8">
            <SheetTitle>
              {selected ? `${selected.name} 登录配置` : "提供商配置"}
            </SheetTitle>
            <SheetDescription className="sr-only">
              配置身份提供商的协议端点、应用凭据与同步策略
            </SheetDescription>
          </SheetHeader>

          {selected ? (
            <div className="space-y-5">
              <div className="space-y-2">
                <h3 className="text-sm font-medium">同步策略</h3>
                <div className="divide-y divide-border/60 rounded-xl bg-surface-2 px-3.5 py-1">
                  <SettingsRow label={`启用 ${selected.name} 登录`}>
                    <Switch
                      checked={draft.enabled}
                      onCheckedChange={(v) =>
                        setDraft((d) => ({ ...d, enabled: v }))
                      }
                    />
                  </SettingsRow>
                  <SettingsRow label="首次登录自动创建团队">
                    <Switch
                      checked={draft.allowRegistration}
                      onCheckedChange={(v) =>
                        setDraft((d) => ({ ...d, allowRegistration: v }))
                      }
                    />
                  </SettingsRow>
                </div>
              </div>

              <div className="space-y-3 border-t border-border/60 pt-4">
                <h3 className="text-sm font-medium">凭据</h3>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-client-id">Client ID</Label>
                  <Input
                    id="oauth-client-id"
                    value={draft.clientId}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, clientId: e.target.value }))
                    }
                    autoComplete="off"
                    spellCheck={false}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-client-secret">
                    Client Secret
                    {selected.hasClientSecret ? (
                      <span className="font-normal text-muted-foreground">
                        （留空保持不变）
                      </span>
                    ) : null}
                  </Label>
                  <Input
                    id="oauth-client-secret"
                    type="password"
                    value={draft.clientSecret}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, clientSecret: e.target.value }))
                    }
                    autoComplete="new-password"
                    placeholder={
                      selected.hasClientSecret ? "已配置" : "粘贴 client_secret"
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-redirect">Redirect URI（只读）</Label>
                  <Input
                    id="oauth-redirect"
                    readOnly
                    value={selected.redirectUri}
                    className="font-mono text-xs"
                    onFocus={(e) => e.currentTarget.select()}
                  />
                </div>
              </div>

              <div className="space-y-3 border-t border-border/60 pt-4">
                <div className="space-y-0.5">
                  <h3 className="text-sm font-medium">内置 / 自定义协议</h3>
                  <p className="text-xs text-muted-foreground">
                    默认使用内置 {protocolLabel(selected)} 端点，也可按自建网关修改。
                  </p>
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-scope">Scope</Label>
                  <Input
                    id="oauth-scope"
                    value={draft.scope}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, scope: e.target.value }))
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-authorize">Authorize URL</Label>
                  <Input
                    id="oauth-authorize"
                    value={draft.authorizeUrl}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, authorizeUrl: e.target.value }))
                    }
                    className="font-mono text-xs"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-token">Token URL</Label>
                  <Input
                    id="oauth-token"
                    value={draft.tokenUrl}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, tokenUrl: e.target.value }))
                    }
                    className="font-mono text-xs"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="oauth-userinfo">Userinfo URL</Label>
                  <Input
                    id="oauth-userinfo"
                    value={draft.userinfoUrl}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, userinfoUrl: e.target.value }))
                    }
                    className="font-mono text-xs"
                  />
                </div>
              </div>
            </div>
          ) : null}

          <SheetFooter className="p-0 pt-3 sm:flex-row sm:justify-end">
            <Button
              type="button"
              variant="outline"
              disabled={saving}
              onClick={() => setSelectedOpen(null)}
            >
              取消
            </Button>
            <Button
              type="button"
              disabled={saving}
              onClick={() => void saveProvider()}
            >
              {saving ? <Loader2 className="size-3.5 animate-spin" /> : null}
              保存
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
    </div>
  );
}
