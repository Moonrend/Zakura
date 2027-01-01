import {
  checkNodeImageUpdates, refreshWorkspaceImage, resolveImageUpdateKind, runnerUpdateProgressText, updateRunner,
  upgradeNodeImage, type ImageUpdateEntry, type ImageUpdateNode, type RuntimeNode,
} from "./runners";

export type UpdateTarget = {
  id: string;
  name: string;
  status: string;
  shared: boolean;
  kind: string;
  check?: ImageUpdateNode;
};

export function updateTarget(node: RuntimeNode, check?: ImageUpdateNode): UpdateTarget {
  return {
    id: node.id, name: node.name, status: node.status, kind: node.kind, check,
    shared: node.access === "shared" || !!node.isShared || check?.access === "shared",
  };
}

export type UpdateAction = {
  key: string;
  target: UpdateTarget;
  kind: "runner" | "workspace";
  label: string;
  entry?: ImageUpdateEntry;
};

export function pendingEntries(check?: ImageUpdateNode) {
  return (check?.entries ?? []).filter((entry) => entry.updateAvailable || entry.runningStale);
}

export function checkError(check?: ImageUpdateNode) {
  return check?.error || check?.entries?.find((entry) => entry.error)?.error;
}

// Only the device detail offers a manual restart or default-image refresh.
// An explicit image must always be sent back intact, even when its tag isn't displayed.
export function updateActions(target: UpdateTarget, admin: boolean, manual = false): UpdateAction[] {
  if (!admin || target.shared || target.status !== "online" || target.kind === "local") return [];
  const entries = pendingEntries(target.check);
  const workspaces = target.kind === "server" ? entries.filter((entry) => resolveImageUpdateKind(entry) === "workspace") : [];
  const actions: UpdateAction[] = workspaces.map((entry, index) => {
    const repo = entry.image.split("@")[0]!.replace(/:[^/:]+$/, "");
    return {
      target, entry, kind: "workspace", key: `${target.id}:workspace:${entry.image}`,
      label: workspaces.length > 1 ? `更新工作区 ${index + 1}（${repo}）` : "更新工作区",
    };
  });
  if (manual && target.kind === "server" && !workspaces.length) {
    actions.push({ target, kind: "workspace", key: `${target.id}:default`, label: "刷新默认工作区" });
  }
  if (manual || entries.some((entry) => resolveImageUpdateKind(entry) === "runner")) {
    actions.push({ target, kind: "runner", key: `${target.id}:runner`, label: "更新代理" });
  }
  return actions;
}

/** "有 2 项更新：工作区镜像、设备代理", or "" when nothing is pending. */
export function pendingSummary(check?: ImageUpdateNode) {
  const entries = pendingEntries(check);
  const workspaces = entries.filter((entry) => resolveImageUpdateKind(entry) === "workspace").length;
  const runner = entries.some((entry) => resolveImageUpdateKind(entry) === "runner");
  const count = workspaces + (runner ? 1 : 0);
  if (!count) return "";
  const parts = [workspaces > 1 ? `${workspaces} 个工作区镜像` : workspaces ? "工作区镜像" : "", runner ? "设备代理" : ""];
  return `有 ${count} 项更新：${parts.filter(Boolean).join("、")}`;
}

export type UpdateOutcome = { text: string; failed?: boolean };

type UpdateHooks = {
  progress: (text: string) => void;
  checked: (check: ImageUpdateNode) => void;
};

const message = (err: unknown) => err instanceof Error ? err.message : String(err);

/**
 * Runs the given actions on one device, then re-reads its status without pulling.
 * Workspace operations finish before the agent restarts, which drops the RPC channel.
 */
export async function applyUpdateActions(target: UpdateTarget, admin: boolean, actions: UpdateAction[], hooks: UpdateHooks): Promise<UpdateOutcome> {
  if (target.kind !== "server" && actions.some((action) => action.kind === "workspace")) {
    return { failed: true, text: "工作区镜像只能在 Docker 服务器上更新" };
  }
  const failures: string[] = [];
  const ordered = [...actions.filter((item) => item.kind === "workspace"), ...actions.filter((item) => item.kind === "runner")];
  for (const action of ordered) {
    hooks.progress(`正在${action.label}…`);
    try {
      if (action.kind === "runner") {
        await updateRunner(target.id, {}, (progress) => hooks.progress(runnerUpdateProgressText(progress)));
      } else if (action.entry) {
        await upgradeNodeImage(target.id, action.entry);
      } else {
        await refreshWorkspaceImage(target.id, { recreateRunning: true });
      }
    } catch (err) {
      failures.push(`${action.label}失败，${message(err)}`);
    }
  }
  // updateRunner waits for the live binary digest. A direct host has no image inventory.
  if (target.kind === "computer") return failures.length ? { failed: true, text: failures.join("。") } : { text: "代理更新完成" };
  hooks.progress("正在确认更新结果…");
  try {
    const next = await checkNodeImageUpdates(target.id, { allowPullFallback: false });
    hooks.checked(next);
    const remaining = updateActions({ ...target, check: next }, admin);
    if (!failures.length && remaining.some((item) => ordered.some((action) => action.key === item.key))) {
      failures.push("更新尚未生效，请重试");
    }
  } catch (err) {
    failures.push(`复查失败，${message(err)}`);
  }
  return failures.length ? { failed: true, text: failures.join("。") } : { text: "更新完成" };
}

/**
 * The whole 更新 job for one device: a fresh check (pulling when the registry
 * can't be read), every pending workspace image and the agent, then a verify.
 * `confirm` runs only when the check found something to do.
 */
export async function updateDevice(target: UpdateTarget, admin: boolean, hooks: UpdateHooks & {
  confirm?: (actions: UpdateAction[]) => Promise<boolean>;
}): Promise<UpdateOutcome | null> {
  if (target.kind === "computer") {
    const actions = updateActions(target, admin, true);
    if (!actions.length || (hooks.confirm && !await hooks.confirm(actions))) return null;
    return applyUpdateActions(target, admin, actions, hooks);
  }
  hooks.progress("正在检查更新…");
  let check: ImageUpdateNode;
  try {
    check = await checkNodeImageUpdates(target.id, { allowPullFallback: true });
  } catch (err) {
    return { failed: true, text: `检查失败，${message(err)}` };
  }
  hooks.checked(check);
  const actions = updateActions({ ...target, check }, admin);
  if (!actions.length) {
    const problem = checkError(check);
    return problem ? { failed: true, text: `检查失败，${problem}` } : { text: "已是最新" };
  }
  if (hooks.confirm && !await hooks.confirm(actions)) return null;
  return applyUpdateActions({ ...target, check }, admin, actions, hooks);
}

/** What confirming an update interrupts, in one or two sentences. */
export function updateConsequence(actions: UpdateAction[]) {
  return [
    actions.some((item) => item.kind === "workspace") && "更新会自动移除旧容器并保留工作区数据盘。运行中的工作区会重建，任务可能中断。已停止的工作区保持停止。",
    actions.some((item) => item.kind === "runner") && "设备代理会重启，连接会短暂中断。",
  ].filter(Boolean).join("");
}

/** Legacy runners and revoked credentials can't update in place; they need the install command. */
export function runnerNeedsReinstall(node: Pick<RuntimeNode, "needsReinstall" | "kind">) {
  return !!node.needsReinstall || node.kind === "runner";
}
