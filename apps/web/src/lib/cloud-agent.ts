"use client";

import type { McpIcon, McpToolAnnotations } from "@/components/mcp/capability-explorers";
import { isMcpAppRef, type McpAppRef } from "./mcp-app";
import type { UISnapshot } from "./generative-ui";
import type {
  CloudAgentAttachment,
  CloudAgentMessageContext,
  CloudAgentConfig,
  CloudAgentContextSourceItem,
  CloudAgentContextSourceKind,
  CloudAgentEvent,
  CloudAgentFollowUpMode,
  CloudAgentQueuedMessage,
  CloudAgentRunOptions,
  CloudAgentRunStatus,
  CloudAgentSessionKind,
  CloudAgentSessionOrigin,
  ComposerCapabilities,
} from "@zakura/shared";
import { isSilentAgentTool, lastCancelledRunId } from "@zakura/shared";
import { api } from "@/lib/api";
import { acquireSocket } from "@/lib/socket";

export { lastCancelledRunId };

export type {
  CloudAgentAttachment,
  CloudAgentMessageContext,
  CloudAgentContextSourceItem,
  CloudAgentContextSourceKind,
  CloudAgentFollowUpMode,
  CloudAgentQueuedMessage,
  CloudAgentSessionKind,
  CloudAgentSessionOrigin,
};

/** 会话类型过滤参数：类型数组或 "all"；缺省=仅 chat */
export type SessionKindsFilter = CloudAgentSessionKind[] | "all";

export type CloudSession = {
  id: string;
  agentId: string;
  title: string;
  status: string;
  /** 会话类型由服务端指定，bot-work 仅用于追踪后台任务。 */
  kind: CloudAgentSessionKind;
  /** 绑定的工作区项目 slug；空 = 未绑定 */
  project: string | null;
  /** 来源链接：父会话/父 Run/调用方 Agent（非 chat 会话） */
  origin: CloudAgentSessionOrigin;
  model: string | null;
  modelRouteId: string | null;
  reasoning: string | null;
  draftText: string;
  lastSeq: number;
  activeRunId: string | null;
  createdAt: string;
  updatedAt: string;
};

export const SESSION_KIND_LABELS: Record<CloudAgentSessionKind, string> = {
  chat: "对话",
  subagent: "子代理",
  delegate: "委派",
  "bot-work": "Bot 后台任务",
  acp: "ACP",
  system: "系统",
};

export type TimelineToolCall = {
  toolCallId: string;
  name: string;
  title?: string;
  /** MCP tool metadata, when the start event carries it (untrusted display hints). */
  annotations?: McpToolAnnotations;
  icons?: McpIcon[];
  arguments?: string;
  resultText?: string;
  isError?: boolean;
  durationMs?: number;
  status: "running" | "done";
  /** 本次调用派生的子会话（子代理/委派运行记录），可跳转查看完整对话 */
  childSessionId?: string;
  /** 子会话所属 Agent（委派时为目标 Agent） */
  childAgentId?: string;
  /** 完整 args/result 未随历史下发，展开时再拉 */
  detailPending?: boolean;
  /** 执行中的 stdout 预览（shell 等） */
  liveStdout?: string;
  liveStderr?: string;
  /** Latest progress message of a running tool (MCP task progress). */
  progress?: string;
  /** MCP App UI attached to the result, and the run it belongs to. */
  mcpApp?: McpAppRef;
  runId?: string | null;
  /** The run ended before the call finished. */
  cancelled?: boolean;
  diffs?: Array<{ path: string; oldText?: string; newText: string }>;
};

export type TimelineMemoryItem = {
  id?: string;
  content: string;
  layer?: string;
};

export type RunLogEntry = {
  id: string;
  seq: number;
  runId: string | null;
  level: "info" | "warn" | "error";
  message: string;
  data?: Record<string, unknown>;
  createdAt: string;
};

export type TimelineItem =
  | { kind: "terminal"; id: string; seq: number; terminalId: string; content: string }
  | { kind: "session_message"; id: string; seq: number; viewSessionId?: string; messageId: string; text: string }
  | { kind: "usage"; id: string; seq: number; used: number; limit?: number; cost?: string }
  /** An ACP Agent's own notice (run_log data.source "acp-notice"). */
  | { kind: "notice"; id: string; seq: number; message: string; severity: "info" | "warning" | "error"; runId?: string | null }
  /** A turn the Agent refused without writing a reply. */
  | { kind: "refusal"; id: string; seq: number; runId?: string | null }
  /** The ACP conversation moved to another project (acp.runtime.updated projectSwitch). */
  | { kind: "project_switch"; id: string; seq: number; notice: string; from: string | null; to: string | null }
  | {
      kind: "user";
      context?: CloudAgentMessageContext;
      id: string;
      content: string;
      seq: number;
      attachments?: CloudAgentAttachment[];
      userId?: string;
      userName?: string;
    }
  | {
      kind: "bot";
      attachments?: CloudAgentAttachment[];
      id: string;
      content: string;
      platform: string;
      botName?: string;
      senderAgentId?: string;
      seq: number;
      runId?: string | null;
    }
  | {
      kind: "assistant";
      id: string;
      content: string;
      uiStates?: Record<number, UISnapshot>;
      final: boolean;
      seq: number;
      runId?: string | null;
      /** The Agent ended this reply with stopReason "refusal". */
      refused?: boolean;
    }
  | {
      kind: "reasoning";
      id: string;
      content: string;
      final: boolean;
      seq: number;
      runId?: string | null;
    }
  | { kind: "tool"; id: string; call: TimelineToolCall; seq: number }
  | {
      kind: "status";
      id: string;
      status: CloudAgentRunStatus;
      detail?: string;
      seq: number;
      runId?: string | null;
    }
  | { kind: "memory"; id: string; items: TimelineMemoryItem[]; seq: number }
  /** 系统注入的上下文来源（记忆召回、摘要等）；UI 汇总到「来源」按钮 */
  | { kind: "sources"; id: string; items: CloudAgentContextSourceItem[]; seq: number }
  | {
      kind: "compaction";
      compactionId?: string;
      id: string;
      /** true=进行中；false=已完成 */
      active: boolean;
      summary: string;
      beforeChars: number;
      afterChars: number;
      droppedMessages: number;
      keptMessages: number;
      source: "manual" | "auto" | "soft" | "fork" | "overflow";
      systemSessionId?: string;
      durationMs?: number;
      model?: string;
      phase?: "start" | "summarizing";
      progress?: number;
      failed?: boolean;
      /** ACP Agent's own compaction (provider "acp"): how it ended and why. */
      provider?: "acp";
      status?: string;
      error?: string;
      seq: number;
      runId?: string | null;
    }
  | { kind: "error"; id: string; message: string; seq: number }
  | {
      kind: "permission";
      id: string;
      requestId: string;
      title?: string;
      options: Array<{ optionId: string; name: string; kind: string }>;
      resolved?: { outcome: string; optionId?: string; optionName?: string };
      seq: number;
    }
  | {
      kind: "elicitation";
      id: string;
      requestId: string;
      mode: "form" | "url";
      message?: string;
      url?: string;
      fields?: Array<{
        id: string;
        type: string;
        title?: string;
        required?: boolean;
        options?: string[];
      }>;
      resolved?: { cancelled?: boolean; action?: "accept" | "decline" | "cancel"; completed?: boolean };
      /** "mcp": an MCP server asking (answered at …/mcp/elicitations); otherwise ACP. */
      source?: "mcp" | "acp";
      server?: string;
      toolCallId?: string;
      expiresAt?: string;
      /** MCP form mode: the flat JSON schema to render. */
      requestedSchema?: unknown;
      /** MCP URL mode: the host the server reports, to emphasize. */
      urlHost?: string;
      seq: number;
    }
  | {
      kind: "ask_user";
      id: string;
      requestId: string;
      question: string;
      options: Array<{ id: string; label: string; description?: string }>;
      allowMultiple?: boolean;
      secret?: boolean;
      mode: "sync" | "async";
      timeoutAction?: "skip" | "default";
      defaultOptionIds?: string[];
      placeholder?: string;
      expiresAt?: string | null;
      resolved?: {
        status: "answered" | "skipped" | "timeout" | "cancelled";
        selected?: string[];
      };
      seq: number;
    }
  | {
      kind: "tool_approval";
      acpOptions?: Array<{ optionId: string; name: string; kind: string }>;
      childSessionId?: string;
      id: string;
      requestId: string;
      toolCallId?: string;
      toolName: string;
      qualifiedName?: string;
      title?: string;
      argumentsJson?: string;
      reason?: string;
      /** "zakura": a Zakura tool requested by an ACP Agent. */
      provider?: string;
      /** The server's one-line argument summary, shown instead of the raw arguments. */
      summary?: string;
      ai?: {
        provider: string;
        model: string;
        decision: string;
        confidence: number;
        probabilities?: Record<string, number>;
        rationale?: string;
        latencyMs?: number;
        degraded?: boolean;
      };
      expiresAt?: string | null;
      resolved?: {
        decision: "approved" | "denied" | "timeout" | "cancelled";
        decidedBy?: string;
        alwaysAllow?: boolean;
      };
      seq: number;
    }
  | {
      kind: "plan";
      id: string;
      /** The ACP plan's id; plans without one share the default plan. */
      planId?: string;
      content?: string;
      path?: string;
      entries: Array<{ content: string; status?: string; priority?: string }>;
      seq: number;
    }
  | {
      /** An ACP subagent (child session) inside the parent turn. */
      kind: "subagent";
      id: string;
      childSessionId: string;
      canCancel?: boolean;
      runtimeId?: string;
      stopReason?: string;
      error?: string;
      compactions?: Array<{ id: string; status: string; summary: string; error?: string }>;
      mode?: string;
      plans?: PlanItem[];
      config?: string[];
      usage?: string;
      title: string;
      description?: string;
      cwd?: string;
      /** pending | running | completed | failed | cancelled, as the Agent reports it. */
      status?: string;
      /** The child's messages in order (text chunks of one message are joined). */
      lines: Array<{ role: "agent" | "thought" | "user" | "message"; text: string; messageId?: string; viewSessionId?: string }>;
      tools: Array<{ toolCallId: string; title: string; status?: string; kind?: string; result?: string }>;
      /** The one line the collapsed row shows. */
      latest: string;
      seq: number;
    };

function parseTimelineAttachments(raw: unknown): CloudAgentAttachment[] {
  if (!Array.isArray(raw)) return [];
  const out: CloudAgentAttachment[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const o = item as Record<string, unknown>;
    if (typeof o.path !== "string" || !o.path) continue;
    out.push({
      ...(typeof o.id === "string" ? { id: o.id } : {}),
      name:
        typeof o.name === "string" && o.name ? o.name : o.path.split("/").pop() || o.path,
      path: o.path,
      mime: typeof o.mime === "string" ? o.mime : "application/octet-stream",
      size: typeof o.size === "number" ? o.size : 0,
      kind: o.kind === "image" ? "image" : "file",
    });
  }
  return out;
}

const SOURCE_KINDS = new Set<string>([
  "memory",
  "file",
  "search",
  "web",
  "summary",
  "other",
]);

function parseContextSourceItems(raw: unknown): CloudAgentContextSourceItem[] {
  if (!Array.isArray(raw)) return [];
  const out: CloudAgentContextSourceItem[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const o = item as Record<string, unknown>;
    if (typeof o.title !== "string" || !o.title.trim()) continue;
    const kind =
      typeof o.kind === "string" && SOURCE_KINDS.has(o.kind)
        ? (o.kind as CloudAgentContextSourceKind)
        : "other";
    const entry: CloudAgentContextSourceItem = {
      kind,
      title: o.title.trim().slice(0, 200),
    };
    if (typeof o.content === "string" && o.content) entry.content = o.content;
    if (typeof o.path === "string" && o.path) entry.path = o.path;
    if (typeof o.url === "string" && o.url) entry.url = o.url;
    if (typeof o.id === "string" && o.id) entry.id = o.id;
    if (typeof o.layer === "string" && o.layer) entry.layer = o.layer;
    out.push(entry);
  }
  return out;
}

