"use client";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { Loader2 } from "lucide-react";
import { api } from "@/lib/api";
import { SettingsLoadError, SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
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
      toast.success(saved.ready ? "系统发信已保存并可用" : "已保存（请确认发件地址与 API Token）");
      onSaved?.();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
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

  return (
    <SettingsSection title="系统发信（Amail）" action={
      <span className="text-[13px] text-muted-foreground">{cfg?.ready ? "已就绪" : draft.enabled ? "未就绪" : "已关闭"}</span>
    }>
      <div className="space-y-3">
        <SettingsRow htmlFor="email-enabled" label="启用系统发信">
          <Switch id="email-enabled"
            checked={draft.enabled}
            onCheckedChange={(v) => setDraft((d) => ({ ...d, enabled: v }))}
          />
        </SettingsRow>
        <div className="space-y-2">
          <Label htmlFor="tx-email-from">发件地址</Label>
          <Input
            id="tx-email-from"
            type="email"
            placeholder="noreply@example.com"
            value={draft.fromEmail}
            onChange={(e) => setDraft((d) => ({ ...d, fromEmail: e.target.value }))}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="tx-email-token">API Token</Label>
          <Input
            id="tx-email-token"
            type="password"
            autoComplete="new-password"
            placeholder={cfg?.hasApiToken ? "留空则保持原 Token" : "Amail API Token"}
            value={draft.apiToken}
            onChange={(e) => setDraft((d) => ({ ...d, apiToken: e.target.value }))}
          />
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor="tx-email-base">API Base URL（可选）</Label>
            <Input
              id="tx-email-base"
              value={draft.baseUrl}
              onChange={(e) => setDraft((d) => ({ ...d, baseUrl: e.target.value }))}
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="tx-email-provider">Provider ID（可选）</Label>
            <Input
              id="tx-email-provider"
              placeholder="auto"
              value={draft.providerId}
              onChange={(e) => setDraft((d) => ({ ...d, providerId: e.target.value }))}
            />
          </div>
        </div>
        <div className="pt-1">
          <Button type="button" onClick={() => void onSave()} disabled={saving}>
            {saving ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : null}
            保存发信设置
          </Button>
        </div>
      </div>
    </SettingsSection>
  );
}
