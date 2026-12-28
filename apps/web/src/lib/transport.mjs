// Shared by the browser, Vite and the Node static server. Only pass hostnames
// parsed by URL: it canonicalizes IPv4 literals and brackets IPv6 addresses.
export function isLoopback(hostname) {
  return hostname === "localhost" || hostname === "[::1]" || /^127(?:\.\d{1,3}){3}$/.test(hostname);
}

// Both proxies are the browser-facing hop. Preserve the actual Origin, not
// forwarding metadata supplied by the requester.
export function stripForwardingHeaders(headers) {
  for (const name of Object.keys(headers)) {
    if (name === "forwarded" || name.startsWith("x-forwarded-") || name === "x-real-ip" || name === "cf-connecting-ip") {
      delete headers[name];
    }
  }
}

export function httpEndpoint(value, devHttp = false) {
  // Do not surface URL parse errors: the rejected input may contain credentials.
  const invalid = () => new Error("仅允许无凭据的 HTTPS 地址，本机开发可显式启用 HTTP");
  if (!/^https?:\/\/[^/]/i.test(value) || /[\\\x00-\x20\x7f]/.test(value)) throw invalid();
  let url;
  try {
    url = new URL(value);
  } catch {
    throw invalid();
  }
  if (url.username || url.password || (url.protocol !== "https:" && !(devHttp && isLoopback(url.hostname)))) {
    throw invalid();
  }
  return url;
}

export function apiBase(value, devHttp = false) {
  const raw = value?.trim() ?? "";
  if (!raw || raw === "/") return ""; // same-origin reverse proxy
  if (/[?#]/.test(raw)) throw new Error("API 基址不能包含查询参数或片段");
  return httpEndpoint(raw, devHttp).href.replace(/\/+$/, "");
}
