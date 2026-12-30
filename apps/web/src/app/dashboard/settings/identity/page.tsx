"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { usePermissions } from "@/hooks/use-permissions";
import {
  EmptyState,
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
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
import { InputCopy } from "@/components/ui/input-copy";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip } from "@/components/ui/tooltip";
import { useSaveStatus } from "@/hooks/use-save-status";

const MFA_OPTIONS: Array<{ value: string; label: string }> = [
  { value: "optional", label: "成员自选" },
  { value: "admins", label: "所有者和管理员必须启用" },
  { value: "all", label: "全员必须启用" },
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

type SsoDraft = Pick<Sso, "protocol" | "issuer" | "clientId"> & { idpSsoUrl: string };
type SsoFlag = "enabled" | "jitEnabled" | "enforceSso" | "defaultRole";

type Scim = {
  endpoint: string;
  tokens: Array<{ id: string; name: string; tokenPrefix: string }>;
};

const PROTOCOLS = [
  { value: "oidc", label: "OIDC" },
  { value: "saml", label: "SAML" },
] as const;

const DEFAULT_ROLES = [
  { value: "member", label: "成员" },
  { value: "admin", label: "管理员" },
] as const;

function errMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

function draftOf(sso: Sso): SsoDraft {
  return { protocol: sso.protocol, issuer: sso.issuer, clientId: sso.clientId, idpSsoUrl: sso.idpSsoUrl ?? "" };
}


export default function IdentitySettingsPage() {
  const { confirm } = useConfirmDialog();
  const save = useSaveStatus();
  // Login and security policy stay with owners and admins.
  const admin = usePermissions().isTeamAdmin;
  const [domains, setDomains] = useState<Domain[]>([]);
  const [sso, setSso] = useState<Sso | null>(null);
  const ssoRef = useRef<Sso | null>(null);
  const [draft, setDraft] = useState<SsoDraft | null>(null);
  const [scim, setScim] = useState<Scim | null>(null);
  const [addDomainOpen, setAddDomainOpen] = useState(false);
  const [clientSecret, setClientSecret] = useState("");
  const [idpCert, setIdpCert] = useState("");
  const [savingSso, setSavingSso] = useState(false);
  const [newToken, setNewToken] = useState<string | null>(null);
  const [generatingToken, setGeneratingToken] = useState(false);
  const [mfaPolicy, setMfaPolicy] = useState<string>("");
  const [verifying, setVerifying] = useState<string | null>(null);
  const [domainErrors, setDomainErrors] = useState<Record<string, string>>({});

  function applySso(next: Sso) {
    ssoRef.current = next;
    setSso(next);
  }

  const load = useCallback(async () => {
    if (!admin) return;
    const [d, s, c, m] = await Promise.all([
      api<{ domains: Domain[] }>("/api/tenant/identity/domains"),
      api<{ sso: Sso }>("/api/tenant/identity/sso"),
      api<Scim>("/api/tenant/identity/scim"),
      api<{ policy: string }>("/api/tenant/identity/mfa"),
    ]);
    setDomains(d.domains);
    ssoRef.current = s.sso;
    setSso(s.sso);
    setDraft((current) => current ?? draftOf(s.sso));
    setScim(c);
    setMfaPolicy(m.policy);
  }, [admin]);

  const [loadError, setLoadError] = useState<string | null>(null);
  const reload = useCallback(() => {
    setLoadError(null);
    void load().catch((err) => setLoadError(errMessage(err)));
  }, [load]);
  useEffect(reload, [reload]);

  function updateMfaPolicy(policy: string) {
    const prev = mfaPolicy;
    setMfaPolicy(policy);
    void save.run(async () => {
      try {
        await api("/api/tenant/identity/mfa", { method: "PUT", json: { policy } });
      } catch (err) {
        setMfaPolicy(prev);
        throw err;
      }
    });
  }

  function updateSsoFlag<K extends SsoFlag>(key: K, value: Sso[K]) {
    const prev = ssoRef.current;
    if (!prev) return;
    const next = { ...prev, [key]: value };
    applySso(next);
    void save.run(async () => {
      try {
        const res = await api<{ sso: Sso }>("/api/tenant/identity/sso", { method: "PUT", json: next });
        applySso(res.sso);
      } catch (err) {
        if (ssoRef.current === next) applySso(prev);
        throw err;
      }
    });
  }

  async function saveSsoConnection() {
    const current = ssoRef.current;
    if (!current || !draft) return;
    setSavingSso(true);
    try {
      const res = await api<{ sso: Sso }>("/api/tenant/identity/sso", {
        method: "PUT",
        json: {
          ...current,
          ...draft,
          clientSecret: clientSecret || undefined,
          idpCertificate: idpCert || undefined,
        },
      });
      applySso(res.sso);
      setDraft(draftOf(res.sso));
      setClientSecret("");
      setIdpCert("");
      toast.success("SSO 连接已保存");
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setSavingSso(false);
    }
  }

  function setJoinMode(row: Domain, joinMode: string) {
    void save.run(async () => {
      await api(`/api/tenant/identity/domains/${row.id}`, {
        method: "PATCH",
        json: { joinMode },
      });
      await load();
    });
  }

  async function verifyDomain(row: Domain) {
    setVerifying(row.id);
    setDomainErrors(({ [row.id]: _, ...rest }) => rest);
    try {
      await api(`/api/tenant/identity/domains/${row.id}/verify`, { method: "POST" });
      await load();
    } catch (err) {
      setDomainErrors((all) => ({ ...all, [row.id]: errMessage(err) }));
    } finally {
      setVerifying(null);
    }
  }

  async function deleteDomain(row: Domain) {
    if (!(await confirm({ title: `删除域名 ${row.domain}？`, description: "删除后，该域名的加入规则将失效。", confirmLabel: "删除" }))) return;
    try {
      await api(`/api/tenant/identity/domains/${row.id}`, { method: "DELETE" });
      await load();
    } catch (err) {
      toast.error(errMessage(err));
    }
  }

  async function generateScimToken() {
    setGeneratingToken(true);
    try {
      const res = await api<{ token: string }>("/api/tenant/identity/scim/tokens", {
        method: "POST",
        json: { name: "SCIM" },
      });
      setNewToken(res.token);
      await load();
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setGeneratingToken(false);
    }
  }

  async function revokeScimToken(row: Scim["tokens"][number]) {
    if (!(await confirm({ title: `吊销 ${row.name}？`, description: "使用此令牌的目录同步将停止。", confirmLabel: "吊销" }))) return;
    try {
      await api(`/api/tenant/identity/scim/tokens/${row.id}`, { method: "DELETE" });
      await load();
    } catch (err) {
      toast.error(errMessage(err));
    }
  }

  if (!admin) {
    return (
      <PageShell width="narrow">
        <PageHeader title="身份认证" description="仅团队管理员可配置域名、SSO 与 SCIM。" />
      </PageShell>
    );
  }
  if (loadError && (!sso || !scim)) {
    return (
      <PageShell width="narrow">
        <PageHeader title="身份认证" />
        <SettingsLoadError label="身份认证" error={loadError} onRetry={reload} />
      </PageShell>
    );
  }
  if (!sso || !scim || !draft) return <PageLoading />;

  const ssoDirty =
    draft.protocol !== sso.protocol ||
    draft.issuer !== sso.issuer ||
    draft.clientId !== sso.clientId ||
    draft.idpSsoUrl !== (sso.idpSsoUrl ?? "") ||
    Boolean(clientSecret) ||
    Boolean(idpCert);

  return (
    <PageShell width="narrow">
      <PageHeader
        title="身份认证"
        description="团队的两步验证要求、验证域名、单点登录和目录同步。"
        actions={<SettingsSaveIndicator status={save.status} error={save.error} />}
      />

      <SettingsSection title="两步验证">
        <SettingsRow label="要求启用" description="哪些成员必须开启两步验证才能使用团队。">
          <Select value={mfaPolicy} onValueChange={updateMfaPolicy}>
            <SelectTrigger className="w-56" aria-label="两步验证要求" placeholder="选择要求" />
            <SelectContent>
              {MFA_OPTIONS.map((option, index) => (
                <SelectItem key={option.value} index={index} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection
        title="验证域名"
        description="验证后，用这个域名邮箱登录的人可以自动加入团队，或者必须走 SSO。"
        action={
          <Button size="compact" variant="secondary" leadingIcon={Plus} onClick={() => setAddDomainOpen(true)}>
            添加域名
          </Button>
        }
      >
        {domains.length === 0 ? (
          <EmptyState className="px-0 py-3" title="还没有验证域名" description="添加公司的邮箱域名，然后在 DNS 里加一条 TXT 记录完成验证。" />
        ) : (
          domains.map((row) => {
            const removeButton = (
              <Tooltip content="删除域名">
                <Button
                  size="icon-compact"
                  variant="ghost"
                  aria-label={`删除域名 ${row.domain}`}
                  onClick={() => void deleteDomain(row)}
                >
                  <Trash2 />
                </Button>
              </Tooltip>
            );
            if (row.verified) {
              return (
                <SettingsRow key={row.id} label={row.domain} description="已验证。用这个域名邮箱登录的人怎样加入团队。">
                  <Select value={row.joinMode} onValueChange={(value) => setJoinMode(row, value)}>
                    <SelectTrigger className="w-36" aria-label={`${row.domain} 的加入方式`} />
                    <SelectContent>
                      {[
                        ...(Object.hasOwn(JOIN_MODE_LABELS, row.joinMode) ? [] : [[row.joinMode, "未知"] as const]),
                        ...Object.entries(JOIN_MODE_LABELS),
                      ].map(([value, label], index) => (
                        <SelectItem key={value} index={index} value={value}>
                          {label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {removeButton}
                </SettingsRow>
              );
            }
            return (
              <SettingsRow
                key={row.id}
                label={row.domain}
                description="未验证。在域名的 DNS 里添加下面这条 TXT 记录，然后点验证。DNS 生效可能需要几分钟。"
                stacked
              >
                <div className="grid w-full gap-2 sm:grid-cols-2">
                  <InputCopy label="主机" value={row.txtHost} />
                  <InputCopy label="值" value={row.txtToken} />
                </div>
                <Button
                  size="compact"
                  variant="secondary"
                  loading={verifying === row.id}
                  onClick={() => void verifyDomain(row)}
                >
                  验证
                </Button>
                {removeButton}
                {domainErrors[row.id] ? (
                  <p role="alert" className="w-full text-caption text-destructive">{domainErrors[row.id]}</p>
                ) : null}
              </SettingsRow>
            );
          })
        )}
      </SettingsSection>

      <SettingsSection title="单点登录（SSO）" description="让成员用公司的身份提供商登录。">
        <SettingsRow label="启用 SSO" description="开启后，登录页会为团队邮箱显示 SSO 登录。">
          <Switch
            label="启用 SSO"
            className={switchLabelHidden}
            checked={sso.enabled}
            onToggle={() => updateSsoFlag("enabled", !sso.enabled)}
          />
        </SettingsRow>
        <SettingsRow label="强制 SSO" description="开启后，成员只能通过 SSO 登录。">
          <Switch
            label="强制 SSO"
            className={switchLabelHidden}
            checked={sso.enforceSso}
            onToggle={() => updateSsoFlag("enforceSso", !sso.enforceSso)}
          />
        </SettingsRow>
        <SettingsRow label="首次登录自动创建账号" description="第一次用 SSO 登录的人自动成为团队成员。">
          <Switch
            label="首次登录自动创建账号"
            className={switchLabelHidden}
            checked={sso.jitEnabled}
            onToggle={() => updateSsoFlag("jitEnabled", !sso.jitEnabled)}
          />
        </SettingsRow>
        <SettingsRow label="默认角色" description="自动创建的账号获得的角色。">
          <Select value={sso.defaultRole} onValueChange={(value) => updateSsoFlag("defaultRole", value)}>
            <SelectTrigger className="w-36" aria-label="默认角色" />
            <SelectContent>
              {DEFAULT_ROLES.map((role, index) => (
                <SelectItem key={role.value} index={index} value={role.value}>
                  {role.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="SSO 连接" description="身份提供商的配置，改完后点保存。">
        <SettingsRow label="协议">
          <Select
            value={draft.protocol}
            onValueChange={(value) => {
              if (value === "oidc" || value === "saml") setDraft({ ...draft, protocol: value });
            }}
          >
            <SelectTrigger className="w-36" aria-label="协议" />
            <SelectContent>
              {PROTOCOLS.map((protocol, index) => (
                <SelectItem key={protocol.value} index={index} value={protocol.value}>
                  {protocol.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
        {draft.protocol === "oidc" ? (
          <>
            <SettingsRow label="Issuer" htmlFor="sso-issuer">
              <Input
                id="sso-issuer"
                className="w-72"
                value={draft.issuer}
                onChange={(e) => setDraft({ ...draft, issuer: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow label="Client ID" htmlFor="sso-client-id">
              <Input
                id="sso-client-id"
                className="w-72"
                value={draft.clientId}
                onChange={(e) => setDraft({ ...draft, clientId: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow
              label="Client Secret"
              description={sso.hasClientSecret ? "已配置。留空则不修改。" : undefined}
              htmlFor="sso-client-secret"
            >
              <Input
                id="sso-client-secret"
                className="w-72"
                type="password"
                autoComplete="off"
                placeholder={sso.hasClientSecret ? "已配置" : ""}
                value={clientSecret}
                onChange={(e) => setClientSecret(e.target.value)}
              />
            </SettingsRow>
            <SettingsRow label="回调地址" description="填到身份提供商的重定向 URI 里。">
              <InputCopy className="w-72" value={sso.redirectUri} />
            </SettingsRow>
          </>
        ) : (
          <>
            <SettingsRow label="IdP SSO URL" htmlFor="sso-idp-url">
              <Input
                id="sso-idp-url"
                className="w-72"
                value={draft.idpSsoUrl}
                onChange={(e) => setDraft({ ...draft, idpSsoUrl: e.target.value })}
              />
            </SettingsRow>
            <SettingsRow label="IdP 证书" description="PEM 格式。已配置则留空。" htmlFor="sso-idp-cert" stacked>
              <Textarea
                id="sso-idp-cert"
                className="font-mono"
                value={idpCert}
                onChange={(e) => setIdpCert(e.target.value)}
                placeholder="-----BEGIN CERTIFICATE-----"
              />
            </SettingsRow>
            <SettingsRow label="ACS 地址" description="填到身份提供商的 Assertion Consumer Service URL 里。">
              <InputCopy className="w-72" value={sso.acsUrl} />
            </SettingsRow>
            <SettingsRow label="Entity ID">
              <InputCopy className="w-72" value={sso.spEntityId} />
            </SettingsRow>
            {sso.metadataUrl ? (
              <SettingsRow label="SP metadata" description="也可以把 metadata 文件直接导入身份提供商。">
                <Button
                  size="compact"
                  variant="secondary"
                  render={<a href={sso.metadataUrl} target="_blank" rel="noreferrer" />}
                >
                  下载
                </Button>
              </SettingsRow>
            ) : null}
          </>
        )}
        <SettingsFooter>
          <Button loading={savingSso} disabled={!ssoDirty} onClick={() => void saveSsoConnection()}>
            保存
          </Button>
        </SettingsFooter>
      </SettingsSection>

      <SettingsSection
        title="目录同步（SCIM）"
        description="让身份提供商自动创建、更新和移除成员。"
        action={
          <Button size="compact" variant="secondary" loading={generatingToken} onClick={() => void generateScimToken()}>
            生成令牌
          </Button>
        }
      >
        <SettingsRow label="SCIM 端点" description="填到身份提供商的 SCIM 连接里。">
          <InputCopy className="w-72" value={scim.endpoint} />
        </SettingsRow>
        {scim.tokens.length === 0 ? (
          <SettingsRow label="访问令牌" description="还没有令牌。生成一个，和端点一起填到身份提供商里。" />
        ) : (
          scim.tokens.map((row) => (
            <SettingsRow
              key={row.id}
              label={row.name}
              description={<code className="font-mono">{row.tokenPrefix}…</code>}
            >
              <Button size="compact" variant="ghost" onClick={() => void revokeScimToken(row)}>
                吊销
              </Button>
            </SettingsRow>
          ))
        )}
      </SettingsSection>

      <AddDomainDialog open={addDomainOpen} onOpenChange={setAddDomainOpen} onAdded={load} />

      <Dialog open={Boolean(newToken)} onOpenChange={(open) => !open && setNewToken(null)}>
        <DialogContent size="sm">
          <DialogHeader>
            <DialogTitle>SCIM 访问令牌</DialogTitle>
            <DialogDescription>令牌只显示这一次，关闭后无法再查看。现在复制，填到身份提供商里。</DialogDescription>
          </DialogHeader>
          <InputCopy value={newToken ?? ""} />
          <DialogFooter>
            <Button onClick={() => setNewToken(null)}>完成</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}

function AddDomainDialog({
  open,
  onOpenChange,
  onAdded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAdded: () => Promise<void>;
}) {
  const [domain, setDomain] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setDomain("");
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    const trimmed = domain.trim();
    if (!trimmed || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api("/api/tenant/identity/domains", { method: "POST", json: { domain: trimmed } });
      onOpenChange(false);
      await onAdded();
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>添加验证域名</DialogTitle>
            <DialogDescription>添加后，按页面上的 TXT 记录完成验证。</DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="identity-new-domain">域名</FieldLabel>
            <Input
              id="identity-new-domain"
              autoFocus
              placeholder="example.com"
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
            />
          </Field>
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!domain.trim()}>
              添加域名
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
