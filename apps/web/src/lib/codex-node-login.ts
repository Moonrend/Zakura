import { api } from "./api";
import type { AcpSettingsTarget } from "./acp";
import { ACP_AUTH_REQUEST_TIMEOUT_MS } from "./acp-auth-errors";
import { workspaceSocketUrl } from "./workspace-socket-url";

export const codexVerificationUrl = "https://auth.openai.com/codex/device";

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
    function finish(error?: Error) {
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
      if (message?.type === "output" && typeof message.data === "string") {
        // PTY frames can split both the ANSI color sequences and the code.
        output = (output + message.data).slice(-8192);
        if (shown) return;
        const text = output.replace(/\x1b\[[0-9;]*m/g, "");
        const match = /(?:^|\n)[ \t]*https:\/\/auth\.openai\.com\/codex\/device[ \t]*\r*\n[\s\S]{0,512}?\n[ \t]*([A-Z0-9]{4}-[A-Z0-9]{4,5})[ \t]*\r*\n/.exec(text);
        if (match) {
          shown = true;
          showCode(match[1]);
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
