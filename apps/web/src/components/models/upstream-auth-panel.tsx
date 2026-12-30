"use client";

import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "@/lib/api";
import { isSafeExternalHttpUrl } from "@/lib/safe-url";
import { mergeLoginPoll } from "@/lib/subscription-login";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { InputCopy } from "@/components/ui/input-copy";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { SettingsRow } from "@/components/settings-shell";

export type UpstreamAuthSnap = {
  loggedIn: boolean;
  email?: string;
  expiresAt?: number;
  accountId?: string;
  loginKind?: string;
};

type AuthKind = "device" | "pkce" | "sdk" | "paste";

type LoginSnap = {
  loginId: string;
  kind: AuthKind;
  status: "pending" | "complete" | "error" | "cancelled";
  userCode?: string;
  verificationUrl?: string;
  interval?: number;
  expiresIn?: number;
  hint?: string;
  error?: string;
};

type Props = {
  protocol: string;
  upstreamId: string;
  authKind?: AuthKind;
  auth?: UpstreamAuthSnap;
  onChanged?: () => void;
};

function formatExpiry(ms?: number): string {
  if (!ms) return "";
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString();
}

export function UpstreamAuthPanel(props: Props) {
  return <SubscriptionLogin key={props.upstreamId} {...props} />;
}

type BusyAction = "start" | "submit" | "logout";

