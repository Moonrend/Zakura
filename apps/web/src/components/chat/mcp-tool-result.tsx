"use client";

import { createContext, useContext, useMemo, useState } from "react";
import { ExternalLink, FileText } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { CodeBlock } from "@/components/ui/code-block";
import { cn } from "@/lib/utils";
import { McpAppFrame } from "@/components/mcp-app/mcp-app-frame";
import type { McpAppRef, McpAppScope } from "@/lib/mcp-app";

/** Whether the tool card holding this detail is expanded (an MCP App unmounts when not). */
export const ToolRowOpenContext = createContext(true);

/**
 * An MCP App's UI for a finished tool call, below its text result. The
 * frame mounts lazily, keeps its reserved height and resizes itself; the
 * text result above stays as the fallback.
 */
export function McpAppSlot({
  scope,
  appRef,
  toolInput,
  resultText,
  cancelled,
}: {
  scope: McpAppScope;
  appRef: McpAppRef;
  toolInput?: Record<string, unknown>;
  resultText: string;
  cancelled: boolean;
}) {
  const expanded = useContext(ToolRowOpenContext);
  const toolResult = useMemo(() => {
    try {
      return JSON.parse(resultText) as unknown;
    } catch {
      return { content: [{ type: "text", text: resultText }] };
    }
  }, [resultText]);
  return (
    <McpAppFrame
      scope={scope}
      appRef={appRef}
      toolInput={toolInput}
      toolResult={toolResult}
      cancelled={cancelled}
      collapsed={!expanded}
    />
  );
}

/**
 * MCP CallToolResult in a chat tool card: the text content, the structured
 * output as formatted JSON (separately, like the capability explorer), and
 * resource links. Results that aren't a CallToolResult return null from
 * parseMcpToolResult and keep the card's generic rendering.
 */

export type McpResourceLink = {
  uri: string;
  name?: string;
  title?: string;
  mimeType?: string;
  description?: string;
  /** An embedded resource's text, when the result carried it inline. */
  text?: string;
};

export type McpToolResult = {
  texts: string[];
  /** structuredContent, pretty-printed. */
  structured?: string;
  links: McpResourceLink[];
  isError: boolean;
};

const object = (value: unknown): Record<string, unknown> | null =>
  value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
const text = (value: unknown) => (typeof value === "string" ? value : undefined);

export function parseMcpToolResult(raw: string | undefined): McpToolResult | null {
  if (!raw || raw[0] !== "{") return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return null;
  }
  const result = object(parsed);
  if (!result || !Array.isArray(result.content)) return null;
  const texts: string[] = [];
  const links: McpResourceLink[] = [];
  for (const item of result.content) {
    const block = object(item);
    if (!block) continue;
    if (block.type === "text" && typeof block.text === "string") {
      texts.push(block.text);
    } else if (block.type === "resource_link" && typeof block.uri === "string") {
      links.push({
        uri: block.uri,
        name: text(block.name),
        title: text(block.title),
        mimeType: text(block.mimeType),
        description: text(block.description),
      });
    } else if (block.type === "resource") {
      const resource = object(block.resource);
      if (resource && typeof resource.uri === "string") {
        links.push({ uri: resource.uri, mimeType: text(resource.mimeType), text: text(resource.text) });
      }
    }
  }
  const structured = result.structuredContent === undefined
    ? undefined
    : JSON.stringify(result.structuredContent, null, 2);
  // Builtins mirror structuredContent into the text block; don't show it twice.
  const shownTexts = structured !== undefined
    ? texts.filter((t) => {
        try {
          return JSON.stringify(JSON.parse(t), null, 2) !== structured;
        } catch {
          return true;
        }
      })
    : texts;
  return { texts: shownTexts, structured, links, isError: result.isError === true };
}

const STRUCTURED_OPEN_LINES = 24;

function StructuredOutput({ json }: { json: string }) {
  const lines = json.split("\n").length;
  const block = <CodeBlock code={json} language="json" wrap maxHeight={256} />;
  if (lines <= STRUCTURED_OPEN_LINES) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <div className="text-[11px] text-muted-foreground">结构化输出</div>
        {block}
      </div>
    );
  }
  return (
    <details className="min-w-0">
      <summary className="cursor-pointer text-[11px] text-muted-foreground hover:text-foreground">
        结构化输出（{lines} 行）
      </summary>
      <div className="pt-1">{block}</div>
    </details>
  );
}

const SAFE_INLINE_MIME = /^(image\/(png|jpeg|gif|webp|avif)|application\/pdf)$/i;