function tryParseToolArgs(raw?: string): Record<string, unknown> {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw) as unknown;
    return parsed && typeof parsed === "object" && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : {};
  } catch {
    return {};
  }
}

function toolArgStr(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function truncateText(s: string, n: number): string {
  return s.length > n ? `${s.slice(0, n)}…` : s;
}

/** 从信息检索类工具调用派生「来源」条目（读文件 / 搜索 / 抓取 / 记忆检索） */
function deriveSourceFromTool(
  call: TimelineToolCall,
): CloudAgentContextSourceItem | null {
  if (call.status !== "done" || call.isError) return null;
  const name = call.name.replace(/^re_/, "");
  const args = tryParseToolArgs(call.arguments);
  const snippet = call.resultText
    ? truncateText(call.resultText.trim(), 400)
    : undefined;

  if (name === "fs_read" || name === "fs_stat") {
    const path = toolArgStr(args.path);
    if (!path) return null;
    return {
      kind: "file",
      title: path.split("/").pop() || path,
      path,
      ...(snippet ? { content: snippet } : {}),
    };
  }

  if (
    /^(memory_|search_memory|list_memories|get_memory|memory_context)/.test(name) &&
    !/^(add_memory|update_memory|delete_memory|pin_memory)/.test(name)
  ) {
    const q = toolArgStr(args.query) || toolArgStr(args.q) || toolArgStr(args.content);
    return {
      kind: "memory",
      title: q ? `记忆检索 “${truncateText(q, 40)}”` : "记忆检索",
      ...(snippet ? { content: snippet } : {}),
    };
  }

  const query = toolArgStr(args.query) || toolArgStr(args.q);
  if (query && /search/i.test(name)) {
    return {
      kind: "search",
      title: `搜索 “${truncateText(query, 60)}”`,
      ...(snippet ? { content: snippet } : {}),
    };
  }

  const url = toolArgStr(args.url);
  if (url && /fetch|crawl|scrape|read_url|web_fetch/i.test(name)) {
    return {
      kind: "web",
      title: truncateText(url, 80),
      url,
      ...(snippet ? { content: snippet } : {}),
    };
  }

  return null;
}

/**
 * 汇总本回合「来源」：系统注入（记忆/摘要）+ 工具检索到的材料。
 * 去重键优先 path/url/id，否则 title+content 前缀。
 */
export function collectTurnSources(
  items: TimelineItem[],
): CloudAgentContextSourceItem[] {
  const out: CloudAgentContextSourceItem[] = [];
  const seen = new Set<string>();
  const push = (item: CloudAgentContextSourceItem) => {
    const key =
      item.path ||
      item.url ||
      item.id ||
      `${item.kind}:${item.title}:${(item.content ?? "").slice(0, 80)}`;
    if (seen.has(key)) return;
    seen.add(key);
    out.push(item);
  };

  for (const it of items) {
    if (it.kind === "sources") {
      for (const s of it.items) push(s);
    } else if (it.kind === "tool") {
      const derived = deriveSourceFromTool(it.call);
      if (derived) push(derived);
    }
  }
  return out;
}

/** Agent 通过 get_file_url 生成的可下载分享文件（UI 附件卡片） */
export type SharedFileAttachment = {
  shareId: string;
  url: string;
  path: string;
  fileName: string;
  mimeType: string;
  sizeBytes: number;
  disposition: "inline" | "attachment";
  expiresAt?: string;
  toolCallId: string;
};

function tryParseJsonObject(raw?: string): Record<string, unknown> | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    const parsed = JSON.parse(trimmed) as unknown;
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>;
    }
  } catch {
    // resultText 可能前后夹杂说明文字，尝试截取首个 JSON 对象
    const start = trimmed.indexOf("{");
    const end = trimmed.lastIndexOf("}");
    if (start >= 0 && end > start) {
      try {
        const parsed = JSON.parse(trimmed.slice(start, end + 1)) as unknown;
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          return parsed as Record<string, unknown>;
        }
      } catch {
        return null;
      }
    }
  }
  return null;
}

/** 解析 get_file_url / re_get_file_url 工具结果为分享附件 */
export function parseSharedFileFromTool(
  call: TimelineToolCall,
): SharedFileAttachment | null {
  if (call.status !== "done" || call.isError) return null;
  const name = call.name.replace(/^re_/, "");
  if (name !== "get_file_url") return null;
  const o = tryParseJsonObject(call.resultText);
  if (!o) return null;
  const url = typeof o.url === "string" ? o.url.trim() : "";
  if (!url) return null;
  const path =
    (typeof o.path === "string" && o.path) ||
    toolArgStr(tryParseToolArgs(call.arguments).path) ||
    "";
  const fileName =
    (typeof o.file_name === "string" && o.file_name) ||
    (typeof o.fileName === "string" && o.fileName) ||
    (path ? path.split("/").pop() : "") ||
    "file";
  const mimeType =
    (typeof o.mime_type === "string" && o.mime_type) ||
    (typeof o.mimeType === "string" && o.mimeType) ||
    "application/octet-stream";
  const sizeRaw = o.size_bytes ?? o.sizeBytes;
  const sizeBytes = typeof sizeRaw === "number" && sizeRaw >= 0 ? sizeRaw : 0;
  const shareId =
    (typeof o.share_id === "string" && o.share_id) ||
    (typeof o.shareId === "string" && o.shareId) ||
    call.toolCallId;
  const disposition = o.disposition === "inline" ? "inline" : "attachment";
  const expiresAt =
    typeof o.expires_at === "string"
      ? o.expires_at
      : typeof o.expiresAt === "string"
        ? o.expiresAt
        : undefined;
  return {
    shareId,
    url,
    path,
    fileName,
    mimeType,
    sizeBytes,
    disposition,
    expiresAt,
    toolCallId: call.toolCallId,
  };
}

/** 汇总本回合 Agent 通过 get_file_url 分享的文件（去重 by shareId/url） */
export function collectTurnSharedFiles(
  items: TimelineItem[],
): SharedFileAttachment[] {
  const out: SharedFileAttachment[] = [];
  const seen = new Set<string>();
  for (const it of items) {
    if (it.kind !== "tool") continue;
    const file = parseSharedFileFromTool(it.call);
    if (!file) continue;
    const key = file.shareId || file.url;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(file);
  }
  return out;
}

function parseMessageContext(raw: unknown): CloudAgentMessageContext | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return;
  const value = raw as Record<string, unknown>;
  const prefix = typeof value.prefix === "string" ? value.prefix : undefined;
  const suffix = typeof value.suffix === "string" ? value.suffix : undefined;
  return prefix || suffix ? { prefix, suffix } : undefined;
}

/** 将事件日志还原为 UI 时间线（多设备重连后可确定性重建） */
const NO_ITEMS: TimelineItem[] = [];

/** ACP subagent events. */
function isAcpSubagentEvent(type: CloudAgentEvent["type"]): type is "acp_subagent" | "acp_subagent_update" | "acp_session_message" {
  return type === "acp_subagent" || type === "acp_subagent_update" || type === "acp_session_message";
}

type PlanItem = Extract<TimelineItem, { kind: "plan" }>;
type SubagentItem = Extract<TimelineItem, { kind: "subagent" }>;

/**
 * One plan per planId: an update replaces that plan where it first appeared,
 * a removal (plan_removed, or removed: true) takes it out. Plans without an id
 * are one default plan, replaced by each new snapshot.
 */
export function foldPlan(items: TimelineItem[], ev: CloudAgentEvent, p: Record<string, unknown>, flush: () => void) {
  const planId = typeof p.planId === "string" && p.planId ? p.planId : undefined;
  const index = items.findIndex((it) => it.kind === "plan" && it.planId === planId);
  if (p.removed === true || p.sessionUpdate === "plan_removed") {
    if (index >= 0) items.splice(index, 1);
    return;
  }
  const entries = Array.isArray(p.entries)
    ? (p.entries as Array<{ content?: unknown; status?: string; priority?: string }>).map((e) => ({
        content: String(e.content ?? ""),
        status: e.status,
        priority: e.priority,
      }))
    : [];
  const markdown = p.type === "markdown" && typeof p.content === "string" ? { content: p.content, path: typeof p.path === "string" ? p.path : undefined } : {};
  if (index >= 0) {
    const plan = items[index] as PlanItem;
    items[index] = { kind: "plan", id: plan.id, planId, ...markdown, entries, seq: plan.seq };
    return;
  }
  flush();
  items.push({ kind: "plan", id: ev.id, ...(planId ? { planId } : {}), ...markdown, entries, seq: ev.seq });
}

const lastLine = (text: string) => {
  const lines = text.trim().split("\n");
  return (lines[lines.length - 1] ?? "").trim();
};

/**
 * Folds an ACP subagent's events into one row: announced by acp_subagent
 * (title, state, …), filled by acp_subagent_update (text chunks, tool rows)
 * and acp_session_message (messages between the sessions).
 */
