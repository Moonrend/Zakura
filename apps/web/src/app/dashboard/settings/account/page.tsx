"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { api, apiUrl } from "@/lib/api";
import {
  DEFAULT_CHAT_MODE_KEY,
  readDefaultChatMode,
  writeDefaultChatMode,
  type DefaultChatMode,
} from "@/lib/default-chat-mode";
import {
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { UserAvatar, compressAvatarFile } from "@/components/user-avatar";
import { Button } from "@/components/ui/button";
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
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useSaveStatus } from "@/hooks/use-save-status";

type Me = {
  user: {
    id: string;
    email: string;
    name: string | null;
    title?: string | null;
    bio?: string | null;
    emailVerified?: boolean;
    // The server omits it when false.
    hasPassword?: boolean;
    avatarRev?: number;
  };
  tenant?: {
    onboardingSteps?: Record<string, unknown> | string;
  };
};

function errMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}


const CHAT_MODES: Array<{ value: DefaultChatMode; label: string }> = [
  { value: "agent", label: "Agent" },
  { value: "bot", label: "Bot" },
];

export default function AccountSettingsPage() {
  const fileRef = useRef<HTMLInputElement>(null);
  const save = useSaveStatus();
  const [me, setMe] = useState<Me | null>(null);
  const [name, setName] = useState("");
  const [title, setTitle] = useState("");
  const [bio, setBio] = useState("");
  const [savingProfile, setSavingProfile] = useState(false);
  const [avatarBusy, setAvatarBusy] = useState(false);
  const [emailChangeOpen, setEmailChangeOpen] = useState(false);
  const [verifyBusy, setVerifyBusy] = useState(false);
  const [defaultChatMode, setDefaultChatMode] = useState<DefaultChatMode>("agent");

  const [loadError, setLoadError] = useState<string | null>(null);
  const load = useCallback(async (initial = false) => {
    setLoadError(null);
    const meRes = await api<Me>("/api/me", { cacheTtlMs: false });
    setMe(meRes);
    setDefaultChatMode(readDefaultChatMode(meRes.tenant?.onboardingSteps));
    // A refresh after an email change must not replace unsaved profile edits.
    if (initial) {
      setName(meRes.user.name ?? "");
      setTitle(meRes.user.title ?? "");
      setBio(meRes.user.bio ?? "");
    }
  }, []);

  const loadAccount = useCallback(() => {
    void load(true).catch((err) => setLoadError(errMessage(err)));
  }, [load]);

  useEffect(loadAccount, [loadAccount]);

  if (loadError && !me) {
    return (
      <PageShell width="narrow">
        <PageHeader title="账户" />
        <SettingsLoadError label="账户" error={loadError} onRetry={loadAccount} />
      </PageShell>
    );
  }
  if (!me) return <PageLoading />;

  const dirty =
    name !== (me.user.name ?? "") || title !== (me.user.title ?? "") || bio !== (me.user.bio ?? "");

  async function saveProfile() {
    setSavingProfile(true);
    try {
      await api("/api/me", { method: "PATCH", json: { name, title, bio } });
      // The server trims; match it so the form isn't left looking unsaved.
      setName(name.trim());
      setTitle(title.trim());
      setBio(bio.trim());
      setMe((prev) =>
        prev ? { ...prev, user: { ...prev.user, name: name.trim() || null, title: title.trim() || null, bio: bio.trim() || null } } : prev,
      );
      toast.success("资料已保存");
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setSavingProfile(false);
    }
  }

  async function uploadAvatar(file: File) {
    setAvatarBusy(true);
    try {
      const blob = await compressAvatarFile(file);
      const token = localStorage.getItem("zakura_session");
      const res = await fetch(apiUrl("/api/me/avatar"), {
        method: "POST",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        body: blob,
      });
      const data = (await res.json().catch(() => ({}))) as { error?: string; avatarRev?: number };
      if (!res.ok) throw new Error(data.error || "上传失败");
      setMe((prev) =>
        prev ? { ...prev, user: { ...prev.user, avatarRev: data.avatarRev ?? Date.now() } } : prev,
      );
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setAvatarBusy(false);
    }
  }

  async function removeAvatar() {
    setAvatarBusy(true);
    try {
      await api("/api/me/avatar", { method: "DELETE" });
      setMe((prev) => (prev ? { ...prev, user: { ...prev.user, avatarRev: 0 } } : prev));
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setAvatarBusy(false);
    }
  }

  async function sendVerification() {
    setVerifyBusy(true);
    try {
      const res = await api<{ sent: boolean }>("/api/me/verify-email", { method: "POST" });
      toast.success(res.sent ? "验证邮件已发送" : "系统邮件未配置，请联系管理员");
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setVerifyBusy(false);
    }
  }

  function changeChatMode(value: string) {
    const next: DefaultChatMode = value === "bot" ? "bot" : "agent";
    setDefaultChatMode(next);
    writeDefaultChatMode(next);
    window.dispatchEvent(new Event(DEFAULT_CHAT_MODE_KEY));
    // The choice is stored locally first; syncing it to the team is best effort.
    void save.run(() =>
      api("/api/tenant/onboarding", {
        method: "PATCH",
        json: { steps: { defaultChatMode: next } },
      }).then(() => undefined, () => undefined),
    );
  }

  const reload = () => void load().catch((err) => toast.error(errMessage(err)));

  return (
    <PageShell width="narrow">
      <PageHeader
        title="账户"
        description="团队成员看到的你，以及你的使用偏好。"
        actions={
          <>
            <SettingsSaveIndicator status={save.status} error={save.error} />
            <Button variant="secondary" render={<Link href={`/dashboard/people/${me.user.id}`} />}>
              查看主页
            </Button>
          </>
        }
      />

      <SettingsSection title="个人资料">
        <SettingsRow label="头像" description="显示在侧栏、对话和你的主页上。图片会裁成正方形。">
          <UserAvatar
            userId={me.user.id}
            name={me.user.name}
            email={me.user.email}
            avatarRev={me.user.avatarRev ?? 0}
            size="lg"
          />
          <input
            ref={fileRef}
            type="file"
            accept="image/*"
            className="hidden"
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file) void uploadAvatar(file);
            }}
          />
          <Button size="compact" variant="secondary" loading={avatarBusy} onClick={() => fileRef.current?.click()}>
            更换头像
          </Button>
          {me.user.avatarRev ? (
            <Button size="compact" variant="ghost" disabled={avatarBusy} onClick={() => void removeAvatar()}>
              移除头像
            </Button>
          ) : null}
        </SettingsRow>

        <SettingsRow
          label="邮箱"
          description={
            me.user.emailVerified
              ? me.user.email
              : `${me.user.email} 尚未验证，验证后才能接收通知邮件。`
          }
        >
          {!me.user.emailVerified ? (
            <Button size="compact" variant="secondary" loading={verifyBusy} onClick={() => void sendVerification()}>
              发送验证邮件
            </Button>
          ) : null}
          <Button size="compact" variant="secondary" onClick={() => setEmailChangeOpen(true)}>
            更改邮箱
          </Button>
        </SettingsRow>

        <SettingsRow label="显示名称" description="团队成员看到的名字。" htmlFor="account-name">
          <Input
            id="account-name"
            className="w-60"
            value={name}
            maxLength={40}
            onChange={(e) => setName(e.target.value)}
          />
        </SettingsRow>

        <SettingsRow label="头衔" description="显示在你的主页上，比如职位。" htmlFor="account-title">
          <Input
            id="account-title"
            className="w-60"
            value={title}
            maxLength={50}
            onChange={(e) => setTitle(e.target.value)}
          />
        </SettingsRow>

        <SettingsRow label="简介" description={`显示在你的主页上，最多 280 字，已写 ${bio.length} 字。`} htmlFor="account-bio" stacked>
          <Textarea
            id="account-bio"
            value={bio}
            maxLength={280}
            onChange={(e) => setBio(e.target.value)}
          />
        </SettingsRow>

        <SettingsFooter>
          <Button loading={savingProfile} disabled={!dirty} onClick={() => void saveProfile()}>
            保存
          </Button>
        </SettingsFooter>
      </SettingsSection>

      <SettingsSection title="偏好">
        <SettingsRow label="默认对话模式" description="打开对话时先进入的模式。">
          <Select value={defaultChatMode} onValueChange={changeChatMode}>
            <SelectTrigger className="w-40" aria-label="默认对话模式" />
            <SelectContent>
              {CHAT_MODES.map((mode, index) => (
                <SelectItem key={mode.value} index={index} value={mode.value}>
                  {mode.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSection>

      <EmailChangeDialog
        open={emailChangeOpen}
        onOpenChange={setEmailChangeOpen}
        hasPassword={me.user.hasPassword === true}
        onDone={reload}
      />
    </PageShell>
  );
}

function EmailChangeDialog({
  open,
  onOpenChange,
  hasPassword,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  hasPassword: boolean;
  onDone: () => void;
}) {
  const [newEmail, setNewEmail] = useState("");
  const [currentPassword, setCurrentPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setNewEmail("");
      setCurrentPassword("");
      setBusy(false);
      setError(null);
    }
  }, [open]);

  const ready = Boolean(newEmail.trim()) && (!hasPassword || Boolean(currentPassword));

  async function submit() {
    if (!ready || busy) return;
    setBusy(true);
    setError(null);
    try {
      const json = hasPassword
        ? { newEmail: newEmail.trim(), currentPassword }
        : { newEmail: newEmail.trim() };
      const res = await api<{ sent: boolean }>("/api/me/email", { method: "POST", json });
      onOpenChange(false);
      onDone();
      toast.success("邮箱已更新", {
        description: res.sent ? "验证邮件已发送到新邮箱" : "系统邮件未配置，请稍后在验证邮箱处重发",
      });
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
            <DialogTitle>更改邮箱</DialogTitle>
            <DialogDescription>改后要用新邮箱登录，旧邮箱不能再登录，也不再收到通知。我们会给新邮箱发一封验证邮件。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="email-new">新邮箱</FieldLabel>
              <Input
                id="email-new"
                type="email"
                autoComplete="email"
                autoFocus
                value={newEmail}
                onChange={(e) => setNewEmail(e.target.value)}
              />
            </Field>
            {hasPassword ? (
              <Field>
                <FieldLabel htmlFor="email-current-password">当前密码</FieldLabel>
                <Input
                  id="email-current-password"
                  type="password"
                  autoComplete="current-password"
                  value={currentPassword}
                  onChange={(e) => setCurrentPassword(e.target.value)}
                />
              </Field>
            ) : null}
          </div>
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!ready}>
              更改邮箱
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
