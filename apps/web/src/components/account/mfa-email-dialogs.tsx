"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import {
  OtpField,
  ReauthFields,
  ResendButton,
  errMessage,
  reauthMethod,
  useReauth,
} from "@/components/account/code-field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

function useCountdown(active: boolean) {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    if (!active || seconds <= 0) return;
    const id = setInterval(() => setSeconds((s) => (s > 0 ? s - 1 : 0)), 1000);
    return () => clearInterval(id);
  }, [active, seconds]);
  return [seconds, setSeconds] as const;
}

function ErrorText({ error }: { error: string | null }) {
  return error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null;
}

export function EmailMfaEnrollDialog({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const [seconds, setSeconds] = useCountdown(open && sent);

  useEffect(() => {
    if (open) {
      setSent(false);
      setBusy(false);
      setError(null);
      setCode("");
      setSeconds(0);
    }
  }, [open, setSeconds]);

  async function send() {
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/mfa/email/start", { method: "POST" });
      setSent(true);
      setSeconds(60);
      setCode("");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function submit(value = code) {
    const digits = value.replace(/\D/g, "");
    if (digits.length !== 6 || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/mfa/email/enable", { method: "POST", json: { code: digits } });
      onOpenChange(false);
      onDone();
      toast.success("邮箱验证码已启用");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (sent) void submit();
            else void send();
          }}
        >
          <DialogHeader>
            <DialogTitle>启用邮箱验证码</DialogTitle>
            <DialogDescription>
              {sent
                ? "验证码已发到你的邮箱，10 分钟内有效。"
                : "登录时需要输入发到邮箱的 6 位验证码。先验证一次邮箱。"}
            </DialogDescription>
          </DialogHeader>

          {sent ? (
            <div className="flex flex-col gap-2">
              <OtpField id="email-enroll-code" value={code} onChange={setCode} onComplete={(v) => void submit(v)} />
              <ResendButton seconds={seconds} disabled={busy} onResend={() => void send()} />
            </div>
          ) : null}

          <ErrorText error={error} />

          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            {sent ? (
              <Button type="submit" loading={busy} disabled={code.length !== 6}>
                验证并启用
              </Button>
            ) : (
              <Button type="submit" loading={busy}>
                发送验证码
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function EmailMfaDisableDialog({
  open,
  onOpenChange,
  onDone,
  hasTotp,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
  hasTotp: boolean;
}) {
  const reauth = useReauth(hasTotp ? "totp" : "email", open);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (busy || !reauth.body) return;
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/mfa/email/disable", { method: "POST", json: reauth.body });
      onOpenChange(false);
      onDone();
      toast.success("已关闭邮箱验证码");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (reauth.needsSend) void reauth.send();
            else void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>关闭邮箱验证码</DialogTitle>
            <DialogDescription>
              {hasTotp
                ? "关闭后，登录时不再发送邮箱验证码。先用验证器确认是你本人。"
                : reauth.sent
                  ? "验证码已发到你的邮箱，输入后即可关闭。"
                  : "关闭前要确认是你本人，我们会把 6 位验证码发到你的邮箱。"}
            </DialogDescription>
          </DialogHeader>
          <ReauthFields reauth={reauth} id="email-disable-code" />
          <ErrorText error={error} />
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            {reauth.needsSend ? (
              <Button type="submit" loading={reauth.sending}>
                发送验证码
              </Button>
            ) : (
              <Button type="submit" variant="destructive" loading={busy} disabled={!reauth.ready}>
                关闭邮箱验证码
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function MfaDisableConfirmDialog({
  open,
  onOpenChange,
  onDone,
  hasTotp,
  hasEmail,
  hasPassword,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
  hasTotp: boolean;
  hasEmail: boolean;
  hasPassword: boolean;
}) {
  const method = reauthMethod({ totp: hasTotp, email: hasEmail, hasPassword });
  const reauth = useReauth(method, open);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (busy || !reauth.body) return;
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/mfa/enabled", { method: "PUT", json: { enabled: false, ...reauth.body } });
      onOpenChange(false);
      onDone();
      toast.success("已关闭两步验证");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const description =
    method === "totp"
      ? "关闭后，登录只需要密码或通行密钥。先用验证器或恢复码确认是你本人。"
      : method === "email"
        ? reauth.sent
          ? "验证码已发到你的邮箱，输入后即可关闭。"
          : "关闭后，登录只需要密码或通行密钥。先确认是你本人，我们会把 6 位验证码发到你的邮箱。"
        : method === "password"
          ? "关闭后，登录只需要密码或通行密钥。先输入当前密码确认是你本人。"
          : "这个账号没有密码、验证器或邮箱验证码，无法确认是你本人，所以不能关闭。先设置密码或验证器。";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (method === "none") onOpenChange(false);
            else if (reauth.needsSend) void reauth.send();
            else void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>关闭两步验证</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          <ReauthFields reauth={reauth} id="mfa-disable-code" />
          <ErrorText error={error} />
          <DialogFooter>
            {method === "none" ? (
              <Button type="submit">知道了</Button>
            ) : (
              <>
                <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
                  取消
                </Button>
                {reauth.needsSend ? (
                  <Button type="submit" loading={reauth.sending}>
                    发送验证码
                  </Button>
                ) : (
                  <Button type="submit" variant="destructive" loading={busy} disabled={!reauth.ready}>
                    关闭两步验证
                  </Button>
                )}
              </>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
