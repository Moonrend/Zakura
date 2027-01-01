"use client";

import { useState } from "react";
import { MoreHorizontal } from "lucide-react";
import { useImageUpdateStatus } from "@/components/image-update-status";
import { SettingsRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Tooltip } from "@/components/ui/tooltip";
import type { ImageUpdateNode, RuntimeNode } from "@/lib/runners";
import {
  applyUpdateActions, checkError, pendingSummary, runnerNeedsReinstall, updateActions, updateConsequence,
  updateDevice, updateTarget, type UpdateAction, type UpdateOutcome, type UpdateTarget,
} from "@/lib/runner-updates";
import { cn } from "@/lib/utils";

/** Whether this viewer can run updates on this device at all. */
export function canUpdateDevice(target: UpdateTarget, admin: boolean) {
  return admin && !target.shared && target.status === "online" && target.kind !== "local";
}

/** Plain status text for a device's updates, from the cached check. */
export function updateStatusText(target: UpdateTarget, admin: boolean, loaded: boolean) {
  if (target.status !== "online") return "设备上线后可检查更新";
  if (target.kind === "computer") return canUpdateDevice(target, admin) ? "更新代理时，直连会短暂中断。" : "设备代理由平台管理员更新。";
  if (!loaded) return "正在读取更新状态…";
  const summary = pendingSummary(target.check);
  if (summary) {
    if (canUpdateDevice(target, admin)) return summary;
    return `${summary}，${target.shared ? "共享设备由平台管理员更新" : "请联系平台管理员更新"}`;
  }
  const problem = checkError(target.check);
  if (problem) return `上次检查失败，${problem}`;
  return target.check?.entries?.length ? "已是最新" : "尚未检查";
}

/**
 * The 更新 row on a device page. One button does the whole job behind one
 * confirmation; the rarely needed manual actions sit in its ⋯ menu.
 */
export function DeviceUpdateRow({ node, admin, check, loaded, replaceCheck }: {
  node: RuntimeNode;
  admin: boolean;
  check?: ImageUpdateNode;
  loaded: boolean;
  replaceCheck: (check: ImageUpdateNode) => void;
}) {
  const { confirm } = useConfirmDialog();
  const { refresh } = useImageUpdateStatus();
  const [running, setRunning] = useState(false);
  const [progress, setProgress] = useState("");
  const [outcome, setOutcome] = useState<UpdateOutcome | null>(null);
  const target = updateTarget(node, check);
  const direct = target.kind === "computer";
  const actions = updateActions(target, admin);
  const canUpdate = canUpdateDevice(target, admin);

  const confirmActions = (list: UpdateAction[], title = `更新「${node.name}」？`) => confirm({
    title, description: updateConsequence(list), confirmLabel: "更新", destructive: false,
  });

  async function run(job: () => Promise<UpdateOutcome | null>) {
    setRunning(true);
    setOutcome(null);
    try {
      const result = await job();
      if (result) setOutcome(result);
    } finally {
      setRunning(false);
      refresh();
    }
  }

  async function update() {
    if (running) return;
    // Nothing known to be pending: check first, and ask only if the check finds something.
    if (actions.length && !await confirmActions(actions)) return;
    await run(() => updateDevice(target, admin, {
      progress: setProgress, checked: replaceCheck, confirm: actions.length ? undefined : (found) => confirmActions(found),
    }));
  }

  async function manual(action: UpdateAction) {
    if (running || !await confirm({
      title: `${action.label}？`, description: updateConsequence([action]), confirmLabel: action.label, destructive: false,
    })) return;
    await run(() => applyUpdateActions(target, admin, [action], { progress: setProgress, checked: replaceCheck }));
  }

  const manualActions: UpdateAction[] = [
    { target, kind: "workspace", key: `${node.id}:default`, label: "刷新默认工作区镜像" },
    { target, kind: "runner", key: `${node.id}:runner`, label: "重新安装代理" },
  ];
  const text = running ? progress : outcome?.text || updateStatusText(target, admin, loaded);

  return (
    <SettingsRow label="更新" description={
      <span role={outcome?.failed ? "alert" : "status"} className={cn(outcome?.failed && !running && "text-destructive")}>
        {text}
      </span>
    }>
      {canUpdate && !runnerNeedsReinstall(node) ? (
        <>
          <Button variant={actions.length ? "primary" : "secondary"} size="compact" loading={running}
            disabled={!direct && !loaded} onClick={() => void update()}>
            {outcome?.failed ? "重试" : direct ? "更新代理" : actions.length ? "更新" : "检查更新"}
          </Button>
          {!direct && <DropdownMenu size="compact">
            <Tooltip content="更多操作">
              <DropdownTrigger disabled={running} render={
                <Button variant="ghost" size="icon-compact" aria-label="更多更新操作"><MoreHorizontal /></Button>
              } />
            </Tooltip>
            <DropdownContent align="end">
              {manualActions.map((action, index) => (
                <MenuItem key={action.key} index={index} label={action.label} onSelect={() => void manual(action)} />
              ))}
            </DropdownContent>
          </DropdownMenu>}
        </>
      ) : null}
    </SettingsRow>
  );
}

export type DeviceRun = UpdateOutcome & { running?: boolean };

/** 全部更新 on the device list: one confirmation, then every device in parallel. */
export function useUpdateAll({ nodes, checks, admin, replaceCheck }: {
  nodes: RuntimeNode[];
  checks: Map<string, ImageUpdateNode> | null;
  admin: boolean;
  replaceCheck: (check: ImageUpdateNode) => void;
}) {
  const { confirm } = useConfirmDialog();
  const { refresh } = useImageUpdateStatus();
  const [runs, setRuns] = useState<Record<string, DeviceRun>>({});
  const [running, setRunning] = useState(false);
  const targets = nodes
    .filter((node) => !runnerNeedsReinstall(node))
    .map((node) => updateTarget(node, checks?.get(node.id)))
    .filter((target) => updateActions(target, admin).length > 0);

  async function run() {
    if (running || !targets.length) return;
    const actions = targets.flatMap((target) => updateActions(target, admin));
    const names = targets.map((target) => target.name).join("、");
    if (!await confirm({
      title: targets.length > 1 ? `更新 ${targets.length} 台设备？` : `更新「${targets[0]!.name}」？`,
      description: `${targets.length > 1 ? `${names}。` : ""}${updateConsequence(actions)}`,
      confirmLabel: "全部更新",
      destructive: false,
    })) return;
    setRunning(true);
    await Promise.all(targets.map(async (target) => {
      const set = (next: DeviceRun) => setRuns((old) => ({ ...old, [target.id]: next }));
      const result = await updateDevice(target, admin, {
        progress: (text) => set({ text, running: true }), checked: replaceCheck,
      });
      set(result ?? { text: "" });
    }));
    setRunning(false);
    refresh();
  }

  return { targets, runs, running, run };
}
