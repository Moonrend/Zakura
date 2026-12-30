"use client";

import { useState } from "react";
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
import { Textarea } from "@/components/ui/textarea";

const PRESETS = [
  "违反使用条款",
  "滥用资源 / 异常用量",
  "垃圾内容或骚扰",
  "安全风险，待人工复核",
];

/** 封号弹窗：可选原因，原因会展示给被封用户。onConfirm 抛错时错误显示在弹窗内。 */
export function SuspendDialog({
  open,
  onOpenChange,
  subject,
  scope,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 被封对象的展示名，如邮箱或团队名 */
  subject: string;
  scope: "user" | "tenant";
  onConfirm: (reason: string) => Promise<void>;
}) {
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The closing dialog keeps its text while it animates out, after the caller clears its target.
  const [shownSubject, setShownSubject] = useState(subject);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setReason("");
      setBusy(false);
      setError(null);
    }
  }
  if (open && subject !== shownSubject) setShownSubject(subject);

  const label = scope === "user" ? "用户" : "团队";

  async function submit() {
    setBusy(true);
    setError(null);
    try {
      await onConfirm(reason.trim());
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
            <DialogTitle className="pr-7">封禁{label}</DialogTitle>
            <DialogDescription className="wrap-anywhere">
              {shownSubject} 将立即失去访问权限，已登录的会话在下一次请求时被拒绝。
              {scope === "tenant" ? "所有成员都将无法访问该团队。" : ""}
            </DialogDescription>
          </DialogHeader>

          <Field>
            <FieldLabel htmlFor="suspend-reason">原因</FieldLabel>
            <Textarea
              id="suspend-reason"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  void submit();
                }
              }}
              rows={3}
            />
            <FieldDescription>可选，会展示给对方。</FieldDescription>
            <div className="-ml-2 flex flex-wrap gap-1">
              {PRESETS.map((preset) => (
                <Button
                  key={preset}
                  type="button"
                  size="compact"
                  variant="ghost"
                  onClick={() => setReason(preset)}
                >
                  {preset}
                </Button>
              ))}
            </div>
          </Field>

          {error ? (
            <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
              {error}
            </p>
          ) : null}

          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" variant="destructive" loading={busy}>
              封禁{label}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