export function foldSubagent(items: TimelineItem[], ev: CloudAgentEvent, p: Record<string, unknown>, flush: () => void) {
  const findChild = (id: string) => items.find((it): it is SubagentItem => it.kind === "subagent" && it.childSessionId === id);
  if (ev.type === "acp_session_message") {
    const sender = typeof p.senderSessionId === "string" ? p.senderSessionId : "";
    const recipient = typeof p.recipientSessionId === "string" ? p.recipientSessionId : "";
    const viewSessionId = typeof p.viewSessionId === "string" ? p.viewSessionId : undefined;
    const messageId = typeof p.messageId === "string" ? p.messageId : undefined;
    const matches = (line: SubagentItem["lines"][number]) => line.role === "message" && line.viewSessionId === viewSessionId && line.messageId === messageId;
    const child = items.find((it): it is SubagentItem => it.kind === "subagent" && it.lines.some(matches)) ?? findChild(viewSessionId ?? "") ?? findChild(sender) ?? findChild(recipient);
    const text = typeof p.text === "string" ? p.text : "";
    if (!messageId) return;
    const standalone = items.find(it => it.kind === "session_message" && it.messageId === messageId && it.viewSessionId === viewSessionId);
    if (standalone?.kind === "session_message") {
      if ("text" in p) standalone.text = p.sessionUpdate === "session_message_chunk" ? standalone.text + text : text;
      return;
    }
    if (!child) {
      flush();
      items.push({ kind: "session_message", id: ev.id, seq: ev.seq, viewSessionId, messageId, text });
      return;
    }
    const existing = child.lines.find(matches);
    if (existing) {
      if ("text" in p) existing.text = p.sessionUpdate === "session_message_chunk" ? existing.text + text : text;
    } else child.lines.push({ role: "message", text, messageId, viewSessionId });
    child.latest = lastLine(existing?.text ?? text);
    return;
  }
  const childId = typeof p.childSessionId === "string" ? p.childSessionId : "";
  if (!childId) return;
  let child = findChild(childId);
  if (!child) {
    flush();
    child = { kind: "subagent", id: ev.id, childSessionId: childId, title: "子代理", lines: [], tools: [], latest: "", seq: ev.seq };
    items.push(child);
  }
  if (ev.type === "acp_subagent") {
    if (p.disconnected || p.historical || (p.runtimeId && child.runtimeId && p.runtimeId !== child.runtimeId)) {
      child.config = child.mode = undefined;
      child.canCancel = false;
      if (child.status === "running" || child.status === "requires_action") child.status = "unknown";
    }
    if ("title" in p) child.title = typeof p.title === "string" && p.title.trim() || "子代理";
    if ("description" in p) child.description = typeof p.description === "string" ? p.description.trim() : undefined;
    if ("cwd" in p) child.cwd = typeof p.cwd === "string" ? p.cwd : undefined;
    const state = p.state as { status?: unknown; stopReason?: unknown; error?: { message?: unknown } } | undefined;
    if (state) child.error = typeof state.error?.message === "string" ? state.error.message : undefined;
    if (state) child.stopReason = typeof state.stopReason === "string" ? state.stopReason : undefined;
    if (child.stopReason === "cancelled") for (const tool of child.tools) {
      if (!tool.status || tool.status === "pending" || tool.status === "in_progress") tool.status = "cancelled";
    }
    if (typeof p.canCancel === "boolean") child.canCancel = p.canCancel;
    if (typeof p.runtimeId === "string") child.runtimeId = p.runtimeId;
    if (state && typeof state.status === "string" && state.status) child.status = state.status;
    if (!child.latest && child.description) child.latest = child.description;
    return;
  }
  const kind = typeof p.sessionUpdate === "string" ? p.sessionUpdate : "";
  if (kind === "plan" || kind === "plan_update" || kind === "plan_removed") {
    foldPlan(child.plans ??= [], ev, kind === "plan_update" && p.plan && typeof p.plan === "object" ? p.plan as Record<string, unknown> : p, () => {});
  } else if (kind === "config_option_update" && Array.isArray(p.configOptions)) {
    child.config = p.configOptions.flatMap(o => o && typeof o.name === "string" ? [`${o.name} · ${String(o.currentValue)}`] : []);
  } else if (kind === "current_mode_update" && typeof p.currentModeId === "string") {
    child.mode = p.currentModeId;
  } else if (kind === "usage_update" && typeof p.used === "number" && typeof p.size === "number") {
    child.usage = `${p.used} / ${p.size} tokens`;
  } else if (kind === "session_info_update" && typeof p.title === "string") {
    child.title = p.title;
  } else if ((kind === "compaction_update" || kind === "compaction_summary_chunk") && typeof p.compactionId === "string") {
    child.compactions ??= [];
    let entry = child.compactions.find(c => c.id === p.compactionId);
    if (!entry) child.compactions.push(entry = { id: p.compactionId, status: "in_progress", summary: "" });
    if (typeof p.status === "string") entry.status = p.status;
    if ("error" in p) entry.error = typeof p.error === "string" ? p.error : undefined;
    if ("summary" in p) entry.summary = Array.isArray(p.summary) ? p.summary.map(b => b?.text ?? "").join("") : "";
    if (kind === "compaction_summary_chunk") entry.summary += (p.content as { text?: string })?.text ?? "";
  } else if (kind === "notice" && typeof p.title === "string") {
    child.lines.push({ role: "message", text: p.title });
  } else if (kind === "agent_message_chunk" || kind === "agent_thought_chunk" || kind === "user_message_chunk") {
    const text = typeof p.text === "string" ? p.text : "";
    if (!text) return;
    const role = kind === "agent_message_chunk" ? "agent" : kind === "agent_thought_chunk" ? "thought" : "user";
    const messageId = typeof p.messageId === "string" ? p.messageId : undefined;
    const last = child.lines[child.lines.length - 1];
    if (last && last.role === role && last.messageId === messageId) last.text += text;
    else child.lines.push({ role, text, messageId });
    if (role !== "thought") child.latest = lastLine(child.lines[child.lines.length - 1]!.text) || child.latest;
  } else if (kind === "tool_call" || kind === "tool_call_update") {
    const toolCallId = typeof p.toolCallId === "string" ? p.toolCallId : "";
    if (!toolCallId) return;
    let tool = child.tools.find((t) => t.toolCallId === toolCallId);
    if (!tool) {
      tool = { toolCallId, title: "工具调用" };
      child.tools.push(tool);
    }
    if (typeof p.title === "string" && p.title) tool.title = p.title;
    if (typeof p.status === "string" && p.status) tool.status = p.status;
    if (typeof p.kind === "string" && p.kind) tool.kind = p.kind;
    if (typeof p.resultText === "string") tool.result = p.resultText;
    child.latest = tool.title;
  }
}

/** Keep background events outside the branch tree and the reply toolbar. */
export function runlessInteractiveItems(events: CloudAgentEvent[]): TimelineItem[] {
  const picked = events.filter((ev) => !ev.runId && (ev.type === "elicitation_request" || ev.type === "elicitation_resolved" || (ev.payload as Record<string, unknown>)?.acpBackground === true));
  return picked.length ? eventsToTimeline(picked) : NO_ITEMS;
}

/** Bucket each item before the next user message, or after the last turn. */
export function placeRunlessItems(turns: ConversationTurn[], items: TimelineItem[]) {
  const groups: TimelineItem[][] = Array.from({ length: turns.length + 1 }, () => []);
  for (const item of items) {
    let lo = 0, hi = turns.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (turns[mid]!.message.seq <= item.seq) lo = mid + 1;
      else hi = mid;
    }
    groups[lo]!.push(item);
  }
  return groups;
}

