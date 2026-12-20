import { isSafeInternalPath } from "./safe-url";

export type BotInlineNode =
  | { type: "text"; value: string }
  | { type: "bold"; children: BotInlineNode[] }
  | { type: "link"; href: string; children: BotInlineNode[] };

const FORBIDDEN_LINK_SCHEMES = new Set([
  "javascript:",
  "data:",
  "vbscript:",
  "blob:",
  "file:",
]);

function hasDisallowedUrlControlChars(raw: string): boolean {
  return /[\u0000-\u001F\u007F]/.test(raw);
}

/**
 * Validates and normalizes link destinations allowed in Bot chat bubbles.
 * Allows safe internal paths (/...), https://, http://, and mailto:.
 * Rejects executable/unsafe schemes such as javascript: or data:.
 */
export function sanitizeBotLinkHref(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed || hasDisallowedUrlControlChars(trimmed)) {
    return null;
  }
  if (isSafeInternalPath(trimmed)) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    const protocol = parsed.protocol.toLowerCase();
    if (FORBIDDEN_LINK_SCHEMES.has(protocol)) {
      return null;
    }
    if (protocol === "https:" || protocol === "http:") {
      return parsed.hostname.length > 0 ? trimmed : null;
    }
    if (protocol === "mailto:") {
      return parsed.pathname.trim().length > 0 ? trimmed : null;
    }
    return null;
  } catch {
    return null;
  }
}

type MarkdownLinkMatch = {
  label: string;
  rawUrl: string;
  endIndex: number;
};

/**
 * Matches a single-line `[label](destination)` starting at `startIndex` (`text[startIndex] === "["`).
 * Supports balanced brackets in label, balanced parentheses in URL, and optional `"title"` / `'title'`.
 */
function matchMarkdownLinkSyntax(
  text: string,
  startIndex: number,
): MarkdownLinkMatch | null {
  if (text[startIndex] !== "[") return null;

  let bracketDepth = 1;
  let i = startIndex + 1;
  while (i < text.length && bracketDepth > 0) {
    const ch = text[i]!;
    if (ch === "\n" || ch === "\r") return null;
    if (ch === "\\") {
      i += 2;
      continue;
    }
    if (ch === "[") bracketDepth += 1;
    else if (ch === "]") bracketDepth -= 1;
    if (bracketDepth === 0) break;
    i += 1;
  }
  if (bracketDepth !== 0) return null;

  const closeBracketIdx = i;
  const label = text.slice(startIndex + 1, closeBracketIdx);
  if (!label.trim()) return null;
  if (text[closeBracketIdx + 1] !== "(") return null;

  let p = closeBracketIdx + 2;
  while (p < text.length && (text[p] === " " || text[p] === "\t")) {
    p += 1;
  }
  if (p >= text.length || text[p] === "\n" || text[p] === "\r" || text[p] === ")") {
    return null;
  }

  let rawUrl = "";
  if (text[p] === "<") {
    const closeAngle = text.indexOf(">", p + 1);
    if (closeAngle < 0) return null;
    const candidate = text.slice(p + 1, closeAngle);
    if (/[\r\n<>]/.test(candidate)) return null;
    rawUrl = candidate;
    p = closeAngle + 1;
  } else {
    const urlStart = p;
    let parenDepth = 0;
    while (p < text.length) {
      const ch = text[p]!;
      if (ch === "\n" || ch === "\r") return null;
      if (ch === " " || ch === "\t") break;
      if (ch === "(") {
        parenDepth += 1;
      } else if (ch === ")") {
        if (parenDepth === 0) break;
        parenDepth -= 1;
      }
      p += 1;
    }
    rawUrl = text.slice(urlStart, p);
  }

  while (p < text.length && (text[p] === " " || text[p] === "\t")) {
    p += 1;
  }

  // Optional Markdown link title: "title" or 'title'
  if (p < text.length && (text[p] === '"' || text[p] === "'")) {
    const quote = text[p]!;
    p += 1;
    while (p < text.length && text[p] !== quote) {
      if (text[p] === "\n" || text[p] === "\r") return null;
      if (text[p] === "\\") p += 1;
      p += 1;
    }
    if (p >= text.length || text[p] !== quote) return null;
    p += 1;
    while (p < text.length && (text[p] === " " || text[p] === "\t")) {
      p += 1;
    }
  }

  if (p >= text.length || text[p] !== ")") return null;
  if (!rawUrl.trim()) return null;

  return {
    label,
    rawUrl,
    endIndex: p + 1,
  };
}

