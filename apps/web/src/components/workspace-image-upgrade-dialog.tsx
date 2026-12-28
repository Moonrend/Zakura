"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { runnerDialog } from "@/components/runner-page";
import { RunnerUpdates } from "@/components/runner-updates";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";

const TRIGGER_EVENT = "zakura:acp-start-failed";

export function WorkspaceImageUpgradeDialog() {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const show = () => setOpen(true);
    window.addEventListener(TRIGGER_EVENT, show);
    return () => window.removeEventListener(TRIGGER_EVENT, show);
  }, []);

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className={runnerDialog}>
        <DialogHeader><DialogTitle className="pr-8">启动失败，检查设备更新</DialogTitle></DialogHeader>
        <RunnerUpdates mode="chat" />
        <DialogFooter>
          <Link href="/dashboard/runners/upgrades" className="py-2 underline" onClick={() => setOpen(false)}>查看所有设备更新</Link>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function notifyAcpStartFailed(): void {
  window.dispatchEvent(new CustomEvent(TRIGGER_EVENT));
}
