"use client";

import { discardLegacyAgentErrors } from "./agent-response";
import { PERMISSION_DENIED_EVENT, permissionDeniedText } from "./permissions";
import { apiBase, httpEndpoint } from "./transport.mjs";

declare global {
  interface Window {
    __ZAKURA_CONFIG__?: {
      apiBaseUrl?: string;
      devHttp?: boolean;
    };
  }
}

function configuredApiBase() {
  const runtime = typeof window !== "undefined" ? window.__ZAKURA_CONFIG__?.apiBaseUrl : undefined;
  if (runtime !== undefined) return runtime;
  const env = import.meta.env;
  const proc = (globalThis as { process?: { env?: Record<string, string | undefined> } }).process;
  return env?.VITE_API_BASE_URL || env?.NEXT_PUBLIC_API_BASE_URL ||
    proc?.env?.VITE_API_BASE_URL || proc?.env?.NEXT_PUBLIC_API_BASE_URL;
}

/** Validate the page itself even for split-domain deployments. A secure page never downgrades. */
export function getApiBaseUrl(
  currentUrl = typeof window !== "undefined" ? window.location?.origin || window.location?.href : undefined,
  configured = configuredApiBase(),
): string {
  const devHttp = import.meta.env?.DEV === true ||
    (typeof window !== "undefined" && window.__ZAKURA_CONFIG__?.devHttp === true);
  const page = currentUrl ? httpEndpoint(currentUrl, devHttp) : undefined;
  return apiBase(configured, page?.protocol === "http:") || page?.origin || "";
}

export function apiUrl(path: string): string {
  const base = getApiBaseUrl();
  // This helper is also used by callers attaching Authorization themselves.
  if (path.startsWith("//") || /[\\\x00-\x20\x7f]/.test(path)) throw new Error("无效的 API 地址");
  if (/^[a-z][a-z0-9+.-]*:/i.test(path)) {
    const target = httpEndpoint(path, base.startsWith("http:"));
    if (!base || target.origin !== new URL(base).origin) throw new Error("API 地址与配置的来源不符");
    return target.href;
  }
  return `${base}${path.startsWith("/") ? path : `/${path}`}`;
}

export type PlatformInfo = {
  setupCompleted: boolean;
  version: string;
  mode: string;
  /** True when SaaS edition is active */
  multiTenant?: boolean;
  /** oss | saas */
  edition?: "oss" | "saas";
  /** Public self-registration (SaaS only) */
  registrationEnabled?: boolean;
  /** 邮箱密码登录；OAuth 启用后可由超管关闭 */
  passwordLoginEnabled?: boolean;
  /** Login OAuth providers (SaaS); secrets never included */
  oauthProviders?: Array<{ id: string; name: string; enabled: boolean }>;
  /** 登录页高亮方式：auto | password | oauth provider id */
  highlightedLoginMethod?: string;
};

type ApiInit = RequestInit & {
  json?: unknown;
  /** Includes response body consumption. Never retries a write. */
  timeoutMs?: number;
  /**
   * GET 缓存 TTL（毫秒）。默认 2000；`false` / `0` 仅做 in-flight 去重不落缓存。
   * 轮询类接口（如 progress）请传 `false`。
   */
  cacheTtlMs?: number | false;
};

type CacheEntry = { expires: number; data: unknown };

const inflight = new Map<string, Promise<unknown>>();
const responseCache = new Map<string, CacheEntry>();
const DEFAULT_GET_TTL_MS = 2000;

export function getSession(): string | null {
  if (typeof window === "undefined" || typeof localStorage === "undefined") return null;
  return localStorage.getItem("zakura_session");
}

export function setSession(token: string | null) {
  if (typeof localStorage !== "undefined") {
    if (token) localStorage.setItem("zakura_session", token);
    else localStorage.removeItem("zakura_session");
  }
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    window.dispatchEvent(new Event("zakura_session_changed"));
  }
}

export class ApiError extends Error {
  constructor(
    message: string,
    public readonly status: number,
    public readonly body: Record<string, unknown> = {},
  ) {
    super(message);
    this.name = "ApiError";
  }
}

/** 清除 GET 响应缓存。传 path 前缀时仅清除匹配项（如 `/api/agents`）。 */
export function invalidateApiCache(pathPrefix?: string) {
  if (!pathPrefix) {
    responseCache.clear();
    return;
  }
  for (const key of responseCache.keys()) {
    if (key.includes(pathPrefix)) responseCache.delete(key);
  }
}

