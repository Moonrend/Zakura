import { resolveImageUpdateKind, type ImageUpdateEntry, type ImageUpdateNode, type RuntimeNode } from "./runners";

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
  const workspaces = entries.filter((entry) => resolveImageUpdateKind(entry) === "workspace");
  const actions: UpdateAction[] = workspaces.map((entry, index) => {
    const repo = entry.image.split("@")[0]!.replace(/:[^/:]+$/, "");
    return {
      target, entry, kind: "workspace", key: `${target.id}:workspace:${entry.image}`,
      label: workspaces.length > 1 ? `更新工作区 ${index + 1}（${repo}）` : "更新工作区",
    };
  });
  if (manual && !workspaces.length) {
    actions.push({ target, kind: "workspace", key: `${target.id}:default`, label: "刷新默认工作区" });
  }
  if (manual || entries.some((entry) => resolveImageUpdateKind(entry) === "runner")) {
    actions.push({ target, kind: "runner", key: `${target.id}:runner`, label: "更新代理" });
  }
  return actions;
}