function SubscriptionLogin({ upstreamId, authKind, auth, onChanged, protocol }: Props) {
  const [snap, setSnap] = useState<LoginSnap | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState<BusyAction | null>(null);
  const busy = busyAction !== null;
  const [paste, setPaste] = useState("");
  const [setupToken, setSetupToken] = useState("");
  const onChangedRef = useRef(onChanged);
  onChangedRef.current = onChanged;
  const active = useRef<string | undefined>(undefined);
  const mounted = useRef(false);
  const endpoint = `/api/model-upstreams/${encodeURIComponent(upstreamId)}/auth`;
  function release(loginId?: string) {
    if (loginId) void api(`${endpoint}/cancel`, { method: "POST", json: { loginId } }).catch(() => {});
  }
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      release(active.current);
      active.current = undefined;
    };
  }, [endpoint]);

  useEffect(() => {
    if (!snap || snap.status !== "pending" || error) return;
    if (snap.kind === "pkce" || snap.kind === "paste") return;
    const controller = new AbortController();
    const t = window.setTimeout(() => {
      void api<LoginSnap>(`/api/model-upstreams/${upstreamId}/auth/poll`, {
        method: "POST",
        json: { loginId: snap.loginId },
        cacheTtlMs: false,
        signal: controller.signal,
      })
        .then((next) => {
          if (controller.signal.aborted || active.current !== snap.loginId) return;
          if (next.status !== "pending") active.current = undefined;
          setSnap(mergeLoginPoll(snap, next));
          if (next.status === "complete") onChangedRef.current?.();
        })
        .catch((err) => {
          if (!controller.signal.aborted && active.current === snap.loginId) setError(err instanceof Error ? err.message : String(err));
        });
    }, Math.max(2, snap.interval || 5) * 1000);
    return () => { window.clearTimeout(t); controller.abort(); };
  }, [upstreamId, snap, error]);

  async function start() {
    setBusyAction("start");
    setError(null);
    setPaste("");
    setSetupToken("");
    try {
      const next = await api<LoginSnap>(`/api/model-upstreams/${upstreamId}/auth/start`, {
        method: "POST",
      });
      if (!mounted.current) return release(next.loginId);
      active.current = next.loginId;
      setSnap(next);
    } catch (err) {
      setError(err instanceof ApiError && err.body.code === "codex_server_region_unsupported"
        ? "OpenAI 不支持从当前服务器所在地区登录。模型路由由服务器发起请求，导入凭据也需要服务器能够访问 ChatGPT。"
        : err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  }

  async function cancel() {
    release(active.current);
    active.current = undefined;
    setSnap(null);
    setError(null);
    setPaste("");
  }

  async function submit(body: { code?: string; setupToken?: string; credentialsJson?: string }) {
    setBusyAction("submit");
    setError(null);
    try {
      const next = await api<LoginSnap>(`/api/model-upstreams/${upstreamId}/auth/submit`, {
        method: "POST",
        json: { loginId: snap?.loginId, ...body },
      });
      if (!mounted.current) return;
      setSnap(next);
      if (next.status === "complete") {
        active.current = undefined;
        setPaste("");
        setSetupToken("");
        onChanged?.();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  }

  async function logout() {
    setBusyAction("logout");
    setError(null);
    try {
      await api(`/api/model-upstreams/${upstreamId}/auth/logout`, { method: "POST" });
      setSnap(null);
      onChanged?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  }

  const errorLine = error ? (
    <p role="alert" className="text-caption text-pretty text-destructive wrap-anywhere">{error}</p>
  ) : null;

  if (auth?.loggedIn && (!snap || snap.status === "complete")) {
    return (
      <div className="flex min-w-0 flex-col gap-2">
        <SettingsRow
          className="py-0"
          label="订阅登录"
          description={
            <>
              {auth.email ? `${auth.email}，` : ""}
              {auth.expiresAt ? `凭证约至 ${formatExpiry(auth.expiresAt)}` : "已登录"}
            </>
          }
        >
          <Button type="button" variant="secondary" size="compact" loading={busyAction === "logout"} disabled={busy} onClick={() => void logout()}>
            退出登录
          </Button>
        </SettingsRow>
        {errorLine}
      </div>
    );
  }

  const protocolNote = protocol === "claude-code" ? (
    <span className="mt-0.5 block">
      Anthropic 可能拒绝第三方使用消费级 OAuth。失败时请改用 API Key，或粘贴 <code>claude setup-token</code>。
    </span>
  ) : protocol === "gemini-cli" ? (
    <span className="mt-0.5 block">
      可直接登录 Google，也可在本机执行 <code>gemini</code> 登录后，粘贴 <code>~/.gemini/oauth_creds.json</code>。
    </span>
  ) : null;

  if (snap) {
    const pasteKind = snap.kind === "pkce" || snap.kind === "paste";
    const status = snap.status === "pending"
      ? pasteKind
        ? snap.hint ?? "授权后把内容粘贴回来"
        : `等待确认…${snap.expiresIn ? `（约 ${Math.round(snap.expiresIn / 60)} 分钟内有效）` : ""}`
      : snap.status === "complete"
        ? "登录完成"
        : snap.status === "cancelled"
          ? "已取消"
          : "登录失败";
    const verificationUrl = snap.status === "pending" && snap.verificationUrl && isSafeExternalHttpUrl(snap.verificationUrl)
      ? snap.verificationUrl
      : null;
    const failure = error ? `失败：${error}` : snap.status === "error" ? snap.error || "登录失败" : null;

    return (
      <div className="flex min-w-0 flex-col gap-3">
        <SettingsRow
          className="py-0"
          label="订阅登录"
          description={<>{status}{protocolNote}</>}
        >
          {error && snap.status === "pending" && (snap.kind === "device" || snap.kind === "sdk") ? (
            <Button type="button" variant="secondary" size="compact" onClick={() => setError(null)}>
              重试轮询
            </Button>
          ) : null}
          <Button type="button" variant="secondary" size="compact" disabled={busy} onClick={() => void cancel()}>
            {snap.status === "pending" ? "取消" : "返回"}
          </Button>
        </SettingsRow>
        {failure ? (
          <p role="alert" className="text-caption text-pretty text-destructive wrap-anywhere">{failure}</p>
        ) : null}
        {verificationUrl ? (
          <div className="flex min-w-0 flex-col gap-2">
            <p className="text-caption text-muted-foreground">
              打开{" "}
              <a href={verificationUrl} target="_blank" rel="noreferrer" className="text-foreground underline underline-offset-2">
                {new URL(verificationUrl).hostname} 授权页
              </a>
              {snap.userCode ? "，输入下面的代码。" : "。"}
            </p>
            {snap.userCode ? (
              <InputCopy value={snap.userCode} aria-label="验证码" className="max-w-72 font-mono" />
            ) : null}
          </div>
        ) : null}
        {snap.kind === "pkce" && snap.status === "pending" ? (
          <Field>
            <FieldLabel htmlFor={`auth-code-${upstreamId}`}>授权码</FieldLabel>
            <div className="flex min-w-0 gap-2">
              <Input
                id={`auth-code-${upstreamId}`}
                type="password"
                autoComplete="off"
                value={paste}
                onChange={(e) => setPaste(e.target.value)}
                placeholder={protocol === "gemini-cli" ? "粘贴 Google 返回的授权码" : "粘贴地址栏里的 code#state 或完整 URL"}
              />
              <Button
                type="button"
                loading={busyAction === "submit"}
                disabled={busy || !paste.trim()}
                onClick={() => void submit({ code: paste })}
              >
                提交授权码
              </Button>
            </div>
          </Field>
        ) : null}
        {snap.kind === "paste" ? (
          <Field>
            <FieldLabel htmlFor={`auth-creds-${upstreamId}`}>oauth_creds.json</FieldLabel>
            <Textarea
              id={`auth-creds-${upstreamId}`}
              value={paste}
              onChange={(e) => setPaste(e.target.value)}
              placeholder='{"access_token":"...","refresh_token":"..."}'
            />
            <Button
              type="button"
              size="compact"
              className="mt-1 self-start"
              loading={busyAction === "submit"}
              disabled={busy || !paste.trim()}
              onClick={() => void submit({ credentialsJson: paste })}
            >
              提交凭据
            </Button>
          </Field>
        ) : null}
      </div>
    );
  }

  const showCredentials = protocol === "gemini-cli" || (protocol === "codex" && !!error);

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <SettingsRow
        className="py-0"
        label="订阅登录"
        description={<>未登录{protocolNote}</>}
      >
        {authKind !== "paste" ? (
          <Button type="button" variant="secondary" size="compact" loading={busyAction === "start"} disabled={busy} onClick={() => void start()}>
            {authKind === "sdk" ? "打开 Cursor 登录" : "开始登录"}
          </Button>
        ) : null}
      </SettingsRow>
      {errorLine}
      {protocol === "claude-code" ? (
        <Field>
          <FieldLabel htmlFor={`setup-token-${upstreamId}`}>setup-token（备选）</FieldLabel>
          <div className="flex min-w-0 gap-2">
            <Input
              id={`setup-token-${upstreamId}`}
              type="password"
              value={setupToken}
              onChange={(e) => setSetupToken(e.target.value)}
              placeholder="粘贴 claude setup-token 的输出"
            />
            <Button
              type="button"
              variant="secondary"
              loading={busyAction === "submit"}
              disabled={busy || !setupToken.trim()}
              onClick={() => void submit({ setupToken })}
            >
              使用 setup-token
            </Button>
          </div>
        </Field>
      ) : null}
      {showCredentials ? (
        <Field>
          <FieldLabel htmlFor={`auth-creds-${upstreamId}`}>
            {protocol === "codex" ? "导入专用于模型路由的 ~/.codex/auth.json" : "oauth_creds.json"}
          </FieldLabel>
          {protocol === "codex" ? (
            <FieldDescription>仅在服务支持的地区使用。导入的账号供租户内的模型路由使用，刷新令牌轮换可能影响原 CLI 登录。</FieldDescription>
          ) : null}
          <Textarea
            id={`auth-creds-${upstreamId}`}
            autoComplete="off"
            spellCheck={false}
            value={paste}
            onChange={(e) => setPaste(e.target.value)}
            placeholder='{"access_token":"...","refresh_token":"..."}'
          />
          <Button
            type="button"
            size="compact"
            className="mt-1 self-start"
            loading={busyAction === "submit"}
            disabled={busy || !paste.trim()}
            onClick={() => void submit({ credentialsJson: paste })}
          >
            提交凭据
          </Button>
        </Field>
      ) : null}
    </div>
  );
}
