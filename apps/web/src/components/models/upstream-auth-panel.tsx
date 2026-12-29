"use client";

import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "@/lib/api";
import { isSafeExternalHttpUrl } from "@/lib/safe-url";
import { mergeLoginPoll } from "@/lib/subscription-login";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";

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

function SubscriptionLogin({ upstreamId, authKind, auth, onChanged, protocol }: Props) {
  const [snap, setSnap] = useState<LoginSnap | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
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
    setBusy(true);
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
      setBusy(false);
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
    setBusy(true);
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
      setBusy(false);
    }
  }

  async function logout() {
    setBusy(true);
    setError(null);
    try {
      await api(`/api/model-upstreams/${upstreamId}/auth/logout`, { method: "POST" });
      setSnap(null);
      onChanged?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (auth?.loggedIn && (!snap || snap.status === "complete")) {
    return (
      <div className="space-y-2 rounded-lg border border-border p-3">
        <p className="text-sm font-medium">订阅登录</p>
        <p className="text-xs text-muted-foreground">
          {auth.email ? `${auth.email} · ` : ""}
          {auth.expiresAt ? `凭证约至 ${formatExpiry(auth.expiresAt)}` : "已登录"}
        </p>
        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void logout()}>
          退出登录
        </Button>
        {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
      </div>
    );
  }

  return (
    <div className="space-y-2 rounded-lg border border-border p-3">
      <p className="text-sm font-medium">订阅登录</p>
      {protocol === "claude-code" ? (
        <p className="text-xs text-muted-foreground">
          Anthropic 可能拒绝第三方使用消费级 OAuth。失败时请改用 API Key，或粘贴{" "}
          <code>claude setup-token</code>。
        </p>
      ) : null}
      {protocol === "gemini-cli" ? (
        <p className="text-xs text-muted-foreground">
          可直接登录 Google，也可在本机执行 <code>gemini</code> 登录后，粘贴{" "}
          <code>~/.gemini/oauth_creds.json</code>。
        </p>
      ) : null}

      {snap ? (
        <>
          {snap.status === "pending" && snap.verificationUrl && isSafeExternalHttpUrl(snap.verificationUrl) ? (
            <p className="text-xs text-muted-foreground">
              打开{" "}
              <a href={snap.verificationUrl} target="_blank" rel="noreferrer" className="underline">
                {new URL(snap.verificationUrl).hostname} 授权页
              </a>
              {snap.userCode ? (
                <>
                  ，输入代码 <span className="font-mono text-foreground">{snap.userCode}</span>
                </>
              ) : null}
            </p>
          ) : null}
          {snap.kind === "pkce" && snap.status === "pending" ? (
            <div className="space-y-1">
              <Label>授权码</Label>
              <Input
                type="password"
                autoComplete="off"
                value={paste}
                onChange={(e) => setPaste(e.target.value)}
                placeholder={protocol === "gemini-cli" ? "粘贴 Google 返回的授权码" : "粘贴地址栏里的 code#state 或完整 URL"}
              />
              <Button
                type="button"
                size="sm"
                disabled={busy || !paste.trim()}
                onClick={() => void submit({ code: paste })}
              >
                提交授权码
              </Button>
            </div>
          ) : null}
          {snap.kind === "paste" ? (
            <div className="space-y-1">
              <Label>oauth_creds.json</Label>
              <Textarea
                value={paste}
                onChange={(e) => setPaste(e.target.value)}
                placeholder='{"access_token":"...","refresh_token":"..."}'
              />
              <Button
                type="button"
                size="sm"
                disabled={busy || !paste.trim()}
                onClick={() => void submit({ credentialsJson: paste })}
              >
                提交凭据
              </Button>
            </div>
          ) : null}
          <p className="text-xs text-muted-foreground">
            {error
              ? `失败：${error}`
              : snap.status === "pending"
                ? snap.kind === "pkce" || snap.kind === "paste"
                  ? snap.hint ?? "授权后把内容粘贴回来"
                  : `等待确认…${snap.expiresIn ? `（约 ${Math.round(snap.expiresIn / 60)} 分钟内有效）` : ""}`
                : snap.status === "complete"
                  ? "登录完成"
                  : snap.error || snap.status}
          </p>
          <div className="flex gap-2">
            {error && snap.status === "pending" && (snap.kind === "device" || snap.kind === "sdk") ? (
              <Button type="button" variant="outline" size="sm" onClick={() => setError(null)}>
                重试轮询
              </Button>
            ) : null}
            <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => void cancel()}>
              {snap.status === "pending" ? "取消" : "返回"}
            </Button>
          </div>
        </>
      ) : (
        <div className="space-y-2">
          {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
          {protocol === "claude-code" ? (
            <div className="space-y-1">
              <Label>setup-token（备选）</Label>
              <Input
                type="password"
                value={setupToken}
                onChange={(e) => setSetupToken(e.target.value)}
                placeholder="粘贴 claude setup-token 的输出"
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={busy || !setupToken.trim()}
                onClick={() => void submit({ setupToken })}
              >
                使用 setup-token
              </Button>
            </div>
          ) : null}
          {protocol === "gemini-cli" || protocol === "codex" && error ? (
            <div className="space-y-1">
              <Label>{protocol === "codex" ? "导入专用于模型路由的 ~/.codex/auth.json" : "oauth_creds.json"}</Label>
              {protocol === "codex" && <p className="text-xs text-muted-foreground">仅在服务支持的地区使用。导入的账号供租户内的模型路由使用，刷新令牌轮换可能影响原 CLI 登录。</p>}
              <Textarea
                autoComplete="off"
                spellCheck={false}
                value={paste}
                onChange={(e) => setPaste(e.target.value)}
                placeholder='{"access_token":"...","refresh_token":"..."}'
              />
              <Button
                type="button"
                size="sm"
                disabled={busy || !paste.trim()}
                onClick={() => void submit({ credentialsJson: paste })}
              >
                提交凭据
              </Button>
            </div>
          ) : null}
          {authKind !== "paste" ? (
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void start()}>
              {authKind === "sdk" ? "打开 Cursor 登录" : "开始登录"}
            </Button>
          ) : null}
        </div>
      )}
    </div>
  );
}
