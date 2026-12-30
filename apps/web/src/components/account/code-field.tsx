"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export const quietLinkClass =
  "inline-flex w-fit items-center gap-1 rounded-[2px] text-caption text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50";

export function errMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

/** A 6-digit one-time code. `onComplete` fires when the sixth digit lands. */
export function OtpField({
  id,
  label = "6 位验证码",
  value,
  onChange,
  onComplete,
  disabled,
}: {
  id: string;
  label?: string;
  value: string;
  onChange: (value: string) => void;
  onComplete?: (value: string) => void;
  disabled?: boolean;
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        autoFocus
        inputMode="numeric"
        autoComplete="one-time-code"
        maxLength={6}
        placeholder="000000"
        className="font-mono tabular-nums"
        disabled={disabled}
        value={value}
        onChange={(e) => {
          const next = e.target.value.replace(/\D/g, "").slice(0, 6);
          onChange(next);
          if (next.length === 6) onComplete?.(next);
        }}
      />
    </Field>
  );
}

export type SecondFactorMode = "totp" | "recovery";

/** The authenticator code, or a recovery code when the authenticator is gone. */
export function SecondFactorField({
  id,
  mode,
  onModeChange,
  value,
  onChange,
}: {
  id: string;
  mode: SecondFactorMode;
  onModeChange: (mode: SecondFactorMode) => void;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <div className="flex flex-col gap-2">
      <Field>
        <FieldLabel htmlFor={id}>{mode === "recovery" ? "恢复码" : "验证器上的 6 位验证码"}</FieldLabel>
        <Input
          key={mode}
          id={id}
          autoFocus
          autoComplete={mode === "totp" ? "one-time-code" : "off"}
          inputMode={mode === "totp" ? "numeric" : "text"}
          placeholder={mode === "totp" ? "000000" : undefined}
          className="font-mono"
          value={value}
          onChange={(e) =>
            onChange(mode === "totp" ? e.target.value.replace(/\D/g, "").slice(0, 6) : e.target.value)
          }
        />
      </Field>
      <button
        type="button"
        className={quietLinkClass}
        onClick={() => onModeChange(mode === "totp" ? "recovery" : "totp")}
      >
        {mode === "totp" ? "验证器不在身边？改用恢复码" : "改用验证器验证码"}
      </button>
    </div>
  );
}

/** "重新发送验证码" with its 60s countdown. */
export function ResendButton({
  seconds,
  disabled,
  onResend,
}: {
  seconds: number;
  disabled?: boolean;
  onResend: () => void;
}) {
  return (
    <button type="button" className={quietLinkClass} disabled={seconds > 0 || disabled} onClick={onResend}>
      {seconds > 0 ? `${seconds} 秒后可重新发送` : "重新发送验证码"}
    </button>
  );
}

/**
 * How the server lets this account prove it is you before a sensitive change:
 * the authenticator (or a recovery code), else an email code, else the password.
 * "none" means the account has none of them, so the change can't be made.
 */
export type ReauthMethod = "totp" | "email" | "password" | "none";

export function reauthMethod(f: { totp: boolean; email: boolean; hasPassword: boolean }): ReauthMethod {
  if (f.totp) return "totp";
  if (f.email) return "email";
  if (f.hasPassword) return "password";
  return "none";
}

export function useReauth(method: ReauthMethod, open: boolean) {
  const [mode, setMode] = useState<SecondFactorMode>("totp");
  const [value, setValue] = useState("");
  const [sent, setSent] = useState(false);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [seconds, setSeconds] = useState(0);

  useEffect(() => {
    if (open) {
      setMode("totp");
      setValue("");
      setSent(false);
      setSending(false);
      setSendError(null);
      setSeconds(0);
    }
  }, [open]);

  useEffect(() => {
    if (!open || seconds <= 0) return;
    const id = setInterval(() => setSeconds((s) => (s > 0 ? s - 1 : 0)), 1000);
    return () => clearInterval(id);
  }, [open, seconds]);

  async function send() {
    setSending(true);
    setSendError(null);
    try {
      await api("/api/me/mfa/email/challenge", { method: "POST" });
      setSent(true);
      setSeconds(60);
      setValue("");
    } catch (err) {
      setSendError(errMessage(err));
    } finally {
      setSending(false);
    }
  }

  const trimmed = value.trim();
  const ready =
    method === "totp"
      ? trimmed.length >= 6
      : method === "email"
        ? sent && trimmed.length === 6
        : method === "password"
          ? trimmed.length > 0
          : false;
  const body: Record<string, string> | null = !ready
    ? null
    : method === "totp"
      ? mode === "recovery" ? { recoveryCode: trimmed } : { totp: trimmed }
      : method === "email"
        ? { emailCode: trimmed }
        : { currentPassword: value };
  /** Email codes have to be sent before they can be typed. */
  const needsSend = method === "email" && !sent;

  return { method, mode, setMode, value, setValue, sent, sending, sendError, seconds, send, ready, body, needsSend };
}

export type Reauth = ReturnType<typeof useReauth>;

export function ReauthFields({ reauth, id }: { reauth: Reauth; id: string }) {
  if (reauth.method === "totp") {
    return (
      <SecondFactorField
        id={id}
        mode={reauth.mode}
        onModeChange={(next) => {
          reauth.setMode(next);
          reauth.setValue("");
        }}
        value={reauth.value}
        onChange={reauth.setValue}
      />
    );
  }
  if (reauth.method === "email") {
    return (
      <div className="flex flex-col gap-2">
        {reauth.sent ? (
          <>
            <OtpField id={id} label="邮箱收到的 6 位验证码" value={reauth.value} onChange={reauth.setValue} />
            <ResendButton seconds={reauth.seconds} disabled={reauth.sending} onResend={() => void reauth.send()} />
          </>
        ) : null}
        {reauth.sendError ? <p role="alert" className="text-body text-destructive">{reauth.sendError}</p> : null}
      </div>
    );
  }
  if (reauth.method === "password") {
    return (
      <Field>
        <FieldLabel htmlFor={id}>当前密码</FieldLabel>
        <Input
          id={id}
          type="password"
          autoFocus
          autoComplete="current-password"
          value={reauth.value}
          onChange={(e) => reauth.setValue(e.target.value)}
        />
      </Field>
    );
  }
  return null;
}
