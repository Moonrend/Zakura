"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { Eye, EyeOff } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { describeUserAgent, formatWhen } from "@/lib/device-from-ua";
import { errMessage, quietLinkClass } from "@/components/account/code-field";
import { EmailMfaDisableDialog, EmailMfaEnrollDialog, MfaDisableConfirmDialog } from "@/components/account/mfa-email-dialogs";
import { PasskeyRows } from "@/components/account/passkey-manager";
import { RecoveryRotateDialog, TotpDisableDialog, TotpSetupDialog } from "@/components/account/totp-dialogs";
import {
  PageHeader,
  PageShell,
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
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";
import { useSaveStatus } from "@/hooks/use-save-status";

type Me = {
  user: {
    id: string;
    email: string;
    // The server omits it when false.
    hasPassword?: boolean;
  };
};

type Mfa = {
  totp: boolean;
  webauthn: boolean;
  email: boolean;
  enabled: boolean;
  methods: string[];
  credentials: Array<{ id: string; name: string | null; createdAt: string }>;
  policy: string;
  required: boolean;
  totpEnabledAt: string | null;
  emailMfaEnabledAt: string | null;
  recoveryRemaining: number;
  recoveryTotal: number;
};

type SessionRow = {
  id: string;
  userAgent: string | null;
  ip: string | null;
  createdAt: string;
  lastSeenAt?: string | null;
  current: boolean;
};

type OAuthIdentity = {
  id: string;
  provider: string;
  providerUserId: string;
  email: string | null;
  name: string | null;
  createdAt: string;
};

// The server accepts 8 on change but asks 10 when a password is set by email;
// one rule for both keeps the message honest.
const PASSWORD_MIN = 10;
const PASSWORD_MAX_BYTES = 72;

function providerLabel(provider: string) {
  if (provider === "github") return "GitHub";
  if (provider === "google") return "Google";
  if (provider === "microsoft") return "Microsoft";
  return provider ? provider.charAt(0).toUpperCase() + provider.slice(1) : provider;
}

function deviceName(ua: string | null) {
  const { os, browser } = describeUserAgent(ua);
  if (os && browser) return `${browser}（${os}）`;
  return browser || os || "未知设备";
}


export default function SecuritySettingsPage() {
  const { confirm } = useConfirmDialog();
  const save = useSaveStatus();
  const [me, setMe] = useState<Me | null>(null);
  const [mfa, setMfa] = useState<Mfa | null>(null);
  const [sessions, setSessions] = useState<SessionRow[]>([]);
  const [identities, setIdentities] = useState<OAuthIdentity[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [totpSetup, setTotpSetup] = useState(false);
  // Set when the 两步验证 switch was turned on with no method yet: finishing
  // the authenticator setup then turns 两步验证 on.
  const enableAfterSetup = useRef(false);
  const [totpDisable, setTotpDisable] = useState(false);
  const [recoveryRotate, setRecoveryRotate] = useState(false);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [emailEnrollOpen, setEmailEnrollOpen] = useState(false);
  const [emailDisableOpen, setEmailDisableOpen] = useState(false);
  const [mfaDisableOpen, setMfaDisableOpen] = useState(false);
  const [revoking, setRevoking] = useState<string | null>(null);

  const load = useCallback(async () => {
    const [meRes, mfaRes, sessRes, identitiesRes] = await Promise.all([
      api<Me>("/api/me", { cacheTtlMs: false }),
      api<Mfa>("/api/me/mfa", { cacheTtlMs: false }),
      api<{ sessions: SessionRow[] }>("/api/me/sessions", { cacheTtlMs: false }),
      api<{ identities: OAuthIdentity[] }>("/api/me/oauth-identities", { cacheTtlMs: false }),
    ]);
    setMe(meRes);
    setMfa(mfaRes);
    setSessions(sessRes.sessions);
    setIdentities(identitiesRes.identities);
    setLoadError(null);
  }, []);

  const initialLoad = useCallback(() => {
    setLoadError(null);
    void load().catch((err) => setLoadError(errMessage(err)));
  }, [load]);
  useEffect(initialLoad, [initialLoad]);

  /** Every change re-reads the server, so no row shows a state it no longer has. */
  const reload = useCallback(() => load().catch((err) => void toast.error(errMessage(err))), [load]);

  if (loadError && (!me || !mfa)) {
    return (
      <PageShell width="narrow">
        <PageHeader title="登录与安全" />
        <SettingsLoadError label="登录与安全" error={loadError} onRetry={initialLoad} />
      </PageShell>
    );
  }
  if (!me || !mfa) return <PageLoading />;

  const hasPassword = me.user.hasPassword === true;
  const passkeys = mfa.credentials.length;
  const methodCount = Number(mfa.totp) + Number(mfa.email) + Number(passkeys > 0);
  const mfaOn = mfa.enabled || mfa.required;
  const onlyMethod = (method: "totp" | "email") =>
    mfa.enabled && methodCount === 1 && (method === "totp" ? mfa.totp : mfa.email);

  function openTotpSetup(thenEnable: boolean) {
    enableAfterSetup.current = thenEnable;
    setTotpSetup(true);
  }

  function toggleMfa() {
    if (!mfa || mfa.required) return;
    if (mfa.enabled) {
      setMfaDisableOpen(true);
      return;
    }
    if (methodCount === 0) {
      openTotpSetup(true);
      return;
    }
    void save.run(async () => {
      try {
        await api("/api/me/mfa/enabled", { method: "PUT", json: { enabled: true } });
      } finally {
        await reload();
      }
    });
  }

  function afterTotpSetup() {
    if (enableAfterSetup.current) {
      enableAfterSetup.current = false;
      void save.run(async () => {
        try {
          await api("/api/me/mfa/enabled", { method: "PUT", json: { enabled: true } });
        } finally {
          await reload();
        }
      });
    } else {
      void reload();
    }
  }

  async function unlinkIdentity(identity: OAuthIdentity) {
    const label = providerLabel(identity.provider);
    const ok = await confirm({
      title: `解除与 ${label} 的连接？`,
      description: `解除后不能再用 ${label} 登录这个账号。`,
      confirmLabel: "解除连接",
    });
    if (!ok) return;
    try {
      await api(`/api/me/oauth-identities/${identity.id}`, { method: "DELETE" });
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      await reload();
    }
  }

  async function revokeSession(id: string) {
    setRevoking(id);
    try {
      await api(`/api/me/sessions/${id}`, { method: "DELETE" });
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      await reload();
      setRevoking(null);
    }
  }

  async function revokeOtherSessions() {
    const ok = await confirm({
      title: "登出其他设备？",
      description: "其他设备上的登录和已授权应用的访问会立刻失效，这台设备保持登录。",
      confirmLabel: "登出其他设备",
    });
    if (!ok) return;
    try {
      await api("/api/me/sessions/revoke-others", { method: "POST" });
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      await reload();
    }
  }

  // A linked account is the last way in when there is no password, no passkey
  // and no other linked account. The server refuses too; say why up front.
  const lastSignIn = !hasPassword && passkeys === 0 && identities.length === 1;
  const otherSessions = sessions.some((row) => !row.current);

  const mfaDescription = mfa.required
    ? methodCount === 0
      ? "团队要求开启。下次登录时会让你先设置验证器。"
      : "团队要求开启，不能关闭。"
    : mfa.enabled
      ? methodCount === 0
        ? "已开启，但还没有验证方式，登录时不会要求验证。请设置下面的一种方式。"
        : "已开启。登录时除了密码，还要用下面的一种方式确认。"
      : methodCount === 0
        ? "登录时除了密码，再确认一次。打开后先设置验证器。"
        : "登录时除了密码，再用验证器、邮箱验证码或通行密钥确认一次。";

  const policyLock = "团队要求两步验证，不能关闭。";

  return (
    <PageShell width="narrow">
      <PageHeader
        title="登录与安全"
        description="你登录这个账号的方式、两步验证，以及已经登录的设备。"
        actions={<SettingsSaveIndicator status={save.status} error={save.error} />}
      />

      <SettingsSection title="登录方式">
        <SettingsRow
          label="密码"
          description={
            hasPassword
              ? "更改后，其他设备上的登录和已授权应用都需要重新登录。"
              : "这个账号还没有密码。设置时会先给你的邮箱发一封确认邮件。"
          }
        >
          {hasPassword ? (
            <Button size="compact" variant="secondary" onClick={() => setPasswordOpen(true)}>
              更改密码
            </Button>
          ) : (
            <Button
              size="compact"
              variant="secondary"
              render={<Link href={`/forgot-password?email=${encodeURIComponent(me.user.email)}&set=1`} />}
            >
              设置密码
            </Button>
          )}
        </SettingsRow>

        {identities.length ? (
          identities.map((identity) => (
            <SettingsRow
              key={identity.id}
              label={providerLabel(identity.provider)}
              description={
                lastSignIn
                  ? "这是你唯一的登录方式。先设置密码或添加通行密钥，才能解除连接。"
                  : identity.email || identity.name
                    ? `已连接 ${identity.email || identity.name}`
                    : "已连接"
              }
            >
              <Button
                size="compact"
                variant="secondary"
                disabled={lastSignIn}
                onClick={() => void unlinkIdentity(identity)}
              >
                解除连接
              </Button>
            </SettingsRow>
          ))
        ) : (
          <SettingsRow label="第三方账号" description="还没有连接第三方账号。" />
        )}

        <PasskeyRows
          credentials={mfa.credentials}
          context={{ hasPassword, identityCount: identities.length, totp: mfa.totp, email: mfa.email, mfaOn }}
          onChanged={reload}
        />
      </SettingsSection>

      <SettingsSection title="两步验证">
        <SettingsRow label="两步验证" description={mfaDescription}>
          <Switch
            label="两步验证"
            className={switchLabelHidden}
            checked={mfaOn}
            disabled={mfa.required || save.status === "saving"}
            onToggle={toggleMfa}
          />
        </SettingsRow>

        <SettingsRow
          label="验证器应用"
          description={
            mfa.totp
              ? mfa.required
                ? `已启用${mfa.totpEnabledAt ? `，设置于 ${formatWhen(mfa.totpEnabledAt)}` : ""}。${policyLock}`
                : onlyMethod("totp")
                  ? "已启用。这是唯一的验证方式，要关闭它，先关闭两步验证或添加其他方式。"
                  : `已启用${mfa.totpEnabledAt ? `，设置于 ${formatWhen(mfa.totpEnabledAt)}` : ""}。`
              : "用手机或密码管理器里的验证器生成 6 位数字。"
          }
        >
          {mfa.totp ? (
            <>
              <Button size="compact" variant="secondary" onClick={() => openTotpSetup(false)}>
                更换
              </Button>
              <Button
                size="compact"
                variant="ghost"
                disabled={mfa.required || onlyMethod("totp")}
                onClick={() => setTotpDisable(true)}
              >
                关闭
              </Button>
            </>
          ) : (
            <Button size="compact" variant="secondary" onClick={() => openTotpSetup(false)}>
              设置验证器
            </Button>
          )}
        </SettingsRow>

        <SettingsRow
          label="邮箱验证码"
          description={
            mfa.email
              ? mfa.required
                ? `已启用。${policyLock}`
                : onlyMethod("email")
                  ? "已启用。这是唯一的验证方式，要关闭它，先关闭两步验证或添加其他方式。"
                  : "已启用。登录时把 6 位验证码发到你的邮箱。"
              : "登录时把 6 位验证码发到你的邮箱。"
          }
        >
          {mfa.email ? (
            <Button
              size="compact"
              variant="ghost"
              disabled={mfa.required || onlyMethod("email")}
              onClick={() => setEmailDisableOpen(true)}
            >
              关闭
            </Button>
          ) : (
            <Button size="compact" variant="secondary" onClick={() => setEmailEnrollOpen(true)}>
              启用邮箱验证码
            </Button>
          )}
        </SettingsRow>

        {mfa.totp ? (
          <SettingsRow
            label="恢复码"
            description={`验证器不在身边时，用一个恢复码登录。还剩 ${mfa.recoveryRemaining} 个，共 ${mfa.recoveryTotal || 10} 个。`}
          >
            <Button size="compact" variant="secondary" onClick={() => setRecoveryRotate(true)}>
              重新生成
            </Button>
          </SettingsRow>
        ) : null}
      </SettingsSection>

      <SettingsSection
        title="登录会话"
        description="登录着这个账号的设备。"
        action={
          otherSessions ? (
            <Button size="compact" variant="secondary" onClick={() => void revokeOtherSessions()}>
              登出其他设备
            </Button>
          ) : null
        }
      >
        {sessions.map((row) => (
          <SettingsRow
            key={row.id}
            label={deviceName(row.userAgent)}
            description={`${row.ip ? `${row.ip}，` : ""}最近活跃于 ${formatWhen(row.lastSeenAt || row.createdAt)}`}
          >
            {row.current ? (
              <span className="text-caption text-muted-foreground">这台设备</span>
            ) : (
              <Button
                size="compact"
                variant="ghost"
                loading={revoking === row.id}
                onClick={() => void revokeSession(row.id)}
              >
                登出
              </Button>
            )}
          </SettingsRow>
        ))}
      </SettingsSection>

      <TotpSetupDialog
        open={totpSetup}
        onOpenChange={setTotpSetup}
        onDone={afterTotpSetup}
        replacing={mfa.totp}
      />
      <TotpDisableDialog open={totpDisable} onOpenChange={setTotpDisable} onDone={() => void reload()} />
      <RecoveryRotateDialog open={recoveryRotate} onOpenChange={setRecoveryRotate} onDone={() => void reload()} />
      <EmailMfaEnrollDialog open={emailEnrollOpen} onOpenChange={setEmailEnrollOpen} onDone={() => void reload()} />
      <EmailMfaDisableDialog
        open={emailDisableOpen}
        onOpenChange={setEmailDisableOpen}
        onDone={() => void reload()}
        hasTotp={mfa.totp}
      />
      <MfaDisableConfirmDialog
        open={mfaDisableOpen}
        onOpenChange={setMfaDisableOpen}
        onDone={() => void reload()}
        hasTotp={mfa.totp}
        hasEmail={mfa.email}
        hasPassword={hasPassword}
      />
      <PasswordDialog open={passwordOpen} onOpenChange={setPasswordOpen} onDone={() => void reload()} />
    </PageShell>
  );
}

function PasswordDialog({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
      setShow(false);
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (busy || !currentPassword || !newPassword) return;
    if (newPassword.length < PASSWORD_MIN) {
      setError(`新密码至少 ${PASSWORD_MIN} 位`);
      return;
    }
    if (new TextEncoder().encode(newPassword).length > PASSWORD_MAX_BYTES) {
      setError("新密码太长，最多 72 个英文字符");
      return;
    }
    if (newPassword !== confirmPassword) {
      setError("两次输入的新密码不一致");
      return;
    }
    if (newPassword === currentPassword) {
      setError("新密码和当前密码相同");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/password", { method: "POST", json: { currentPassword, newPassword } });
      onOpenChange(false);
      onDone();
      toast.success("密码已更改，其他设备需要重新登录");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const type = show ? "text" : "password";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>更改密码</DialogTitle>
            <DialogDescription>改完之后，除这台设备外的登录和已授权应用都要重新登录。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="pw-current">当前密码</FieldLabel>
              <Input
                id="pw-current"
                type={type}
                autoComplete="current-password"
                autoFocus
                value={currentPassword}
                onChange={(e) => setCurrentPassword(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="pw-new">新密码</FieldLabel>
              <Input
                id="pw-new"
                type={type}
                autoComplete="new-password"
                minLength={PASSWORD_MIN}
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
              />
              <FieldDescription>至少 {PASSWORD_MIN} 位。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="pw-confirm">再输入一次新密码</FieldLabel>
              <Input
                id="pw-confirm"
                type={type}
                autoComplete="new-password"
                value={confirmPassword}
                onChange={(e) => setConfirmPassword(e.target.value)}
              />
            </Field>
            <button
              type="button"
              className={quietLinkClass}
              aria-pressed={show}
              onClick={() => setShow((v) => !v)}
            >
              {show ? <EyeOff aria-hidden className="size-3.5" /> : <Eye aria-hidden className="size-3.5" />}
              {show ? "隐藏密码" : "显示密码"}
            </button>
          </div>
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!currentPassword || !newPassword}>
              更改密码
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
