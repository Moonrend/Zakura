import { api } from "@/lib/api";
import { isSafeExternalHttpUrl } from "@/lib/safe-url";

export const MCP_OAUTH_MESSAGE = "zakura-mcp-oauth" as const;
export const MCP_OAUTH_CHANNEL = "zakura-mcp-oauth";

export type McpOauthMessage = {
  type: typeof MCP_OAUTH_MESSAGE;
  ok: boolean;
  instanceId?: string;
  error?: string;
};

const POPUP_FEATURES = "popup=yes,width=520,height=720,menubar=no,toolbar=no,location=yes,status=no,resizable=yes,scrollbars=yes";

function popupFeatures(useNoopener = false): string {
  const base = useNoopener ? `${POPUP_FEATURES},noopener` : POPUP_FEATURES;
  if (typeof window === "undefined") return base;
  const w = 520;
  const h = 720;
  const left = Math.max(0, Math.round(window.screenX + (window.outerWidth - w) / 2));
  const top = Math.max(0, Math.round(window.screenY + (window.outerHeight - h) / 2));
  return `${base},left=${left},top=${top}`;
}

/** 每个安装流程使用独立窗口名，互不抢占 */
function uniquePopupName(): string {
  return `zakura-mcp-oauth-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
}

export function isMcpOauthMessage(data: unknown): data is McpOauthMessage {
  return (
    !!data &&
    typeof data === "object" &&
    (data as McpOauthMessage).type === MCP_OAUTH_MESSAGE
  );
}

/** 居中弹出窗口打开授权（支持 BroadcastChannel 时使用 noopener） */
export function openOauthAuthorizeTab(authorizeUrl: string): Window | null {
  if (!isSafeExternalHttpUrl(authorizeUrl)) {
    throw new Error("无效的 OAuth 授权地址");
  }
  const canUseBroadcastChannel = typeof BroadcastChannel !== "undefined";
  return window.open(authorizeUrl, uniquePopupName(), popupFeatures(canUseBroadcastChannel));
}

/**
 * 在用户手势内先打开空白弹出窗口，避免后续 async 后被拦截。
 * 拿到 authorizeUrl 后再导航。
 */
export function prepareOauthTab(): Window | null {
  // 需要返回可导航的 Window 引用，因此预开空白页不能带 noopener
  return window.open("about:blank", uniquePopupName(), popupFeatures(false));
}

export function navigateOauthTab(tab: Window | null, authorizeUrl: string): Window | null {
  if (!isSafeExternalHttpUrl(authorizeUrl)) {
    try {
      if (tab && !tab.closed) tab.close();
    } catch {
      /* ignore */
    }
    throw new Error("无效的 OAuth 授权地址");
  }
  if (tab && !tab.closed) {
    try {
      if (typeof BroadcastChannel !== "undefined") {
        try {
          tab.opener = null;
        } catch {
          /* ignore */
        }
      }
      tab.location.href = authorizeUrl;
      try {
        tab.focus();
      } catch {
        /* ignore */
      }
      return tab;
    } catch {
      /* fall through */
    }
  }
  return openOauthAuthorizeTab(authorizeUrl);
}

/** 向 opener + BroadcastChannel 广播 OAuth 结果 */
export function broadcastMcpOauthResult(msg: McpOauthMessage): void {
  try {
    if (typeof BroadcastChannel !== "undefined") {
      const ch = new BroadcastChannel(MCP_OAUTH_CHANNEL);
      ch.postMessage(msg);
      ch.close();
    }
  } catch {
    /* ignore */
  }
  try {
    if (window.opener && !window.opener.closed) {
      window.opener.postMessage(msg, window.location.origin);
    }
  } catch {
    /* ignore */
  }
}

/**
 * 监听 OAuth 回调（postMessage + BroadcastChannel）。
 * 返回取消订阅函数。
 */
export function listenMcpOauthCallback(
  onResult: (msg: McpOauthMessage) => void,
): () => void {
  const onMessage = (ev: MessageEvent) => {
    if (ev.origin !== window.location.origin) return;
    if (!isMcpOauthMessage(ev.data)) return;
    onResult(ev.data);
  };
  window.addEventListener("message", onMessage);

  let channel: BroadcastChannel | null = null;
  try {
    if (typeof BroadcastChannel !== "undefined") {
      channel = new BroadcastChannel(MCP_OAUTH_CHANNEL);
      channel.onmessage = (ev) => {
        if (!isMcpOauthMessage(ev.data)) return;
        onResult(ev.data);
      };
    }
  } catch {
    channel = null;
  }

  return () => {
    window.removeEventListener("message", onMessage);
    channel?.close();
  };
}

export function humanizeMcpAuthError(raw: string): string {
  const msg = raw.trim();
  if (!msg) return "无法启动 OAuth 授权";
  if (/mcpUrl required/i.test(msg)) {
    return "缺少有效的 MCP 服务地址（https://...），请检查服务地址配置后重试。";
  }
  if (/clientId required/i.test(msg)) {
    return "该服务不支持自动注册 OAuth 客户端，请直接改用「API Key / 令牌」粘贴密钥，或在高级选项中填写自备 OAuth Client ID。";
  }
  if (/invalid OAuth metadata|404/i.test(msg)) {
    return "该服务未公开标准 OAuth 授权入口，建议切换至「API Key / 令牌」方式配置。";
  }
  return msg;
}

export async function startUpstreamOauth(
  instanceId: string,
  byo?: {
    mcpUrl?: string;
    oauthClientId?: string;
    oauthClientSecret?: string;
    oauthConnectorRef?: string;
    scope?: string;
  },
): Promise<{ authorizeUrl: string }> {
  let resolvedUrl = byo?.mcpUrl?.trim() ?? "";
  let fallbackClientId = byo?.oauthClientId?.trim() || undefined;

  if (!resolvedUrl && instanceId) {
    try {
      const detail = await api<{
        endpointUrl?: string | null;
        config?: Record<string, unknown>;
      }>(`/api/instances/${encodeURIComponent(instanceId)}`, {
        cacheTtlMs: false,
      });
      const cfg = detail.config ?? {};
      resolvedUrl =
        (typeof cfg.url === "string" && cfg.url.trim()) ||
        (typeof cfg.mcpUrl === "string" && cfg.mcpUrl.trim()) ||
        (detail.endpointUrl?.trim() ?? "");
      if (!fallbackClientId && typeof cfg.oauthClientId === "string" && cfg.oauthClientId.trim()) {
        fallbackClientId = cfg.oauthClientId.trim();
      }
    } catch {
      /* backend will still resolve by instanceId if reachable */
    }
  }

  const clientSecret = byo?.oauthClientSecret?.trim() || undefined;
  try {
    const res = await api<{
      ok?: boolean;
      authorizeUrl?: string;
      error?: string;
    }>("/api/mcp/upstream-oauth/start", {
      method: "POST",
      json: {
        instanceId,
        ...(resolvedUrl ? { mcpUrl: resolvedUrl } : {}),
        ...(fallbackClientId
          ? { clientId: fallbackClientId, oauthClientId: fallbackClientId }
          : {}),
        ...(clientSecret
          ? { clientSecret, oauthClientSecret: clientSecret }
          : {}),
        ...(byo?.oauthConnectorRef
          ? { oauthConnectorRef: byo.oauthConnectorRef }
          : {}),
        ...(byo?.scope ? { scope: byo.scope } : {}),
      },
    });
    if (!res.authorizeUrl) {
      throw new Error(humanizeMcpAuthError(res.error || "无法启动 OAuth"));
    }
    return { authorizeUrl: res.authorizeUrl };
  } catch (err) {
    const raw = err instanceof Error ? err.message : String(err);
    throw new Error(humanizeMcpAuthError(raw));
  }
}

/** 使用用户自备 Client 直接发起授权（已有实例时） */
export async function authorizeUpstreamOauth(input: {
  mcpUrl: string;
  clientId: string;
  clientSecret?: string;
  instanceId?: string;
  scope?: string;
}): Promise<{ authorizeUrl: string }> {
  const res = await api<{
    ok?: boolean;
    authorizeUrl?: string;
    error?: string;
  }>("/api/mcp/upstream-oauth/authorize", {
    method: "POST",
    json: {
      mcpUrl: input.mcpUrl,
      clientId: input.clientId,
      clientSecret: input.clientSecret,
      instanceId: input.instanceId,
      scope: input.scope,
    },
  });
  if (!res.authorizeUrl) {
    throw new Error(res.error || "无法启动 OAuth");
  }
  return { authorizeUrl: res.authorizeUrl };
}

export async function verifyUpstreamOauth(instanceId: string): Promise<void> {
  await api("/api/mcp/upstream-oauth/verify", {
    method: "POST",
    json: { instanceId },
  });
}
