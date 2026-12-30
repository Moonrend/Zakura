"use client";

import { useCallback, useEffect, useState } from "react";
import { api } from "@/lib/api";
import { SettingsFooter, SettingsLoadError, SettingsSaveIndicator, SettingsRow, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";

export type TransactionalEmailConfig = {
  enabled: boolean;
  fromEmail: string;
  baseUrl: string;
  providerId: string;
  hasApiToken: boolean;
  ready: boolean;
};

type Draft = {
  enabled: boolean;
  fromEmail: string;
  baseUrl: string;
  providerId: string;
  apiToken: string;
};

/**
 * 平台系统发信（Amail），配置落库；SaaS 超管 / OSS 管理员。
 */
export function PlatformTransactionalEmailPanel({ onSaved }: { onSaved?: () => void }) {
  const [cfg, setCfg] = useState<TransactionalEmailConfig | null>(null);
  const [draft, setDraft] = useState<Draft>({
    enabled: false,
    fromEmail: "",
    baseUrl: "",
    providerId: "",
    apiToken: "",
  });
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [savedOnce, setSavedOnce] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [forbidden, setForbidden] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    setForbidden(false);
    try {
      const res = await api<TransactionalEmailConfig>("/api/settings/email/transactional");
      setCfg(res);
      setDraft({
        enabled: res.enabled,
        fromEmail: res.fromEmail,
        baseUrl: res.baseUrl,
        providerId: res.providerId,
        apiToken: "",
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (/403|平台管理员|Admin|权限/i.test(msg)) {
        setForbidden(true);
      } else {
        setLoadError(msg);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function onSave() {
    setSaving(true);
    setSaveError("");
    try {
      const body: {
        enabled: boolean;
        fromEmail: string;
        baseUrl: string;
        providerId: string;
        apiToken?: string;
      } = {
        enabled: draft.enabled,
        fromEmail: draft.fromEmail.trim(),
        baseUrl: draft.baseUrl.trim(),
        providerId: draft.providerId.trim(),
      };
      if (draft.apiToken.trim()) body.apiToken = draft.apiToken.trim();
      const saved = await api<TransactionalEmailConfig>("/api/settings/email/transactional", {
        method: "PUT",
        body: JSON.stringify(body),
      });
      setCfg(saved);
      setDraft((d) => ({
        ...d,
        apiToken: "",
        enabled: saved.enabled,
        fromEmail: saved.fromEmail,
        baseUrl: saved.baseUrl,
        providerId: saved.providerId,
      }));
      setSavedOnce(true);
      onSaved?.();
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  if (forbidden) return null;
  if (loadError) return <SettingsLoadError label="发信设置" error={loadError} onRetry={() => void load()} />;

  if (loading) {
    return (
      <SettingsSection title="系统发信（Amail）">
        <PageLoading />
      </SettingsSection>
    );
  }

  const changed = !cfg || draft.apiToken.trim() !== "" || draft.enabled !== cfg.enabled ||
    draft.fromEmail.trim() !== cfg.fromEmail || draft.baseUrl.trim() !== cfg.baseUrl || draft.providerId.trim() !== cfg.providerId;

  return (
    <form onSubmit={(event) => { event.preventDefault(); void onSave(); }}>
      <SettingsSection title="系统发信（Amail）" description="发送邀请、重置密码等系统邮件。" action={
        <span className="text-caption text-muted-foreground">{cfg?.ready ? "已就绪" : draft.enabled ? "未就绪" : "已关闭"}</span>
      }>
        <SettingsRow label="启用系统发信" description="关闭时不发送任何系统邮件。">
          <Switch label="启用系统发信" className={switchLabelHidden} checked={draft.enabled}
            onToggle={() => setDraft((d) => ({ ...d, enabled: !d.enabled }))} />
        </SettingsRow>
        <SettingsRow label="发件地址" description="收件人看到的发件人。" htmlFor="tx-email-from">
          <Input id="tx-email-from" size="compact" type="email" className="w-64 max-w-full" placeholder="noreply@example.com"
            value={draft.fromEmail} onChange={(e) => setDraft((d) => ({ ...d, fromEmail: e.target.value }))} />
        </SettingsRow>
        <SettingsRow label="API Token" description={cfg?.hasApiToken ? "已保存，留空保持原值。" : "Amail 后台生成的 API Token。"} htmlFor="tx-email-token">
          <Input id="tx-email-token" size="compact" type="password" autoComplete="new-password" className="w-64 max-w-full"
            placeholder={cfg?.hasApiToken ? "••••••••" : undefined}
            value={draft.apiToken} onChange={(e) => setDraft((d) => ({ ...d, apiToken: e.target.value }))} />
        </SettingsRow>
        <SettingsRow label="API 地址" description="可选，留空使用默认地址。" htmlFor="tx-email-base">
          <Input id="tx-email-base" size="compact" className="w-64 max-w-full"
            value={draft.baseUrl} onChange={(e) => setDraft((d) => ({ ...d, baseUrl: e.target.value }))} />
        </SettingsRow>
        <SettingsRow label="Provider ID" description="可选，默认自动选择。" htmlFor="tx-email-provider">
          <Input id="tx-email-provider" size="compact" className="w-64 max-w-full" placeholder="auto"
            value={draft.providerId} onChange={(e) => setDraft((d) => ({ ...d, providerId: e.target.value }))} />
        </SettingsRow>
        <SettingsFooter>
          <SettingsSaveIndicator className="mr-auto" error={saveError}
            status={saving ? "saving" : saveError ? "error" : savedOnce && !changed ? "saved" : "idle"} />
          <Button type="submit" size="compact" loading={saving} disabled={!changed}>保存</Button>
        </SettingsFooter>
      </SettingsSection>
    </form>
  );
}
