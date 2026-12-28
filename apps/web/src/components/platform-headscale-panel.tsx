"use client";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Loader2 } from "lucide-react";
import {
  fetchPlatformHeadscale,
  savePlatformHeadscale,
  type PlatformHeadscaleConfig,
} from "@/lib/network";
import { SettingsLoadError, SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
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
      toast.success(saved.ready ? "Headscale 已保存并可用" : "已保存（请确认 URL / API Key）");
      onSaved?.();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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

  return (
    <SettingsSection title="Headscale" action={
      <span className="text-[13px] text-muted-foreground">{cfg?.ready ? "已就绪" : draft.enabled ? "未就绪" : "已关闭"}</span>
    }>
      <div className="mt-4 space-y-4">
        <SettingsRow htmlFor="headscale-enabled" label="启用平台托管网络">
          <Switch id="headscale-enabled"
            checked={draft.enabled}
            onCheckedChange={(v) => setDraft((d) => ({ ...d, enabled: v }))}
          />
        </SettingsRow>
        <div className="space-y-2">
          <Label htmlFor="hs-url">Headscale URL</Label>
          <Input
            id="hs-url"
            value={draft.url}
            onChange={(e) => setDraft((d) => ({ ...d, url: e.target.value }))}
            placeholder="https://headscale.example.com"
            className="font-mono text-xs"
            autoComplete="off"
            spellCheck={false}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="hs-api-key">
            API Key
            {cfg?.hasApiKey ? (
              <span className="font-normal text-muted-foreground">（留空则保持原值）</span>
            ) : null}
          </Label>
          <Input
            id="hs-api-key"
            type="password"
            value={draft.apiKey}
            onChange={(e) => setDraft((d) => ({ ...d, apiKey: e.target.value }))}
            autoComplete="new-password"
            placeholder={cfg?.hasApiKey ? "••••••••" : "headscale apikeys create"}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="hs-platform-key">
            平台 PreAuth Key（可选）
            {cfg?.hasPlatformAuthKey ? (
              <span className="font-normal text-muted-foreground">（留空则保持原值）</span>
            ) : null}
          </Label>
          <Input
            id="hs-platform-key"
            type="password"
            value={draft.platformAuthKey}
            onChange={(e) => setDraft((d) => ({ ...d, platformAuthKey: e.target.value }))}
            autoComplete="new-password"
            placeholder={
              cfg?.hasPlatformAuthKey ? "••••••••" : "不填则首次启用时自动签发"
            }
          />
        </div>
        <Button type="button" onClick={() => void onSave()} disabled={saving}>
          {saving ? <Loader2 className="animate-spin" /> : null}
          {saving ? "保存中…" : "保存网络设置"}
        </Button>
      </div>
    </SettingsSection>
  );
}
