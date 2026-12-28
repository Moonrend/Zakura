"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Building2, ChevronLeft, Eye, EyeOff, Fingerprint, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api, setSession, type PlatformInfo, ApiError } from "@/lib/api";
import { defaultChatHref } from "@/lib/default-chat-mode";
import { isSafeExternalHttpUrl, isSafeInternalPath } from "@/lib/safe-url";
import { AuthField, AuthFooter, AuthScreen } from "@/components/auth-screen";
import { OauthProviderIcon } from "@/components/oauth-provider-icon";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

type OauthProvider = { id: string; name: string; enabled: boolean };
type Mode = "signin" | "register";
type Step = "email" | "password" | "mfa";
type MfaMode = "totp" | "webauthn" | "recovery" | "email";
type SsoHint = { protocol: string; tenantSlug?: string };
type Discover = {
  sso?: boolean;
  required?: boolean;
  protocol?: string;
  tenantSlug?: string;
  hasPassword?: boolean;
};

export default function LoginPage() {
  const router = useRouter();
  const [mode, setMode] = useState<Mode>("signin");
  const [step, setStep] = useState<Step>("email");
  const [loading, setLoading] = useState(false);
  const [oauthLoading, setOauthLoading] = useState<string | null>(null);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [name, setName] = useState("");
  const [tenantName, setTenantName] = useState("");
  const [code, setCode] = useState("");
  const [mfaTicket, setMfaTicket] = useState<string | null>(null);
  const [mfaMethods, setMfaMethods] = useState<string[]>([]);
  const [mfaMode, setMfaMode] = useState<MfaMode>("totp");
  const [ssoHint, setSsoHint] = useState<SsoHint | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [suspendNotice, setSuspendNotice] = useState<string | null>(null);
  const [registrationEnabled, setRegistrationEnabled] = useState(false);
  const [oauthProviders, setOauthProviders] = useState<OauthProvider[]>([]);
  const [passwordLoginEnabled, setPasswordLoginEnabled] = useState(true);
  const [highlightedMethod, setHighlightedMethod] = useState("auto");
  const [platformReady, setPlatformReady] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);
  const [resendIn, setResendIn] = useState(0);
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
    const nextParam = params.get("next");
    if (nextParam && nextParam !== "/login" && isSafeInternalPath(nextParam)) {
      nextPath.current = nextParam;
    }
    if (params.get("mode") === "register") setMode("register");
    const ticket = params.get("mfa_ticket");
    if (ticket) {
      const methodsParam = params.get("mfa_methods");
      const methods = methodsParam ? methodsParam.split(",") : [];
      setMfaTicket(ticket);
      setMfaMethods(methods);
      setMfaMode(pickMfaMode(methods));
      setCode("");
      passkeyTried.current = false;
      emailSentFor.current = null;
      go("mfa");
      window.history.replaceState(null, "", "/login");
    }
  }, []);

  useEffect(() => {
    void api<PlatformInfo>("/api/platform")
      .then((p) => {
        setOauthProviders((p.oauthProviders ?? []).filter((x) => x.enabled));
        const pwd = p.passwordLoginEnabled !== false;
        setPasswordLoginEnabled(pwd);
        setRegistrationEnabled(!!(p.registrationEnabled || (p.edition === "saas" && pwd)));
        setHighlightedMethod(p.highlightedLoginMethod || "auto");
        if (!(p.registrationEnabled || (p.edition === "saas" && pwd))) {
          setMode((current) => (current === "register" ? "signin" : current));
        }
      })
      .catch(() => undefined)
      .finally(() => setPlatformReady(true));
  }, []);

  function go(next: Step) {
    setNotice(null);
    setStep(next);
  }

  function pickMfaMode(methods: string[]): MfaMode {
    if (methods.includes("webauthn")) return "webauthn";
    if (methods.includes("email") && !methods.includes("totp")) return "email";
    return "totp";
  }

  function backToEmail() {
    setPassword("");
    setCode("");
    setMfaTicket(null);
    setSsoHint(null);
    setShowPassword(false);
    go("email");
  }

  function switchMode(next: Mode) {
    setMode(next);
    setStep("email");
    setNotice(null);
    setPassword("");
    setCode("");
    setMfaTicket(null);
    setSsoHint(null);
  }

  async function finishLogin(session: string) {
    setSession(session);
    if (nextPath.current) {
      router.push(nextPath.current);
      return;
    }
    const current = await api<{
      onboardingCompleted?: boolean;
      onboardingSteps?: Record<string, unknown> | string;
    }>("/api/tenant/current");
    router.push(
      current.onboardingCompleted === false
        ? "/onboarding"
        : defaultChatHref(current.onboardingSteps),
    );
  }

  async function startSso(hint: SsoHint) {
    setOauthLoading("sso");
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
      toast.error(err instanceof Error ? err.message : String(err));
      setOauthLoading(null);
    }
  }

  async function continueFromEmail() {
    const trimmed = email.trim();
    if (!trimmed) return;
    setLoading(true);
    setNotice(null);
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
      else toast.error("无法确认登录方式，请稍后重试");
    } finally {
      setLoading(false);
    }
  }

  async function submitPassword() {
    setLoading(true);
    try {
      const res = await api<{ session?: string; mfaRequired?: boolean; mfaTicket?: string; methods?: string[] }>(
        "/api/auth/login",
        { method: "POST", json: { email, password } },
      );
      if (res.mfaRequired && res.mfaTicket) {
        const methods = res.methods ?? [];
        setMfaTicket(res.mfaTicket);
        setMfaMethods(methods);
        setMfaMode(pickMfaMode(methods));
        setCode("");
        passkeyTried.current = false;
        emailSentFor.current = null;
        go("mfa");
        setLoading(false);
        return;
      }
      if (!res.session) throw new Error("登录失败");
      await finishLogin(res.session);
    } catch (err) {
      const message =
        err instanceof ApiError && err.body.code === "sso_required"
          ? err.message
          : err instanceof Error ? err.message : String(err);
      toast.error(message);
      setLoading(false);
    }
  }

  async function submitRegister() {
    setLoading(true);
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
      router.push(res.next && isSafeInternalPath(res.next) ? res.next : "/onboarding");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setLoading(false);
    }
  }

  async function completeMfa(extra: Record<string, unknown>) {
    setLoading(true);
    try {
      const res = await api<{ session: string }>("/api/auth/mfa/complete", {
        method: "POST",
        json: { ticket: mfaTicket, ...extra },
      });
      await finishLogin(res.session);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setLoading(false);
    }
  }

  async function sendEmailCode() {
    if (!mfaTicket) return;
    setSendingCode(true);
    try {
      await api("/api/auth/mfa/email/send", { method: "POST", json: { ticket: mfaTicket } });
      toast.success("验证码已发送");
      setResendIn(60);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSendingCode(false);
    }
  }

  async function startPasskeyLogin() {
    const addr = email.trim();
    setPasskeyBusy(true);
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
      if (nextPath.current) {
        router.push(nextPath.current);
        return;
      }
      router.push(
        res.tenant?.onboardingCompleted === false
          ? "/onboarding"
          : defaultChatHref(res.tenant?.onboardingSteps),
      );
    } catch (err) {
      const name = err instanceof Error ? err.name : "";
      if (name !== "NotAllowedError") {
        toast.error(err instanceof Error ? err.message : String(err));
      }
      setPasskeyBusy(false);
    }
  }

  async function startPasskey() {
    if (!mfaTicket) return;
    setLoading(true);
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
      if (name !== "NotAllowedError") {
        toast.error(err instanceof Error ? err.message : String(err));
      }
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

  useEffect(() => {
    if (step !== "mfa" || mfaMode !== "email" || resendIn <= 0) return;
    const timer = setTimeout(() => setResendIn((s) => s - 1), 1000);
    return () => clearTimeout(timer);
  }, [step, mfaMode, resendIn]);

  async function startOauth(providerId: string) {
    setOauthLoading(providerId);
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
      toast.error(err instanceof Error ? err.message : String(err));
      setOauthLoading(null);
    }
  }

  const orderedOauth = useMemo(() => {
    if (highlightedMethod === "auto" || highlightedMethod === "password") return oauthProviders;
    const hit = oauthProviders.find((p) => p.id === highlightedMethod);
    if (!hit) return oauthProviders;
    return [hit, ...oauthProviders.filter((p) => p.id !== hit.id)];
  }, [oauthProviders, highlightedMethod]);

  const showPasskey = mode === "signin";

  const oauthRow = orderedOauth.length > 0 || showPasskey ? (
    <div className="flex flex-wrap gap-2">
      {orderedOauth.map((p) => (
        <Button
          key={p.id}
          type="button"
          variant="outline"
          className="min-w-0 flex-auto whitespace-normal"
          disabled={!!oauthLoading || loading}
          aria-label={`使用 ${p.name} 继续`}
          title={p.name}
          onClick={() => void startOauth(p.id)}
        >
          {oauthLoading === p.id ? <Loader2 className="animate-spin" /> : <OauthProviderIcon id={p.id} />}
          <span className="min-w-0 wrap-anywhere">{p.name}</span>
        </Button>
      ))}
      {showPasskey ? (
        <Button
          type="button"
          variant="outline"
          className="min-w-0 flex-auto whitespace-normal"
          disabled={!!oauthLoading || loading || passkeyBusy}
          aria-label="使用通行密钥登录"
          title="使用通行密钥登录"
          onClick={() => void startPasskeyLogin()}
        >
          {passkeyBusy ? <Loader2 className="animate-spin" /> : <Fingerprint className="size-4" />}
          通行密钥
        </Button>
      ) : null}
    </div>
  ) : null;

  const title = mode === "register" ? "注册 Zakura" : step === "mfa" ? "双重验证" : "登录 Zakura";
  const busy = loading || !!oauthLoading;

  if (!platformReady) {
    return (
      <AuthScreen title={title}>
        <p role="status" className="text-muted-foreground">正在加载登录方式…</p>
      </AuthScreen>
    );
  }

  const footer =
    mode === "register" ? (
      <AuthFooter>
        已有账号？{" "}
        <button type="button" className="text-foreground underline-offset-4 hover:underline" onClick={() => switchMode("signin")}>
          登录
        </button>
      </AuthFooter>
    ) : step === "email" && registrationEnabled ? (
      <AuthFooter>
        没有账号？{" "}
        <button type="button" className="text-foreground underline-offset-4 hover:underline" onClick={() => switchMode("register")}>
          注册
        </button>
      </AuthFooter>
    ) : null;

  return (
    <AuthScreen title={title} footer={footer}>
      {suspendNotice ? (
        <div role="alert" className="mb-4 text-destructive">
          {suspendNotice}
        </div>
      ) : null}
      {notice ? (
        <div role="alert" className="mb-4">
          {notice}
        </div>
      ) : null}

      <div key={`${mode}-${step}`} className="space-y-4">
        {mode === "register" ? (
          <>
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                void submitRegister();
              }}
            >
              <AuthField label="邮箱" htmlFor="email">
                <Input
                  id="email"
                  className="h-10"
                  type="email"
                  autoComplete="username"
                  autoFocus
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </AuthField>
              <AuthField label="密码（至少 10 位）" htmlFor="password">
                <div className="relative">
                  <Input
                    id="password"
                    className="h-10 pr-10"
                    type={showPassword ? "text" : "password"}
                    minLength={10}
                    autoComplete="new-password"
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                  />
                  <button
                    type="button"
                    className="absolute inset-y-0 right-0 grid size-10 place-items-center text-muted-foreground hover:text-foreground"
                    onClick={() => setShowPassword((v) => !v)}
                    aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  >
                    {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
              </AuthField>
              <AuthField label="显示名称（选填）" htmlFor="name">
                <Input
                  id="name"
                  className="h-10"
                  autoComplete="name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </AuthField>
              <AuthField label="团队名称（选填）" htmlFor="tenantName">
                <Input
                  id="tenantName"
                  className="h-10"
                  value={tenantName}
                  onChange={(e) => setTenantName(e.target.value)}
                />
              </AuthField>
              <Button type="submit" className="h-10 w-full" disabled={busy}>
                {loading ? <Loader2 className="animate-spin" /> : null}
                {loading ? "创建中…" : "注册"}
              </Button>
            </form>
            {oauthRow}
          </>
        ) : null}

        {mode === "signin" && step === "email" ? (
          <>
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                void continueFromEmail();
              }}
            >
              <AuthField label="邮箱" htmlFor="email">
                <Input
                  id="email"
                  className="h-10"
                  type="email"
                  autoComplete="username"
                  autoFocus
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </AuthField>
              <Button type="submit" className="h-10 w-full" disabled={busy}>
                {loading ? <Loader2 className="animate-spin" /> : null}
                {loading ? "正在检查…" : "继续"}
              </Button>
            </form>
            {oauthRow}
          </>
        ) : null}

        {mode === "signin" && step === "password" ? (
          <>
            {ssoHint ? (
              <Button
                type="button"
                variant="secondary"
                className="h-10 w-full"
                disabled={busy}
                onClick={() => void startSso(ssoHint)}
              >
                {oauthLoading === "sso" ? <Loader2 className="animate-spin" /> : <Building2 className="size-4" />}
                {oauthLoading === "sso" ? "跳转中…" : "使用公司账号"}
              </Button>
            ) : null}
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                void submitPassword();
              }}
            >
              <AuthField
                label="邮箱"
                htmlFor="email"
                action={
                  <button type="button" className="text-sm text-muted-foreground hover:text-foreground" onClick={backToEmail}>
                    更换邮箱
                  </button>
                }
              >
                <Input id="email" className="h-10" type="email" readOnly value={email} />
              </AuthField>
              <AuthField
                label="密码"
                htmlFor="password"
                action={
                  <Link
                    href={`/forgot-password?email=${encodeURIComponent(email.trim())}`}
                    className="text-sm text-muted-foreground hover:text-foreground"
                  >
                    重置密码
                  </Link>
                }
              >
                <div className="relative">
                  <Input
                    id="password"
                    className="h-10 pr-10"
                    type={showPassword ? "text" : "password"}
                    autoComplete="current-password"
                    autoFocus
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                  />
                  <button
                    type="button"
                    className="absolute inset-y-0 right-0 grid size-10 place-items-center text-muted-foreground hover:text-foreground"
                    onClick={() => setShowPassword((v) => !v)}
                    aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  >
                    {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
              </AuthField>
              <Button type="submit" className="h-10 w-full" disabled={busy}>
                {loading ? <Loader2 className="animate-spin" /> : null}
                {loading ? "登录中…" : "登录"}
              </Button>
            </form>
          </>
        ) : null}

        {mode === "signin" && step === "mfa" ? (
          <>
            {mfaMode === "webauthn" ? (
              <div className="space-y-3">
                <Button type="button" className="h-10 w-full" disabled={loading} onClick={() => void startPasskey()}>
                  {loading ? <Loader2 className="animate-spin" /> : null}
                  {loading ? "等待设备…" : "使用通行密钥"}
                </Button>
                <div className="flex flex-wrap justify-center gap-x-4 gap-y-1 text-sm">
                  {mfaMethods.includes("totp") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("totp"); setCode(""); }}>
                      改用验证器
                    </button>
                  ) : null}
                  {mfaMethods.includes("email") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("email"); setCode(""); }}>
                      改用邮箱验证码
                    </button>
                  ) : null}
                  <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("recovery"); setCode(""); }}>
                    使用恢复码
                  </button>
                </div>
              </div>
            ) : mfaMode === "email" ? (
              <form
                className="space-y-4"
                onSubmit={(e) => {
                  e.preventDefault();
                  void completeMfa({ emailCode: code });
                }}
              >
                <AuthField
                  label="邮箱验证码"
                  htmlFor="mfa-code"
                  action={
                    <button
                      type="button"
                      className="text-sm text-muted-foreground hover:text-foreground disabled:opacity-50"
                      disabled={sendingCode || resendIn > 0}
                      onClick={() => void sendEmailCode()}
                    >
                      {resendIn > 0 ? `${resendIn} 秒后重发` : sendingCode ? "发送中…" : "发送验证码"}
                    </button>
                  }
                >
                  <Input
                    id="mfa-code"
                    className="h-10 tracking-widest"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    autoFocus
                    placeholder="6 位数字"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                  />
                </AuthField>
                <Button type="submit" className="h-10 w-full" disabled={loading || code.trim().length < 6}>
                  {loading ? <Loader2 className="animate-spin" /> : null}
                  {loading ? "验证中…" : "验证"}
                </Button>
                <div className="flex flex-wrap justify-center gap-x-4 gap-y-1 text-sm">
                  {mfaMethods.includes("totp") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("totp"); setCode(""); }}>
                      改用验证器
                    </button>
                  ) : null}
                  {mfaMethods.includes("webauthn") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("webauthn"); passkeyTried.current = false; setCode(""); }}>
                      改用通行密钥
                    </button>
                  ) : null}
                  <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("recovery"); setCode(""); }}>
                    使用恢复码
                  </button>
                </div>
              </form>
            ) : (
              <form
                className="space-y-4"
                onSubmit={(e) => {
                  e.preventDefault();
                  if (mfaMode === "recovery") void completeMfa({ recoveryCode: code });
                  else void completeMfa({ totp: code });
                }}
              >
                <AuthField label={mfaMode === "recovery" ? "恢复码" : "验证器验证码"} htmlFor="mfa-code">
                  <Input
                    id="mfa-code"
                    className="h-10 tracking-widest"
                    inputMode={mfaMode === "totp" ? "numeric" : "text"}
                    autoComplete={mfaMode === "totp" ? "one-time-code" : "off"}
                    autoFocus
                    placeholder={mfaMode === "recovery" ? undefined : "6 位数字"}
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                  />
                </AuthField>
                <Button type="submit" className="h-10 w-full" disabled={loading || code.trim().length < 6}>
                  {loading ? <Loader2 className="animate-spin" /> : null}
                  {loading ? "验证中…" : "验证"}
                </Button>
                <div className="flex flex-wrap justify-center gap-x-4 gap-y-1 text-sm">
                  {mfaMode !== "totp" && mfaMethods.includes("totp") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("totp"); setCode(""); }}>
                      改用验证器
                    </button>
                  ) : null}
                  {mfaMethods.includes("webauthn") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("webauthn"); passkeyTried.current = false; }}>
                      改用通行密钥
                    </button>
                  ) : null}
                  {mfaMethods.includes("email") ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("email"); setCode(""); }}>
                      改用邮箱验证码
                    </button>
                  ) : null}
                  {mfaMode !== "recovery" ? (
                    <button type="button" className="text-muted-foreground hover:text-foreground" onClick={() => { setMfaMode("recovery"); setCode(""); }}>
                      使用恢复码
                    </button>
                  ) : null}
                </div>
              </form>
            )}
            <p className="text-center text-sm">
              <button
                type="button"
                className="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
                onClick={() => {
                  setMfaTicket(null);
                  setCode("");
                  go(email.trim() ? "password" : "email");
                }}
              >
                <ChevronLeft className="size-3.5" />
                更换方式
              </button>
            </p>
          </>
        ) : null}
      </div>
    </AuthScreen>
  );
}