export function eventsToTimeline(events: CloudAgentEvent[]): TimelineItem[] {
  const uiStates = new Map<string, Record<number, UISnapshot>>();
  for (const event of events) {
    if (event.type !== "ui_state_updated") continue;
    const snapshot = event.payload as UISnapshot;
    if (typeof snapshot.messageId !== "string" || !Number.isInteger(snapshot.blockIndex) || !snapshot.state) continue;
    const states = uiStates.get(snapshot.messageId) ?? {};
    if (!states[snapshot.blockIndex] || states[snapshot.blockIndex]!.revision < snapshot.revision) states[snapshot.blockIndex] = snapshot;
    uiStates.set(snapshot.messageId, states);
  }
  const items: TimelineItem[] = [];
  const toolMap = new Map<string, TimelineToolCall>();
  /** toolCallId → 所属 runId，用于 Run 结束时只收尾自己的工具调用 */
  const toolRunIds = new Map<string, string | null>();
  /** 被 assistant_rollback 丢弃的流式消息（模型中断重试），其 delta 不渲染 */
  const rolledBack = new Set<string>();
  for (const ev of events) {
    if (ev.type === "assistant_rollback") {
      const p = ev.payload as Record<string, unknown>;
      if (typeof p.messageId === "string") rolledBack.add(p.messageId);
    }
  }
  let currentAssistant: {
    id: string;
    content: string;
    seq: number;
    runId: string | null;
    final: boolean;
    refused?: boolean;
  } | null = null;
  let currentReasoning: {
    id: string;
    content: string;
    seq: number;
    runId: string | null;
    final: boolean;
  } | null = null;

  const flushAssistant = () => {
    if (!currentAssistant) return;
    items.push({
      kind: "assistant",
      id: currentAssistant.id,
      content: currentAssistant.content,
      uiStates: uiStates.get(currentAssistant.id),
      final: currentAssistant.final,
      seq: currentAssistant.seq,
      runId: currentAssistant.runId,
      ...(currentAssistant.refused ? { refused: true } : {}),
    });
    currentAssistant = null;
  };
  const flushReasoning = () => {
    if (!currentReasoning) return;
    items.push({
      kind: "reasoning",
      id: currentReasoning.id,
      content: currentReasoning.content,
      final: currentReasoning.final,
      seq: currentReasoning.seq,
      runId: currentReasoning.runId,
    });
    currentReasoning = null;
  };

  for (const ev of events) {
    const p = ev.payload as Record<string, unknown>;
    if (ev.type === "user_message") {
      flushReasoning();
      flushAssistant();
      const attachments = parseTimelineAttachments(p.attachments);
      items.push({
        kind: "user",
        id: typeof p.messageId === "string" ? p.messageId : ev.id,
        content: typeof p.content === "string" ? p.content : "",
        context: parseMessageContext(p.context),
        seq: ev.seq,
        ...(attachments.length ? { attachments } : {}),
        ...(typeof p.userId === "string" ? { userId: p.userId } : {}),
        ...(typeof p.userName === "string" ? { userName: p.userName } : {}),
      });
      continue;
    }
    if (ev.type === "bot_message") {
      flushReasoning();
      flushAssistant();
      items.push({ kind: "bot", attachments:parseTimelineAttachments(p.attachments), id: typeof p.messageId === "string" ? p.messageId : ev.id,
        content: typeof p.content === "string" ? p.content : "",
        platform: typeof p.platform === "string" ? p.platform : "bot",
        botName: typeof p.botName === "string" ? p.botName : undefined,
        ...(typeof p.senderAgentId === "string" && p.senderAgentId ? { senderAgentId: p.senderAgentId } : {}),
        seq: ev.seq, runId: ev.runId });
      continue;
    }
    if (ev.type === "reasoning_delta") {
      const mid = typeof p.messageId === "string" ? p.messageId : ev.id;
      if (rolledBack.has(mid)) continue;
      if (!currentReasoning || currentReasoning.id !== mid) {
        flushReasoning();
        currentReasoning = {
          id: mid,
          content: "",
          seq: ev.seq,
          runId: ev.runId,
          final: false,
        };
      }
      if (typeof p.delta === "string") currentReasoning.content += p.delta;
      continue;
    }
    if (ev.type === "assistant_delta") {
      flushReasoning();
      const mid = typeof p.messageId === "string" ? p.messageId : ev.id;
      if (rolledBack.has(mid)) continue;
      if (!currentAssistant || currentAssistant.id !== mid) {
        flushAssistant();
        currentAssistant = {
          id: mid,
          content: "",
          seq: ev.seq,
          runId: ev.runId,
          final: false,
        };
      }
      if (typeof p.delta === "string") currentAssistant.content += p.delta;
      continue;
    }
    if (ev.type === "assistant_message") {
      flushReasoning();
      const mid = typeof p.messageId === "string" ? p.messageId : ev.id;
      if (rolledBack.has(mid)) continue;
      if (!currentAssistant || currentAssistant.id !== mid) {
        flushAssistant();
        currentAssistant = {
          id: mid,
          content: "",
          seq: ev.seq,
          runId: ev.runId,
          final: true,
        };
      }
      if (typeof p.content === "string") currentAssistant.content = p.content;
      currentAssistant.final = true;
      if (p.stopReason === "refusal") currentAssistant.refused = true;
      flushAssistant();
      // 旧 Gateway / 交还客户端：assistant_message 自带 toolCalls，无 tool_call_start
      const embedded = Array.isArray(p.toolCalls) ? p.toolCalls : [];
      for (const raw of embedded) {
        if (!raw || typeof raw !== "object") continue;
        const tc = raw as {
          id?: unknown;
          function?: { name?: unknown; arguments?: unknown };
        };
        const id = typeof tc.id === "string" ? tc.id : "";
        if (!id || toolMap.has(id)) continue;
        const name =
          typeof tc.function?.name === "string" ? tc.function.name : "tool";
        if (isSilentAgentTool(name)) continue;
        const args =
          typeof tc.function?.arguments === "string" ? tc.function.arguments : undefined;
        const call: TimelineToolCall = {
          toolCallId: id,
          name,
          status: "running",
          ...(args ? { arguments: args } : {}),
        };
        toolMap.set(id, call);
        toolRunIds.set(id, ev.runId);
        items.push({ kind: "tool", id, call, seq: ev.seq });
      }
      continue;
    }
    if (ev.type === "tool_call_start") {
      flushReasoning();
      flushAssistant();
      const id = typeof p.toolCallId === "string" ? p.toolCallId : ev.id;
      const name = typeof p.name === "string" ? p.name : "tool";
      if (isSilentAgentTool(name)) continue;
      const call: TimelineToolCall = {
        toolCallId: id,
        name,
        title: typeof p.title === "string" ? p.title : undefined,
        ...(p.annotations && typeof p.annotations === "object" && !Array.isArray(p.annotations)
          ? { annotations: p.annotations as McpToolAnnotations }
          : {}),
        ...(Array.isArray(p.icons) ? { icons: p.icons as McpIcon[] } : {}),
        arguments: typeof p.arguments === "string" ? p.arguments : undefined,
        status: "running",
      };
      toolMap.set(id, call);
      toolRunIds.set(id, ev.runId);
      items.push({ kind: "tool", id, call, seq: ev.seq });
      continue;
    }
    if (ev.type === "tool_call_args") {
      const id = typeof p.toolCallId === "string" ? p.toolCallId : "";
      const call = toolMap.get(id);
      if (call && typeof p.arguments === "string") call.arguments = p.arguments;
      continue;
    }
    if (ev.type === "tool_call_progress") {
      const id = typeof p.toolCallId === "string" ? p.toolCallId : "";
      const call = toolMap.get(id);
      if (call && call.status === "running") {
        // An ACP tool's title evolves through its progress; for other tools
        // (MCP tasks) the message is a quiet progress line on the card.
        if (typeof p.message === "string" && p.message) {
          if (call.title !== undefined && !call.progress) call.title = p.message;
          else call.progress = p.message;
        }
        if (typeof p.delta === "string") call.liveStdout = ((call.liveStdout ?? "") + p.delta).slice(-12000);
        if (typeof p.stdout === "string") call.liveStdout = p.stdout;
        if (typeof p.stderr === "string") call.liveStderr = p.stderr;
      }
      continue;
    }
    if (ev.type === "tool_call_result") {
      const id = typeof p.toolCallId === "string" ? p.toolCallId : "";
      const resultName = typeof p.name === "string" ? p.name : "";
      if (isSilentAgentTool(resultName)) continue;
      let call = toolMap.get(id);
      // 旧 Gateway 只写 result、无 start：合成工具卡片，避免结果被丢弃
      if (!call && id) {
        flushReasoning();
        flushAssistant();
        call = {
          toolCallId: id,
          name: resultName || "tool",
          status: "done",
        };
        toolMap.set(id, call);
        toolRunIds.set(id, ev.runId);
        items.push({ kind: "tool", id, call, seq: ev.seq });
      }
      // delegate_agent announces its child session while the call still runs.
      const announcesChild = typeof p.childSessionId === "string"
        && p.resultText === undefined && p.isError === undefined && p.durationMs === undefined;
      if (call && announcesChild) {
        call.childSessionId = p.childSessionId as string;
        if (typeof p.childAgentId === "string") call.childAgentId = p.childAgentId;
        continue;
      }
      if (call) {
        call.status = "done";
        call.isError = p.isError === true;
        call.runId = ev.runId;
        if (isMcpAppRef(p.mcpApp)) call.mcpApp = p.mcpApp;
        call.resultText = typeof p.resultText === "string" && p.resultText ? p.resultText : call.liveStdout ?? "";
        call.durationMs = typeof p.durationMs === "number" ? p.durationMs : undefined;
        if (typeof p.name === "string" && p.name !== "tool") call.name = p.name;
        if (typeof p.childSessionId === "string") call.childSessionId = p.childSessionId;
        if (typeof p.childAgentId === "string") call.childAgentId = p.childAgentId;
        if (p.detailPending === true) call.detailPending = true;
        if (Array.isArray(p.diffs)) {
          call.diffs = (p.diffs as Array<{ path?: string; oldText?: string; newText?: string }>)
            .filter((d) => typeof d.path === "string" && typeof d.newText === "string")
            .map((d) => ({
              path: String(d.path),
              newText: String(d.newText),
              ...(typeof d.oldText === "string" ? { oldText: d.oldText } : {}),
            }));
        }
      }
      continue;
    }
    if (ev.type === "acp.runtime.updated") {
      const change = p.projectSwitch as { from?: unknown; to?: unknown } | undefined;
      if (change && typeof change === "object" && typeof p.notice === "string" && p.notice.trim()) {
        items.push({
          kind: "project_switch",
          id: ev.id,
          seq: ev.seq,
          notice: p.notice.trim(),
          from: typeof change.from === "string" && change.from ? change.from : null,
          to: typeof change.to === "string" && change.to ? change.to : null,
        });
      }
      continue;
    }
    if (ev.type === "run_log") {
      const data = p.data as Record<string, unknown> | undefined;
      if (data?.source === "acp-history" && typeof p.message === "string") {
        flushAssistant(); flushReasoning();
        const kind = data.role === "user_message" ? "user" : data.role === "thought" ? "reasoning" : "assistant";
        items.push({ kind, id: ev.id, seq: ev.seq, content: p.message, final: true });
      } else if (data?.source === "acp-terminal" && typeof p.message === "string") {
        const terminalId = String(data.terminalId ?? "");
        const previous = items.at(-1);
        if (previous?.kind === "terminal" && previous.terminalId === terminalId) {
          previous.content += p.message;
        } else {
          items.push({ kind: "terminal", id: ev.id, seq: ev.seq, terminalId, content: p.message });
        }
      } else if (data?.source === "acp-notice" && data.code === "acp_mcp_unavailable") {
        // A degraded start (no MCP tools) is shown once, persistently, in the
        // conversation's ACP status area from the runtime's mcpWarning.
      } else if (data?.source === "acp-notice" && typeof p.message === "string" && p.message.trim()) {
        const severity = data.severity === "warning" || data.severity === "error" ? data.severity : "info";
        items.push({ kind: "notice", id: ev.id, seq: ev.seq, message: p.message.trim(), severity, runId: ev.runId });
      } else if (p.message === "ACP 用量" && typeof data?.promptTokens === "number") {
        const cost = data.cost as { amount?: number; currency?: string } | undefined;
        items.push({ kind: "usage", id: ev.id, seq: ev.seq, used: data.promptTokens,
          limit: typeof data.contextLimit === "number" ? data.contextLimit : undefined,
          cost: typeof cost?.amount === "number" ? `${cost.amount} ${cost.currency ?? ""}` : undefined });
      }
      continue;
    }
    if (ev.type === "run_status") {
      const detail = typeof p.detail === "string" ? p.detail : undefined;
      if (detail && isSilentAgentTool(detail)) continue;
      items.push({
        kind: "status",
        id: ev.id,
        status: (typeof p.status === "string" ? p.status : "thinking") as CloudAgentRunStatus,
        detail,
        seq: ev.seq,
        runId: ev.runId,
      });
      continue;
    }
    if (ev.type === "memory_updated") {
      const raw = Array.isArray(p.items) ? (p.items as unknown[]) : [];
      const items2: TimelineMemoryItem[] = [];
      for (const it of raw) {
        if (!it || typeof it !== "object") continue;
        const o = it as Record<string, unknown>;
        if (typeof o.content !== "string") continue;
        items2.push({
          id: typeof o.id === "string" ? o.id : undefined,
          content: o.content,
          layer: typeof o.layer === "string" ? o.layer : undefined,
        });
      }
      if (items2.length) {
        items.push({ kind: "memory", id: ev.id, items: items2, seq: ev.seq });
      }
      continue;
    }
    if (ev.type === "context_sources") {
      const parsed = parseContextSourceItems(p.items);
      if (parsed.length) {
        items.push({ kind: "sources", id: ev.id, items: parsed, seq: ev.seq });
      }
      continue;
    }
    if (ev.type === "context_compacting") {
      flushReasoning();
      flushAssistant();
      // 与工具类似：同一 Run 内复用进行中条目，避免刷多条
      const compactionId = typeof p.compactionId === "string" ? p.compactionId : undefined;
      const runKey = compactionId ?? ev.runId ?? ev.id;
      let existing = items.find(
        (it) =>
          it.kind === "compaction" &&
          (it.active || !!compactionId) && it.compactionId === compactionId &&
          (it.runId === ev.runId || it.id === `compacting-${runKey}`),
      ) as Extract<TimelineItem, { kind: "compaction" }> | undefined;
      if (!existing) {
        existing = {
          kind: "compaction",
          id: `compacting-${runKey}`,
          compactionId,
          active: true,
          summary: typeof p.summary === "string" ? p.summary : "",
          beforeChars: typeof p.beforeChars === "number" ? p.beforeChars : 0,
          afterChars: 0,
          droppedMessages: typeof p.olderMessages === "number" ? p.olderMessages : 0,
          keptMessages: typeof p.keepMessages === "number" ? p.keepMessages : 0,
          source:
            p.source === "manual" ||
            p.source === "soft" ||
            p.source === "overflow" ||
            p.source === "auto"
              ? p.source
              : "auto",
          phase: p.phase === "summarizing" ? "summarizing" : "start",
          progress: typeof p.progress === "number" ? p.progress : 15,
          seq: ev.seq,
          runId: ev.runId,
        };
        items.push(existing);
      } else {
        if (!compactionId) existing.seq = ev.seq;
        if (typeof p.summary === "string") existing.summary = p.summary;
        if (typeof p.beforeChars === "number") existing.beforeChars = p.beforeChars;
        if (p.phase === "start" || p.phase === "summarizing") existing.phase = p.phase;
        if (typeof p.progress === "number") existing.progress = p.progress;
      }
      if (p.provider === "acp") {
        existing.provider = "acp";
        existing.status = typeof p.status === "string" ? p.status : existing.status ?? "in_progress";
        existing.active = existing.status === "in_progress";
        existing.failed = existing.status === "failed" || existing.status === "cancelled";
        if ("error" in p) existing.error = typeof p.error === "string" ? p.error : undefined;
        if (typeof p.delta === "string") existing.summary = (existing.summary + p.delta).slice(0, 20_000);
      }
      continue;
    }
    if (ev.type === "context_compacted") {
      flushReasoning();
      flushAssistant();
      const compactionId = typeof p.compactionId === "string" ? p.compactionId : undefined;
      const source =
        p.source === "manual" ||
        p.source === "soft" ||
        p.source === "fork" ||
        p.source === "overflow"
          ? p.source
          : "auto";
      // 结束进行中的压缩步骤
      const active = items.find(
        (it) =>
          it.kind === "compaction" &&
          (it.active || !!compactionId) && it.compactionId === compactionId &&
          (ev.runId == null || it.runId === ev.runId || it.runId == null),
      ) as Extract<TimelineItem, { kind: "compaction" }> | undefined;
      const done: Extract<TimelineItem, { kind: "compaction" }> = {
        kind: "compaction",
        compactionId,
        id: ev.id,
        active: false,
        summary: compactionId && active && (p.retainSummary || !("summary" in p)) ? active.summary : typeof p.summary === "string" ? p.summary : "",
        beforeChars: typeof p.beforeChars === "number" ? p.beforeChars : 0,
        afterChars: typeof p.afterChars === "number" ? p.afterChars : 0,
        droppedMessages: typeof p.droppedMessages === "number" ? p.droppedMessages : 0,
        keptMessages: typeof p.keptMessages === "number" ? p.keptMessages : 0,
        source,
        systemSessionId:
          typeof p.systemSessionId === "string" ? p.systemSessionId : undefined,
        durationMs: typeof p.durationMs === "number" ? p.durationMs : undefined,
        model: typeof p.model === "string" ? p.model : undefined,
        failed: p.failed === true,
        ...(p.provider === "acp" ? {
          provider: "acp" as const,
          status: typeof p.status === "string" ? p.status : "completed",
          error: !("error" in p) ? active?.error : typeof p.error === "string" && p.error.trim() ? p.error.trim() : undefined,
        } : {}),
        progress: 100,
        seq: ev.seq,
        runId: ev.runId,
      };
      if (active) {
        Object.assign(active, done, compactionId ? { id: active.id, seq: active.seq } : {});
      } else {
        items.push(done);
      }
      continue;
    }
    if (ev.type === "permission_request") {
      const requestId = typeof p.requestId === "string" ? p.requestId : ev.id;
      if (items.some(item => item.kind === "tool_approval" && item.requestId === requestId)) continue;
      flushReasoning();
      flushAssistant();
      items.push({
        kind: "permission",
        id: ev.id,
        requestId: typeof p.requestId === "string" ? p.requestId : ev.id,
        title: typeof p.title === "string" ? p.title : undefined,
        options: Array.isArray(p.options)
          ? (p.options as Array<{ optionId?: string; name?: string; kind?: string }>)
              .filter((o) => typeof o.optionId === "string")
              .map((o) => ({
                optionId: String(o.optionId),
                name: String(o.name ?? o.optionId),
                kind: String(o.kind ?? ""),
              }))
          : [],
        seq: ev.seq,
      });
      continue;
    }
    if (ev.type === "permission_resolved") {
      const rid = typeof p.requestId === "string" ? p.requestId : "";
      const card = items.find(
        (it) => it.kind === "permission" && it.requestId === rid,
      ) as Extract<TimelineItem, { kind: "permission" }> | undefined;
      if (card) {
        const optionId = typeof p.optionId === "string" ? p.optionId : undefined;
        card.resolved = {
          outcome: typeof p.outcome === "string" ? p.outcome : "cancelled",
          optionId,
          // 展示选项名而不是内部 optionId（往往是 allow_once 之类的机器值）。
          optionName: optionId
            ? card.options.find((o) => o.optionId === optionId)?.name
            : undefined,
        };
      }
      continue;
    }
    if (ev.type === "elicitation_request") {
      flushReasoning();
      flushAssistant();
      items.push({
        kind: "elicitation",
        id: ev.id,
        requestId: typeof p.requestId === "string" ? p.requestId : ev.id,
        mode: p.mode === "url" ? "url" : "form",
        message: typeof p.message === "string" ? p.message : undefined,
        url: typeof p.url === "string" ? p.url : undefined,
        ...(p.source === "mcp"
          ? {
              source: "mcp" as const,
              server: typeof p.server === "string" ? p.server : undefined,
              toolCallId: typeof p.toolCallId === "string" ? p.toolCallId : undefined,
              expiresAt: typeof p.expiresAt === "string" ? p.expiresAt : undefined,
              requestedSchema: p.requestedSchema,
              urlHost: typeof p.urlHost === "string" ? p.urlHost : undefined,
            }
          : p.source === "acp" || p.requestedSchema || p.mode === "url" ? {
            source: "acp" as const, requestedSchema: p.requestedSchema,
            server: [p.requester || "ACP Agent", p.childSessionId].filter(x => typeof x === "string").join(" · "),
          } : {}),
        fields: Array.isArray(p.fields)
          ? (p.fields as Array<{
              id?: string;
              type?: string;
              title?: string;
              required?: boolean;
              options?: unknown;
            }>)
              .filter((f) => typeof f.id === "string")
              .map((f) => ({
                id: String(f.id),
                type: String(f.type ?? "string"),
                title: typeof f.title === "string" ? f.title : undefined,
                required: f.required === true,
                options: Array.isArray(f.options)
                  ? f.options.filter((v): v is string => typeof v === "string")
                  : undefined,
              }))
          : undefined,
        seq: ev.seq,
      });
      continue;
    }
    if (ev.type === "elicitation_resolved") {
      const rid = typeof p.requestId === "string" ? p.requestId : "";
      const card = items.find(
        (it) => it.kind === "elicitation" && it.requestId === rid,
      ) as Extract<TimelineItem, { kind: "elicitation" }> | undefined;
      if (card) {
        card.resolved = {
          cancelled: p.cancelled === true,
          ...(p.action === "accept" || p.action === "decline" || p.action === "cancel" ? { action: p.action } : {}),
          ...(p.completed === true || card.resolved?.completed ? { completed: true } : {}),
        };
      }
      continue;
    }
    if (ev.type === "ask_user_request") {
      flushReasoning();
      flushAssistant();
      items.push({
        kind: "ask_user",
        id: ev.id,
        requestId: typeof p.requestId === "string" ? p.requestId : ev.id,
        question: typeof p.question === "string" ? p.question : "",
        options: Array.isArray(p.options)
          ? (p.options as Array<{ id?: string; label?: string; description?: string }>)
              .filter((o) => typeof o.id === "string" && typeof o.label === "string")
              .map((o) => ({
                id: String(o.id),
                label: String(o.label),
                ...(typeof o.description === "string" ? { description: o.description } : {}),
              }))
          : [],
        allowMultiple: p.allowMultiple === true,
        secret: p.secret === true,
        mode: p.mode === "async" ? "async" : "sync",
        timeoutAction: p.timeoutAction === "default" ? "default" : "skip",
        defaultOptionIds: Array.isArray(p.defaultOptionIds)
          ? p.defaultOptionIds.filter((v): v is string => typeof v === "string")
          : undefined,
        placeholder: typeof p.placeholder === "string" ? p.placeholder : undefined,
        expiresAt: typeof p.expiresAt === "string" ? p.expiresAt : null,
        seq: ev.seq,
      });
      continue;
    }
    if (ev.type === "ask_user_resolved") {
      const rid = typeof p.requestId === "string" ? p.requestId : "";
      const card = items.find(
        (it) => it.kind === "ask_user" && it.requestId === rid,
      ) as Extract<TimelineItem, { kind: "ask_user" }> | undefined;
      if (card) {
        card.resolved = {
          status:
            p.status === "skipped" ||
            p.status === "timeout" ||
            p.status === "cancelled" ||
            p.status === "answered"
              ? p.status
              : "answered",
          selected: Array.isArray(p.selected)
            ? p.selected.filter((v): v is string => typeof v === "string")
            : undefined,
        };
      }
      continue;
    }
    if (ev.type === "tool_approval_request") {
      flushReasoning();
      flushAssistant();
      const ai = p.ai as
        | {
            provider?: string;
            model?: string;
            decision?: string;
            confidence?: number;
            probabilities?: Record<string, number>;
            rationale?: string;
            latencyMs?: number;
            degraded?: boolean;
          }
        | undefined;
      const requestId = typeof p.requestId === "string" ? p.requestId : ev.id;
      const duplicate = items.findIndex(item => (item.kind === "permission" || item.kind === "tool_approval") && item.requestId === requestId);
      const existing = items[duplicate];
      // A replayed request must never reopen an already resolved approval.
      if (existing?.kind === "tool_approval" && existing.resolved) continue;
      if (duplicate >= 0) items.splice(duplicate, 1);
      items.push({
        kind: "tool_approval",
        ...(p.acpPermission === true && Array.isArray(p.options) ? { acpOptions: p.options.flatMap(o => typeof o?.optionId === "string" && typeof o.kind === "string" ? [{ optionId: o.optionId, name: typeof o.name === "string" ? o.name : o.optionId, kind: o.kind }] : []), childSessionId: typeof p.childSessionId === "string" ? p.childSessionId : undefined } : {}),
        id: ev.id,
        requestId,
        toolCallId: typeof p.toolCallId === "string" ? p.toolCallId : undefined,
        toolName: typeof p.toolName === "string" ? p.toolName : "",
        qualifiedName: typeof p.qualifiedName === "string" ? p.qualifiedName : undefined,
        title: typeof p.title === "string" ? p.title : undefined,
        argumentsJson: typeof p.argumentsJson === "string" ? p.argumentsJson : undefined,
        reason: typeof p.reason === "string" ? p.reason : undefined,
        ...(typeof p.provider === "string" && p.provider ? { provider: p.provider } : {}),
        ...(typeof p.summary === "string" && p.summary.trim() ? { summary: p.summary.trim() } : {}),
        ...(ai && typeof ai.decision === "string"
          ? {
              ai: {
                provider: String(ai.provider ?? "jev"),
                model: String(ai.model ?? ""),
                decision: String(ai.decision),
                confidence: typeof ai.confidence === "number" ? ai.confidence : 0,
                probabilities:
                  ai.probabilities && typeof ai.probabilities === "object"
                    ? ai.probabilities
                    : undefined,
                rationale: typeof ai.rationale === "string" ? ai.rationale : undefined,
                latencyMs: typeof ai.latencyMs === "number" ? ai.latencyMs : undefined,
                degraded: ai.degraded === true,
              },
            }
          : {}),
        expiresAt: typeof p.expiresAt === "string" ? p.expiresAt : null,
        seq: ev.seq,
      });
      continue;
    }
    if (ev.type === "tool_approval_resolved") {
      const rid = typeof p.requestId === "string" ? p.requestId : "";
      const card = items.find(
        (it) => it.kind === "tool_approval" && it.requestId === rid,
      ) as Extract<TimelineItem, { kind: "tool_approval" }> | undefined;
      if (card) {
        card.resolved = {
          decision:
            p.decision === "approved" ||
            p.decision === "denied" ||
            p.decision === "timeout" ||
            p.decision === "cancelled"
              ? p.decision
              : "denied",
          decidedBy: typeof p.decidedBy === "string" ? p.decidedBy : undefined,
          alwaysAllow: p.alwaysAllow === true,
        };
      }
      continue;
    }
    if (ev.type === "acp_plan") {
      foldPlan(items, ev, p, () => { flushReasoning(); flushAssistant(); });
      continue;
    }
    if (isAcpSubagentEvent(ev.type)) {
      foldSubagent(items, ev, p, () => { flushReasoning(); flushAssistant(); });
      continue;
    }
    if (ev.type === "run_error") {
      flushReasoning();
      flushAssistant();
      items.push({
        kind: "error",
        id: ev.id,
        message: typeof p.message === "string" ? p.message : typeof p.error === "string" ? p.error : "未知错误",
        seq: ev.seq,
      });
    }
    // Run 结束：把该 Run 里仍挂着的工具调用收尾，避免永远显示「运行中」
    // （服务端已为取消补发结果事件；这里兜底历史数据与进程中断的情况）
    if (ev.type === "run_end" || ev.type === "run_error") {
      const status = typeof p.status === "string" ? p.status : "";
      const result = p.result as { stopReason?: unknown } | undefined;
      if (
        ev.type === "run_end" &&
        result?.stopReason === "refusal" &&
        !items.some((it) => it.kind === "assistant" && it.runId === ev.runId && it.refused)
      ) {
        items.push({ kind: "refusal", id: ev.id, seq: ev.seq, runId: ev.runId });
      }
      if (status === "completed") continue;
      for (const [id, call] of toolMap) {
        if (call.status !== "running") continue;
        if (toolRunIds.get(id) !== ev.runId) continue;
        call.status = "done";
        call.isError = true;
        call.cancelled = status === "cancelled";
        call.resultText =
          status === "cancelled"
            ? "（已取消：该工具调用未完成）"
            : "（该工具调用未完成：运行已中断）";
      }
    }
  }
  flushAssistant();
  flushReasoning();
  return items;
}

