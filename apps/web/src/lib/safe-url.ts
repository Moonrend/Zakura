const ALLOWED_NATIVE_OAUTH_SCHEMES = new Set([
  "zakurabot:",
  "vscode:",
  "cursor:",
  "vscode-insiders:",
]);

const FORBIDDEN_SCHEMES = new Set([
  "javascript:",
  "data:",
  "vbscript:",
  "blob:",
  "file:",
]);

function isLoopbackHostname(hostname: string): boolean {
  const lower = hostname.toLowerCase().replace(/\.$/, "");
  return (
    lower === "localhost" ||
    lower === "127.0.0.1" ||
    lower === "::1" ||
    lower === "[::1]"
  );
}

function hasControlChars(raw: string): boolean {
  return /[\r\n\0]/.test(raw);
}

/** Validates a relative in-app path (single leading slash, no protocol-relative //, no backslashes or newlines). */
export function isSafeInternalPath(path: string): boolean {
  if (!path || hasControlChars(path) || path.includes("\\")) {
    return false;
  }
  return /^\/(?!\/)/.test(path);
}

/** Validates an external HTTP(S) navigation URL (https: anywhere, or http: only on loopback). */
export function isSafeExternalHttpUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || hasControlChars(trimmed)) {
    return false;
  }
  try {
    const parsed = new URL(trimmed);
    const protocol = parsed.protocol.toLowerCase();
    if (FORBIDDEN_SCHEMES.has(protocol)) {
      return false;
    }
    if (protocol === "https:") {
      return parsed.hostname.length > 0;
    }
    if (protocol === "http:") {
      return parsed.hostname.length > 0 && isLoopbackHostname(parsed.hostname);
    }
    return false;
  } catch {
    return false;
  }
}

/** Validates an OAuth redirect URI (https:, loopback http:, or allowlisted native MCP schemes). */
export function isSafeOAuthRedirectUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || hasControlChars(trimmed)) {
    return false;
  }
  try {
    const parsed = new URL(trimmed);
    const protocol = parsed.protocol.toLowerCase();
    if (FORBIDDEN_SCHEMES.has(protocol)) {
      return false;
    }
    if (protocol === "https:") {
      return parsed.hostname.length > 0;
    }
    if (protocol === "http:") {
      return parsed.hostname.length > 0 && isLoopbackHostname(parsed.hostname);
    }
    return ALLOWED_NATIVE_OAUTH_SCHEMES.has(protocol);
  } catch {
    return false;
  }
}
