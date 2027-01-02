import { acpAdapterId, type AcpAgentSetup } from "@zakura/shared";
import { api } from "./api";
import { startAcpDeviceLogin, type AcpSettingsTarget } from "./acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, classifyAcpAuthError } from "./acp-auth-errors";
import { workspaceSocketUrl } from "./workspace-socket-url";

export const codexVerificationUrl = "https://auth.openai.com/codex/device";

export function acpDeviceLoginMode(setup: Pick<AcpAgentSetup, "id" | "command" | "setupMode" | "modelProvider" | "env">): "node" | "device" | undefined {
  if (setup.command?.trim() || setup.modelProvider === "zakura" || (setup.setupMode !== "oauth" && setup.setupMode !== "self")) return;
  const adapter = acpAdapterId(setup.id);
  if (adapter === "grok" && !setup.env?.XAI_API_KEY?.trim() && !setup.env?.GROK_API_KEY?.trim()) return "node";
  if (adapter === "codex") return setup.setupMode === "self" ? "node" : "device";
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
// may each cross WebSocket frames.
function visibleLines(output: string) {
  return output.slice(0, output.lastIndexOf("\n") + 1)
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .split("\n").map(line => line.trim());
}

function codexDeviceCode(lines: string[]): string | undefined {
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

export type NodeChallenge = { code: string; uri: string };

// Grok prints the verification URL first, then the short code. Ignore
// loopback OAuth URLs and never forward arbitrary CLI links or parameters.
function grokDeviceChallenge(lines: string[]): NodeChallenge | undefined {
  let index = lines.length - 1;
  while (index >= 0 && !/^https?:\/\//i.test(lines[index])) index--;
  if (index < 0) return;
  const match = /^https:\/\/(?:accounts\.x\.ai|auth\.x\.ai|accounts\.grok\.com|grok\.com|x\.ai)\/(?:oauth2\/)?(?:device|activate|device-auth)\/?(?:\?user_code=([A-Za-z0-9-]{4,64}))?$/.exec(lines[index]);
  if (!match) return;
  const tail = lines.slice(index + 1, index + 10);
  const prompt = tail.findIndex(line => /^Confirm this code in your browser:/i.test(line));
  if (prompt < 0) return;
  const code = tail.slice(prompt + 1).find(Boolean);
  if (!code || !/^[A-Za-z0-9][A-Za-z0-9-]{3,63}$/.test(code) || (match[1] && match[1] !== code)) return;
  return { code, uri: match[0] };
}

export function nodeLoginTicketPath(target: AcpSettingsTarget, profile: string) {
  if (!/^(?:codex|grok)(?:\.p-[0-9a-f]{16})?$/.test(profile)) throw new Error("无效的设备登录配置");
  return typeof target === "string"
    ? `/api/agents/${encodeURIComponent(target)}/terminal-ticket?adapterId=${profile}`
    : `/api/spaces/${encodeURIComponent(target.spaceId)}/acp/agents/${profile}/terminal-ticket`;
}

// The existing login bridge runs the registry's fixed device login command
// in an isolated HOME. Never send terminal input or render arbitrary CLI output.
export async function loginOnNode(
  target: AcpSettingsTarget, profile: string, signal: AbortSignal, show: (challenge: NodeChallenge) => void,
) {
  const ticket = await api<{ url: string }>(nodeLoginTicketPath(target, profile), {
    method: "POST", signal, timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS,
  });
  signal.throwIfAborted();
  const url = workspaceSocketUrl(ticket.url, window.location.href);
  if (!new URL(url).pathname.endsWith(`/acp/agents/${profile}/terminal-proxy`)) throw new Error("设备登录目标不匹配");
  return watchNodeLogin(new WebSocket(url), signal, acpAdapterId(profile) === "grok" ? "grok" : "codex", show);
}

export function watchNodeLogin(socket: WebSocket, signal: AbortSignal, adapter: "codex" | "grok", show: (challenge: NodeChallenge) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    const label = adapter === "grok" ? "Grok" : "Codex";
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
        codeTimer = setTimeout(() => finish(new Error(`运行节点未返回 ${label} 设备码，请重新获取。`)), 60_000);
      } else if (message?.type === "output" && typeof message.data === "string") {
        // PTY frames can split both the ANSI color sequences and the code.
        output = (output + message.data).slice(-8192);
        if (shown) return;
        const lines = visibleLines(output);
        const code = adapter === "codex" ? codexDeviceCode(lines) : undefined;
        const challenge = adapter === "grok" ? grokDeviceChallenge(lines) : code && { code, uri: codexVerificationUrl };
        if (challenge) {
          clearTimeout(codeTimer);
          shown = true;
          show(challenge);
        }
      } else if (message?.type === "exit") {
        // The bridge sends zero only after validating and publishing the new HOME.
        if (message.code === 0) return finish();
        finish(new Error(adapter === "codex" && /unsupported_country_region_territory/.test(output)
          ? "OpenAI 不支持此运行节点所在地区的设备登录。"
          : `运行节点上的 ${label} 未能完成设备登录，请检查节点网络后重试。`));
      } else if (message?.type === "error") {
        finish(new Error(typeof message.message === "string" ? message.message : "无法启动节点登录"));
      }
    };
  });
}