// —— 消息树（分支 / 重新生成变体） ——

export type ConversationSelection = {
  /** userMessageId → 选中的回答变体 runId */
  variantByMessage: Record<string, string>;
  /** 父节点（parentRunId；"" 表示根）→ 选中的子用户消息 id */
  branchByParent: Record<string, string>;
};

export type ConversationTurn = {
  message: {
    id: string;
    content: string;
    seq: number;
    parentKey: string;
    /** 从中断处接着做：不展示用户气泡 */
    continue?: boolean;
    userId?: string;
    userName?: string;
  };
  /** 兄弟用户消息 id（含自身，seq 升序） */
  siblings: string[];
  siblingIndex: number;
  /** 回答本消息的 Run 变体（seq 升序） */
  variants: string[];
  variantIndex: number;
  activeRunId: string | null;
  /** 当前变体的时间线条目（首条为 user） */
  items: TimelineItem[];
};

/**
 * 将事件流还原为当前分支路径上的回合序列。
 * 旧事件缺少 parentRunId / replyToMessageId 时按 seq 线性推断（与服务端一致）。
 * 未显式选择时，默认走最新的分支 / 最新的变体。
 */
export function buildConversationTurns(
  events: CloudAgentEvent[],
  selection?: Partial<ConversationSelection>,
): ConversationTurn[] {
  type UserNode = {
    id: string;
    content: string;
    seq: number;
    parentKey: string;
    continue?: boolean;
    userId?: string;
    userName?: string;
    event: CloudAgentEvent;
  };
  const userMsgs = new Map<string, UserNode>();
  const childrenByParent = new Map<string, string[]>();
  const runsByReply = new Map<string, string[]>();
  const eventsByRun = new Map<string, CloudAgentEvent[]>();
  let lastRunId: string | null = null;
  let lastUserMessageId: string | null = null;

  for (const ev of events) {
    const p = ev.payload as Record<string, unknown>;
    if (ev.type === "user_message") {
      const mid = typeof p.messageId === "string" ? p.messageId : ev.id;
      // 同 Run 注入：进当前回合时间线，不开新 turn
      if (p.steer === true && ev.runId) {
        const list = eventsByRun.get(ev.runId) ?? [];
        list.push(ev);
        eventsByRun.set(ev.runId, list);
        continue;
      }
      const parentKey =
        "parentRunId" in p
          ? typeof p.parentRunId === "string"
            ? p.parentRunId
            : ""
          : (lastRunId ?? "");
      const node: UserNode = {
        id: mid,
        content: typeof p.content === "string" ? p.content : "",
        seq: ev.seq,
        parentKey,
        ...(p.continue === true ? { continue: true } : {}),
        ...(typeof p.userId === "string" ? { userId: p.userId } : {}),
        ...(typeof p.userName === "string" ? { userName: p.userName } : {}),
        event: ev,
      };
      userMsgs.set(mid, node);
      const list = childrenByParent.get(parentKey) ?? [];
      list.push(mid);
      childrenByParent.set(parentKey, list);
      lastUserMessageId = mid;
      continue;
    }
    if (ev.type === "run_start") {
      const rid = ev.runId ?? (typeof p.runId === "string" ? p.runId : null);
      if (!rid) continue;
      const replyTo =
        typeof p.replyToMessageId === "string" ? p.replyToMessageId : lastUserMessageId;
      if (replyTo) {
        const list = runsByReply.get(replyTo) ?? [];
        if (!list.includes(rid)) list.push(rid);
        runsByReply.set(replyTo, list);
      }
      lastRunId = rid;
      continue;
    }
    // A project switch happens between turns: show it after the turn it follows.
    if (ev.type === "acp.runtime.updated" && p.projectSwitch && typeof p.projectSwitch === "object" && typeof p.notice === "string" && p.notice.trim()) {
      const rid = ev.runId ?? lastRunId;
      if (rid) {
        const list = eventsByRun.get(rid) ?? [];
        list.push(ev);
        eventsByRun.set(rid, list);
      }
      continue;
    }
    if ((ev.type === "context_compacting" || ev.type === "context_compacted") && !ev.runId && typeof p.anchorRunId === "string") {
      const list = eventsByRun.get(p.anchorRunId) ?? [];
      list.push(ev);
      eventsByRun.set(p.anchorRunId, list);
      continue;
    }
    if (ev.type === "ui_state_updated") {
      const messageId = typeof p.messageId === "string" ? p.messageId : "";
      const rid = ev.runId ?? `orphan:${messageId}`;
      const list = eventsByRun.get(rid) ?? [];
      list.push(ev);
      eventsByRun.set(rid, list);
      continue;
    }
    // Gateway 等无 Run 的事件流：assistant_message.runId 为空，合成一条 run 挂到上一用户消息
    if (ev.type === "assistant_message" && !ev.runId) {
      const mid = typeof p.messageId === "string" ? p.messageId : ev.id;
      const rid = `orphan:${mid}`;
      if (lastUserMessageId) {
        const list = runsByReply.get(lastUserMessageId) ?? [];
        if (!list.includes(rid)) list.push(rid);
        runsByReply.set(lastUserMessageId, list);
      }
      lastRunId = rid;
      const list = eventsByRun.get(rid) ?? [];
      list.push(ev);
      eventsByRun.set(rid, list);
      continue;
    }
    if (
      ev.runId &&
      (ev.type === "assistant_delta" ||
        ev.type === "reasoning_delta" ||
        ev.type === "assistant_message" ||
        ev.type === "bot_message" ||
        ev.type === "assistant_rollback" ||
        ev.type === "tool_call_start" ||
        ev.type === "tool_call_args" ||
        ev.type === "tool_call_progress" ||
        ev.type === "tool_call_result" ||
        ev.type === "run_log" ||
        ev.type === "run_status" ||
        ev.type === "run_end" ||
        ev.type === "run_error" ||
        ev.type === "memory_updated" ||
        ev.type === "context_sources" ||
        ev.type === "context_compacting" ||
        ev.type === "context_compacted" ||
        // 交互卡：挂在所属 Run 的时间线上（询问 / 授权 / 审批 / 计划）
        ev.type === "permission_request" ||
        ev.type === "permission_resolved" ||
        ev.type === "elicitation_request" ||
        ev.type === "elicitation_resolved" ||
        ev.type === "ask_user_request" ||
        ev.type === "ask_user_resolved" ||
        ev.type === "tool_approval_request" ||
        ev.type === "tool_approval_resolved" ||
        ev.type === "acp_plan" ||
        isAcpSubagentEvent(ev.type))
    ) {
      const list = eventsByRun.get(ev.runId) ?? [];
      list.push(ev);
      eventsByRun.set(ev.runId, list);
    }
  }

  // 历史尾窗截断时，最早一批 user_message 的 parentRunId 可能不在已加载事件里，
  // 若不提升为根，从 parentKey="" 起步会得到空 turns（长对话空白欢迎页）。
  if ((childrenByParent.get("") ?? []).length === 0 && userMsgs.size > 0) {
    const knownParents = new Set<string>([""]);
    for (const [reply, list] of runsByReply) {
      if (!userMsgs.has(reply)) continue;
      for (const rid of list) knownParents.add(rid);
    }
    for (const node of userMsgs.values()) {
      if (knownParents.has(node.parentKey)) continue;
      const prev = childrenByParent.get(node.parentKey);
      if (prev) {
        const idx = prev.indexOf(node.id);
        if (idx >= 0) prev.splice(idx, 1);
        if (prev.length === 0) childrenByParent.delete(node.parentKey);
      }
      node.parentKey = "";
      const roots = childrenByParent.get("") ?? [];
      roots.push(node.id);
      childrenByParent.set("", roots);
    }
    const roots = childrenByParent.get("");
    if (roots && roots.length > 1) {
      roots.sort((a, b) => (userMsgs.get(a)?.seq ?? 0) - (userMsgs.get(b)?.seq ?? 0));
    }
  }

  const variantSel = selection?.variantByMessage ?? {};
  const branchSel = selection?.branchByParent ?? {};
  const turns: ConversationTurn[] = [];
  let parentKey = "";
  const guard = new Set<string>();

  for (;;) {
    const siblings = childrenByParent.get(parentKey) ?? [];
    if (siblings.length === 0) break;
    const chosenId =
      branchSel[parentKey] && siblings.includes(branchSel[parentKey]!)
        ? branchSel[parentKey]!
        : siblings[siblings.length - 1]!;
    if (guard.has(chosenId)) break;
    guard.add(chosenId);
    const node = userMsgs.get(chosenId);
    if (!node) break;

    const variants = runsByReply.get(chosenId) ?? [];
    const activeRunId =
      variantSel[chosenId] && variants.includes(variantSel[chosenId]!)
        ? variantSel[chosenId]!
        : (variants[variants.length - 1] ?? null);

    const turnEvents = [node.event, ...(activeRunId ? (eventsByRun.get(activeRunId) ?? []) : [])];
    turns.push({
      message: {
        id: node.id,
        content: node.content,
        seq: node.seq,
        parentKey,
        ...(node.continue ? { continue: true } : {}),
        ...(node.userId ? { userId: node.userId } : {}),
        ...(node.userName ? { userName: node.userName } : {}),
      },
      siblings,
      siblingIndex: siblings.indexOf(chosenId),
      variants,
      variantIndex: activeRunId ? variants.indexOf(activeRunId) : -1,
      activeRunId,
      items: eventsToTimeline(turnEvents),
    });

    if (!activeRunId) break;
    parentKey = activeRunId;
  }
  return turns;
}

