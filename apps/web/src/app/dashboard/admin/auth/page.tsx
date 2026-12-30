"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/admin";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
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
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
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

type LoginPolicy = {
  disablePasswordLogin: boolean;
  passwordLoginEnabled: boolean;
  anyOauthReady: boolean;
  highlightedMethod: string;
};

type PolicyPatch = { disablePasswordLogin?: boolean; highlightedMethod?: string };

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

function providerStatus(p: ProviderConfig): string {
  return p.ready ? "已启用" : p.enabled ? "待补全凭据" : "未启用";
}

/** SaaS-only — stripped from OSS builds. */
export default function AdminAuthPage() {
  const [providers, setProviders] = useState<ProviderConfig[]>([]);
  const [disablePasswordLogin, setDisablePasswordLogin] = useState(false);
  const [highlightedMethod, setHighlightedMethod] = useState("auto");
  const [passwordLoginEnabled, setPasswordLoginEnabled] = useState(true);
  const [anyOauthReady, setAnyOauthReady] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [openId, setOpenId] = useState<string | null>(null);

  // What the server last confirmed, to put back when a save fails.
  const confirmed = useRef({ disablePasswordLogin: false, highlightedMethod: "auto" });

  function applyPolicy(res: LoginPolicy) {
    setDisablePasswordLogin(res.disablePasswordLogin);
    setPasswordLoginEnabled(res.passwordLoginEnabled !== false);
    setAnyOauthReady(res.anyOauthReady);
    setHighlightedMethod(res.highlightedMethod || "auto");
    confirmed.current = {
      disablePasswordLogin: res.disablePasswordLogin,
      highlightedMethod: res.highlightedMethod || "auto",
    };
  }

  function applyList(res: ProvidersResponse) {
    setProviders(res.providers);
    applyPolicy(res);
  }

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    void (async () => {
      try {
        const res = await api<ProvidersResponse>("/api/admin/oauth/providers");
        if (!cancelled) applyList(res);
      } catch (err) {
        if (!cancelled) setLoadError(errorMessage(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [attempt]);

  const policy = useAutoSave<PolicyPatch>(async (patch) => {
    try {
      applyPolicy(await api<LoginPolicy>("/api/admin/oauth/login-policy", { method: "PUT", json: patch }));
    } catch (err) {
      setDisablePasswordLogin(confirmed.current.disablePasswordLogin);
      setHighlightedMethod(confirmed.current.highlightedMethod);
      throw err;
    }
  });

  const highlightOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [{ value: "auto", label: "自动" }];
    if (passwordLoginEnabled) opts.push({ value: "password", label: "邮箱密码" });
    for (const p of providers) {
      if (p.ready) opts.push({ value: p.id, label: p.name });
    }
    if (!opts.some((o) => o.value === highlightedMethod)) {
      const fallbackProvider = providers.find((p) => p.id === highlightedMethod);
      opts.push({
        value: highlightedMethod,
        label: highlightedMethod === "password" ? "邮箱密码" : (fallbackProvider?.name ?? highlightedMethod),
      });
    }
    return opts;
  }, [passwordLoginEnabled, providers, highlightedMethod]);

  const header = (
    <PageHeader
      title="登录与认证"
      actions={<SettingsSaveIndicator status={policy.status} error={policy.error} />}
    />
  );

  if (loading) {
    return (
      <PageShell width="narrow">
        {header}
        <PageLoading rows={6} />
      </PageShell>
    );
  }
  if (loadError) {
    return (
      <PageShell width="narrow">
        {header}
        <SettingsLoadError label="登录策略" error={loadError} onRetry={() => setAttempt((n) => n + 1)} />
      </PageShell>
    );
  }

  return (
    <PageShell width="narrow">
      {header}

      <SettingsSection title="登录策略">
        <SettingsRow
          label="仅允许 OAuth 登录"
          description={
            !anyOauthReady
              ? disablePasswordLogin
                ? "没有可用的身份提供商，用户现在无法登录。关闭此项以恢复邮箱密码登录。"
                : "至少启用一个身份提供商后才能开启，否则没有人能登录。"
              : "关闭邮箱密码登录，用户只能通过下方的身份提供商登录。"
          }
        >
          <Switch
            label="仅允许 OAuth 登录"
            className={switchLabelHidden}
            checked={disablePasswordLogin}
            disabled={policy.status === "saving" || (!anyOauthReady && !disablePasswordLogin)}
            onToggle={() => {
              const next = !disablePasswordLogin;
              setDisablePasswordLogin(next);
              policy.saveNow({ disablePasswordLogin: next });
            }}
          />
        </SettingsRow>
        <SettingsRow htmlFor="highlighted-method" label="首选登录方式" description="登录页最先展示的方式。">
          <Select
            value={highlightedMethod}
            disabled={policy.status === "saving"}
            onValueChange={(value) => {
              if (value && value !== highlightedMethod) {
                setHighlightedMethod(value);
                policy.saveNow({ highlightedMethod: value });
              }
            }}
          >
            <SelectTrigger id="highlighted-method" className="w-56" />
            <SelectContent>
              {highlightOptions.map((opt, i) => (
                <SelectItem key={opt.value} index={i} value={opt.value}>
                  {opt.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="身份提供商" description="使用相同邮箱登录时，账号会自动合并。" plain>
        <ListGroup aria-label="身份提供商">
          {providers.map((p) => (
            <ListRow
              key={p.id}
              title={p.name}
              description={protocolLabel(p)}
              meta={<span className={p.ready ? "text-foreground" : undefined}>{providerStatus(p)}</span>}
              aria-haspopup="dialog"
              onClick={() => setOpenId(p.id)}
            />
          ))}
        </ListGroup>
      </SettingsSection>

      <ProviderDialog
        provider={providers.find((p) => p.id === openId) ?? null}
        isOnlySignIn={(p) => !passwordLoginEnabled && p.ready && providers.filter((x) => x.ready).length === 1}
        open={openId !== null}
        onOpenChange={(open) => !open && setOpenId(null)}
        onSaved={(res, keepOpen) => {
          applyList(res);
          if (!keepOpen) setOpenId(null);
        }}
      />
    </PageShell>
  );
}

function ProviderDialog({
  provider,
  isOnlySignIn,
  open,
  onOpenChange,
  onSaved,
}: {
  provider: ProviderConfig | null;
  /** Password sign-in is off and this is the only ready provider. */
  isOnlySignIn: (provider: ProviderConfig) => boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: (res: ProvidersResponse, keepOpen: boolean) => void;
}) {
  // The closing dialog keeps showing its provider while it animates out.
  const [shown, setShown] = useState<ProviderConfig | null>(provider);
  const [draft, setDraft] = useState<Draft | null>(provider ? draftFrom(provider) : null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [wasOpen, setWasOpen] = useState(false);

  if (open !== wasOpen) {
    setWasOpen(open);
    if (open && provider) {
      setShown(provider);
      setDraft(draftFrom(provider));
      setError(null);
      setNotice(null);
    }
  } else if (open && provider && provider !== shown) {
    // Saved but kept open: show the fresh status; save() already reset the draft.
    setShown(provider);
  }

  async function save() {
    if (!shown || !draft || locksOut) return;
    const currentId = shown.id;
    setSaving(true);
    setError(null);
    setNotice(null);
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
      if (keepOpen && saved) {
        setDraft(draftFrom(saved));
        setNotice("已保存。补全 Client ID 与 Client Secret 后才能用它登录。");
      }
      onSaved(res, keepOpen);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  }

  const set = (patch: Partial<Draft>) => setDraft((d) => (d ? { ...d, ...patch } : d));
  const onlySignIn = !!shown && isOnlySignIn(shown);
  // Saving would leave nobody able to sign in.
  const locksOut = onlySignIn && !!draft && (!draft.enabled || !draft.clientId.trim());
  const endpointsMissing = !!draft && (!draft.authorizeUrl || !draft.tokenUrl || !draft.userinfoUrl);

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent size="lg">
        {shown && draft ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <DialogHeader>
              <DialogTitle className="pr-7">{shown.name} 登录</DialogTitle>
              <DialogDescription>
                在 {shown.name} 创建 {protocolLabel(shown)} 应用，把回调地址填进去，再粘贴它给出的凭据。
              </DialogDescription>
            </DialogHeader>

            <div className="flex flex-col gap-4">
              <div className="flex flex-col">
                <SettingsRow
                  label={`启用 ${shown.name} 登录`}
                  description={
                    onlySignIn ? "这是现在唯一的登录方式。要停用它，先开启邮箱密码登录或启用其他提供商。" : undefined
                  }
                  className="py-2"
                >
                  <Switch
                    label={`启用 ${shown.name} 登录`}
                    className={switchLabelHidden}
                    disabled={onlySignIn && draft.enabled}
                    checked={draft.enabled}
                    onToggle={() => set({ enabled: !draft.enabled })}
                  />
                </SettingsRow>
                <SettingsRow label="首次登录自动创建团队" className="py-2">
                  <Switch
                    label="首次登录自动创建团队"
                    className={switchLabelHidden}
                    checked={draft.allowRegistration}
                    onToggle={() => set({ allowRegistration: !draft.allowRegistration })}
                  />
                </SettingsRow>
              </div>

              <InputCopy value={shown.redirectUri} label="回调地址" />
              <Field>
                <FieldLabel htmlFor="oauth-client-id">Client ID</FieldLabel>
                <Input
                  id="oauth-client-id"
                  value={draft.clientId}
                  onChange={(e) => set({ clientId: e.target.value })}
                  autoComplete="off"
                  spellCheck={false}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="oauth-client-secret">Client Secret</FieldLabel>
                <Input
                  id="oauth-client-secret"
                  type="password"
                  value={draft.clientSecret}
                  onChange={(e) => set({ clientSecret: e.target.value })}
                  autoComplete="new-password"
                  placeholder={shown.hasClientSecret ? "已配置" : undefined}
                />
                {shown.hasClientSecret ? <FieldDescription>留空则不修改。</FieldDescription> : null}
              </Field>

              <AdvancedFields defaultOpen={endpointsMissing}>
                <Field>
                  <FieldLabel htmlFor="oauth-scope">Scope</FieldLabel>
                  <Input
                    id="oauth-scope"
                    value={draft.scope}
                    onChange={(e) => set({ scope: e.target.value })}
                    spellCheck={false}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="oauth-authorize">Authorize URL</FieldLabel>
                  <Input
                    id="oauth-authorize"
                    value={draft.authorizeUrl}
                    onChange={(e) => set({ authorizeUrl: e.target.value })}
                    className="font-mono"
                    spellCheck={false}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="oauth-token">Token URL</FieldLabel>
                  <Input
                    id="oauth-token"
                    value={draft.tokenUrl}
                    onChange={(e) => set({ tokenUrl: e.target.value })}
                    className="font-mono"
                    spellCheck={false}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="oauth-userinfo">Userinfo URL</FieldLabel>
                  <Input
                    id="oauth-userinfo"
                    value={draft.userinfoUrl}
                    onChange={(e) => set({ userinfoUrl: e.target.value })}
                    className="font-mono"
                    spellCheck={false}
                  />
                </Field>
              </AdvancedFields>
            </div>

            {error || (locksOut && draft.enabled) ? (
              <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
                {error ?? "这是现在唯一的登录方式，Client ID 不能为空。"}
              </p>
            ) : notice ? (
              <p role="status" className="mt-4 text-caption text-muted-foreground">
                {notice}
              </p>
            ) : null}

            <DialogFooter>
              <Button type="button" variant="secondary" disabled={saving} onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button type="submit" loading={saving} disabled={locksOut}>
                保存
              </Button>
            </DialogFooter>
          </form>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
