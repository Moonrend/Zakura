"use client";

import { api, getApiBaseUrl } from "@/lib/api";

/**
 * MCP Apps (io.modelcontextprotocol/ui, revision 2026-01-26): host side for
 * the chat. The server hands tool events a small reference; the HTML is
 * fetched only when the card is visible, rendered in a sandboxed iframe, and
 * every tool call or resource read the app makes goes back through Zakura's
 * MCP policy and approval path (`/api/mcp/apps/*`).
 */

export const MCP_APP_PROTOCOL_VERSION = "2026-01-26";

/** Reference carried by `tool_call_start` / `tool_call_result` events (`mcpApp`). */
export type McpAppRef = { instanceId: string; tool: string; resourceUri: string };

/** Where the app was rendered: the run whose tool call produced the card. */
export type McpAppScope = { agentId: string; sessionId: string; runId: string };

export type McpAppCsp = {
  connectDomains?: string[];
  resourceDomains?: string[];
  frameDomains?: string[];
  baseUriDomains?: string[];
};

export type McpAppResource = {
  uri: string;
  mimeType: string;
  html: string;
  digest: string;
  csp?: McpAppCsp;
  permissions?: Record<string, unknown>;
  prefersBorder?: boolean;
};

type ResourceResponse = { resource: McpAppResource; server: string; instanceId: string; tool: string };

export function isMcpAppRef(value: unknown): value is McpAppRef {
  if (!value || typeof value !== "object") return false;
  const ref = value as Record<string, unknown>;
  return typeof ref.instanceId === "string" && typeof ref.tool === "string" &&
    typeof ref.resourceUri === "string" && ref.resourceUri.startsWith("ui://");
}

// A handful of recently shown apps, so switching back to a conversation does
// not refetch. The server caches too (with the resource's ttlMs).
const resourceCache = new Map<string, { at: number; value: Promise<ResourceResponse> }>();
const RESOURCE_CACHE_MS = 5 * 60_000;
const RESOURCE_CACHE_MAX = 16;

export function fetchMcpAppResource(scope: McpAppScope, ref: McpAppRef, signal?: AbortSignal): Promise<ResourceResponse> {
  const key = `${scope.agentId}\u0000${ref.instanceId}\u0000${ref.tool}\u0000${ref.resourceUri}`;
  const hit = resourceCache.get(key);
  if (hit && Date.now() - hit.at < RESOURCE_CACHE_MS) return hit.value;
  const query = new URLSearchParams({ ...scope, instanceId: ref.instanceId, tool: ref.tool });
  const value = api<ResourceResponse>(`/api/mcp/apps/resource?${query.toString()}`, { cacheTtlMs: false, signal });
  resourceCache.set(key, { at: Date.now(), value });
  value.catch(() => resourceCache.delete(key));
  while (resourceCache.size > RESOURCE_CACHE_MAX) {
    const oldest = resourceCache.keys().next().value;
    if (oldest === undefined) break;
    resourceCache.delete(oldest);
  }
  return value;
}

export function callMcpAppTool(scope: McpAppScope, ref: McpAppRef, name: string, args: unknown): Promise<{ result: unknown }> {
  return api(`/api/mcp/apps/call`, { method: "POST", json: { ...scope, instanceId: ref.instanceId, tool: ref.tool, name, arguments: args ?? {} } });
}

export function readMcpAppResource(scope: McpAppScope, ref: McpAppRef, uri: string): Promise<{ result: unknown }> {
  return api(`/api/mcp/apps/read`, { method: "POST", json: { ...scope, instanceId: ref.instanceId, tool: ref.tool, uri } });
}

const SOURCE = /^(https|wss):\/\/(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)*(:[0-9]{1,5})?$/i;

function sources(list: string[] | undefined, excludedHosts: string[] = []): string {
  return (list ?? []).filter((s) => SOURCE.test(s) && !coversHost(s.toLowerCase(), excludedHosts)).slice(0, 32).join(" ");
}

/** Whether a CSP source ("https://host[:port]", "https://*.domain") matches a host. */
export function coversHost(source: string, hosts: string[]): boolean {
  const rest = source.split("://")[1] ?? "";
  const [pattern, port] = rest.split(":");
  return hosts.some((entry) => {
    const [host, hostPort] = entry.toLowerCase().split(":");
    if (port && hostPort && port !== hostPort) return false;
    if (pattern.startsWith("*.")) {
      const domain = pattern.slice(2);
      return host === domain || host.endsWith(`.${domain}`);
    }
    return host === pattern;
  });
}

/** This deployment's web and API hosts: apps may never connect to or frame them. */
export function zakuraHosts(): string[] {
  const hosts = new Set<string>();
  if (typeof window !== "undefined" && window.location?.host) hosts.add(window.location.host.toLowerCase());
  try {
    const base = getApiBaseUrl();
    if (base) hosts.add(new URL(base).host.toLowerCase());
  } catch {
    // no configured API base
  }
  return [...hosts];
}

/**
 * The Content-Security-Policy for an app, built from its declared domains and
 * deny-by-default otherwise (spec "Restrictive Default"). Domains the server
 * did not declare are never allowed; malformed ones are dropped.
 */
