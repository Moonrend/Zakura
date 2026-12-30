"use client";

import { useEffect, useState } from "react";
import { MoreHorizontal, Plus } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { describeUserAgent, formatWhen } from "@/lib/device-from-ua";
import { ReauthFields, errMessage, reauthMethod, useReauth } from "@/components/account/code-field";
import { SettingsRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { MenuItem } from "@/components/ui/menu-item";

export type PasskeyCredential = { id: string; name: string | null; createdAt: string };

/** What else the account can sign in and verify with; decides whether a passkey may go. */
export type PasskeyContext = {
  hasPassword: boolean;
  identityCount: number;
  totp: boolean;
  email: boolean;
  /** 两步验证 is on, by choice or by team policy. */
  mfaOn: boolean;
};

// The server stores at most 40 bytes and cuts longer names mid-character.
const NAME_MAX_BYTES = 40;
const byteLength = (value: string) => new TextEncoder().encode(value).length;

function defaultName() {
  const device = describeUserAgent(navigator.userAgent);
  const name = device.os || device.browser || "Passkey";
  return byteLength(name) <= NAME_MAX_BYTES ? name : "Passkey";
}

/**
 * The 通行密钥 rows of a SettingsSection: one row to add (straight to the
 * browser's passkey prompt, named after this device), then one row per
 * passkey with rename and delete in its ⋯ menu.
 */
export function PasskeyRows({
  credentials,
  context,
  onChanged,
}: {
  credentials: PasskeyCredential[];
  context: PasskeyContext;
  onChanged: () => Promise<void> | void;
}) {
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [renameTarget, setRenameTarget] = useState<PasskeyCredential | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<PasskeyCredential | null>(null);

  async function add() {
    setAdding(true);
    setError(null);
    try {
      const { startRegistration } = await import("@simplewebauthn/browser");
      const options = await api<Record<string, unknown>>("/api/me/mfa/webauthn/register/options", {
        method: "POST",
      });
      const json = (options as { publicKey?: Record<string, unknown> }).publicKey ?? options;
      const response = await startRegistration({ optionsJSON: json } as never);
      await api("/api/me/mfa/webauthn/register", {
        method: "POST",
        json: { response, name: defaultName() },
      });
      await onChanged();
      toast.success("已添加通行密钥");
    } catch (err) {
      // The user closed the browser's prompt: nothing to report.
      if (err instanceof Error && (err.name === "NotAllowedError" || err.name === "AbortError")) return;
      if (err instanceof Error && err.name === "InvalidStateError") {
        setError("这台设备上已经有这个账号的通行密钥。");
        return;
      }
      setError(errMessage(err));
    } finally {
      setAdding(false);
    }
  }

  return (
    <>
      <SettingsRow
        label="通行密钥"
        description={
          credentials.length
            ? `已添加 ${credentials.length} 个。用指纹、面容或硬件密钥登录，也能用于两步验证。`
            : "用指纹、面容或硬件密钥登录，不用输入密码，也能用于两步验证。"
        }
      >
        <Button size="compact" variant="secondary" leadingIcon={Plus} loading={adding} onClick={() => void add()}>
          添加通行密钥
        </Button>
      </SettingsRow>
      {error ? (
        <p role="alert" className="text-caption text-destructive">
          {error}
        </p>
      ) : null}
      {credentials.map((credential) => (
        <SettingsRow
          key={credential.id}
          className="pl-4"
          label={credential.name || "Passkey"}
          description={`添加于 ${formatWhen(credential.createdAt)}`}
        >
          <DropdownMenu size="compact">
            <DropdownTrigger
              render={
                <Button variant="ghost" size="icon-compact" aria-label={`${credential.name || "Passkey"} 的操作`}>
                  <MoreHorizontal />
                </Button>
              }
            />
            <DropdownContent align="end">
              <MenuItem index={0} label="重命名" onSelect={() => setRenameTarget(credential)} />
              <MenuItem index={1} label="删除" destructive onSelect={() => setDeleteTarget(credential)} />
            </DropdownContent>
          </DropdownMenu>
        </SettingsRow>
      ))}
      <RenamePasskeyDialog target={renameTarget} onClose={() => setRenameTarget(null)} onRenamed={onChanged} />
      <DeletePasskeyDialog
        target={deleteTarget}
        onClose={() => setDeleteTarget(null)}
        onDeleted={onChanged}
        context={context}
        count={credentials.length}
      />
    </>
  );
}

function RenamePasskeyDialog({
  target,
  onClose,
  onRenamed,
}: {
  target: PasskeyCredential | null;
  onClose: () => void;
  onRenamed: () => Promise<void> | void;
}) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (target) {
      setName(target.name ?? "");
      setBusy(false);
      setError(null);
    }
  }, [target]);

  const tooLong = byteLength(name.trim()) > NAME_MAX_BYTES;

  async function save() {
    if (!target || !name.trim() || tooLong || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api(`/api/me/mfa/webauthn/${target.id}`, {
        method: "PATCH",
        json: { name: name.trim() },
      });
      await onRenamed();
      onClose();
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={Boolean(target)} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <DialogHeader>
            <DialogTitle>重命名通行密钥</DialogTitle>
            <DialogDescription>起一个能认出它的名字，比如设备或密码管理器的名字。</DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="passkey-rename-input">名称</FieldLabel>
            <Input
              id="passkey-rename-input"
              autoFocus
              aria-invalid={tooLong || undefined}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          {tooLong ? (
            <p role="alert" className="mt-2 text-caption text-destructive">名称太长，最多 40 个英文字符或 13 个汉字。</p>
          ) : null}
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={onClose}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!name.trim() || tooLong}>
              保存
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DeletePasskeyDialog({
  target,
  onClose,
  onDeleted,
  context,
  count,
}: {
  target: PasskeyCredential | null;
  onClose: () => void;
  onDeleted: () => Promise<void> | void;
  context: PasskeyContext;
  count: number;
}) {
  const open = Boolean(target);
  const method = reauthMethod({ totp: context.totp, email: context.email, hasPassword: context.hasPassword });
  const reauth = useReauth(method, open);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setBusy(false);
      setError(null);
    }
  }, [open]);

  const last = count <= 1;
  const blockedReason =
    last && !context.hasPassword && context.identityCount === 0
      ? "这是你唯一的登录方式，删除后就无法登录。先设置密码或连接第三方账号。"
      : last && context.mfaOn && !context.totp && !context.email
        ? "这是你唯一的两步验证方式。先设置验证器或邮箱验证码，或者关闭两步验证。"
        : method === "none"
          ? "删除前要确认是你本人，但这个账号没有密码、验证器或邮箱验证码。先设置密码。"
          : null;

  async function submit() {
    if (!target || busy || !reauth.body) return;
    setBusy(true);
    setError(null);
    try {
      await api(`/api/me/mfa/webauthn/${target.id}`, { method: "DELETE", json: reauth.body });
      await onDeleted();
      onClose();
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const name = target?.name || "Passkey";

  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (blockedReason) onClose();
            else if (reauth.needsSend) void reauth.send();
            else void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle className="pr-7 wrap-anywhere">删除通行密钥「{name}」？</DialogTitle>
            <DialogDescription>
              {blockedReason ??
                (method === "email" && !reauth.sent
                  ? "删除后不能再用它登录。先确认是你本人，我们会把 6 位验证码发到你的邮箱。"
                  : "删除后不能再用它登录。先确认是你本人。")}
            </DialogDescription>
          </DialogHeader>
          {blockedReason ? null : <ReauthFields reauth={reauth} id="passkey-delete-code" />}
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            {blockedReason ? (
              <Button type="submit">知道了</Button>
            ) : (
              <>
                <Button type="button" variant="secondary" disabled={busy} onClick={onClose}>
                  取消
                </Button>
                {reauth.needsSend ? (
                  <Button type="submit" loading={reauth.sending}>
                    发送验证码
                  </Button>
                ) : (
                  <Button type="submit" variant="destructive" loading={busy} disabled={!reauth.ready}>
                    删除通行密钥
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