/** 提取运行日志（供日志抽屉展示） */
export function eventsToRunLogs(events: CloudAgentEvent[]): RunLogEntry[] {
  const logs: RunLogEntry[] = [];
  for (const ev of events) {
    if (ev.type !== "run_log") continue;
    const p = ev.payload as Record<string, unknown>;
    logs.push({
      id: ev.id,
      seq: ev.seq,
      runId: ev.runId,
      level: p.level === "warn" || p.level === "error" ? p.level : "info",
      message: typeof p.message === "string" ? p.message : "",
      data:
        p.data && typeof p.data === "object"
          ? (p.data as Record<string, unknown>)
          : undefined,
      createdAt: ev.createdAt,
    });
  }
  return logs;
}

export function gatewaySpaceId(owner: string): string | null {
  return owner.startsWith("gateway:") ? owner.slice("gateway:".length) : null;
}

function sessionBase(owner: string): string {
  const space = gatewaySpaceId(owner);
  return space ? `/api/spaces/${encodeURIComponent(space)}/gateway/sessions` : `/api/agents/${owner}/cloud/sessions`;
}

/** Gateway tool loops are a single chronological transcript, without branches. */
export function buildGatewayConversationTurns(events: CloudAgentEvent[]): ConversationTurn[] {
  const turns: ConversationTurn[] = [];
  const continuations = new Set(events.filter(ev => ev.type === "user_message" && (ev.payload as Record<string, unknown>).continue === true).map(ev => ev.seq));
  let pending: TimelineItem[] = [];
  const flushPending = () => {
    if (!pending.length) return;
    const first = pending[0]!;
    turns.push({
      message: { id: `gateway-continuation-${first.id}`, content: "", seq: first.seq, parentKey: "", continue: true },
      siblings: [], siblingIndex: 0, variants: [], variantIndex: 0,
      activeRunId: null, items: pending,
    });
    pending = [];
  };
  // Tools can flush the streaming answer before its final snapshot arrives.
  // Place that snapshot at the first delta and suppress its later duplicate.
  const answers = new Map<string, CloudAgentEvent>();
  for (const ev of events) {
    const p = ev.payload as Record<string, unknown>;
    if (ev.type === "assistant_message" && typeof p.messageId === "string") answers.set(p.messageId, ev);
  }
  const emitted = new Set<string>();
  const projected = events.flatMap(ev => {
    const p = ev.payload as Record<string, unknown>;
    if ((ev.type !== "assistant_delta" && ev.type !== "assistant_message") || typeof p.messageId !== "string") return [ev];
    const final = answers.get(p.messageId);
    if (!final) return [ev];
    if (emitted.has(p.messageId)) return [];
    emitted.add(p.messageId);
    return [{ ...final, seq: ev.seq }];
  });
  for (const item of eventsToTimeline(projected)) {
    if (item.kind === "user") {
      // A paginated tail can start halfway through a response. Do not attach
      // that response to the next user turn or discard a page with no user.
      if (pending.some(entry => entry.kind !== "sources")) flushPending();
      const turn: ConversationTurn = {
        message: { id: item.id, content: item.content, seq: item.seq, parentKey: "", ...(continuations.has(item.seq) ? { continue: true } : {}) },
        siblings: [item.id], siblingIndex: 0, variants: [], variantIndex: 0,
        activeRunId: null, items: [item, ...pending],
      };
      pending = [];
      turns.push(turn);
    } else if (turns.length) {
      turns[turns.length - 1]!.items.push(item);
    } else pending.push(item);
  }
  flushPending();
  let latestRun: string | null = null;
  for (const ev of events) {
    if (ev.type === "run_start") latestRun = ev.runId;
    else if ((ev.type === "run_end" || ev.type === "run_error") && ev.runId === latestRun) latestRun = null;
  }
  if (latestRun && turns.length) turns[turns.length - 1]!.activeRunId = latestRun;
  return turns;
}