export function mcpAppCsp(csp: McpAppCsp | undefined, excludedHosts: string[] = zakuraHosts()): string {
  const resource = sources(csp?.resourceDomains);
  const connect = sources(csp?.connectDomains, excludedHosts);
  const frame = sources(csp?.frameDomains, excludedHosts);
  const base = sources(csp?.baseUriDomains);
  const join = (...parts: string[]) => parts.filter(Boolean).join(" ");
  return [
    "default-src 'none'",
    `script-src ${join("'unsafe-inline'", resource)}`,
    `style-src ${join("'unsafe-inline'", resource)}`,
    `img-src ${join("data:", "blob:", resource)}`,
    `font-src ${join("data:", resource) || "'none'"}`,
    `media-src ${join("data:", "blob:", resource)}`,
    `connect-src ${connect || "'none'"}`,
    `frame-src ${frame || "'none'"}`,
    "object-src 'none'",
    `base-uri ${base || "'none'"}`,
    "form-action 'none'",
  ].join("; ");
}

function escapeAttribute(value: string): string {
  return value.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/**
 * The iframe document: the policy goes first, before anything the app ships,
 * so it applies to every script. A later policy can only tighten it.
 *
 * This srcdoc frame inherits the embedding page's CSP on top of its own. It
 * works because the SPA sets no CSP today; if a stricter one is added (for
 * example without 'unsafe-inline' or with a narrow connect-src), apps will
 * break and need a separately served frame on its own origin instead.
 */
export function mcpAppDocument(resource: McpAppResource): string {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${escapeAttribute(mcpAppCsp(resource.csp))}"><meta name="referrer" content="no-referrer">`;
  const html = resource.html;
  const doctype = /^\s*<!doctype[^>]*>/i.exec(html);
  if (doctype) return doctype[0] + meta + html.slice(doctype[0].length);
  return meta + html;
}

// --- Host bridge ---------------------------------------------------------

type JsonRpcId = string | number;
type JsonRpcMessage = {
  jsonrpc: "2.0";
  id?: JsonRpcId;
  method?: string;
  params?: unknown;
  result?: unknown;
  error?: { code: number; message: string };
};

export type McpAppBridgeOptions = {
  scope: McpAppScope;
  ref: McpAppRef;
  server: string;
  csp?: McpAppCsp;
  toolInput?: Record<string, unknown>;
  toolResult?: unknown;
  cancelled?: boolean;
  theme: "light" | "dark";
  maxHeight: number;
  onSizeChange: (height: number) => void;
  /** Asks the user before an app opens a link; never opens without consent. */
  confirmOpenLink: (url: string) => Promise<boolean>;
};

const MAX_INFLIGHT_CALLS = 4;
const MAX_CALLS_PER_MINUTE = 60;

function isJsonRpc(value: unknown): value is JsonRpcMessage {
  return !!value && typeof value === "object" && (value as JsonRpcMessage).jsonrpc === "2.0";
}

/**
 * Host side of the app bridge for one iframe. Messages are accepted only from
 * that iframe's window; nothing is sent before the view's initialized
 * notification.
 */
export class McpAppBridge {
  private initialized = false;
  private disposed = false;
  private inflight = 0;
  private callTimes: number[] = [];
  private sentInput = false;
  private sentResult = false;
  private teardownId = 0;
  private readonly listener = (event: MessageEvent) => this.onMessage(event);

  constructor(private readonly frame: HTMLIFrameElement, private options: McpAppBridgeOptions) {
    window.addEventListener("message", this.listener);
  }

  update(options: Partial<McpAppBridgeOptions>) {
    const themeChanged = options.theme && options.theme !== this.options.theme;
    this.options = { ...this.options, ...options };
    if (!this.initialized) return;
    if (themeChanged) this.notify("ui/notifications/host-context-changed", { theme: this.options.theme });
    this.flushToolData();
  }

  dispose() {
    if (this.disposed) return;
    if (this.initialized) {
      this.teardownId += 1;
      this.post({ jsonrpc: "2.0", id: `teardown-${this.teardownId}`, method: "ui/resource-teardown", params: { reason: "hidden" } });
    }
    this.disposed = true;
    window.removeEventListener("message", this.listener);
  }

  private post(message: JsonRpcMessage) {
    // The sandboxed frame has an opaque origin, so "*" is the only target;
    // the payload never carries host secrets.
    this.frame.contentWindow?.postMessage(message, "*");
  }

  private notify(method: string, params: unknown) {
    if (this.initialized && !this.disposed) this.post({ jsonrpc: "2.0", method, params });
  }

  private reply(id: JsonRpcId, result: unknown) {
    this.post({ jsonrpc: "2.0", id, result });
  }

  private fail(id: JsonRpcId, code: number, message: string) {
    this.post({ jsonrpc: "2.0", id, error: { code, message } });
  }

  private flushToolData() {
    if (!this.initialized) return;
    if (!this.sentInput && this.options.toolInput) {
      this.sentInput = true;
      this.notify("ui/notifications/tool-input", { arguments: this.options.toolInput });
    }
    if (this.sentInput && !this.sentResult && this.options.toolResult !== undefined) {
      this.sentResult = true;
      this.notify("ui/notifications/tool-result", this.options.toolResult);
    }
    if (this.sentInput && !this.sentResult && this.options.cancelled) {
      this.sentResult = true;
      this.notify("ui/notifications/tool-cancelled", { reason: "工具调用已取消" });
    }
  }

  private allowCall(): boolean {
    const now = Date.now();
    this.callTimes = this.callTimes.filter((t) => now - t < 60_000);
    if (this.inflight >= MAX_INFLIGHT_CALLS || this.callTimes.length >= MAX_CALLS_PER_MINUTE) return false;
    this.callTimes.push(now);
    return true;
  }

  private onMessage(event: MessageEvent) {
    if (this.disposed || event.source !== this.frame.contentWindow || !isJsonRpc(event.data)) return;
    const msg = event.data;
    if (msg.method === undefined) return; // responses (e.g. to teardown) need no handling
    if (msg.id === undefined) {
      this.onNotification(msg.method, msg.params);
      return;
    }
    void this.onRequest(msg.id, msg.method, msg.params);
  }

  private onNotification(method: string, params: unknown) {
    const p = (params ?? {}) as Record<string, unknown>;
    switch (method) {
      case "ui/notifications/initialized":
        this.initialized = true;
        this.flushToolData();
        return;
      case "ui/notifications/size-changed": {
        const height = Number(p.height);
        if (Number.isFinite(height) && height > 0) this.options.onSizeChange(Math.min(height, this.options.maxHeight));
        return;
      }
      default:
        // notifications/message and unknown notifications are ignored.
        return;
    }
  }

  private async onRequest(id: JsonRpcId, method: string, params: unknown) {
    const p = (params ?? {}) as Record<string, unknown>;
    try {
      switch (method) {
        case "ui/initialize":
          this.reply(id, {
            protocolVersion: MCP_APP_PROTOCOL_VERSION,
            hostInfo: { name: "zakura", version: "1" },
            hostCapabilities: { openLinks: {}, serverTools: {}, serverResources: {}, logging: {}, sandbox: { csp: this.appliedCsp() } },
            hostContext: {
              toolInfo: { tool: { name: this.options.ref.tool } },
              theme: this.options.theme,
              displayMode: "inline",
              availableDisplayModes: ["inline"],
              containerDimensions: { maxHeight: this.options.maxHeight },
              locale: navigator.language,
              timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
              platform: "web",
            },
          });
          return;
        case "ping":
          this.reply(id, {});
          return;
        case "tools/call": {
          const name = typeof p.name === "string" ? p.name : "";
          if (!name) return this.fail(id, -32602, "Invalid params");
          if (!this.allowCall()) return this.fail(id, -32000, "Too many tool calls");
          this.inflight += 1;
          try {
            const res = await callMcpAppTool(this.options.scope, this.options.ref, name, p.arguments);
            if (!this.disposed) this.reply(id, res.result);
          } finally {
            this.inflight -= 1;
          }
          return;
        }
        case "resources/read": {
          const uri = typeof p.uri === "string" ? p.uri : "";
          if (!uri) return this.fail(id, -32602, "Invalid params");
          if (!this.allowCall()) return this.fail(id, -32000, "Too many requests");
          const res = await readMcpAppResource(this.options.scope, this.options.ref, uri);
          if (!this.disposed) this.reply(id, res.result);
          return;
        }
        case "ui/open-link": {
          const url = typeof p.url === "string" ? p.url : "";
          let parsed: URL | null = null;
          try {
            parsed = new URL(url);
          } catch {
            parsed = null;
          }
          if (!parsed || (parsed.protocol !== "https:" && parsed.protocol !== "http:") || parsed.username || parsed.password) {
            return this.fail(id, -32000, "Invalid URL");
          }
          if (!(await this.options.confirmOpenLink(parsed.href))) return this.fail(id, -32000, "Link opening denied by user");
          window.open(parsed.href, "_blank", "noopener,noreferrer");
          this.reply(id, {});
          return;
        }
        case "ui/request-display-mode":
          this.reply(id, { mode: "inline" });
          return;
        case "ui/message":
          return this.fail(id, -32000, "Message sending denied");
        case "ui/update-model-context":
          return this.fail(id, -32000, "Context update denied");
        default:
          return this.fail(id, -32601, "Method not found");
      }
    } catch (err) {
      if (!this.disposed) this.fail(id, -32000, err instanceof Error ? err.message : "Request failed");
    }
  }

  private appliedCsp(): McpAppCsp {
    const keep = (list?: string[]) => (list ?? []).filter((s) => SOURCE.test(s)).slice(0, 32);
    const csp = this.options.csp;
    return { connectDomains: keep(csp?.connectDomains), resourceDomains: keep(csp?.resourceDomains), frameDomains: keep(csp?.frameDomains), baseUriDomains: keep(csp?.baseUriDomains) };
  }
}
