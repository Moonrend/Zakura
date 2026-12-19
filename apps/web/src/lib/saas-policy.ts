export type SaaSEditionInput = {
  edition?: string | null;
  multiTenant?: boolean | null;
};

export function isSaaSEdition(input?: SaaSEditionInput | null): boolean {
  if (!input) return false;
  return (
    String(input.edition ?? "")
      .trim()
      .toLowerCase() === "saas" || input.multiTenant === true
  );
}

function normalizeHost(rawHost: string): string {
  return rawHost.trim().replace(/^\[|\]$/g, "").replace(/\.$/, "").toLowerCase();
}

function isPrivateOrNonPublicIPv4(host: string): boolean {
  const match = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (!match) return false;
  const octets = match.slice(1).map((n) => Number(n));
  if (octets.some((n) => Number.isNaN(n) || n < 0 || n > 255)) return true;
  const [a, b] = octets;
  if (a === 0) return true; // 0.0.0.0/8
  if (a === 10) return true; // 10.0.0.0/8
  if (a === 127) return true; // 127.0.0.0/8 loopback
  if (a === 169 && b === 254) return true; // 169.254.0.0/16 link-local / metadata
  if (a === 172 && b >= 16 && b <= 31) return true; // 172.16.0.0/12
  if (a === 192 && b === 168) return true; // 192.168.0.0/16
  if (a === 100 && b >= 64 && b <= 127) return true; // 100.64.0.0/10 CGNAT / Tailscale
  if (a === 198 && (b === 18 || b === 19)) return true; // 198.18.0.0/15
  if (a >= 224) return true; // multicast & reserved
  return false;
}

function isPrivateOrNonPublicIPv6(host: string): boolean {
  if (!host.includes(":")) return false;
  const zoneStripped = host.split("%")[0] ?? host;
  if (
    zoneStripped === "::" ||
    zoneStripped === "::1" ||
    zoneStripped === "0:0:0:0:0:0:0:1" ||
    zoneStripped === "0:0:0:0:0:0:0:0"
  ) {
    return true;
  }
  if (zoneStripped.startsWith("::ffff:")) {
    const mapped = zoneStripped.slice("::ffff:".length);
    if (isPrivateOrNonPublicIPv4(mapped)) return true;
  }
  if (
    zoneStripped.startsWith("fc") ||
    zoneStripped.startsWith("fd") ||
    zoneStripped.startsWith("fe8") ||
    zoneStripped.startsWith("fe9") ||
    zoneStripped.startsWith("fea") ||
    zoneStripped.startsWith("feb") ||
    zoneStripped.startsWith("ff")
  ) {
    return true;
  }
  return false;
}

export function isLocalOrPrivateHost(rawHost: string): boolean {
  const host = normalizeHost(rawHost);
  if (!host) return true;
  if (host.includes("%")) return true;
  if (
    host === "localhost" ||
    host === "host.docker.internal" ||
    host === "gateway.docker.internal" ||
    host === "kubernetes.default" ||
    host === "metadata.google.internal" ||
    host.endsWith(".localhost") ||
    host.endsWith(".local") ||
    host.endsWith(".internal") ||
    host.endsWith(".lan") ||
    host.endsWith(".home.arpa")
  ) {
    return true;
  }
  if (isPrivateOrNonPublicIPv4(host)) return true;
  if (isPrivateOrNonPublicIPv6(host)) return true;
  return false;
}

export function isLocalOrPrivateUrl(rawUrl: string): boolean {
  const trimmed = rawUrl.trim();
  if (!trimmed) return false;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return true;
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
    return true;
  }
  return isLocalOrPrivateHost(parsed.hostname);
}

export function validateSaaSEndpointUrl(
  rawUrl: string,
  isSaaS: boolean,
): string | null {
  if (!isSaaS) return null;
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return "请输入有效的 HTTP(S) 服务地址";
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
    return "SaaS 模式仅支持 HTTP(S) 远程服务地址";
  }
  if (isLocalOrPrivateHost(parsed.hostname)) {
    return "SaaS 模式禁止连接本地或内网地址";
  }
  return null;
}

export function validateSaaSSSHHost(
  rawHost: string,
  isSaaS: boolean,
): string | null {
  if (!isSaaS) return null;
  const trimmed = rawHost.trim();
  if (!trimmed) return null;
  if (isLocalOrPrivateHost(trimmed)) {
    return "SaaS 模式禁止连接本地或内网 SSH 主机";
  }
  return null;
}