export async function listCloudSessions(
  agentId: string,
  opts?: { kinds?: SessionKindsFilter; limit?: number },
) {
  const params = new URLSearchParams();
  if (opts?.kinds) {
    params.set("kinds", opts.kinds === "all" ? "all" : opts.kinds.join(","));
  }
  if (opts?.limit) params.set("limit", String(opts.limit));
  const qs = params.toString();
  return api<{ sessions: CloudSession[] }>(
    `${sessionBase(agentId)}${qs ? `?${qs}` : ""}`,
    { cacheTtlMs: false, timeoutMs: 12000 },
  );
}

export async function listGatewaySessions(agentId: string) {
  return api<{ sessions: CloudSession[] }>(
    `/api/agents/${agentId}/gateway/sessions`,
    { cacheTtlMs: false },
  );
}

export async function createCloudSession(
  agentId: string,
  title?: string,
  opts?: {
    project?: string | null;
    kind?: CloudAgentSessionKind;
    origin?: CloudAgentSessionOrigin;
    initialComputerId?: string;
  },
) {
  const created = await api<CloudSession & { initialComputerId?: string }>(`/api/agents/${agentId}/cloud/sessions`, {
    timeoutMs: 30000,
    method: "POST",
    json: {
      title,
      ...(opts?.project !== undefined ? { project: opts.project } : {}),
      ...(opts?.kind ? { kind: opts.kind } : {}),
      ...(opts?.origin ? { origin: opts.origin } : {}),
      ...(opts?.initialComputerId ? { initialComputerId: opts.initialComputerId } : {}),
    },
  });
  // Older servers can ignore unfamiliar fields. Never send the first turn
  // to the workspace when the user explicitly chose another computer.
  if (opts?.initialComputerId && created.initialComputerId !== opts.initialComputerId) {
    throw new Error("服务端未确认所选电脑，消息未发送。请更新服务端后重试。");
  }
  return created;
}

export async function getCloudSession(
  agentId: string,
  sessionId: string,
  opts: number | { afterSeq?: number; beforeSeq?: number; aroundSeq?: number; signal?: AbortSignal } = 0,
) {
  const afterSeq = typeof opts === "number" ? opts : (opts.afterSeq ?? 0);
  const beforeSeq = typeof opts === "number" ? undefined : opts.beforeSeq;
  const aroundSeq = typeof opts === "number" ? undefined : opts.aroundSeq;
  const qs = new URLSearchParams();
  if (aroundSeq != null && aroundSeq > 0) qs.set("aroundSeq", String(aroundSeq));
  else if (beforeSeq != null && beforeSeq > 0) qs.set("beforeSeq", String(beforeSeq));
  else qs.set("afterSeq", String(afterSeq));
  return api<{
    session: CloudSession;
    events: CloudAgentEvent[];
    /** 是否还有更早事件可翻页 */
    hasMore?: boolean;
    hasMoreAfter?: boolean;
    /** 服务端排队中的后续消息（跨设备同步） */
    queue?: CloudAgentQueuedMessage[];
  }>(`${sessionBase(agentId)}/${sessionId}?${qs}`, {
    signal: typeof opts === "number" ? undefined : opts.signal,
    timeoutMs: 12000,
    cacheTtlMs: false,
  });
}

/** 按需加载工具完整参数/结果（历史瘦身后展开） */
export async function getCloudToolDetails(
  agentId: string,
  sessionId: string,
  toolCallIds: string[],
) {
  const ids = [...new Set(toolCallIds.filter(Boolean))].slice(0, 40);
  if (ids.length === 0) return { tools: [] as Array<{
    toolCallId: string;
    name?: string;
    arguments?: string;
    resultText?: string;
    isError?: boolean;
    durationMs?: number;
    childSessionId?: string;
    childAgentId?: string;
  }> };
  const qs = new URLSearchParams({ ids: ids.join(",") });
  return api<{
    tools: Array<{
      toolCallId: string;
      name?: string;
      arguments?: string;
      resultText?: string;
      isError?: boolean;
      durationMs?: number;
      childSessionId?: string;
      childAgentId?: string;
    }>;
  }>(`/api/agents/${agentId}/cloud/sessions/${sessionId}/tools?${qs}`, {
    cacheTtlMs: false,
  });
}

export async function forkCloudSession(agentId: string, sessionId: string, title?: string) {
  return api<{
    sessionId: string;
    title: string;
    sourceSessionId: string;
    copiedEvents: number;
    mode: "copy";
    session: CloudSession | null;
  }>(`/api/agents/${agentId}/cloud/sessions/${sessionId}/fork`, {
    timeoutMs: 30000,
    method: "POST",
    json: title ? { title } : {},
  });
}

export async function deleteCloudSession(agentId: string, sessionId: string) {
  return api(`${sessionBase(agentId)}/${sessionId}`, { method: "DELETE", timeoutMs: 12000 });
}

export async function fetchComposerCapabilities(agentId: string) {
  return api<ComposerCapabilities>(`/api/agents/${agentId}/cloud/composer`, {
    cacheTtlMs: false, timeoutMs: 12000,
  });
}

export async function saveGeneratedUIState(agentId: string, sessionId: string, input: Omit<UISnapshot, "revision"> & { expectedRevision: number }) {
  return api<UISnapshot>(`/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(sessionId)}/ui-state`, { method: "PUT", json: input });
}

export async function sendCloudMessage(
  agentId: string,
  sessionId: string,
  content: string,
  parentRunId?: string | null,
  attachments?: CloudAgentAttachment[],
  options?: CloudAgentRunOptions,
  followUp?: CloudAgentFollowUpMode,
  messageId?: string,
  context?: CloudAgentMessageContext,
) {
  const json: Record<string, unknown> = { content, ...(context ? { context } : {}), ...(messageId ? { messageId } : {}) };
  if (parentRunId !== undefined) json.parentRunId = parentRunId;
  if (attachments?.length) json.attachments = attachments;
  if (options && Object.keys(options).length > 0) json.options = options;
  if (followUp) json.followUp = followUp;
  return api<{
    runId?: string;
    /** 服务端已入队（运行中或前面还有排队消息） */
    queued?: boolean;
    messageId?: string;
    mode?: CloudAgentFollowUpMode;
  }>(`/api/agents/${agentId}/cloud/sessions/${sessionId}/messages`, {
    timeoutMs: 30000,
    method: "POST",
    json,
  });
}

/** 重新生成某条用户消息的回答（缺省为最后一条）；产生新的变体 */
export async function regenerateCloudRun(
  agentId: string,
  sessionId: string,
  messageId?: string,
  options?: CloudAgentRunOptions,
) {
  const json: Record<string, unknown> = {};
  if (messageId) json.messageId = messageId;
  if (options && Object.keys(options).length > 0) json.options = options;
  return api<{ runId: string }>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/regenerate`,
    { method: "POST", timeoutMs: 30000, json },
  );
}

export async function cancelCloudRun(agentId: string, sessionId: string, runId?: string) {
  return api<{ ok: boolean }>(`/api/agents/${agentId}/cloud/sessions/${sessionId}/cancel`, {
    timeoutMs: 30000,
    method: "POST",
    json: { runId },
  });
}

export async function resolveAskUser(
  agentId: string,
  sessionId: string,
  body: { requestId: string; cancelled?: boolean; selected?: string[]; text?: string },
) {
  return api<{ ok: boolean }>(`/api/agents/${agentId}/sessions/${sessionId}/ask-user`, {
    method: "POST",
    json: body,
  });
}

/** 工具调用审批：允许 / 拒绝（可记住「总是允许」） */
export async function resolveToolApproval(
  agentId: string,
  sessionId: string,
  body: { requestId: string; decision: "approved" | "denied"; alwaysAllow?: boolean; cancelled?: boolean; optionId?: string },
) {
  return api<{ ok: boolean }>(`/api/agents/${agentId}/sessions/${sessionId}/approvals`, {
    method: "POST",
    json: body,
  });
}

/** 编辑服务端排队中的消息 */
export async function updateQueuedMessage(
  agentId: string,
  sessionId: string,
  messageId: string,
  content: string,
) {
  return api<{ ok: boolean; item: CloudAgentQueuedMessage }>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/queue/${messageId}`,
    { method: "PATCH", json: { content } },
  );
}

/** 移除服务端排队中的消息 */
export async function removeQueuedMessage(
  agentId: string,
  sessionId: string,
  messageId: string,
) {
  return api<{ ok: boolean; removed: boolean; item?: CloudAgentQueuedMessage }>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/queue/${messageId}`,
    { method: "DELETE" },
  );
}

/** 立即发送：从队列摘出该条，取消当前 Run 后优先用它开新回合 */
export async function interruptWithQueuedMessage(
  agentId: string,
  sessionId: string,
  messageId: string,
) {
  return api<{ ok: boolean }>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/queue/${messageId}/interrupt`,
    { method: "POST", json: {} },
  );
}

export type CloudSessionCompactionResult = {
  compacted: boolean;
  beforeTokens: number;
  afterTokens: number;
  summary: string;
  beforeChars: number;
  afterChars: number;
  droppedMessages: number;
  keptMessages: number;
  systemSessionId?: string;
};