const BARE_URL_STOP_RE =
  /[\s<>'"`\u0000-\u001F\u007F\u2014-\u2026\u3000-\u303F\uFF01-\uFF0F\uFF1A-\uFF20\uFF3B-\uFF40\uFF5B-\uFF65]/;
const TRAILING_PUNCT_RE = /[.,!?;:*~]$|^$/;

function countChar(str: string, target: string): number {
  let count = 0;
  for (let i = 0; i < str.length; i += 1) {
    if (str[i] === target) count += 1;
  }
  return count;
}

function matchBareHttpUrl(
  text: string,
  startIndex: number,
): { url: string; endIndex: number } | null {
  const ch = text[startIndex];
  if (ch !== "h" && ch !== "H") return null;
  const slice = text.slice(startIndex, startIndex + 8).toLowerCase();
  if (!slice.startsWith("https://") && !slice.startsWith("http://")) {
    return null;
  }
  if (startIndex > 0) {
    const prev = text[startIndex - 1]!;
    if (/[A-Za-z0-9/_:-]/.test(prev)) {
      return null;
    }
  }

  let end = startIndex;
  while (end < text.length && !BARE_URL_STOP_RE.test(text[end]!)) {
    end += 1;
  }

  let candidate = text.slice(startIndex, end);
  // Trim trailing punctuation and unbalanced closing brackets/parens.
  while (candidate.length > 0) {
    const last = candidate[candidate.length - 1]!;
    if (TRAILING_PUNCT_RE.test(last)) {
      candidate = candidate.slice(0, -1);
      continue;
    }
    if (
      last === ")" &&
      countChar(candidate, ")") > countChar(candidate, "(")
    ) {
      candidate = candidate.slice(0, -1);
      continue;
    }
    if (
      last === "]" &&
      countChar(candidate, "]") > countChar(candidate, "[")
    ) {
      candidate = candidate.slice(0, -1);
      continue;
    }
    if (
      last === "}" &&
      countChar(candidate, "}") > countChar(candidate, "{")
    ) {
      candidate = candidate.slice(0, -1);
      continue;
    }
    break;
  }

  const sanitized = sanitizeBotLinkHref(candidate);
  if (!sanitized) return null;
  return {
    url: sanitized,
    endIndex: startIndex + candidate.length,
  };
}

function findClosingBoldDelimiter(text: string, contentStart: number): number {
  let i = contentStart;
  while (i < text.length - 1) {
    const ch = text[i]!;
    if (ch === "\n" || ch === "\r") return -1;
    // Skip over inline `[label](url)` links so `**` inside a URL doesn't close bold prematurely.
    if (ch === "[") {
      const link = matchMarkdownLinkSyntax(text, i);
      if (link) {
        i = link.endIndex;
        continue;
      }
    }
    if (ch === "*" && text[i + 1] === "*") {
      const prev = text[i - 1]!;
      if (i > contentStart && !/\s/.test(prev)) {
        return i;
      }
    }
    i += 1;
  }
  return -1;
}

function pushText(out: BotInlineNode[], value: string): void {
  if (!value) return;
  const last = out[out.length - 1];
  if (last && last.type === "text") {
    last.value += value;
  } else {
    out.push({ type: "text", value });
  }
}

function parseInlineRange(
  text: string,
  opts: { allowBold: boolean; allowLinks: boolean },
): BotInlineNode[] {
  const out: BotInlineNode[] = [];
  let i = 0;

  while (i < text.length) {
    const ch = text[i]!;

    // 1. Markdown image syntax `![alt](url)` -> do NOT render image or turn into link; keep literal.
    if (ch === "!" && text[i + 1] === "[") {
      const imgMatch = matchMarkdownLinkSyntax(text, i + 1);
      if (imgMatch) {
        pushText(out, text.slice(i, imgMatch.endIndex));
        i = imgMatch.endIndex;
        continue;
      }
    }

    // 2. Markdown link `[label](url)`
    if (opts.allowLinks && ch === "[") {
      const linkMatch = matchMarkdownLinkSyntax(text, i);
      if (linkMatch) {
        const href = sanitizeBotLinkHref(linkMatch.rawUrl);
        if (href) {
          const children = parseInlineRange(linkMatch.label, {
            allowBold: opts.allowBold,
            allowLinks: false,
          });
          out.push({
            type: "link",
            href,
            children:
              children.length > 0
                ? children
                : [{ type: "text", value: linkMatch.label }],
          });
        } else {
          pushText(out, text.slice(i, linkMatch.endIndex));
        }
        i = linkMatch.endIndex;
        continue;
      }
    }

    // 3. Angle-bracket autolink `<https://...>` / `<http://...>` / `<mailto:...>`
    if (opts.allowLinks && ch === "<") {
      const angleMatch = /^<((?:https?:\/\/|mailto:)[^\s<>]+)>/i.exec(
        text.slice(i),
      );
      if (angleMatch) {
        const inner = angleMatch[1]!;
        const href = sanitizeBotLinkHref(inner);
        if (href) {
          out.push({
            type: "link",
            href,
            children: [{ type: "text", value: inner }],
          });
          i += angleMatch[0].length;
          continue;
        }
      }
    }

    // 4. Bold `**...**` (single-line, non-empty, no outer inner-padding whitespace)
    if (opts.allowBold && ch === "*" && text[i + 1] === "*") {
      // Count consecutive asterisks starting at `i`
      let runEnd = i;
      while (runEnd < text.length && text[runEnd] === "*") {
        runEnd += 1;
      }
      const runLen = runEnd - i;

      if (runLen > 2) {
        // Check if this is purely a run of asterisks (e.g. `****`) or leading asterisks before bold (e.g. `***bold***`)
        if (
          runEnd >= text.length ||
          /\s/.test(text[runEnd]!) ||
          findClosingBoldDelimiter(text, runEnd) < 0
        ) {
          pushText(out, text.slice(i, runEnd));
          i = runEnd;
          continue;
        }
        // Emit extra leading `*` literally, leaving the inner `**` to pair cleanly with the closing `**`
        pushText(out, text.slice(i, runEnd - 2));
        i = runEnd - 2;
      }

      const nextChar = text[i + 2];
      if (nextChar && !/\s/.test(nextChar) && nextChar !== "*") {
        const closeIdx = findClosingBoldDelimiter(text, i + 2);
        if (closeIdx > i + 2) {
          const innerText = text.slice(i + 2, closeIdx);
          const children = parseInlineRange(innerText, {
            allowBold: false,
            allowLinks: opts.allowLinks,
          });
          out.push({
            type: "bold",
            children:
              children.length > 0
                ? children
                : [{ type: "text", value: innerText }],
          });
          i = closeIdx + 2;
          continue;
        }
      }
    }

    // 5. Bare `https://...` or `http://...` URL
    if (opts.allowLinks && (ch === "h" || ch === "H")) {
      const bare = matchBareHttpUrl(text, i);
      if (bare) {
        out.push({
          type: "link",
          href: bare.url,
          children: [{ type: "text", value: bare.url }],
        });
        i = bare.endIndex;
        continue;
      }
    }

    pushText(out, ch);
    i += 1;
  }

  return out;
}

/**
 * Parses a Bot message into an inline-only AST supporting ONLY:
 * - Bold text (`**...**`)
 * - Links (`[label](url)`, `<https://...>`, and bare `http(s)://...`)
 *
 * All other Markdown syntax (headings `#`, lists `-`/`1.`, blockquotes `>`,
 * code blocks/inline code, tables, italics `*`/`_`, strikethrough `~~`,
 * images `![alt](url)`, math `$`, HTML) is intentionally preserved as literal text.
 */
export function parseBotInlineMarkdown(text: string): BotInlineNode[] {
  if (!text) return [];
  return parseInlineRange(text, { allowBold: true, allowLinks: true });
}

/** Number of visible lines kept crisp when a long Bot message is collapsed. */
export const BOT_COLLAPSED_VISIBLE_LINES = 3;

/**
 * Minimum rendered line count threshold before a Bot message is treated as a
 * "long message" and auto-collapsed (avoids collapsing a 4-line message into
 * 3 lines + 1 prompt line).
 */
export const BOT_LONG_MESSAGE_MIN_LINES = 4.5;

/**
 * Fast synchronous pre-paint estimate of visual line count so obviously long
 * Bot messages mount in collapsed state immediately without a flash of uncollapsed height.
 */
export function estimateBotMessageLineCount(
  text: string,
  unitsPerLine = 54,
): number {
  if (!text) return 0;
  const rawLines = text.split(/\r?\n/);
  let total = 0;
  for (const line of rawLines) {
    if (!line) {
      total += 1;
      continue;
    }
    let units = 0;
    for (let i = 0; i < line.length; i += 1) {
      const code = line.charCodeAt(i);
      // CJK / fullwidth characters occupy ~2 ASCII width units
      units += code > 0x2e7f ? 2 : 1;
    }
    total += Math.max(1, Math.ceil(units / unitsPerLine));
  }
  return total;
}

export function estimateIsLongBotMessage(text: string): boolean {
  return estimateBotMessageLineCount(text) >= 5;
}

export type ScrollAnchorAfterCollapseInput = {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
  /** Message row's top (client Y) BEFORE collapsing */
  beforeRowTop: number;
  /** Message row's top (client Y) AFTER collapsing (prior to scroll correction) */
  afterRowTop: number;
  /** Top Y of the unobstructed visible reading area in client coordinates */
  visibleReadingTop: number;
};

/**
 * Computes the corrected `scrollTop` right after collapsing an expanded long Bot message:
 * - If the message's top was visible (`beforeRowTop >= visibleReadingTop`), keeps its top
 *   at the exact same screen Y coordinate (`beforeRowTop`).
 * - If the user had scrolled partway/deep into the message (`beforeRowTop < visibleReadingTop`),
 *   anchors the collapsed message's top cleanly at `visibleReadingTop` so it doesn't vanish off-screen above.
 */
export function computeScrollTopAfterCollapse({
  scrollTop,
  scrollHeight,
  clientHeight,
  beforeRowTop,
  afterRowTop,
  visibleReadingTop,
}: ScrollAnchorAfterCollapseInput): number {
  const desiredRowTop = Math.max(beforeRowTop, visibleReadingTop);
  const delta = afterRowTop - desiredRowTop;
  const maxScrollTop = Math.max(0, scrollHeight - clientHeight);
  return Math.max(0, Math.min(maxScrollTop, scrollTop + delta));
}

export type VisibleExpandedCandidate = {
  messageId: string;
  top: number;
  bottom: number;
  expandedOrder: number;
};

/**
 * Selects which expanded long Bot message (if any) is actively being browsed
 * inside `[visibleTop, visibleBottom]`, choosing the candidate with the largest
 * visible vertical overlap (breaking ties by most-recently-expanded).
 */
export function pickActiveExpandedBotMessageId(
  candidates: readonly VisibleExpandedCandidate[],
  visibleTop: number,
  visibleBottom: number,
  edgeMargin = 20,
): string | null {
  if (candidates.length === 0) return null;
  const paddedTop = visibleTop + edgeMargin;
  const paddedBottom = visibleBottom - edgeMargin;
  const winTop = paddedBottom > paddedTop ? paddedTop : visibleTop;
  const winBottom = paddedBottom > paddedTop ? paddedBottom : visibleBottom;
  if (winBottom <= winTop) return null;

  let bestId: string | null = null;
  let bestOverlap = 0;
  let bestOrder = -1;

  for (const c of candidates) {
    const overlap = Math.min(c.bottom, winBottom) - Math.max(c.top, winTop);
    if (overlap <= 0) continue;
    if (
      bestId === null ||
      overlap > bestOverlap + 8 ||
      (Math.abs(overlap - bestOverlap) <= 8 && c.expandedOrder > bestOrder)
    ) {
      bestId = c.messageId;
      bestOverlap = overlap;
      bestOrder = c.expandedOrder;
    }
  }

  return bestId;
}