function requestKey(method: string, path: string) {
  return `${method.toUpperCase()} ${path}`;
}

async function executeRequest<T>(path: string, init?: ApiInit): Promise<T> {
  const headers = new Headers(init?.headers);
  headers.set("Accept", "application/json");
  const session = getSession();
  if (session) headers.set("Authorization", `Bearer ${session}`);
  let body = init?.body;
  if (init?.json !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(init.json);
  }
  const { json: _json, cacheTtlMs: _ttl, timeoutMs, ...fetchInit } = init ?? {};
  if (timeoutMs) {
    const deadline = AbortSignal.timeout(timeoutMs);
    fetchInit.signal = init?.signal ? AbortSignal.any([init.signal, deadline]) : deadline;
  }
  const res = await fetch(apiUrl(path), {
    credentials: "include",
    ...fetchInit,
    redirect: "error", // never replay credentials or a request body at a redirected URL
    headers,
    body,
  });
  const data = (await res.json().catch((error) => {
    // A broken connection after headers is not an empty successful response.
    fetchInit.signal?.throwIfAborted();
    if (res.ok && res.status !== 204 && !(error instanceof SyntaxError)) throw error;
    if (res.ok && timeoutMs && res.status !== 204) throw new Error("响应不完整，请刷新状态");
    return {};
  })) as Record<string, unknown>;
  if (!res.ok) {
    // 封号后旧会话仍能过签名校验，但中间件会回 403；清掉本地 token 并踢回登录页。
    if (
      typeof window !== "undefined" &&
      res.status === 403 &&
      data.code === "account_suspended" &&
      !window.location.pathname.startsWith("/login")
    ) {
      setSession(null);
      const reason =
        typeof data.error === "string" ? data.error : "账号或所在团队已被封禁";
      const next = `/login?suspended=1&reason=${encodeURIComponent(reason)}`;
      window.location.replace(next);
    }
    if (res.status >= 500 && typeof window !== "undefined") {
      void import("./otel").then(({ reportClientError }) => {
        reportClientError("client.api", typeof data.error === "string" ? data.error : `HTTP ${res.status}`, {
          kind: "api",
          status_class: "5xx",
        });
      });
    }
    const denied = permissionDeniedText(data);
    if (denied && typeof window !== "undefined") {
      window.dispatchEvent(new Event(PERMISSION_DENIED_EVENT));
    }
    throw new ApiError(
      denied ?? (typeof data.error === "string" ? data.error : `HTTP ${res.status}`),
      res.status,
      data,
    );
  }
  discardLegacyAgentErrors(path, data);
  return data as T;
}

export async function api<T = unknown>(path: string, init?: ApiInit): Promise<T> {
  const method = (init?.method ?? "GET").toUpperCase();
  const isGet =
    method === "GET" && init?.json === undefined && init?.body === undefined;

  if (!isGet) {
    // 写操作后整表失效，避免子页读到陈旧 agent/me 等
    invalidateApiCache();
    return executeRequest<T>(path, init);
  }

  const key = `${requestKey(method, path)}:${init?.timeoutMs ?? 0}`;
  const ttl =
    init?.cacheTtlMs === false || init?.cacheTtlMs === 0
      ? 0
      : (init?.cacheTtlMs ?? DEFAULT_GET_TTL_MS);

  if (ttl > 0 && !init?.signal?.aborted) {
    const hit = responseCache.get(key);
    if (hit && hit.expires > Date.now()) return hit.data as T;
  }

  // 带 AbortSignal 的请求不参与 in-flight 去重：避免调用方 A abort 后导致共享同一 promise 的调用方 B 收到 AbortError，
  // 也避免调用方 B 复用无 signal 的请求而无法响应自身的 signal。
  if (init?.signal) {
    const data = await executeRequest<T>(path, init);
    if (ttl > 0) {
      responseCache.set(key, { expires: Date.now() + ttl, data });
    }
    return data;
  }

  const pending = inflight.get(key);
  if (pending) return pending as Promise<T>;

  const promise = executeRequest<T>(path, init).then((data) => {
    if (ttl > 0) {
      responseCache.set(key, { expires: Date.now() + ttl, data });
    }
    return data;
  });

  inflight.set(key, promise);
  try {
    return await promise;
  } finally {
    inflight.delete(key);
  }
}
