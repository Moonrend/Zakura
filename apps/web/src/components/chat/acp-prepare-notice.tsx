"use client";

import Link from "next/link";
import { Button } from "@/components/ui/button";
import { notifyAcpStartFailed } from "@/components/workspace-image-upgrade-dialog";
import { ACP_START_ACTION_LABELS, type AcpStartFailure } from "@/lib/acp-start-errors";

/**
 * One line next to the composer's runtime selector when preparing the chosen
 * ACP Agent failed: what happened, in Chinese, and the one action that helps.
 * The server's own text, when it adds something, is only in the tooltip.
 */
export function AcpPrepareNotice({
  failure,
  settingsHref,
  busy,
  onRetry,
  canManage = false,
}: {
  failure: AcpStartFailure;
  /** The ACP Agent's detail page (login, settings); null when the Space is unknown. */
  settingsHref: string | null;
  busy: boolean;
  onRetry: () => void;
  /** May manage devices (the device link is for managers only). */
  canManage?: boolean;
}) {
  const action = failure.action;
  return (
    <span role="alert" className="flex min-w-0 items-center gap-1.5 text-caption">
      <span className="min-w-0 truncate text-destructive" title={failure.detail}>
        {failure.message}
      </span>
      {action === "retry" ? (
        <Button size="compact" variant="ghost" loading={busy} onClick={onRetry}>
          {ACP_START_ACTION_LABELS.retry}
        </Button>
      ) : (action === "login" || action === "settings") && settingsHref ? (
        <Button size="compact" variant="ghost" render={<Link href={settingsHref} />}>
          {ACP_START_ACTION_LABELS[action]}
        </Button>
      ) : action === "devices" && canManage ? (
        <Button size="compact" variant="ghost" render={<Link href="/dashboard/runners" />}>
          {ACP_START_ACTION_LABELS.devices}
        </Button>
      ) : action === "prepare_image" ? (
        <Button size="compact" variant="ghost" onClick={() => notifyAcpStartFailed()}>
          {ACP_START_ACTION_LABELS.prepare_image}
        </Button>
      ) : null}
    </span>
  );
}