function base64Blob(data: string, mimeType: string): Blob {
  const bytes = Uint8Array.from(atob(data), (c) => c.charCodeAt(0));
  return new Blob([bytes], { type: mimeType });
}

/**
 * Reads a zakura-mcp:// resource and shows it in a new tab. The tab is opened
 * inside the click (so it isn't blocked) and filled once the read returns.
 * Text is always served as text/plain: an HTML resource must never run with
 * this origin; binary content opens inline only for images and PDF.
 */
async function openMcpResource(link: McpResourceLink, agentId: string | null | undefined) {
  const tab = window.open("", "_blank");
  if (tab) tab.opener = null;
  try {
    const res = await api<{ ok: boolean; result: { contents?: unknown[] } }>("/api/mcp/resources/read", {
      method: "POST",
      json: { agentId: agentId ?? undefined, uri: link.uri },
    });
    const first = object(res.result?.contents?.[0]);
    let blob: Blob;
    if (first && typeof first.blob === "string") {
      const mime = text(first.mimeType) ?? link.mimeType ?? "application/octet-stream";
      blob = SAFE_INLINE_MIME.test(mime)
        ? base64Blob(first.blob, mime)
        : new Blob([`此资源为二进制内容（${mime}），无法在浏览器中显示。`], { type: "text/plain;charset=utf-8" });
    } else {
      const body = (res.result?.contents ?? [])
        .map((item) => text(object(item)?.text) ?? "")
        .join("\n\n");
      blob = new Blob([body], { type: "text/plain;charset=utf-8" });
    }
    const url = URL.createObjectURL(blob);
    if (tab) tab.location.href = url;
    else window.open(url, "_blank", "noopener");
    window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
  } catch (err) {
    tab?.close();
    toast.error(err instanceof Error ? `读取资源失败：${err.message}` : "读取资源失败");
  }
}

function ResourceLinkRow({ link, agentId }: { link: McpResourceLink; agentId?: string | null }) {
  const [opening, setOpening] = useState(false);
  const label = link.title || link.name || link.uri;
  const web = /^https?:\/\//i.test(link.uri);
  const gateway = link.uri.startsWith("zakura-mcp://");
  const content = (
    <>
      <FileText className="size-3.5 shrink-0 text-muted-foreground" />
      <span className="min-w-0 truncate">{label}</span>
      {link.mimeType ? <span className="shrink-0 text-muted-foreground/70">{link.mimeType}</span> : null}
      {web || gateway ? <ExternalLink className="size-3 shrink-0 text-muted-foreground/60" /> : null}
    </>
  );
  const rowClass = "flex min-w-0 max-w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-[12px] text-foreground";
  if (web) {
    return (
      <a href={link.uri} target="_blank" rel="noreferrer" title={link.description || link.uri} className={cn(rowClass, "hover:bg-hover")}>
        {content}
      </a>
    );
  }
  if (gateway) {
    return (
      <button
        type="button"
        title={link.description || "在新标签页打开资源内容"}
        aria-busy={opening || undefined}
        disabled={opening}
        onClick={async () => {
          setOpening(true);
          await openMcpResource(link, agentId);
          setOpening(false);
        }}
        className={cn(rowClass, "text-left hover:bg-hover disabled:opacity-60")}
      >
        {content}
      </button>
    );
  }
  // Other schemes (file://, custom) can't be opened from the browser.
  return (
    <span title={link.uri} className={cn(rowClass, "text-muted-foreground")}>
      {content}
    </span>
  );
}

export function McpToolResultView({
  result,
  agentId,
  hints,
}: {
  result: McpToolResult;
  agentId?: string | null;
  /** Server-declared behavior hints (mcpToolHintsText). */
  hints?: string | null;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      {hints ? <div className="text-[11px] text-muted-foreground">{hints}</div> : null}
      {result.texts.map((t, i) => (
        <pre
          key={i}
          className={cn(
            "max-h-56 overflow-auto rounded-lg bg-muted/40 px-2.5 py-2 font-mono text-[11.5px] leading-relaxed break-all whitespace-pre-wrap text-muted-foreground",
            result.isError && "text-destructive",
          )}
        >
          {t}
        </pre>
      ))}
      {result.structured !== undefined ? <StructuredOutput json={result.structured} /> : null}
      {result.links.length > 0 ? (
        <div className="flex min-w-0 flex-col">
          {result.links.map((link, i) => (
            <div key={`${link.uri}-${i}`} className="flex min-w-0 flex-col">
              <ResourceLinkRow link={link} agentId={agentId} />
              {link.text ? (
                <pre className="ml-6 max-h-40 overflow-auto whitespace-pre-wrap break-all text-[11.5px] text-muted-foreground">{link.text}</pre>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}