export async function compactCloudSession(agentId: string, sessionId: string, runId?: string) {
  return api<CloudSessionCompactionResult>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/compact`,
    { method: "POST", timeoutMs: 30000, json: runId ? { runId } : {} },
  );
}

/** 失败后重试：不追加用户消息，基于现有历史重新运行 */
export async function retryCloudRun(
  agentId: string,
  sessionId: string,
  options?: CloudAgentRunOptions,
) {
  return api<{ runId: string }>(`/api/agents/${agentId}/cloud/sessions/${sessionId}/retry`, {
    method: "POST", timeoutMs: 30000,
    json: options && Object.keys(options).length > 0 ? { options } : {},
  });
}

/** 中途停止后继续：从上次 cancelled Run 接着做 */
export async function continueCloudRun(
  agentId: string,
  sessionId: string,
  options?: CloudAgentRunOptions,
) {
  return api<{ runId: string }>(
    `/api/agents/${agentId}/cloud/sessions/${sessionId}/continue`,
    {
      timeoutMs: 30000,
      method: "POST",
      json: options && Object.keys(options).length > 0 ? { options } : {},
    },
  );
}

export async function updateCloudSession(
  agentId: string,
  sessionId: string,
  patch: {
    title?: string;
    status?: "active" | "archived";
    /** 重新打类型标记 */
    kind?: CloudAgentSessionKind;
    model?: string | null;
    modelRouteId?: string | null;
    reasoning?: string | null;
    draftText?: string;
    project?: string | null;
    origin?: CloudAgentSessionOrigin;
  },
) {
  return api<CloudSession>(`${sessionBase(agentId)}/${sessionId}`, {
    timeoutMs: 30000,
    method: "PATCH",
    json: patch,
  });
}

export type CloudSearchHit = CloudSession & {
  snippet: string | null;
  agentName: string | null;
  agentSlug: string | null;
};

/** 跨 Agent 会话搜索（标题+内容） */
export async function searchCloudSessions(q: string, agentId?: string, limit = 50) {
  const params = new URLSearchParams({ q });
  if (agentId) params.set("agentId", agentId);
  if (limit) params.set("limit", String(limit));
  return api<{ results: CloudSearchHit[] }>(`/api/cloud/search?${params.toString()}`, {
    cacheTtlMs: false,
  });
}

export type ModelCapabilityFilter = "chat" | "embedding" | "rerank" | "image" | "video" | "evaluation";

export type ChatModelOption = {
  alias: string;
  name: string;
  providers: Array<{ id: string; name: string; contextLimit?: number }>;
  upstream?: string;
  isDefault?: boolean;
  /** 设为默认的具体上游部署 id（自动路由时为 undefined） */
  defaultRouteId?: string;
  reasoning?: boolean;
  reasoningLevels?: string[];
  defaultReasonLevel?: string;
  contextLimit?: number;
};

function intersectStringSets(values: string[][]): string[] | undefined {
  if (values.length === 0) return undefined;
  const display = new Map<string, string>();
  for (const v of values.flat()) {
    const text = String(v).trim();
    if (text) display.set(text.toLowerCase(), text);
  }
  let acc = new Set((values[0] ?? []).map((v) => String(v).trim().toLowerCase()).filter(Boolean));
  for (const list of values.slice(1)) {
    const next = new Set(list.map((v) => String(v).trim().toLowerCase()).filter(Boolean));
    acc = new Set([...acc].filter((v) => next.has(v)));
  }
  return [...acc].map((v) => display.get(v) ?? v);
}

/** 按能力列出可用模型（alias 去重，多上游聚合为 providers） */
export async function listModelsByCapability(
  capability: ModelCapabilityFilter = "chat",
  throwOnError = false,
): Promise<ChatModelOption[]> {
  try {
    const res = await api<{
      routes?: Array<{
        alias?: unknown;
        status?: string;
        model?: unknown;
        id?: unknown;
        name?: unknown;
        isDefault?: unknown;
        meta?: unknown;
        upstream?: { name?: unknown; status?: string } | null;
      } | null>;
    }>(`/api/model-routes?capability=${encodeURIComponent(capability)}`, { timeoutMs: 12000 });
    const byAlias = new Map<
      string,
      {
        alias: string;
        name: string;
        upstreams: string[];
        providers: ChatModelOption["providers"];
        isDefault: boolean;
        defaultRouteId?: string;
        reasoningFlags: boolean[];
        levels: string[][];
        defaultReasonLevel?: string;
        contextLimit?: number;
      }
    >();
    for (const r of Array.isArray(res.routes) ? res.routes : []) {
      if (!r || typeof r !== "object" || (r.status && r.status !== "ready")) continue;
      if (r.upstream?.status && r.upstream.status !== "ready") continue;
      const alias = (typeof r.alias === "string" ? r.alias.trim() : "") ||
        (typeof r.model === "string" ? r.model.trim() : "");
      if (!alias) continue;
      const name = typeof r.name === "string" ? r.name : "";
      const upstreamName = typeof r.upstream?.name === "string" ? r.upstream.name : "";
      const routeId = typeof r.id === "string" ? r.id : "";
      const meta = r.meta && typeof r.meta === "object" && !Array.isArray(r.meta)
        ? r.meta as Record<string, unknown>
        : undefined;
      const entry =
        byAlias.get(alias) ??
        {
          alias,
          name: name || alias,
          upstreams: [],
          providers: [],
          isDefault: false,
          reasoningFlags: [],
          levels: [],
        };
      if (name && entry.name === alias) entry.name = name;
      if (upstreamName && !entry.upstreams.includes(upstreamName)) {
        entry.upstreams.push(upstreamName);
      }
      const providerName = upstreamName || name || alias;
      let contextLimit: number | undefined;
      for (const limit of [meta?.contextLimit, meta?.inputLimit]) {
        if (typeof limit === "number" && Number.isFinite(limit) && limit > 0) {
          contextLimit = Math.min(contextLimit ?? limit, limit);
        }
      }
      if (contextLimit) entry.contextLimit = Math.min(entry.contextLimit ?? contextLimit, contextLimit);
      if (routeId && !entry.providers.some((p) => p.id === routeId)) {
        entry.providers.push({ id: routeId, name: providerName, ...(contextLimit ? { contextLimit } : {}) });
      }
      if (r.isDefault === true) {
        entry.isDefault = true;
        if (routeId) entry.defaultRouteId = routeId;
      }
      if (typeof meta?.reasoning === "boolean") {
        entry.reasoningFlags.push(meta.reasoning);
      }
      if (Array.isArray(meta?.reasoningLevels)) {
        entry.levels.push(meta.reasoningLevels
          .filter((level): level is string => typeof level === "string")
          .map((level) => level.trim()).filter(Boolean));
      }
      if (!entry.defaultReasonLevel && typeof meta?.defaultReasonLevel === "string") {
        entry.defaultReasonLevel = meta.defaultReasonLevel.trim() || undefined;
      }
      byAlias.set(alias, entry);
    }
    return [...byAlias.values()].map((entry) => {
      const reasoningLevels = intersectStringSets(entry.levels);
      // 仅一个部署被标默认、且同 alias 还有其它部署时，视为锁定该上游；
      // 若只有一个部署或未区分，defaultRouteId 留空表示自动。
      const defaultRouteId =
        entry.isDefault &&
        entry.defaultRouteId &&
        entry.providers.length > 1
          ? entry.defaultRouteId
          : undefined;
      return {
        alias: entry.alias,
        name: entry.name,
        providers: entry.providers,
        upstream: entry.upstreams.join(", ") || undefined,
        isDefault: entry.isDefault,
        defaultRouteId,
        reasoning:
          entry.reasoningFlags.length > 0
            ? entry.reasoningFlags.every(Boolean)
            : reasoningLevels
              ? reasoningLevels.length > 0
              : undefined,
        reasoningLevels,
        defaultReasonLevel: entry.defaultReasonLevel,
        contextLimit: entry.contextLimit,
      };
    });
  } catch (err) {
    if (throwOnError) throw err;
    return [];
  }
}

/** 可用 chat 模型（模型路由 alias 去重） */
export async function listChatModels(): Promise<ChatModelOption[]> {
  return listModelsByCapability("chat");
}

export async function getCloudConfig(agentId: string) {
  if (gatewaySpaceId(agentId)) return { cloud: {} as CloudAgentConfig, hasChatRoute: false, spaceDefaults: undefined };
  return api<{ cloud: CloudAgentConfig; hasChatRoute: boolean; spaceDefaults?: { model?: string; modelRouteId?: string; compactModel?: string; compactModelRouteId?: string } }>(
    `/api/agents/${agentId}/cloud/config`, { timeoutMs: 12000 },
  );
}

export async function saveCloudConfig(
  agentId: string,
  cloud: Partial<
    Omit<
      CloudAgentConfig,
      | "maxToolRounds"
      | "model"
      | "modelRouteId"
      | "compactModel"
      | "compactModelRouteId"
      | "maxSubagentDepth"
      | "gatewayModelMap"
      | "compactThresholdChars"
      | "compactSoftThresholdChars"
      | "compactKeepRecent"
      | "compactKeepRecentChars"
      | "maxToolResultChars"
    >
  > & {
    /** null 表示清除限制 */
    maxToolRounds?: number | null;
    /** 空串/undefined 表示恢复默认路由 */
    model?: string | null;
    /** 空串/undefined 表示动态路由 */
    modelRouteId?: string | null;
    /** 压缩专用模型；null/"" 清除 → 回退对话模型 */
    compactModel?: string | null;
    compactModelRouteId?: string | null;
    autoCompact?: boolean;
    compactThresholdChars?: number | null;
    compactSoftThresholdChars?: number | null;
    compactKeepRecent?: number | null;
    compactKeepRecentChars?: number | null;
    maxToolResultChars?: number | null;
    /** null/0 恢复默认嵌套深度（2） */
    maxSubagentDepth?: number | null;
    /** null/{} 清除 Gateway 模型转发 */
    gatewayModelMap?: Record<string, string> | null;
  },
) {
  return api<{ cloud: CloudAgentConfig }>(`/api/agents/${agentId}/cloud/config`, {
    method: "PUT",
    json: cloud,
  });
}

/**
 * 订阅会话事件（Socket.IO，room `session:<id>`），支持 afterSeq 续传。
 *
 * 重连由 Socket.IO 内建处理：内部记录已收到的最大 seq，每次 connect 都用最新
 * 游标重新订阅，因此断线期间产生的事件会被服务端回放补齐。返回 unsubscribe。
 */
export function subscribeCloudEvents(
  agentId: string,
  sessionId: string,
  afterSeq: number,
  handlers: {
    onEvent: (ev: CloudAgentEvent) => void;
    onReady?: (afterSeq: number) => void;
    onDisconnect?: () => void;
    onError?: (message: string) => void;
  },
): () => void {
  const { socket, release } = acquireSocket();
  let closed = false;
  let lastSeq = afterSeq;
  let generation = 0;
  let retry: ReturnType<typeof setTimeout> | undefined;

  const onCloud = (ev: CloudAgentEvent) => {
    if (closed || ev.sessionId !== sessionId) return;
    if (ev.seq > lastSeq) lastSeq = ev.seq;
    handlers.onEvent(ev);
  };

  const armSubscription = () => {
    if (closed || !socket.connected) return;
    clearTimeout(retry);
    const attempt = ++generation;
    socket.timeout(8000).emit(
      "subscribe:session",
      { agentId, sessionId, afterSeq: lastSeq },
      (error: Error | null, res?: { ok: true; afterSeq: number } | { ok: false; error: string }) => {
        if (closed || generation !== attempt || !socket.connected) return;
        if (error) {
          handlers.onDisconnect?.();
          retry = setTimeout(armSubscription, 3000);
        } else if (res?.ok) {
          handlers.onReady?.(res.afterSeq);
        } else {
          handlers.onError?.(res?.error ?? "subscribe failed");
        }
      },
    );
  };

  const onDisconnect = () => {
    generation++;
    clearTimeout(retry);
    if (!closed) handlers.onDisconnect?.();
  };
  const onConnectError = (err: Error) => {
    if (closed) return;
    // 中间件拒绝（鉴权失败）：socket.active 为 false，不会自动重试，属终态需上报。
    // 传输错误：active 仍为 true，Socket.IO 正在退避重连，保持安静 —— 否则调用方
    // 的 toast.error 会随每次重试刷屏。
    if (!socket.active) handlers.onError?.(err.message);
    else handlers.onDisconnect?.();
  };

  socket.on("cloud", onCloud);
  socket.on("disconnect", onDisconnect);
  socket.on("connect", armSubscription);
  socket.on("connect_error", onConnectError);
  if (socket.connected) armSubscription();
  else if (!socket.active) socket.connect();

  return () => {
    closed = true;
    clearTimeout(retry);
    socket.off("disconnect", onDisconnect);
    socket.off("cloud", onCloud);
    socket.off("connect", armSubscription);
    socket.off("connect_error", onConnectError);
    if (socket.connected) socket.emit("unsubscribe:session", { sessionId });
    release();
  };
}
