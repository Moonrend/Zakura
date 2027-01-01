import { isSafeExternalHttpUrl } from "./safe-url";

const maxUrlLength = 8192;
const maxControlLength = maxUrlLength + 256;
const oscLink = "\x1b]8;;";
const end = "\x1b\\";

export function terminalHref(raw: string): string | undefined {
  if (raw.length > maxUrlLength || !/^https?:\/\//i.test(raw) || /[\\\s\x00-\x1f\x7f-\x9f]/.test(raw)) return;
  if (!isSafeExternalHttpUrl(raw)) return;
  const url = new URL(raw);
  if (!url.username && !url.password && url.href.length <= maxUrlLength) return url.href;
}

// Only highlight recognized sign-in routes. All links require a user click.
function isLoginLink(href: string) {
  const url = new URL(href);
  if (url.protocol !== "https:" || url.port) return false;
  if (url.hostname === "github.com") return /^\/login\/(device|oauth\/authorize)\/?$/.test(url.pathname);
  if (url.hostname === "vercel.com") return url.pathname === "/oauth/device";
  if (url.hostname === "claude.com") return url.pathname === "/cai/oauth/authorize";
  if (url.hostname === "cursor.com") return url.pathname === "/loginDeepControl" && url.searchParams.get("mode") === "login";
  if (url.hostname === "www.kimi.com" && url.pathname === "/code/authorize_device") return true;
  if (url.hostname === "view.awsapps.com") return url.pathname === "/start" || url.pathname === "/start/";
  if (![
    "auth.openai.com", "accounts.google.com", "claude.ai", "console.anthropic.com",
    "grok.com", "accounts.grok.com", "accounts.x.ai", "auth.x.ai", "x.ai",
    "auth.kimi.com", "www.kimi.com", "kimi.com", "kiro.dev", "app.kiro.dev",
  ].includes(url.hostname)) return false;
  return /\/(?:auth|oauth2?|authorize|login|signin|device|activate|verify)(?:\/|$)/i.test(url.pathname);
}

// Pi treats a multi-character paste containing Enter as editor input. Wait for
// the post-startup sign-in hint, then send Enter once the editor echoes it.
export function piLoginInput(send: (data: string) => void) {
  let stage = 0;
  let tail = "";
  return (chunk: string) => {
    if (stage === 2) return;
    tail = (tail + chunk).slice(-16384);
    const visible = tail.replace(/\x1b\[[\d;?<>:]*[a-zA-Z~]|\x1b\][^\x07]*\x07/g, "");
    if (visible.includes("Select authentication method")) stage = 2;
    if (stage === 0 && /No models available\.\s*Use\s+\/login/.test(visible)) {
      stage = 1;
      tail = "";
      send("/login");
    } else if (stage === 1 && visible.includes("/login")) {
      stage = 2;
      tail = "";
      send("\r");
    }
  };
}

/** Give bare URLs native OSC 8 metadata before WTerm wraps them into grid rows. */
export function createTerminalOutput(write: (data: string) => void, onLogin?: (href: string) => void) {
  // The built-in core drops OSC payloads over 512 bytes. Keep complete URLs in
  // this session and resolve the short keys on the native anchors before use.
  const longLinks = new Map<string, string>();
  function linkTarget(href: string) {
    if (href.length <= 500) return href;
    const key = `https://terminal.invalid/${crypto.randomUUID()}`;
    if (longLinks.size >= 128) longLinks.delete(longLinks.keys().next().value!);
    longLinks.set(key, href);
    return key;
  }
  let tail = "";
  let timer: ReturnType<typeof setTimeout> | undefined;
  let inLink = false;
  let opened = false;
  let control: string | null = null;

  function offer(href?: string) {
    if (!onLogin || !href || opened || !isLoginLink(href)) return;
    opened = true;
    onLogin(href);
  }

  function render(chunk: string, final: boolean) {
    clearTimeout(timer);
    const text = tail + chunk;
    tail = "";
    let output = "";
    let offset = 0;
    // Never insert escape codes into a title, an existing link, or a control string.
    const token = /\x1b(?:[\]P_^Xc]|$)|https?:\/\/[^\s\x00-\x1f\x7f-\x9f<>"'`，。；、！？）】》]*|(?:h|ht|htt|https?(?::\/?)?)$/gi;
    while (offset < text.length) {
      if (control !== null) {
        const terminator = /\x07|\x1b\\/g;
        terminator.lastIndex = offset;
        const match = terminator.exec(text);
        const stop = match?.index ?? (!final && text.endsWith("\x1b") ? text.length - 1 : text.length);
        const content = text.slice(offset, stop);
        if (control.length >= maxControlLength) {
          output += content;
        } else if (control.length + content.length >= maxControlLength) {
          // Stream oversized control strings without inspecting their contents.
          output += "\x1b" + control + content;
          control += content.slice(0, maxControlLength - control.length);
        } else {
          control += content;
        }
        if (!match) {
          tail = text.slice(stop);
          break;
        }
        if (control.length < maxControlLength && control.startsWith("]8;")) {
          const separator = control.indexOf(";", 3);
          if (separator !== -1) {
            const target = control.slice(separator + 1);
            inLink = target !== "";
            const href = terminalHref(target);
            offer(href);
            if (href && (control.length > 500 || href.length > 500)) control = `]8;;${linkTarget(href)}`;
          }
        }
        if (control.length < maxControlLength) output += "\x1b" + control;
        control = null;
        output += match[0];
        offset = terminator.lastIndex;
        continue;
      }

      token.lastIndex = offset;
      const match = token.exec(text);
      if (!match) {
        output += text.slice(offset);
        break;
      }
      output += text.slice(offset, match.index);
      const raw = match[0];
      offset = token.lastIndex;
      if (raw.startsWith("\x1b")) {
        if (raw === "\x1b" && !final) tail = raw;
        else if (raw.length === 2 && "]P_^X".includes(raw[1])) control = raw[1];
        else {
          if (raw === "\x1bc") inLink = false;
          output += raw;
        }
      } else if (inLink || raw.length > maxUrlLength) {
        output += raw;
      } else if (!final && offset === text.length) {
        // A WebSocket frame can end anywhere, including in the scheme or query.
        tail = raw;
        timer = setTimeout(flush, raw.length < 4 ? 20 : 120);
      } else {
        const visible = raw.replace(/[.,;:!?]+$/, "").replace(/\)+$/, suffix => raw.includes("(") ? suffix : "");
        const href = terminalHref(visible);
        offer(href);
        output += href ? `${oscLink}${linkTarget(href)}${end}${visible}${oscLink}${end}${raw.slice(visible.length)}` : raw;
      }
    }
    if (output) write(output);
  }

  function flush() {
    render("", true);
    if (control !== null && control.length < maxControlLength) write("\x1b" + control);
    control = null;
  }
  function dispose() {
    clearTimeout(timer);
    tail = "";
    control = null;
    inLink = false;
  }
  return {
    resolve: (href: string) => longLinks.get(href) ?? href,
    push: (data: string) => render(data, false),
    flush,
    dispose,
    reset() { dispose(); write("\x1bc"); },
  };
}
