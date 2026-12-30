"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Building2, Eye, EyeOff, Fingerprint } from "lucide-react";
import { toast } from "sonner";
import { api, setSession, type PlatformInfo, ApiError } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { isSafeExternalHttpUrl, isSafeInternalPath } from "@/lib/safe-url";
import {
  AuthDivider,
  AuthField,
  AuthFooter,
  AuthMessage,
  AuthPending,
  AuthScreen,
  authLinkClass,
  authQuietLinkClass,
  peekLoginNext,
  rememberLoginNext,
} from "@/components/auth-screen";
import { RecoveryCodesView } from "@/components/account/recovery-codes";
import { OauthProviderIcon } from "@/components/oauth-provider-icon";
import type { IconComponent } from "@/lib/icon-context";
import { QrSvg } from "@/lib/qr";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";

type OauthProvider = { id: string; name: string; enabled: boolean };
type Mode = "signin" | "register";
type Step = "email" | "password" | "mfa" | "enroll" | "recovery";
type MfaMode = "totp" | "webauthn" | "recovery" | "email";
type SsoHint = { protocol: string; tenantSlug?: string };
type Discover = {
  sso?: boolean;
  required?: boolean;
  protocol?: string;
  tenantSlug?: string;
  hasPassword?: boolean;
};

const MFA_HINT: Record<MfaMode, string> = {
  totp: "打开验证器应用，输入其中的 6 位验证码。",
  email: "输入邮箱收到的 6 位验证码。",
  recovery: "输入一个尚未使用过的恢复码。",
  webauthn: "使用这台设备上的通行密钥完成验证。",
};

const MFA_CODE_LABEL: Record<Exclude<MfaMode, "webauthn">, string> = {
  totp: "验证码",
  email: "邮箱验证码",
  recovery: "恢复码",
};

