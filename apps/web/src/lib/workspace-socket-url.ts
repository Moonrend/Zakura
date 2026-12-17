import { getApiBaseUrl } from "@/lib/api";

/** Resolve server tickets against configured split-domain API base or current reverse proxy. */
export function workspaceSocketUrl(url: string, currentUrl: string, apiBaseUrl = getApiBaseUrl()): string {
  const current = new URL(currentUrl);
  const fallbackBase = apiBaseUrl ? new URL(apiBaseUrl, current) : current;
  const target = new URL(url, fallbackBase);
  if (["127.0.0.1", "localhost", "[::1]", "0.0.0.0"].includes(target.hostname)) {
    target.protocol = fallbackBase.protocol === "https:" ? "wss:" : "ws:";
    target.hostname = fallbackBase.hostname;
    // URL.host = "example.com" retains an existing :3000 port. Clear it explicitly.
    target.port = fallbackBase.port;
  } else {
    target.protocol = target.protocol === "https:" || target.protocol === "wss:" ? "wss:" : "ws:";
  }
  return target.toString();
}
