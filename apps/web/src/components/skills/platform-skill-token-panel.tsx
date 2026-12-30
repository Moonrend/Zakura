"use client";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import {
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  deleteSkillToken,
  formatRelative,
  listSkillTokens,
  saveSkillToken,
  type SkillTokenInfo,
} from "@/lib/skills";

const TITLE = "GitHub 技能来源";
const DESCRIPTION = "从 GitHub 安装技能时使用的整站令牌，可访问私有仓库并提高限额。";

export function PlatformSkillTokenPanel() {
  const { confirm } = useConfirmDialog();
  const [token, setToken] = useState<SkillTokenInfo | null>(null);
  const [value, setValue] = useState("");
  const [label, setLabel] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [forbidden, setForbidden] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const res = await listSkillTokens();
      if (!res.canManagePlatform) {
        setForbidden(true);
        return;
      }
      setToken(res.tokens.find((t) => t.scope === "platform") ?? null);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (/403|平台管理员|权限/i.test(msg)) setForbidden(true);
      else setLoadError(msg);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function save() {
    if (!value.trim()) return;
    setSaving(true);
    try {
      await saveSkillToken({
        provider: "github",
        token: value.trim(),
        scope: "platform",
        ...(label.trim() ? { label: label.trim() } : {}),
      });
      toast.success("整站 GitHub 令牌已保存");
      setValue("");
      setLabel("");
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    if (!(await confirm({
      title: "移除整站 GitHub 令牌？",
      description: "依赖此令牌的技能来源将无法继续使用它。",
      confirmLabel: "移除",
    }))) return;
    setRemoving(true);
    try {
      await deleteSkillToken("github", "platform");
      toast.success("已移除整站令牌");
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setRemoving(false);
    }
  }

  if (forbidden) return null;

  if (loadError) {
    return (
      <SettingsSection title={TITLE} plain>
        <SettingsLoadError label="技能来源" error={loadError} onRetry={() => void load()} />
      </SettingsSection>
    );
  }

  if (loading) {
    return (
      <SettingsSection title={TITLE} description={DESCRIPTION} aria-label={`${TITLE}加载中`}>
        {[0, 1].map((i) => (
          <div key={i} aria-hidden className="flex min-h-12 items-center justify-between gap-6">
            <div className="h-4 w-28 rounded-[4px] bg-hover" />
            <div className="h-9 w-64 rounded-[4px] bg-hover" />
          </div>
        ))}
      </SettingsSection>
    );
  }

  const envManaged = token?.label === "GITHUB_TOKEN 环境变量";
  const usage = token?.lastUsedAt ? `最近使用于 ${formatRelative(token.lastUsedAt)}` : "尚未使用";

  return (
    <SettingsSection title={TITLE} description={DESCRIPTION}>
      {token ? (
        <SettingsRow
          label={token.label ?? "未命名令牌"}
          description={envManaged ? `由环境变量提供，在下方保存会覆盖它。${usage}。` : `${usage}。`}
        >
          <span className="font-mono text-caption text-muted-foreground">••••{token.hint}</span>
          {envManaged ? null : (
            <Button
              variant="secondary"
              size="compact"
              loading={removing}
              onClick={() => void remove()}
            >
              移除
            </Button>
          )}
        </SettingsRow>
      ) : null}
      <SettingsRow
        label={token ? "新令牌" : "GitHub Token"}
        description="以 ghp_ 或 github_pat_ 开头。"
        htmlFor="platform-gh-pat"
      >
        <Input
          id="platform-gh-pat"
          type="password"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder="ghp_…"
          className="w-64 font-mono"
          autoComplete="off"
        />
      </SettingsRow>
      <SettingsRow label="备注" description="可选，方便以后认出这个令牌。" htmlFor="platform-gh-label">
        <Input
          id="platform-gh-label"
          value={label}
          onChange={(e) => setLabel(e.target.value)}
          className="w-64"
        />
      </SettingsRow>
      <SettingsFooter>
        <Button
          variant="primary"
          disabled={!value.trim()}
          loading={saving}
          onClick={() => void save()}
        >
          {token ? "替换令牌" : "保存"}
        </Button>
      </SettingsFooter>
    </SettingsSection>
  );
}
