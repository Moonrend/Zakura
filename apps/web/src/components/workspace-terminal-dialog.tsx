"use client";

import dynamic from "next/dynamic";
import type { useTerminalLoginWindow } from "@/hooks/use-terminal-login-window";

export type WorkspaceTerminalRequest = {
  profileId?: string;
  profileName?: string;
};

export type WorkspaceTerminalDialogProps = {
  agentId?: string;
  open: boolean;
  request?: WorkspaceTerminalRequest;
  loginWindow?: ReturnType<typeof useTerminalLoginWindow>;
  ticketPath?: string;
  ticketBody?: { methodId: string };
  /** JSON body for the ticket request (e.g. { sessionId } for a conversation's computer). */
  ticketJson?: Record<string, unknown>;
  /** Plain sentence for a failed ticket request (coded server errors). */
  describeError?: (error: unknown) => string;
  onExit?: (code: number | null) => void;
  onOpenChange: (open: boolean) => void;
};

const WorkspaceTerminalDialogInner = dynamic(
  () =>
    import(
      /* webpackChunkName: "workspace-terminal-dialog-inner" */
      "./workspace-terminal-dialog-inner"
    ).then((m) => m.WorkspaceTerminalDialogInner),
  { ssr: false },
);

export function WorkspaceTerminalDialog(props: WorkspaceTerminalDialogProps) {
  if (!props.open) return null;
  return <WorkspaceTerminalDialogInner {...props} />;
}

export type WorkspaceTerminalEmbedProps = Omit<WorkspaceTerminalDialogProps, "open" | "onOpenChange"> & {
  className?: string;
};

const WorkspaceTerminalEmbedInner = dynamic(
  () =>
    import(
      /* webpackChunkName: "workspace-terminal-dialog-inner" */
      "./workspace-terminal-dialog-inner"
    ).then((m) => m.WorkspaceTerminalEmbedInner),
  { ssr: false },
);

/** The same terminal, embedded in a page region instead of a dialog. Mounted = connected. */
export function WorkspaceTerminalEmbed(props: WorkspaceTerminalEmbedProps) {
  return <WorkspaceTerminalEmbedInner {...props} />;
}