function messageOf(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

// Button takes an icon component; one per provider, made once.
const providerIcons = new Map<string, IconComponent>();
function providerIcon(id: string): IconComponent {
  let icon = providerIcons.get(id);
  if (!icon) {
    icon = function ProviderIcon() {
      return <OauthProviderIcon id={id} />;
    };
    providerIcons.set(id, icon);
  }
  return icon;
}

function PasswordInput({
  id,
  value,
  onChange,
  autoComplete,
  autoFocus,
  minLength,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  autoComplete: string;
  autoFocus?: boolean;
  minLength?: number;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div className="relative">
      <Input
        id={id}
        className="pr-10"
        type={visible ? "text" : "password"}
        autoComplete={autoComplete}
        autoFocus={autoFocus}
        minLength={minLength}
        required
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <button
        type="button"
        className="absolute inset-y-0 right-0 grid w-9 place-items-center rounded-r-[4px] text-muted-foreground transition-colors duration-150 hover:text-foreground focus-visible:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
        onClick={() => setVisible((v) => !v)}
        aria-label={visible ? "隐藏密码" : "显示密码"}
        aria-pressed={visible}
      >
        {visible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
      </button>
    </div>
  );
}

export default function LoginPage() {
  const router = useRouter();
  const [mode, setMode] = useState<Mode>("signin");
  const [step, setStep] = useState<Step>("email");
  const [loading, setLoading] = useState(false);
  const [oauthLoading, setOauthLoading] = useState<string | null>(null);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [tenantName, setTenantName] = useState("");
  const [code, setCode] = useState("");
  const [mfaTicket, setMfaTicket] = useState<string | null>(null);
  const [mfaMethods, setMfaMethods] = useState<string[]>([]);
  const [mfaMode, setMfaMode] = useState<MfaMode>("totp");
  const [ssoHint, setSsoHint] = useState<SsoHint | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [suspendNotice, setSuspendNotice] = useState<string | null>(null);
  const [registrationEnabled, setRegistrationEnabled] = useState(false);
  const [oauthProviders, setOauthProviders] = useState<OauthProvider[]>([]);
  const [passwordLoginEnabled, setPasswordLoginEnabled] = useState(true);
  const [highlightedMethod, setHighlightedMethod] = useState("auto");
  const [platformReady, setPlatformReady] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [resendIn, setResendIn] = useState(0);
  const [enrollTicket, setEnrollTicket] = useState<string | null>(null);
  const [enrollSecret, setEnrollSecret] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [pendingSession, setPendingSession] = useState<string | null>(null);
  const enrollStartedFor = useRef<string | null>(null);
  const passkeyTried = useRef(false);
  const emailSentFor = useRef<string | null>(null);
  const nextPath = useRef<string | null>(null);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    if (params.get("suspended") === "1") {
      setSuspendNotice(params.get("reason")?.trim() || "账号已被封禁");
    }
    const preset = params.get("email")?.trim();
    if (preset) setEmail(preset);
    const ticket = params.get("mfa_ticket");
    const enroll = params.get("enroll_ticket");
    const ssoError = params.get("sso_error");
    // OAuth and SSO come back here for a second factor without `next`; the
    // tab remembered it when this page first opened.
    const nextParam = params.get("next");
    if (nextParam && nextParam !== "/login" && isSafeInternalPath(nextParam)) {
      nextPath.current = nextParam;
      rememberLoginNext(nextParam);
    } else if (ticket || enroll) {
      nextPath.current = peekLoginNext();
    } else {
      rememberLoginNext(null);
    }
    if (params.get("mode") === "register") setMode("register");
    if (ticket) {
      const methodsParam = params.get("mfa_methods");
      const methods = methodsParam ? methodsParam.split(",").filter(Boolean) : [];
      startMfa(ticket, methods);
    } else if (enroll) {
      startEnrollmentStep(enroll);
    } else if (ssoError) {
      setError(`公司账号登录失败：${ssoError}`);
    }
    if (ticket || enroll || ssoError) {
      window.history.replaceState(
        null,
        "",
        nextPath.current ? `/login?next=${encodeURIComponent(nextPath.current)}` : "/login",
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    void api<PlatformInfo>("/api/platform")
      .then((p) => {
        setOauthProviders((p.oauthProviders ?? []).filter((x) => x.enabled));
        const pwd = p.passwordLoginEnabled !== false;
        setPasswordLoginEnabled(pwd);
        // The register form needs a password; the server refuses it when
        // password sign-in is off, and OAuth buttons create accounts instead.
        const canRegister = pwd && !!(p.registrationEnabled || p.edition === "saas");
        setRegistrationEnabled(canRegister);
        setHighlightedMethod(p.highlightedLoginMethod || "auto");
        if (!canRegister) {
          setMode((current) => (current === "register" ? "signin" : current));
        }
      })
      // Without platform info, password sign-in stays available and
      // registration is off.
      .catch(() => setMode((current) => (current === "register" ? "signin" : current)))
      .finally(() => setPlatformReady(true));
  }, []);

  function go(next: Step) {
    setNotice(null);
    setError(null);
    setStep(next);
  }

  function pickMfaMode(methods: string[]): MfaMode {
    if (methods.includes("webauthn")) return "webauthn";
    if (methods.includes("email") && !methods.includes("totp")) return "email";
    return "totp";
  }

  function startMfa(ticket: string, methods: string[]) {
    setMfaTicket(ticket);
    setMfaMethods(methods);
    setMfaMode(pickMfaMode(methods));
    setCode("");
    setResendIn(0);
    passkeyTried.current = false;
    emailSentFor.current = null;
    go("mfa");
  }

  function startEnrollmentStep(ticket: string) {
    setEnrollTicket(ticket);
    setEnrollSecret(null);
    setCode("");
    enrollStartedFor.current = null;
    go("enroll");
  }

  function switchMfaMode(next: MfaMode) {
    if (next === "webauthn") passkeyTried.current = false;
    setError(null);
    setNotice(null);
    setCode("");
    setMfaMode(next);
  }

  function backToEmail() {
    setPassword("");
    setCode("");
    setMfaTicket(null);
    setEnrollTicket(null);
    setEnrollSecret(null);
    setResendIn(0);
    setSsoHint(null);
    go("email");
  }

  /** The page to open after any successful sign-in: `next` if it was given. */
  function leaveTo(fallback: string) {
    const next = nextPath.current;
    rememberLoginNext(null);
    router.push(next ?? fallback);
  }

  function switchMode(next: Mode) {
    setMode(next);
    setStep("email");
    setNotice(null);
    setError(null);
    setPassword("");
    setCode("");
    setMfaTicket(null);
    setSsoHint(null);
  }

  async function finishLogin(session: string) {
    setSession(session);
    if (nextPath.current) {
      leaveTo(nextPath.current);
      return;
    }
    const current = await api<{
      onboardingCompleted?: boolean;
      onboardingSteps?: Record<string, unknown> | string;
    }>("/api/tenant/current");
    leaveTo(
      current.onboardingCompleted === false
        ? "/onboarding"
        : defaultChatHref(current.onboardingSteps),
    );
  }

  async function startSso(hint: SsoHint) {
    setOauthLoading("sso");
    setError(null);
    try {
      const res = await api<{ authorizeUrl: string }>(`/api/auth/sso/${encodeURIComponent(hint.protocol)}/start`, {
        method: "POST",
        json: { email, tenantSlug: hint.tenantSlug },
      });
      if (!isSafeExternalHttpUrl(res.authorizeUrl)) {
        throw new Error("无效的 SSO 跳转地址");
      }
      window.location.href = res.authorizeUrl;
    } catch (err) {
      setError(messageOf(err));
      setOauthLoading(null);
    }
  }

  async function continueFromEmail() {
    const trimmed = email.trim();
    if (!trimmed) return;
    setLoading(true);
    setNotice(null);
    setError(null);
    try {
      const found = await api<Discover>("/api/auth/sso/discover", {
        method: "POST",
        json: { email: trimmed },
      });
      const hint = found.sso && found.protocol
        ? { protocol: found.protocol, tenantSlug: found.tenantSlug }
        : null;
      setSsoHint(hint);

      if (found.required && hint) {
        await startSso(hint);
        return;
      }
      if (found.required && !hint) {
        setNotice("该邮箱需通过公司 SSO 登录，请联系管理员完成配置。");
        return;
      }
      if (hint && !passwordLoginEnabled) {
        await startSso(hint);
        return;
      }
      if (!passwordLoginEnabled && !hint) {
        setNotice(oauthProviders.length ? "该邮箱不支持密码登录，请选择其他方式。" : "当前没有可用的登录方式，请联系管理员。");
        return;
      }
      if (found.hasPassword === false) {
        router.push(`/forgot-password?email=${encodeURIComponent(trimmed)}&set=1`);
        return;
      }
      go("password");
    } catch {
      if (passwordLoginEnabled) go("password");
      else setError("无法确认登录方式，请稍后重试。");
    } finally {
      setLoading(false);
    }
  }

  async function submitPassword() {
    setLoading(true);
    setError(null);
    try {
      const res = await api<{
        session?: string;
        mfaRequired?: boolean;
        mfaTicket?: string;
        methods?: string[];
        mfaEnrollmentRequired?: boolean;
        mfaEnrollmentTicket?: string;
      }>("/api/auth/login", { method: "POST", json: { email, password } });
      if (res.mfaRequired && res.mfaTicket) {
        startMfa(res.mfaTicket, res.methods ?? []);
        setLoading(false);
        return;
      }
      if (res.mfaEnrollmentRequired && res.mfaEnrollmentTicket) {
        startEnrollmentStep(res.mfaEnrollmentTicket);
        setLoading(false);
        return;
      }
      if (!res.session) throw new Error("登录失败");
      await finishLogin(res.session);
    } catch (err) {
      setError(err instanceof ApiError && err.body.code === "sso_required" ? err.message : messageOf(err));
      setLoading(false);
    }
  }

  async function submitRegister() {
    setLoading(true);
    setError(null);
    try {
      const res = await api<{ session: string; next?: string }>("/api/auth/register", {
        method: "POST",
        json: {
          email,
          password,
          name: name || undefined,
          tenantName: tenantName || undefined,
        },
      });
      setSession(res.session);
      toast.success("注册成功");
      leaveTo(res.next && isSafeInternalPath(res.next) ? res.next : "/onboarding");
    } catch (err) {
      setError(messageOf(err));
      setLoading(false);
    }
  }

  async function completeMfa(extra: Record<string, unknown>) {
    setLoading(true);
    setError(null);
    try {
      const res = await api<{ session: string }>("/api/auth/mfa/complete", {
        method: "POST",
        json: { ticket: mfaTicket, ...extra },
      });
      await finishLogin(res.session);
    } catch (err) {
      setError(messageOf(err));
      setLoading(false);
    }
  }

  async function sendEmailCode() {
    if (!mfaTicket) return;
    setSendingCode(true);
    setError(null);
    try {
      await api("/api/auth/mfa/email/send", { method: "POST", json: { ticket: mfaTicket } });
      setNotice("验证码已发送到你的邮箱。");
      setResendIn(60);
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setSendingCode(false);
    }
  }

  async function startPasskeyLogin() {
    const addr = email.trim();
    setPasskeyBusy(true);
    setError(null);
    try {
      const { startAuthentication } = await import("@simplewebauthn/browser");
      const options = await api<Record<string, unknown>>("/api/auth/webauthn/login/options", {
        method: "POST",
        json: { email: addr },
      });
      const json = (options as { publicKey?: Record<string, unknown> }).publicKey ?? options;
      const assertion = await startAuthentication({ optionsJSON: json } as never);
      const res = await api<{
        session: string;
        tenant?: {
          onboardingCompleted?: boolean;
          onboardingSteps?: Record<string, unknown> | string;
        };
      }>(
        "/api/auth/webauthn/login",
        { method: "POST", json: { email: addr, assertion } },
      );
      setSession(res.session);
      leaveTo(
        res.tenant?.onboardingCompleted === false
          ? "/onboarding"
          : defaultChatHref(res.tenant?.onboardingSteps),
      );
    } catch (err) {
      const name = err instanceof Error ? err.name : "";
      if (name !== "NotAllowedError") setError(messageOf(err));
      setPasskeyBusy(false);
    }
  }

  async function startPasskey() {
    if (!mfaTicket) return;
    setLoading(true);
    setError(null);
    try {
      const { startAuthentication } = await import("@simplewebauthn/browser");
      const options = await api<Record<string, unknown>>("/api/auth/mfa/webauthn/options", {
        method: "POST",
        json: { ticket: mfaTicket },
      });
      const json = (options as { publicKey?: Record<string, unknown> }).publicKey ?? options;
      const assertion = await startAuthentication({ optionsJSON: json } as never);
      await completeMfa({ webauthn: assertion });
    } catch (err) {
      const name = err instanceof Error ? err.name : "";
      if (name !== "NotAllowedError") setError(messageOf(err));
      setLoading(false);
    }
  }

  useEffect(() => {
    if (step !== "mfa" || mfaMode !== "webauthn" || passkeyTried.current) return;
    passkeyTried.current = true;
    void startPasskey();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, mfaMode]);

  useEffect(() => {
    if (step !== "mfa" || mfaMode !== "email") return;
    if (!mfaTicket || emailSentFor.current === mfaTicket) return;
    emailSentFor.current = mfaTicket;
    void sendEmailCode();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, mfaMode, mfaTicket]);

  // Keeps counting while another method is shown, so switching back can't
  // shorten the wait.
  useEffect(() => {
    if (step !== "mfa" || resendIn <= 0) return;
    const timer = setTimeout(() => setResendIn((s) => s - 1), 1000);
    return () => clearTimeout(timer);
  }, [step, resendIn]);

  async function startEnrollment() {
    if (!enrollTicket) return;
    setLoading(true);
    setError(null);
    try {
      setEnrollSecret(
        await api<{ secret: string; otpauthUrl: string }>("/api/auth/mfa/enrollment/totp/start", {
          method: "POST",
          json: { ticket: enrollTicket },
        }),
      );
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setLoading(false);
    }
  }

  async function completeEnrollment() {
    if (!enrollTicket) return;
    setLoading(true);
    setError(null);
    try {
      const res = await api<{ session: string; recoveryCodes?: string[] }>(
        "/api/auth/mfa/enrollment/totp/complete",
        { method: "POST", json: { ticket: enrollTicket, code: code.trim() } },
      );
      if (res.recoveryCodes?.length) {
        // Signed in already; the codes are shown once before leaving.
        setSession(res.session);
        setPendingSession(res.session);
        setRecoveryCodes(res.recoveryCodes);
        setCode("");
        go("recovery");
        setLoading(false);
        return;
      }
      await finishLogin(res.session);
    } catch (err) {
      setError(messageOf(err));
      setLoading(false);
    }
  }

  useEffect(() => {
    if (step !== "enroll" || !enrollTicket || enrollStartedFor.current === enrollTicket) return;
    enrollStartedFor.current = enrollTicket;
    void startEnrollment();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, enrollTicket]);

  async function startOauth(providerId: string) {
    setOauthLoading(providerId);
    setError(null);
    try {
      const res = await api<{ authorizeUrl: string }>(
        `/api/auth/oauth/${encodeURIComponent(providerId)}/start`,
        { method: "POST" },
      );
      if (!isSafeExternalHttpUrl(res.authorizeUrl)) {
        throw new Error("无效的 OAuth 跳转地址");
      }
      window.location.href = res.authorizeUrl;
    } catch (err) {
      setError(messageOf(err));
      setOauthLoading(null);
    }
  }

  const orderedOauth = useMemo(() => {
    if (highlightedMethod === "auto" || highlightedMethod === "password") return oauthProviders;
    const hit = oauthProviders.find((p) => p.id === highlightedMethod);
    if (!hit) return oauthProviders;
    return [hit, ...oauthProviders.filter((p) => p.id !== hit.id)];
  }, [oauthProviders, highlightedMethod]);

  const busy = loading || !!oauthLoading;
  const title =
    mode === "register"
      ? "创建账号"
      : step === "mfa"
        ? "双重验证"
        : step === "enroll"
          ? "设置双重验证"
          : step === "recovery"
            ? "保存恢复码"
            : "登录";

  if (!platformReady) {
    return (
      <AuthScreen title={title}>
        <AuthPending label="正在加载登录方式" />
      </AuthScreen>
    );
  }

  // The admin's preferred method leads the page as its one main button.
  // With password sign-in off, the email field only finds a company SSO.
  const leadProvider = mode === "signin" && step === "email"
    ? orderedOauth.find((p) => p.id === highlightedMethod)
      ?? (highlightedMethod === "auto" && !passwordLoginEnabled ? orderedOauth[0] : undefined)
    : undefined;
  const otherProviders = orderedOauth.filter((p) => p.id !== leadProvider?.id);

  function providerButton(p: OauthProvider, primary = false) {
    return (
      <Button
        key={p.id}
        type="button"
        variant={primary ? "primary" : "secondary"}
        className="w-full"
        leadingIcon={providerIcon(p.id)}
        loading={oauthLoading === p.id}
        disabled={busy}
        onClick={() => void startOauth(p.id)}
      >
        使用 {p.name} 继续
      </Button>
    );
  }

  const passkeyButton = mode === "signin" ? (
    <Button
      type="button"
      variant="secondary"
      className="w-full"
      leadingIcon={Fingerprint}
      loading={passkeyBusy}
      disabled={busy}
      onClick={() => void startPasskeyLogin()}
    >
      使用通行密钥继续
    </Button>
  ) : null;

  const alternatives = otherProviders.length > 0 || passkeyButton ? (
    <div className="grid gap-2">
      {otherProviders.map((p) => providerButton(p))}
      {passkeyButton}
    </div>
  ) : null;

  const emailForm = (primary: boolean) => (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        void continueFromEmail();
      }}
    >
      <AuthField label="邮箱" htmlFor="email">
        <Input
          id="email"
          type="email"
          autoComplete="username"
          autoFocus={primary}
          required
          value={email}
          onChange={(e) => {
            setEmail(e.target.value);
            setError(null);
          }}
        />
      </AuthField>
      <Button type="submit" variant={primary ? "primary" : "secondary"} className="w-full" loading={loading} disabled={busy}>
        继续
      </Button>
      {messages}
    </form>
  );

  // Every step after the first names the account in the same place, with
  // the same way back.
  const accountLine = (
    <span className="flex flex-wrap items-baseline gap-x-2">
      {email.trim() ? <span className="text-foreground">{email.trim()}</span> : null}
      <button type="button" className={authQuietLinkClass} onClick={backToEmail}>
        {email.trim() ? "更换" : "返回登录"}
      </button>
    </span>
  );
  const description =
    mode === "signin" && step !== "email" && step !== "recovery" ? accountLine : undefined;

  const messages = notice || error ? (
    <div className="grid gap-2">
      {notice ? <AuthMessage tone="info">{notice}</AuthMessage> : null}
      {error ? <AuthMessage>{error}</AuthMessage> : null}
    </div>
  ) : null;

  const mfaAlternatives = ([
    ["totp", "改用验证器"],
    ["webauthn", "改用通行密钥"],
    ["email", "改用邮箱验证码"],
    ["recovery", "使用恢复码"],
  ] as const).filter(([value]) =>
    value !== mfaMode && (value === "recovery" || mfaMethods.includes(value)),
  );

  const footer =
    mode === "register" ? (
      <AuthFooter>
        已有账号？
        <button type="button" className={authLinkClass} onClick={() => switchMode("signin")}>
          登录
        </button>
      </AuthFooter>
    ) : step === "email" && registrationEnabled ? (
      <AuthFooter>
        还没有账号？
        <button type="button" className={authLinkClass} onClick={() => switchMode("register")}>
          注册
        </button>
      </AuthFooter>
    ) : null;

  return (
    <AuthScreen title={title} description={description} footer={footer}>
      {suspendNotice ? (
        <div className="mb-6">
          <AuthMessage>{suspendNotice}</AuthMessage>
        </div>
      ) : null}

      {/* A new key per step and per MFA method, so autoFocus lands on the new field. */}
      <div key={step === "mfa" ? `mfa-${mfaMode}` : `${mode}-${step}`}>
        {mode === "register" ? (
          <div className="grid gap-6">
            <form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void submitRegister();
              }}
            >
              <AuthField label="邮箱" htmlFor="email">
                <Input
                  id="email"
                  type="email"
                  autoComplete="username"
                  autoFocus
                  required
                  value={email}
                  onChange={(e) => {
                    setEmail(e.target.value);
                    setError(null);
                  }}
                />
              </AuthField>
              <AuthField label="密码" htmlFor="password" hint="至少 10 位">
                <PasswordInput
                  id="password"
                  autoComplete="new-password"
                  minLength={10}
                  value={password}
                  onChange={(value) => {
                    setPassword(value);
                    setError(null);
                  }}
                />
              </AuthField>
              <AuthField label="显示名称" htmlFor="name" action={<span className="text-muted-foreground">选填</span>}>
                <Input
                  id="name"
                  autoComplete="name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </AuthField>
              <AuthField label="团队名称" htmlFor="tenantName" action={<span className="text-muted-foreground">选填</span>}>
                <Input
                  id="tenantName"
                  value={tenantName}
                  onChange={(e) => setTenantName(e.target.value)}
                />
              </AuthField>
              <Button type="submit" className="mt-1 w-full" loading={loading} disabled={busy}>
                创建账号
              </Button>
              {messages}
            </form>
            {orderedOauth.length > 0 ? (
              <>
                <AuthDivider />
                <div className="grid gap-2">{orderedOauth.map((p) => providerButton(p))}</div>
              </>
            ) : null}
          </div>
        ) : null}

        {mode === "signin" && step === "email" ? (
          leadProvider ? (
            <div className="grid gap-6">
              <div className="grid gap-2">
                {providerButton(leadProvider, true)}
                {otherProviders.map((p) => providerButton(p))}
                {passkeyButton}
              </div>
              <AuthDivider />
              {emailForm(false)}
            </div>
          ) : (
            <div className="grid gap-6">
              {emailForm(true)}
              {alternatives ? (
                <>
                  <AuthDivider />
                  {alternatives}
                </>
              ) : null}
            </div>
          )
        ) : null}

        {mode === "signin" && step === "password" ? (
          <div className="grid gap-6">
            {ssoHint ? (
              <>
                <Button
                  type="button"
                  variant="secondary"
                  className="w-full"
                  leadingIcon={Building2}
                  loading={oauthLoading === "sso"}
                  disabled={busy}
                  onClick={() => void startSso(ssoHint)}
                >
                  使用公司账号登录
                </Button>
                <AuthDivider />
              </>
            ) : null}
            <form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void submitPassword();
              }}
            >
              <input
                type="email"
                name="username"
                autoComplete="username"
                value={email}
                readOnly
                tabIndex={-1}
                aria-hidden="true"
                className="sr-only"
              />
              <AuthField
                label="密码"
                htmlFor="password"
                action={
                  <Link
                    href={`/forgot-password?email=${encodeURIComponent(email.trim())}`}
                    className={authQuietLinkClass}
                  >
                    忘记密码？
                  </Link>
                }
              >
                <PasswordInput
                  id="password"
                  autoComplete="current-password"
                  autoFocus
                  value={password}
                  onChange={(value) => {
                    setPassword(value);
                    setError(null);
                  }}
                />
              </AuthField>
              <Button type="submit" className="w-full" loading={loading} disabled={busy}>
                登录
              </Button>
              {messages}
            </form>
          </div>
        ) : null}

        {mode === "signin" && step === "mfa" ? (
          <div className="grid gap-5">
            <p className="text-muted-foreground">{MFA_HINT[mfaMode]}</p>
            {mfaMode === "webauthn" ? (
              <Button type="button" className="w-full" autoFocus leadingIcon={Fingerprint} loading={loading} onClick={() => void startPasskey()}>
                使用通行密钥验证
              </Button>
            ) : (
              <form
                className="grid gap-4"
                onSubmit={(e) => {
                  e.preventDefault();
                  if (mfaMode === "recovery") void completeMfa({ recoveryCode: code });
                  else if (mfaMode === "email") void completeMfa({ emailCode: code });
                  else void completeMfa({ totp: code });
                }}
              >
                <AuthField
                  label={MFA_CODE_LABEL[mfaMode]}
                  htmlFor="mfa-code"
                  action={
                    mfaMode === "email" ? (
                      <button
                        type="button"
                        className={authQuietLinkClass}
                        disabled={sendingCode || resendIn > 0}
                        onClick={() => void sendEmailCode()}
                      >
                        {resendIn > 0 ? `${resendIn} 秒后可重发` : sendingCode ? "正在发送…" : "重新发送"}
                      </button>
                    ) : undefined
                  }
                >
                  <Input
                    id="mfa-code"
                    className="tabular-nums"
                    inputMode={mfaMode === "recovery" ? "text" : "numeric"}
                    autoComplete={mfaMode === "recovery" ? "off" : "one-time-code"}
                    autoFocus
                    value={code}
                    onChange={(e) => {
                      setCode(e.target.value);
                      setError(null);
                    }}
                  />
                </AuthField>
                <Button type="submit" className="w-full" loading={loading} disabled={code.trim().length < 6}>
                  验证
                </Button>
              </form>
            )}
            {messages}
            {mfaAlternatives.length > 0 ? (
              <div className="flex flex-wrap gap-x-4 gap-y-2 text-[13px]">
                {mfaAlternatives.map(([value, label]) => (
                  <button key={value} type="button" className={authQuietLinkClass} onClick={() => switchMfaMode(value)}>
                    {label}
                  </button>
                ))}
              </div>
            ) : null}
          </div>
        ) : null}

        {mode === "signin" && step === "enroll" ? (
          <div className="grid gap-5">
            <p className="text-muted-foreground">
              你的团队要求启用双重验证。用验证器应用扫描二维码，然后输入它显示的 6 位数字。
            </p>
            {enrollSecret ? (
              <div className="grid gap-4">
                <QrSvg value={enrollSecret.otpauthUrl} label="验证器二维码" />
                <InputCopy label="无法扫码时手动输入密钥" value={enrollSecret.secret} />
              </div>
            ) : (
              <div aria-hidden="true" className="size-44 rounded-md bg-hover" />
            )}
            {enrollSecret ? (
              <form
                className="grid gap-4"
                onSubmit={(e) => {
                  e.preventDefault();
                  void completeEnrollment();
                }}
              >
                <AuthField label="验证码" htmlFor="enroll-code">
                  <Input
                    id="enroll-code"
                    className="tabular-nums"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    autoFocus
                    value={code}
                    onChange={(e) => {
                      setCode(e.target.value);
                      setError(null);
                    }}
                  />
                </AuthField>
                <Button type="submit" className="w-full" loading={loading} disabled={code.trim().length < 6}>
                  验证并启用
                </Button>
              </form>
            ) : error ? (
              <Button type="button" variant="secondary" className="w-full" loading={loading} onClick={() => void startEnrollment()}>
                重试
              </Button>
            ) : null}
            {messages}
          </div>
        ) : null}

        {mode === "signin" && step === "recovery" ? (
          <div className="grid gap-5">
            <p className="text-muted-foreground">
              验证器丢失时，用这些恢复码登录，每个只能用一次。它们只显示这一次。
            </p>
            <RecoveryCodesView codes={recoveryCodes} />
            <Button
              type="button"
              className="w-full"
              autoFocus
              loading={loading}
              onClick={() => {
                if (!pendingSession) return;
                setLoading(true);
                setError(null);
                void finishLogin(pendingSession).catch((err) => {
                  setError(messageOf(err));
                  setLoading(false);
                });
              }}
            >
              已保存，继续
            </Button>
            {messages}
          </div>
        ) : null}
      </div>
    </AuthScreen>
  );
}
