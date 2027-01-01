"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { ChevronRight, CircleAlert, LogIn, SquareTerminal } from "lucide-react";
import { AcpAccessDialog, AcpOfflineDialog, AcpVerificationDialog } from "@/components/acp-access-dialog";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { notifyAcpStartFailed } from "@/components/workspace-image-upgrade-dialog";
import { ACP_START_ACTION_LABELS } from "@/lib/acp-start-errors";
import type { AcpAccessIssue, AcpLoginChoice } from "@/lib/acp-access";
import type { AcpDeviceAttempt } from "@/lib/acp";
import type { ChatAcpAuthMethod } from "./chat-helpers";

type Props = {
  issue: AcpAccessIssue;
  profileId: string;
  label: string;
  settingsHref: string | null;
  deviceHref: string | null;
  busy: boolean;
  disabled: boolean;
  suspended: boolean;
  prepareLogin: boolean;
  choices: AcpLoginChoice[];
  login: { method: ChatAcpAuthMethod; attempt: AcpDeviceAttempt; cancelling: boolean } | null;
  authDetail: string | null;
  challengeError?: string;
  retry: { allowed: boolean; methodId?: string; detail?: string; cancelUnconfirmed?: boolean } | null;
  warning?: string;
  onRetry: () => void;
  onChoose: (choice: AcpLoginChoice) => void;
  onLoginAction: (action: "poll" | "cancel") => void;
  onChallenge: (action: "accept" | "decline") => void;
};

/** The parent keys this by conversation and issue, never by poll or challenge. */
export function AcpAccessPrompt({ issue, profileId, label, settingsHref, deviceHref, busy, disabled, choices,
  login, authDetail, challengeError, retry, warning, suspended, prepareLogin, onRetry, onChoose, onLoginAction, onChallenge }: Props) {
  const [open, setOpen] = useState(true);
  const [selected, setSelected] = useState("");
  const cancelling = useRef(false);
  useEffect(() => {
    if (!cancelling.current || busy) return;
    cancelling.current = false;
    if (!login && !authDetail) setOpen(false);
  }, [login, busy, authDetail]);
  if (suspended) return null;
  const choice = choices.find(item => item.key === selected) ?? choices[0];
  const common = { open, profileId, onClose: () => setOpen(false) };
  const signingIn = issue.action === "authenticate";
  const title = signingIn ? `登录 ${label}` : issue.action === "devices" ? "运行设备离线" : `${label} 暂时不可用`;
  const settings = settingsHref && <Button render={<Link href={settingsHref} />}>Agent 设置</Button>;
  function content() {
    if (issue.action === "devices") return <AcpOfflineDialog {...common} label={label} busy={busy || disabled} deviceHref={deviceHref} onRetry={onRetry} detail={issue.detail} />;
    if (signingIn && login) {
      const attempt = login.attempt;
      const cancel = () => { cancelling.current = true; onLoginAction("cancel"); };
      return <AcpVerificationDialog {...common} key={attempt.attemptId} title={title} code={attempt.userCode}
        uri={attempt.verificationUri} expiresAt={attempt.expiresAt} instruction={busy ? authDetail ?? undefined : undefined}
        onCancel={cancel} cancelling={login.cancelling}
        onAccept={attempt.challengeId ? () => onChallenge("accept") : undefined}
        onDecline={attempt.challengeId ? () => onChallenge("decline") : undefined}
        detail={retry?.detail} error={retry?.cancelUnconfirmed ? authDetail ?? undefined : challengeError}
        onResume={!busy && retry?.allowed ? () => onLoginAction("poll") : undefined} />;
    }
    if (signingIn) {
      const retrying = retry?.methodId && retry.methodId === choice?.method?.id;
      const verb = choice?.kind === "terminal" ? "打开终端" : choice?.kind === "device" ? "获取设备码" : retrying ? "重新登录" : "开始登录";
      const action = prepareLogin && !choice ? <Button loading={busy} disabled={disabled} onClick={onRetry}>查看登录方式</Button>
        : choice && (retry?.allowed !== false || choice.kind === "terminal")
        ? <Button loading={busy} disabled={disabled} leadingIcon={choice.kind === "terminal" ? SquareTerminal : undefined}
            onClick={() => {
              if (choice.kind !== "agent") setOpen(false);
              onChoose(choice);
            }}>{verb}</Button> : settings;
      const failed = !busy && !!authDetail && !!retry?.methodId;
      return <AcpAccessDialog {...common} title={title} cancelLabel={busy ? "稍后查看" : undefined}
        description={failed ? authDetail : issue.message} action={action} detail={retry?.detail}
        error={!failed && !busy && authDetail ? authDetail : undefined}>
        {warning && <p className="wrap-anywhere">{warning}</p>}
        {choices.length > 1 && <div className="flex flex-col gap-2">
          <label htmlFor="acp-login-method" className="font-medium">登录方式</label>
          <Select value={choice.key} onValueChange={setSelected} disabled={busy || disabled}>
            <SelectTrigger id="acp-login-method" className="w-full" />
            <SelectContent>{choices.map((item, index) => <SelectItem key={item.key} index={index} value={item.key}>{item.label}</SelectItem>)}</SelectContent>
          </Select>
        </div>}
        {choice?.method?.description && <p className="wrap-anywhere text-muted-foreground">{choice.method.description}</p>}
        {busy && authDetail && <p role="status">{authDetail}</p>}
      </AcpAccessDialog>;
    }
    const action = issue.action === "prepare_image" ? <Button onClick={() => { setOpen(false); notifyAcpStartFailed(); }}>准备镜像</Button>
      : issue.action === "settings" || issue.action === "login" ? settings
      : issue.action === "retry" ? <Button disabled={disabled} loading={busy} onClick={onRetry}>{ACP_START_ACTION_LABELS.retry}</Button> : null;
    return <AcpAccessDialog {...common} title={title} action={action} description={issue.message} detail={issue.detail} />;
  }
  return <>
    {!open && <div className="mx-auto mb-2 max-w-3xl">
      <Button variant="secondary" className="max-w-full" aria-haspopup="dialog" leadingIcon={signingIn ? LogIn : CircleAlert}
        trailingIcon={ChevronRight} onClick={() => setOpen(true)}>
        <span className="truncate">{login ? "查看登录进度" : title}</span>
      </Button>
    </div>}
    {content()}
  </>;
}
