import type { AcpComposerBar, ChatAcpAuthMethod, ChatAcpRuntimeView } from "@/components/chat/chat-helpers";
import type { AcpStartAction, AcpStartFailure } from "./acp-start-errors";

export type AcpAccessIssue = {
  action: AcpStartAction | "authenticate" | null;
  message: string;
  detail?: string;
};

/** A draft failure is newer than a standby probe. A live runtime supersedes both. */
export function acpAccessIssue({ draft, standby, bar, needsLogin, retryLogin, imageMissing, canManage }: {
  draft?: AcpStartFailure;
  standby?: AcpStartFailure | null;
  bar: AcpComposerBar | null;
  needsLogin: boolean;
  retryLogin: boolean;
  imageMissing: boolean;
  canManage: boolean;
}): AcpAccessIssue | null {
  const failure = bar ? null : draft ?? standby;
  const denied = { action: null, message: "请有「管理 Agent」权限的空间成员登录，完成后即可继续对话。" };
  if (failure) return !canManage && failure.action === "login" ? denied : failure;
  if (bar?.action === "devices") return { action: "devices", message: bar.text, detail: bar.detail };
  if (bar?.needsLogin || needsLogin || retryLogin) return canManage ? { action: "authenticate", message: "登录后即可继续对话。这个账号由空间成员共用。" } : denied;
  if (!bar) return null;
  const action = bar.action !== undefined ? bar.action : bar.failed ? (imageMissing ? "prepare_image" : "retry") : null;
  if (action === "login" && !canManage) return denied;
  return { action, message: bar.text, detail: bar.detail };
}

/** Older servers also send an untyped session_update after a structured failure. */
export function legacyAcpState(previous: ChatAcpRuntimeView | null, state?: ChatAcpRuntimeView["state"], error?: string) {
  if (!error) return state ? { state } : {};
  if (previous?.state === "error" && previous.errorCode) return {};
  return { state: "error" as const, error };
}

export type AcpLoginChoice = {
  key: string;
  label: string;
  kind: "device" | "agent" | "terminal";
  method?: ChatAcpAuthMethod;
};

export function acpLoginChoices(methods: ChatAcpAuthMethod[], device: boolean, terminal: boolean, managedAdapter?: string): AcpLoginChoice[] {
  const choices: AcpLoginChoice[] = [];
  if (device) choices.push({ key: "device", label: "设备码登录", kind: "device" });
  for (const method of methods) {
    if (!method?.id || choices.some(choice => choice.method?.id === method.id)) continue;
    // A persisted snapshot from before the upgrade may still offer this browser RPC.
    if (managedAdapter === "cursor" && method.id === "cursor_login" && method.type !== "terminal") continue;
    // Grok's ACP method starts a loopback callback inside the adapter. The
    // device option runs its headless CLI on the same node instead.
    if (managedAdapter === "grok" && method.id === "grok.com" && method.type !== "terminal") continue;
    if (method.type && method.type !== "agent" && method.type !== "terminal") continue;
    const kind = method.type === "terminal" ? "terminal" : "agent";
    choices.push({ key: `method:${method.id}`, label: method.name || method.id, kind, method });
  }
  if (terminal && !choices.some(choice => choice.kind === "terminal")) {
    choices.push({ key: "terminal", label: "终端登录", kind: "terminal" });
  }
  return choices;
}
