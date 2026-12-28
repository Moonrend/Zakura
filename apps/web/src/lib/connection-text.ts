// Display only. Never substitute these strings into a saved configuration.
export function safeConnectionText(value: unknown, secrets: string[] = []) {
  const text = secrets.reduce(
    (message, key) => key.trim() ? message.replaceAll(key.trim(), "••••") : message,
    value instanceof Error ? value.message : String(value),
  );
  return text
    .replace(/-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)/g, "••••")
    .replace(/(\w+:\/\/)[^\s/]+@/g, "$1")
    .replace(/(\w+:\/\/[^\s?#"'<>]+)[?#][^\s"'<>]*/g, "$1…")
    .replace(/\b((?:set-)?cookie|authorization)\s*:\s*[^\r\n]+/gi, "$1: ••••")
    .replace(/\b(?:Bearer|Basic)\s+[^\s,;"']+/gi, "••••")
    .replace(/((?:authorization|cookie|api[-_]?key|password|passwd|token|secret|credential|signature|\bkey)["']?\s*[:=]\s*|--[\w-]*(?:token|key|password|secret)\s+)(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;]+)/gi, "$1••••")
    .replace(/\b(?:tskey-|github_pat_|gh[pousr]_|sk[-_]|rk_live_|lin_api_|sntryu_|ctx7sk-|ntn_)[\w.-]+/gi, "••••");
}

// Keep structured arguments parseable for built-in tool renderers.
export function safeToolPayload(raw: string) {
  try {
    return JSON.stringify(JSON.parse(raw), (key, value) => {
      if (/(?:authorization|cookie|api[-_]?key|private[-_]?key|password|passwd|token|secret|credentials?|signature|^key)$/i.test(key)) return "••••";
      return typeof value === "string" ? safeConnectionText(value) : value;
    }, 2);
  } catch {
    return safeConnectionText(raw);
  }
}
