"use client";

import { useCallback, useEffect, useState } from "react";
import {
  fetchPlatformHeadscale,
  savePlatformHeadscale,
  type PlatformHeadscaleConfig,
} from "@/lib/network";
import { SettingsFooter, SettingsLoadError, SettingsSaveIndicator, SettingsRow, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";

type Draft = {
  enabled: boolean;
  url: string;
  apiKey: string;
  platformAuthKey: string;
};

/**
 * Platform Headscale credentials (DB-backed).
 * SaaS 超管专用；OSS 不支持 Headscale。
 */
export function PlatformHeadscalePanel({ onSaved }: { onSaved?: () => void }) {
  const [cfg, setCfg] = useState<PlatformHeadscaleConfig | null>(null);
  const [draft, setDraft] = useState<Draft>({
    enabled: false,
    url: "",
    apiKey: "",
    platformAuthKey: "",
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
      const res = await fetchPlatformHeadscale();
      setCfg(res);
      setDraft({
        enabled: res.enabled,
        url: res.url,
        apiKey: "",
        platformAuthKey: "",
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
        url: string;
        apiKey?: string;
        platformAuthKey?: string;
      } = {
        enabled: draft.enabled,
        url: draft.url.trim(),
      };
      if (draft.apiKey.trim()) body.apiKey = draft.apiKey.trim();
      if (draft.platformAuthKey.trim()) {
        body.platformAuthKey = draft.platformAuthKey.trim();
      }
      const saved = await savePlatformHeadscale(body);
      setCfg(saved);
      setDraft((d) => ({ ...d, apiKey: "", platformAuthKey: "", enabled: saved.enabled }));
      setSavedOnce(true);
      onSaved?.();
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  if (forbidden) return null;
  if (loadError) return <SettingsLoadError label="网络设置" error={loadError} onRetry={() => void load()} />;

  if (loading) {
    return (
      <SettingsSection title="Headscale">
        <PageLoading />
      </SettingsSection>
    );
  }

  const changed = !cfg || draft.enabled !== cfg.enabled || draft.url.trim() !== cfg.url ||
    draft.apiKey.trim() !== "" || draft.platformAuthKey.trim() !== "";

  return (
    <form onSubmit={(event) => { event.preventDefault(); void onSave(); }}>
      <SettingsSection title="Headscale" description="平台托管的组网服务，团队的设备自动加入。" action={
        <span className="text-caption text-muted-foreground">{cfg?.ready ? "已就绪" : draft.enabled ? "未就绪" : "已关闭"}</span>
      }>
        <SettingsRow label="启用平台托管网络" description="开启后，新设备默认通过 Headscale 组网。">
          <Switch label="启用平台托管网络" className={switchLabelHidden} checked={draft.enabled}
            onToggle={() => setDraft((d) => ({ ...d, enabled: !d.enabled }))} />
        </SettingsRow>
        <SettingsRow label="Headscale URL" htmlFor="hs-url">
          <Input id="hs-url" size="compact" className="w-64 max-w-full font-mono" placeholder="https://headscale.example.com"
            autoComplete="off" spellCheck={false}
            value={draft.url} onChange={(e) => setDraft((d) => ({ ...d, url: e.target.value }))} />
        </SettingsRow>
        <SettingsRow label="API Key" description={cfg?.hasApiKey ? "已保存，留空保持原值。" : "用 headscale apikeys create 生成。"} htmlFor="hs-api-key">
          <Input id="hs-api-key" size="compact" type="password" autoComplete="new-password" className="w-64 max-w-full"
            placeholder={cfg?.hasApiKey ? "••••••••" : undefined}
            value={draft.apiKey} onChange={(e) => setDraft((d) => ({ ...d, apiKey: e.target.value }))} />
        </SettingsRow>
        <SettingsRow label="平台 PreAuth Key" description={cfg?.hasPlatformAuthKey
          ? "已保存，留空保持原值。" : "可选，不填则首次启用时自动签发。"} htmlFor="hs-platform-key">
          <Input id="hs-platform-key" size="compact" type="password" autoComplete="new-password" className="w-64 max-w-full"
            placeholder={cfg?.hasPlatformAuthKey ? "••••••••" : undefined}
            value={draft.platformAuthKey} onChange={(e) => setDraft((d) => ({ ...d, platformAuthKey: e.target.value }))} />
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
