"use client";

import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { QrSvg } from "@/lib/qr";
import { RecoveryCodesView } from "@/components/account/recovery-codes";
import { OtpField, SecondFactorField, errMessage, type SecondFactorMode } from "@/components/account/code-field";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { InputCopy } from "@/components/ui/input-copy";

function SavedCheck({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-2 text-body">
      <Checkbox checked={checked} onCheckedChange={onChange} className="mt-0.5" />
      {children}
    </label>
  );
}

export function TotpSetupDialog({
  open,
  onOpenChange,
  onDone,
  replacing = false,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
  /** An authenticator is already set up: finishing replaces it and its recovery codes. */
  replacing?: boolean;
}) {
  const [step, setStep] = useState<"verify" | "scan" | "recovery">("scan");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [secret, setSecret] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [code, setCode] = useState("");
  const [proofMode, setProofMode] = useState<SecondFactorMode>("totp");
  const [proof, setProof] = useState("");
  const [recovery, setRecovery] = useState<string[] | null>(null);
  const [saved, setSaved] = useState(false);
  const startedFor = useRef(false);
  const started = Boolean(secret) && step !== "recovery";
  const blocking = step === "recovery" && !saved;

  // Replacing an authenticator needs the current one (or a recovery code) first.
  async function begin(current?: Record<string, string>) {
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ secret: string; otpauthUrl: string }>("/api/me/mfa/totp/start", {
        method: "POST",
        ...(current ? { json: current } : {}),
      });
      setSecret(res);
      setStep("scan");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function verifyCurrent() {
    const trimmed = proof.trim();
    if (trimmed.length < 6 || busy) return;
    void begin(proofMode === "recovery" ? { recoveryCode: trimmed } : { code: trimmed });
  }

  // Opening the dialog is the choice to set one up: fetch the secret right away,
  // unless the current authenticator has to be confirmed first.
  useEffect(() => {
    if (!open) {
      startedFor.current = false;
      return;
    }
    if (startedFor.current) return;
    startedFor.current = true;
    setStep(replacing ? "verify" : "scan");
    setSecret(null);
    setCode("");
    setProofMode("totp");
    setProof("");
    setError(null);
    setRecovery(null);
    setSaved(false);
    if (!replacing) void begin();
  }, [open]);

  async function close(next: boolean) {
    if (next) {
      onOpenChange(true);
      return;
    }
    if (blocking) return;
    if (started) {
      await api("/api/me/mfa/totp/cancel", { method: "POST" }).catch(() => undefined);
    }
    onOpenChange(false);
  }

  async function enable(nextCode: string) {
    const trimmed = nextCode.replace(/\s+/g, "");
    if (trimmed.length !== 6 || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ recoveryCodes: string[] }>("/api/me/mfa/totp/enable", {
        method: "POST",
        json: { code: trimmed },
      });
      setRecovery(res.recoveryCodes);
      setCode("");
      setStep("recovery");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function finish() {
    onOpenChange(false);
    onDone();
    toast.success(replacing ? "验证器已更换" : "验证器已启用");
  }

  return (
    <Dialog open={open} onOpenChange={(next) => void close(next)}>
      <DialogContent size="sm" showCloseButton={!blocking} className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (step === "verify") verifyCurrent();
            else if (step === "scan") void enable(code);
            else if (saved) finish();
          }}
        >
          <DialogHeader>
            <DialogTitle>{replacing ? "更换验证器" : "设置验证器"}</DialogTitle>
            <DialogDescription>
              {step === "verify"
                ? "先用当前的验证器确认是你本人。验证器已经不在身边时，可以改用恢复码。"
                : step === "scan"
                ? replacing
                  ? "用新的验证器扫描二维码，然后输入它显示的 6 位数字。完成后，旧验证器和旧恢复码都会失效。"
                  : "用验证器应用扫描二维码，然后输入它显示的 6 位数字。"
                : "验证器已绑定。验证器丢失时，用这些恢复码登录，每个只能用一次。它们只显示这一次。"}
            </DialogDescription>
          </DialogHeader>

          {step === "verify" ? (
            <SecondFactorField
              id="totp-replace-current"
              mode={proofMode}
              onModeChange={(next) => {
                setProofMode(next);
                setProof("");
                setError(null);
              }}
              value={proof}
              onChange={setProof}
            />
          ) : step === "scan" ? (
            <div className="flex flex-col gap-4">
              {secret ? (
                <QrSvg value={secret.otpauthUrl} label="验证器二维码" className="mx-auto" />
              ) : (
                <div aria-hidden className="mx-auto size-44 rounded-md bg-hover" />
              )}
              <InputCopy label="无法扫码时手动输入密钥" value={secret?.secret ?? ""} disabled={!secret} />
              <OtpField
                id="totp-enable-code"
                value={code}
                onChange={setCode}
                onComplete={(value) => void enable(value)}
                disabled={!secret}
              />
            </div>
          ) : recovery ? (
            <div className="flex flex-col gap-4">
              <RecoveryCodesView codes={recovery} />
              <SavedCheck checked={saved} onChange={setSaved}>我已把恢复码存到密码管理器或离线位置</SavedCheck>
            </div>
          ) : null}

          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}

          <DialogFooter>
            {step === "verify" ? (
              <>
                <Button type="button" variant="secondary" onClick={() => void close(false)}>
                  取消
                </Button>
                <Button type="submit" loading={busy} disabled={proof.trim().length < 6}>
                  继续
                </Button>
              </>
            ) : step === "scan" ? (
              <>
                <Button type="button" variant="secondary" onClick={() => void close(false)}>
                  取消
                </Button>
                {!secret && error ? (
                  <Button type="button" loading={busy} onClick={() => void begin()}>
                    重试
                  </Button>
                ) : (
                  <Button type="submit" loading={busy && Boolean(secret)} disabled={!secret || code.length !== 6}>
                    验证并启用
                  </Button>
                )}
              </>
            ) : (
              <Button type="submit" disabled={!saved}>
                完成
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TotpDisableDialog({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [mode, setMode] = useState<SecondFactorMode>("totp");
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setMode("totp");
      setValue("");
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    const trimmed = value.trim();
    if (trimmed.length < 6 || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api("/api/me/mfa/totp/disable", {
        method: "POST",
        json: mode === "recovery" ? { recoveryCode: trimmed } : { code: trimmed },
      });
      onOpenChange(false);
      onDone();
      toast.success("已关闭验证器");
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
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>关闭验证器</DialogTitle>
            <DialogDescription>关闭后，登录不再需要验证器，现有恢复码也会作废。</DialogDescription>
          </DialogHeader>
          <SecondFactorField
            id="totp-disable-code"
            mode={mode}
            onModeChange={(next) => {
              setMode(next);
              setValue("");
              setError(null);
            }}
            value={value}
            onChange={setValue}
          />
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" variant="destructive" loading={busy} disabled={value.trim().length < 6}>
              关闭验证器
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function RecoveryRotateDialog({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [recovery, setRecovery] = useState<string[] | null>(null);
  const [saved, setSaved] = useState(false);
  const blocking = Boolean(recovery) && !saved;

  useEffect(() => {
    if (open) {
      setCode("");
      setBusy(false);
      setError(null);
      setRecovery(null);
      setSaved(false);
    }
  }, [open]);

  async function rotate(value = code) {
    const trimmed = value.replace(/\s+/g, "");
    if (trimmed.length !== 6 || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ recoveryCodes: string[] }>("/api/me/mfa/totp/recovery", {
        method: "POST",
        json: { code: trimmed },
      });
      setRecovery(res.recoveryCodes);
      setCode("");
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function finish() {
    onOpenChange(false);
    onDone();
    toast.success("恢复码已更新");
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && blocking) return;
        onOpenChange(next);
      }}
    >
      <DialogContent size="sm" showCloseButton={!blocking} className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!recovery) void rotate();
            else if (saved) finish();
          }}
        >
          <DialogHeader>
            <DialogTitle>重新生成恢复码</DialogTitle>
            <DialogDescription>
              {recovery
                ? "旧恢复码已作废。新的恢复码只显示这一次，请现在保存。"
                : "生成后，之前未用过的恢复码立刻失效。"}
            </DialogDescription>
          </DialogHeader>
          {recovery ? (
            <div className="flex flex-col gap-4">
              <RecoveryCodesView codes={recovery} />
              <SavedCheck checked={saved} onChange={setSaved}>我已保存新的恢复码</SavedCheck>
            </div>
          ) : (
            <OtpField id="totp-rotate-code" label="验证器上的 6 位验证码" value={code} onChange={setCode} />
          )}
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            {recovery ? (
              <Button type="submit" disabled={!saved}>
                完成
              </Button>
            ) : (
              <>
                <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
                  取消
                </Button>
                <Button type="submit" loading={busy} disabled={code.length !== 6}>
                  生成新恢复码
                </Button>
              </>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
