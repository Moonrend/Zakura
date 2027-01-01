import { acpAdapterId, type AcpAgentSetup } from "@zakura/shared";
import { api } from "./api";
import { startAcpDeviceLogin, type AcpSettingsTarget } from "./acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, classifyAcpAuthError } from "./acp-auth-errors";
import { workspaceSocketUrl } from "./workspace-socket-url";

export const codexVerificationUrl = "https://auth.openai.com/codex/device";

export function codexLoginMode(setup: Pick<AcpAgentSetup, "id" | "command" | "setupMode" | "modelProvider">): "node" | "device" | undefined {
  if (acpAdapterId(setup.id) !== "codex" || setup.command?.trim() || setup.modelProvider === "zakura") return;
  if (setup.setupMode === "self") return "node";
  if (setup.setupMode === "oauth") return "device";
}

// Called only after looking for a pending attempt. An explicit request for a
// code must not succeed just because the rejected HOME still has a future expiry.
export async function requestCodexDeviceCode(target: AcpSettingsTarget, profile: string, signal: AbortSignal, nodeOnly: boolean) {
  if (nodeOnly) return null;
  try {
    return await startAcpDeviceLogin(target, profile, signal, true);
  } catch (error) {
    if (classifyAcpAuthError(error).kind !== "server_region") throw error;
    return null;
  }
}

// Inspect complete visible lines only. Escape sequences, the URL and the code
// may each cross WebSocket frames. Never use a terminal-supplied destination.
function codexDeviceCode(output: string): string | undefined {
  const lines = output.slice(0, output.lastIndexOf("\n") + 1)
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .split("\n").map(line => line.trim());
  const index = lines.lastIndexOf(codexVerificationUrl);
  if (index < 0) return;
  let instructed = false;
  for (const line of lines.slice(index + 1, index + 7)) {
    if (/https?:\/\//i.test(line)) return;
    if (/\b(?:one-time|device|verification) code\b/i.test(line)) {
      instructed = true;
      continue;
    }
    if (/^[A-Z0-9]{4}-[A-Z0-9]{4,5}$/.test(line)) return line;
    if (instructed && /^(?:[A-Z0-9]{3,6}(?:-[A-Z0-9]{3,6}){1,2}|[A-Z0-9]{8,10})$/.test(line)) return line;
  }
}

export function codexNodeTicketPath(target: AcpSettingsTarget, profile: string) {
  if (!/^codex(?:\.p-[0-9a-f]{16})?$/.test(profile)) throw new Error("无效的 Codex 配置");
  return typeof target === "string"
    ? `/api/agents/${encodeURIComponent(target)}/terminal-ticket?adapterId=${profile}`
    : `/api/spaces/${encodeURIComponent(target.spaceId)}/acp/agents/${profile}/terminal-ticket`;
}

// The existing login bridge runs the registry's fixed `codex login --device-auth`
// command in an isolated HOME. Never send terminal input or render arbitrary CLI output.
export async function loginCodexOnNode(
  target: AcpSettingsTarget, profile: string, signal: AbortSignal, showCode: (code: string) => void,
) {
  const ticket = await api<{ url: string }>(codexNodeTicketPath(target, profile), {
    method: "POST", signal, timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS,
  });
  signal.throwIfAborted();
  const url = workspaceSocketUrl(ticket.url, window.location.href);
  if (!new URL(url).pathname.endsWith(`/acp/agents/${profile}/terminal-proxy`)) throw new Error("Codex 登录目标不匹配");
  return watchCodexNodeLogin(new WebSocket(url), signal, showCode);
}

export function watchCodexNodeLogin(socket: WebSocket, signal: AbortSignal, showCode: (code: string) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    let output = "";
    let shown = false;
    let codeTimer: ReturnType<typeof setTimeout> | undefined;
    function finish(error?: Error) {
      clearTimeout(codeTimer);
      signal.removeEventListener("abort", abort);
      socket.onmessage = socket.onclose = socket.onerror = null;
      socket.close();
      if (error) reject(error);
      else resolve();
    }
    function abort() { finish(new DOMException("已断开节点登录", "AbortError")); }
    if (signal.aborted) return abort();
    signal.addEventListener("abort", abort, { once: true });
    socket.onerror = socket.onclose = () => finish(new Error("节点登录连接已断开，请重新检查登录状态。"));
    socket.onmessage = event => {
      let message;
      try { message = JSON.parse(event.data); } catch { return; }
      if (message?.type === "ready" && !shown && !codeTimer) {
        codeTimer = setTimeout(() => finish(new Error("运行节点未返回 Codex 设备码，请重新获取。")), 60_000);
      } else if (message?.type === "output" && typeof message.data === "string") {
        // PTY frames can split both the ANSI color sequences and the code.
        output = (output + message.data).slice(-8192);
        if (shown) return;
        const code = codexDeviceCode(output);
        if (code) {
          clearTimeout(codeTimer);
          shown = true;
          showCode(code);
        }
      } else if (message?.type === "exit") {
        // The bridge sends zero only after validating and publishing the new HOME.
        if (message.code === 0) return finish();
        finish(new Error(/unsupported_country_region_territory/.test(output)
          ? "OpenAI 不支持此运行节点所在地区的设备登录。"
          : "运行节点上的 Codex 未能完成设备登录，请检查节点能否访问 OpenAI 后重试。"));
      } else if (message?.type === "error") {
        finish(new Error(typeof message.message === "string" ? message.message : "无法启动节点登录"));
      }
    };
  });
}
