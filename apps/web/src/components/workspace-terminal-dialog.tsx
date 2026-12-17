"use client";

import dynamic from "next/dynamic";

export type WorkspaceTerminalRequest = {
  profileId?: string;
  profileName?: string;
};

export type WorkspaceTerminalDialogProps = {
  agentId?: string;
  open: boolean;
  request?: WorkspaceTerminalRequest;
  ticketPath?: string;
  ticketBody?: { methodId: string };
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
