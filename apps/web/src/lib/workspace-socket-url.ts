import { getApiBaseUrl } from "@/lib/api";
import { isLoopback } from "./transport.mjs";

// Ticket issuers may resolve an agent to its backing space or ACP profile.
const agentProxy = /^\/api\/agents\/[^/]+\/(?:desktop-proxy|(?:sessions\/[^/]+\/acp\/)?terminal-proxy)$/;
const spaceProxy = /^\/api\/spaces\/[^/]+\/(?:desktop-proxy|workspace-terminal-proxy|computers\/[^/]+\/(?:desktop|terminal)-proxy|acp\/agents\/[^/]+\/terminal-proxy)$/;

/** A ticket grants a single proxy path, never authority to choose the WebSocket host. */
export function workspaceSocketUrl(url: string, currentUrl: string, apiBaseUrl?: string): string {
  const base = getApiBaseUrl(currentUrl, apiBaseUrl);
  const target = new URL(base);
  const invalid = () => new Error("无效的终端或桌面连接票据地址");
  if (!/^(?:\/(?!\/)|(?:\.\/)?api\/|(?:https?|wss?):\/\/[^/])/i.test(url) || /[\\#\x00-\x20\x7f]/.test(url)) throw invalid();
  let issued: URL;
  try {
    issued = new URL(url, target.origin);
  } catch {
    throw invalid(); // parser errors can contain the one-time secret
  }
  if (issued.protocol === "wss:") issued.protocol = "https:";
  if (issued.protocol === "ws:") issued.protocol = "http:";
  // Older servers can stamp their own loopback or Compose host on a ticket.
  // These are path-only hints: no request is ever sent to the supplied host.
  const internal = isLoopback(issued.hostname) || issued.hostname === "0.0.0.0" ||
    (issued.hostname === "server" && issued.protocol === "https:");
  if (issued.username || issued.password ||
      (!internal && issued.origin !== target.origin && issued.origin !== new URL(currentUrl).origin)) throw invalid();

  const prefix = target.pathname.replace(/\/+$/, "");
  const path = prefix && issued.pathname.startsWith(`${prefix}/api/`)
    ? issued.pathname.slice(prefix.length) : issued.pathname;
  if ((!agentProxy.test(path) && !spaceProxy.test(path)) || /%(?:2f|5c)/i.test(path) ||
      issued.searchParams.size !== 1 || !issued.searchParams.get("token")) throw invalid();
  target.protocol = target.protocol === "https:" ? "wss:" : "ws:";
  target.pathname = prefix + path;
  target.search = issued.search;
  return target.href;
}
