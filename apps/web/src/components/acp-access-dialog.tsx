"use client";

import { useState, type ReactNode } from "react";
import Link from "next/link";
import { Check, ChevronRight, ExternalLink, MonitorOff } from "lucide-react";
import { RuntimeIcon } from "@/components/chat/runtime-icon";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { safeConnectionText } from "@/lib/connection-text";
import { acpVerificationLink } from "@/lib/acp-login";

type AccessProps = {
  open?: boolean;
  profileId: string;
  title: string;
  description: string;
  children?: ReactNode;
  error?: string;
  detail?: string;
  action?: ReactNode;
  cancelLabel?: string;
  showCloseButton?: boolean;
  cancelling?: boolean;
  onClose: () => void;
  onCancel?: () => void;
};

/** One surface for a blocked Agent, its sign-in and its recovery action. */
export function AcpAccessDialog({ open = true, profileId, title, description, children, error, detail, action,
  cancelLabel, cancelling, onClose, onCancel, showCloseButton = false }: AccessProps) {
  const showDetail = detail && detail !== description && detail !== error;
  return (
    <Dialog open={open} disablePointerDismissal={!!onCancel} onOpenChange={next => { if (!next && !cancelling) onClose(); }}>
      <DialogContent size="sm" showCloseButton={showCloseButton}>
        <DialogHeader className="gap-2">
          <DialogTitle className="flex items-center gap-2">
            <RuntimeIcon id={profileId} className="size-5" />
            <span className="min-w-0 wrap-anywhere">{title}</span>
          </DialogTitle>
          <DialogDescription className="wrap-anywhere" aria-live="polite">{safeConnectionText(description)}</DialogDescription>
        </DialogHeader>
        {(children || error || showDetail) && <div className="flex min-w-0 flex-col gap-3 text-body">
          {children}
          {error && <p role="alert" className="wrap-anywhere text-destructive">{safeConnectionText(error)}</p>}
          {showDetail && (
            <details className="group">
              <summary className="flex cursor-pointer list-none items-center gap-1 text-muted-foreground hover:text-foreground">
                <ChevronRight className="size-4 group-open:rotate-90" />错误详情
              </summary>
              <pre className="mt-2 max-h-40 overflow-auto font-mono text-caption whitespace-pre-wrap wrap-anywhere">{safeConnectionText(detail)}</pre>
            </details>
          )}
        </div>}
        <DialogFooter className="flex-wrap">
          {!showCloseButton && <Button variant="secondary" loading={cancelling} onClick={onCancel ?? onClose}>{cancelLabel ?? (action ? "取消" : "关闭")}</Button>}
          {action}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function AcpOfflineDialog({ profileId, label, deviceHref, onRetry, busy, ...props }: {
  profileId: string; label: string; deviceHref?: string | null; onRetry?: () => void; busy?: boolean;
} & Pick<AccessProps, "open" | "onClose" | "detail">) {
  const link = deviceHref && <Link href={deviceHref} />;
  return <AcpAccessDialog {...props} profileId={profileId} title="运行设备离线"
    description={deviceHref ? `${label} 无法连接到运行设备。请先启动设备上的代理，再回到这里重试。` : `${label} 无法连接到运行设备。请联系设备管理员，设备上线后再试。`}
    showCloseButton={!!link && !!onRetry}
    action={(link || onRetry) && <>
      {onRetry && <Button variant={link ? "secondary" : "primary"} loading={busy} onClick={onRetry}>重试</Button>}
      {link && <Button leadingIcon={MonitorOff} render={link}>查看设备</Button>}
    </>} />;
}

type VerificationProps = Pick<AccessProps, "open" | "profileId" | "title" | "onClose" | "onCancel" | "cancelling" | "cancelLabel" | "error" | "detail"> & {
  code?: string;
  uri?: string;
  expiresAt?: string;
  instruction?: string;
  onAccept?: () => void;
  onDecline?: () => void;
  onResume?: () => void;
};

/** A link is never opened by polling. Only a click can acknowledge a challenge. */
export function AcpVerificationDialog({ code, uri, expiresAt, instruction, onAccept, onDecline, onResume, ...props }: VerificationProps) {
  const link = acpVerificationLink(uri);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState(false);
  const expiry = Date.parse(expiresAt ?? "");
  const copy = async () => {
    if (!code) return;
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      setCopyError(false);
    } catch { setCopyError(true); }
  };
  const description = props.cancelling ? "正在取消本次登录…"
    : onResume ? "暂时无法获取结果，可继续检查本次授权。"
    : code ? "在授权页输入设备码，完成后将自动登录。"
    : link ? "在浏览器中授权，完成后将自动登录。"
    : instruction || "正在等待 Agent 提供登录信息…";
  const action = props.cancelling ? null : onResume ? <Button onClick={onResume}>继续检查</Button>
    : link ? <Button trailingIcon={ExternalLink} render={<a href={link.href} target="_blank" rel="noopener noreferrer" />}
        onClick={() => { if (code) void copy(); onAccept?.(); }}>{code ? "复制并打开授权页" : "打开授权页"}</Button>
    : code ? <Button leadingIcon={copied ? Check : undefined} onClick={() => void copy()}>{copied ? "已复制" : "复制设备码"}</Button> : null;
  return (
    <AcpAccessDialog {...props} description={description} action={action} cancelLabel={props.cancelLabel ?? "取消登录"}>
      {!props.cancelling && <>
        {code && !onResume && <div className="flex flex-col gap-1 border-y border-border py-4 text-center">
          <code className="select-all font-mono text-[24px] leading-8 wrap-anywhere" dir="ltr">{code}</code>
          {Number.isFinite(expiry) && <span className="text-caption text-muted-foreground">有效至 {new Date(expiry).toLocaleTimeString()}</span>}
          {copyError && <span role="alert" className="text-caption text-destructive">复制失败，请手动复制设备码。</span>}
        </div>}
        {link && !onResume && <details className="group min-w-0">
          <summary className="flex cursor-pointer list-none items-center gap-1 text-muted-foreground hover:text-foreground">
            <ChevronRight className="size-4 shrink-0 group-open:rotate-90" />
            <bdi className="min-w-0 wrap-anywhere" dir="ltr">{link.hostname}</bdi>
          </summary>
          <p className="mt-2 max-h-28 select-all overflow-y-auto font-mono text-caption wrap-anywhere" dir="ltr">{link.href}</p>
        </details>}
        {onDecline && !onResume && <button type="button" className="self-start text-muted-foreground underline underline-offset-2 hover:text-foreground" onClick={onDecline}>拒绝打开此链接</button>}
      </>}
    </AcpAccessDialog>
  );
}
