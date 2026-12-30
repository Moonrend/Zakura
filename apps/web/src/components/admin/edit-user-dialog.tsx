"use client";

import { useState } from "react";
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/admin";
import { Button } from "@/components/ui/button";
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

type EditableUser = { id: string; email: string; name: string | null };
export type SavedUser = { name: string | null; email: string; hasPassword: boolean };

/** 编辑用户资料或重置密码。只提交改动过的字段。 */
export function EditUserDialog({
  user,
  open,
  onOpenChange,
  onSaved,
}: {
  user: EditableUser | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** null when nothing changed and the dialog just closed. */
  onSaved: (saved: SavedUser | null) => void;
}) {
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [initialisedFor, setInitialisedFor] = useState<string | null>(null);

  // 打开时用当前用户初始化一次，之后交给本地状态
  if (open && user && initialisedFor !== user.id) {
    setInitialisedFor(user.id);
    setName(user.name ?? "");
    setEmail(user.email);
    setPassword("");
    setError(null);
  }
  if (!open && initialisedFor !== null) setInitialisedFor(null);

  async function submit() {
    if (!user) return;
    if (password && password.length < 8) {
      setError("新密码至少 8 位");
      return;
    }
    const json: Record<string, unknown> = {};
    if (name !== (user.name ?? "")) json.name = name;
    if (email !== user.email) json.email = email.trim();
    if (password) json.password = password;
    if (!Object.keys(json).length) {
      onSaved(null);
      onOpenChange(false);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ user: SavedUser }>(`/api/admin/users/${user.id}`, {
        method: "PATCH",
        json,
      });
      onSaved({ name: res.user.name, email: res.user.email, hasPassword: res.user.hasPassword });
      onOpenChange(false);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle className="pr-7">编辑用户</DialogTitle>
            <DialogDescription className="sr-only">修改用户邮箱、姓名或重置登录密码</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="edit-user-email">邮箱</FieldLabel>
              <Input
                id="edit-user-email"
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                autoComplete="off"
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-user-name">姓名</FieldLabel>
              <Input id="edit-user-name" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-user-password">新密码</FieldLabel>
              <Input
                id="edit-user-password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="new-password"
              />
              <FieldDescription>留空则不修改，至少 8 位。</FieldDescription>
            </Field>
          </div>
          {error ? (
            <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy}>
              保存
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
