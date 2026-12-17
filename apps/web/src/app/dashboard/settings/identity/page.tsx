"use client";

import { useCallback, useEffect, useState } from "react";
import { Check, Copy, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import { SettingsHeader, SettingsSection, SettingsRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { PageLoading } from "@/components/ui/progress-linear";
import { cn } from "@/lib/utils";

const MFA_OPTIONS: Array<{ value: string; label: string; description: string }> = [
  { value: "optional", label: "自愿启用", description: "由成员自己在账号设置中开启" },
  { value: "admins", label: "管理员必须", description: "owner 与 admin 需要启用" },
  { value: "all", label: "全员必须", description: "所有成员登录时都必须完成两步验证" },
];

type Domain = {
  id: string;
  domain: string;
  joinMode: string;
  verified: boolean;
  txtHost: string;
  txtToken: string;
};

const JOIN_MODE_LABELS: Record<string, string> = {
  auto_join: "自动加入",
  sso_required: "需要 SSO",
  invite_only: "仅邀请",
};

type Sso = {
  enabled: boolean;
  protocol: "oidc" | "saml";
  issuer: string;
  clientId: string;
  hasClientSecret: boolean;
  jitEnabled: boolean;
  enforceSso: boolean;
  defaultRole: string;
  acsUrl: string;
  redirectUri: string;
  spEntityId: string;
  idpSsoUrl?: string;
  metadataUrl?: string;
};

export default function IdentitySettingsPage() {
  const me = useMe();
  const admin = me.role === "owner" || me.role === "admin";
  const [domains, setDomains] = useState<Domain[]>([]);
  const [sso, setSso] = useState<Sso | null>(null);
  const [scim, setScim] = useState<{
    endpoint: string;
    tokens: Array<{ id: string; name: string; tokenPrefix: string }>;
  } | null>(null);
  const [addDomainOpen, setAddDomainOpen] = useState(false);
  const [addingDomain, setAddingDomain] = useState(false);
  const [newDomain, setNewDomain] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [idpCert, setIdpCert] = useState("");
  const [newToken, setNewToken] = useState<string | null>(null);
  const [generatingToken, setGeneratingToken] = useState(false);
  const [tokenCopied, setTokenCopied] = useState(false);
  const [mfaPolicy, setMfaPolicy] = useState<string>("");

  const load = useCallback(async () => {
    if (!admin) return;
    const [d, s, c, m] = await Promise.all([
      api<{ domains: Domain[] }>("/api/tenant/identity/domains"),
      api<{ sso: Sso }>("/api/tenant/identity/sso"),
      api<{
        endpoint: string;
        tokens: Array<{ id: string; name: string; tokenPrefix: string }>;
      }>("/api/tenant/identity/scim"),
      api<{ policy: string }>("/api/tenant/identity/mfa"),
    ]);
    setDomains(d.domains);
    setSso(s.sso);
    setScim(c);
    setMfaPolicy(m.policy);
  }, [admin]);

  async function updateMfaPolicy(policy: string) {
    const prev = mfaPolicy;
    setMfaPolicy(policy);
    try {
      await api("/api/tenant/identity/mfa", { method: "PUT", json: { policy } });
      toast.success("策略已更新");
    } catch (err) {
      setMfaPolicy(prev);
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleAddDomain() {
    const trimmed = newDomain.trim();
    if (!trimmed) return;
    setAddingDomain(true);
    try {
      await api("/api/tenant/identity/domains", {
        method: "POST",
        json: { domain: trimmed },
      });
      setNewDomain("");
      setAddDomainOpen(false);
      await load();
      toast.success("已添加域名");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setAddingDomain(false);
    }
  }

  async function handleGenerateScimToken() {
    setGeneratingToken(true);
    try {
      const res = await api<{ token: string }>(
        "/api/tenant/identity/scim/tokens",
        { method: "POST", json: { name: "SCIM" } },
      );
      setTokenCopied(false);
      setNewToken(res.token);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setGeneratingToken(false);
    }
  }

  async function handleCopyScimToken() {
    if (!newToken) return;
    try {
      await navigator.clipboard.writeText(newToken);
      setTokenCopied(true);
      toast.success("已复制令牌");
    } catch {
      toast.error("复制失败，请手动复制");
    }
  }

  useEffect(() => {
    void load().catch((err) =>
      toast.error(err instanceof Error ? err.message : String(err)),
    );
  }, [load]);

  if (!admin) {
    return (
      <div className="settings-page">
        <SettingsHeader title="身份" description="仅团队管理员可配置域名、SSO 与 SCIM。" />
      </div>
    );
  }
  if (!sso || !scim) return <PageLoading />;

  return (
    <div className="settings-page">
      <SettingsHeader title="身份" description="验证域名、企业 SSO 与目录同步" />

      <SettingsSection
        title="验证域名"
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() => setAddDomainOpen(true)}
          >
            添加域名
          </Button>
        }
      >
        {domains.length === 0 ? (
          <p className="text-sm text-muted-foreground">暂未添加验证域名</p>
        ) : (
          <div className="space-y-2.5">
            {domains.map((row) => (
              <div
                key={row.id}
                className="space-y-2 rounded-xl bg-surface-2 p-3.5 text-sm"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium">{row.domain}</span>
                  <span className="text-xs text-muted-foreground">
                    {row.verified ? "已验证" : "未验证"} ·{" "}
                    {JOIN_MODE_LABELS[row.joinMode] ?? row.joinMode}
                  </span>
                </div>
                <p className="font-mono text-xs text-muted-foreground break-all">
                  TXT {row.txtHost} = {row.txtToken}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={async () => {
                      try {
                        await api(`/api/tenant/identity/domains/${row.id}/verify`, {
                          method: "POST",
                        });
                        await load();
                        toast.success("域名已验证");
                      } catch (err) {
                        toast.error(err instanceof Error ? err.message : String(err));
                      }
                    }}
                  >
                    验证 DNS
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={!row.verified}
                    title={row.verified ? undefined : "验证域名后可切换加入方式"}
                    onClick={async () => {
                      const next =
                        row.joinMode === "auto_join"
                          ? "sso_required"
                          : row.joinMode === "sso_required"
                            ? "invite_only"
                            : "auto_join";
                      try {
                        await api(`/api/tenant/identity/domains/${row.id}`, {
                          method: "PATCH",
                          json: { joinMode: next },
                        });
                        await load();
                      } catch (err) {
                        toast.error(err instanceof Error ? err.message : String(err));
                      }
                    }}
                  >
                    加入方式：{JOIN_MODE_LABELS[row.joinMode] ?? row.joinMode}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={async () => {
                      try {
                        await api(`/api/tenant/identity/domains/${row.id}`, {
                          method: "DELETE",
                        });
                        await load();
                      } catch (err) {
                        toast.error(err instanceof Error ? err.message : String(err));
                      }
                    }}
                  >
                    删除
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </SettingsSection>

      <SettingsSection title="SSO">
        <SettingsRow label="启用">
          <Switch
            checked={sso.enabled}
            onCheckedChange={(enabled) => setSso({ ...sso, enabled })}
          />
        </SettingsRow>
        <SettingsRow label="协议">
          <div className="flex gap-2">
            <Button
              size="sm"
              variant={sso.protocol === "oidc" ? "default" : "outline"}
              onClick={() => setSso({ ...sso, protocol: "oidc" })}
            >
              OIDC
            </Button>
            <Button
              size="sm"
              variant={sso.protocol === "saml" ? "default" : "outline"}
              onClick={() => setSso({ ...sso, protocol: "saml" })}
            >
              SAML
            </Button>
          </div>
        </SettingsRow>
        {sso.protocol === "oidc" ? (
          <>
            <SettingsRow label="Issuer">
              <Input
                value={sso.issuer}
                onChange={(e) => setSso({ ...sso, issuer: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow label="Client ID">
              <Input
                value={sso.clientId}
                onChange={(e) => setSso({ ...sso, clientId: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow label="Client Secret">
              <Input
                type="password"
                placeholder={sso.hasClientSecret ? "已配置" : ""}
                value={clientSecret}
                onChange={(e) => setClientSecret(e.target.value)}
              />
            </SettingsRow>
            <p className="text-xs text-muted-foreground">回调 {sso.redirectUri}</p>
          </>
        ) : (
          <>
            <SettingsRow label="IdP SSO URL">
              <Input
                value={sso.idpSsoUrl ?? ""}
                onChange={(e) => setSso({ ...sso, idpSsoUrl: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow label="IdP 证书">
              <Input
                value={idpCert}
                onChange={(e) => setIdpCert(e.target.value)}
                placeholder="已配置则留空"
              />
            </SettingsRow>
            <p className="text-xs text-muted-foreground">
              ACS {sso.acsUrl}
              <br />
              Entity ID {sso.spEntityId}
            </p>
          </>
        )}
        <SettingsRow label="自动开通">
          <Switch
            checked={sso.jitEnabled}
            onCheckedChange={(jitEnabled) => setSso({ ...sso, jitEnabled })}
          />
        </SettingsRow>
        <SettingsRow label="强制 SSO">
          <Switch
            checked={sso.enforceSso}
            onCheckedChange={(enforceSso) => setSso({ ...sso, enforceSso })}
          />
        </SettingsRow>
        <SettingsRow label="默认角色">
          <div className="flex gap-2">
            <Button
              size="sm"
              variant={sso.defaultRole === "member" ? "default" : "outline"}
              onClick={() => setSso({ ...sso, defaultRole: "member" })}
            >
              成员
            </Button>
            <Button
              size="sm"
              variant={sso.defaultRole === "admin" ? "default" : "outline"}
              onClick={() => setSso({ ...sso, defaultRole: "admin" })}
            >
              管理员
            </Button>
          </div>
        </SettingsRow>
        {sso.protocol === "saml" && sso.metadataUrl ? (
          <p className="text-xs text-muted-foreground">
            <a
              href={sso.metadataUrl}
              className="underline"
              target="_blank"
              rel="noreferrer"
            >
              下载 SP metadata
            </a>
          </p>
        ) : null}
        <Button
          size="sm"
          onClick={async () => {
            try {
              const res = await api<{ sso: Sso }>("/api/tenant/identity/sso", {
                method: "PUT",
                json: {
                  ...sso,
                  clientSecret: clientSecret || undefined,
                  idpCertificate: idpCert || undefined,
                },
              });
              setSso(res.sso);
              setClientSecret("");
              setIdpCert("");
              toast.success("已保存");
            } catch (err) {
              toast.error(err instanceof Error ? err.message : String(err));
            }
          }}
        >
          保存 SSO
        </Button>
      </SettingsSection>

      <SettingsSection
        title="SCIM"
        action={
          <Button
            size="sm"
            variant="outline"
            disabled={generatingToken}
            onClick={() => void handleGenerateScimToken()}
          >
            {generatingToken ? <Loader2 className="size-3.5 animate-spin" /> : null}
            生成令牌
          </Button>
        }
      >
        <p className="font-mono text-xs text-muted-foreground break-all">
          端点 {scim.endpoint}
        </p>
        {scim.tokens.length === 0 ? (
          <p className="text-sm text-muted-foreground">暂无 SCIM 访问令牌</p>
        ) : (
          <div className="divide-y divide-border/60">
            {scim.tokens.map((row) => (
              <div
                key={row.id}
                className="flex items-center justify-between py-2 text-sm first:pt-0 last:pb-0"
              >
                <span>
                  {row.name} · <code className="font-mono text-xs">{row.tokenPrefix}…</code>
                </span>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={async () => {
                    try {
                      await api(`/api/tenant/identity/scim/tokens/${row.id}`, {
                        method: "DELETE",
                      });
                      await load();
                      toast.success("已吊销令牌");
                    } catch (err) {
                      toast.error(err instanceof Error ? err.message : String(err));
                    }
                  }}
                >
                  吊销
                </Button>
              </div>
            ))}
          </div>
        )}
      </SettingsSection>

      <SettingsSection
        title="两步验证策略"
        description="控制在登录时是否强制成员完成两步验证。"
      >
        <div className="space-y-2">
          {MFA_OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              onClick={() => void updateMfaPolicy(option.value)}
              className={cn(
                "w-full rounded-xl px-3.5 py-2.5 text-left transition-colors",
                mfaPolicy === option.value
                  ? "bg-selected/50 text-foreground"
                  : "bg-surface-2 hover:bg-hover",
              )}
            >
              <div className="text-sm font-medium">{option.label}</div>
              <div className="mt-0.5 text-xs text-muted-foreground">
                {option.description}
              </div>
            </button>
          ))}
        </div>
      </SettingsSection>

      <Dialog
        open={addDomainOpen}
        onOpenChange={(open) => {
          if (!addingDomain) {
            setAddDomainOpen(open);
            if (!open) setNewDomain("");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>添加验证域名</DialogTitle>
            <DialogDescription className="sr-only">
              输入要绑定并验证的企业域名
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-1.5">
            <Label htmlFor="identity-new-domain">域名</Label>
            <Input
              id="identity-new-domain"
              placeholder="example.com"
              value={newDomain}
              onChange={(e) => setNewDomain(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && newDomain.trim() && !addingDomain) {
                  void handleAddDomain();
                }
              }}
            />
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={addingDomain}
              onClick={() => setAddDomainOpen(false)}
            >
              取消
            </Button>
            <Button
              disabled={addingDomain || !newDomain.trim()}
              onClick={() => void handleAddDomain()}
            >
              {addingDomain ? <Loader2 className="size-3.5 animate-spin" /> : null}
              添加
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(newToken)}
        onOpenChange={(open) => {
          if (!open) {
            setNewToken(null);
            setTokenCopied(false);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>SCIM 访问令牌已生成</DialogTitle>
            <DialogDescription>
              此令牌仅显示一次，关闭后无法再次查看完整内容，请立即复制保存。
            </DialogDescription>
          </DialogHeader>

          <div className="rounded-xl bg-surface-2 p-3.5 font-mono text-xs break-all select-all">
            {newToken}
          </div>

          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setNewToken(null);
                setTokenCopied(false);
              }}
            >
              取消
            </Button>
            <Button onClick={() => void handleCopyScimToken()}>
              {tokenCopied ? (
                <Check className="size-3.5" />
              ) : (
                <Copy className="size-3.5" />
              )}
              {tokenCopied ? "已复制" : "复制令牌"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
