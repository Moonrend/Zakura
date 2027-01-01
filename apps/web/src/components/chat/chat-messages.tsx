"use client";

import { useMemo, useState, type ReactNode } from "react";
import {
  BookmarkCheck,
  Info,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  File as FileIcon,
  Image as ImageIcon,
  Pencil,
  RefreshCw,
} from "lucide-react";
import { AskUserCard } from "@/components/chat/ask-user-card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Separator } from "@/components/ui/separator";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { formatSize } from "@/lib/agent-fs";
import type {
  CloudAgentAttachment,
  CloudAgentContextSourceItem,
  ConversationTurn,
  SharedFileAttachment,
  TimelineItem,
  TimelineMemoryItem,
} from "@/lib/cloud-agent";
import { AcpTaskRecords } from "./acp-task-records";
import type { acpTasksByMessage } from "@/lib/acp-tasks";
import { collectTurnSharedFiles, collectTurnSources, placeRunlessItems } from "@/lib/cloud-agent";
import { GeneratedUIContent, type UIContinue } from "./generative-ui/content";
import { ToolActivity, type ActivityStep } from "./tool-activity";
import { McpElicitationCard } from "./mcp-elicitation-card";
import { AcpSubagentRow } from "./acp-subagent-row";
import { ChatMarkdown } from "@/components/markdown/chat-markdown";
import { AnswerSourcesSheet, AnswerSourcesTrigger } from "./answer-sources";
import { useMeOptional } from "@/components/me-context";
import { AgentCharacter } from "./agent-character";
import { BotFile } from "./bot-file";
import { BotCollapsibleText } from "./bot-message-content";
import type { BotProfileMeta } from "./bot-thread";
import { UserAvatar } from "@/components/user-avatar";

function isImageMime(mime: string, fileName: string): boolean {
  if (mime.startsWith("image/")) return true;
  return /\.(png|jpe?g|gif|webp|svg|bmp|ico)$/i.test(fileName);
}

function AttachmentChips({
  agentId,attachments,
  onOpenFile,
}: {
  agentId?: string | null; attachments: CloudAgentAttachment[];
  onOpenFile?: (path: string) => void;
}) {
  if (attachments.length === 0) return null;
  return (
    <div className="flex max-w-[85%] flex-wrap justify-end gap-1.5">
      {attachments.map((a) => agentId && a.path.startsWith("chat-files/") ? <BotFile key={a.path} agentId={agentId} file={{id:a.path.split("/")[1]!,name:a.name,mime:a.mime}}/> : (
        <Button
          key={a.path}
          type="button"
          variant="tertiary"
          size="compact"
          leadingIcon={a.kind === "image" ? ImageIcon : FileIcon}
          onClick={() => onOpenFile?.(a.path)}
          className="text-muted-foreground hover:text-foreground"
          title={a.path}
        >
          <span className="block max-w-40 truncate">{a.name}</span>
        </Button>
      ))}
    </div>
  );
}

function SharedFilePreview({ url, fileName }: { url: string; fileName: string }) {
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  return (
    <a
      href={url}
      target="_blank"
      rel="noreferrer"
      className="block border-b border-border/50 bg-background/40"
    >
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={url}
        alt={fileName}
        className="max-h-64 w-full object-contain"
        loading="lazy"
        onError={() => setFailed(true)}
      />
    </a>
  );
}

/**
 * Agent 通过 get_file_url 分享的文件：左侧对齐的附件卡片。
 * 图片可预览；点击下载打开公开 URL；可选在工作区打开路径。
 */
function SharedFileCards({
  files,
  onOpenFile,
}: {
  files: SharedFileAttachment[];
  onOpenFile?: (path: string) => void;
}) {
  if (files.length === 0) return null;
  return (
    <div className="flex max-w-[min(100%,28rem)] flex-col gap-2">
      {files.map((f) => {
        const image = isImageMime(f.mimeType, f.fileName);
        return (
          <div
            key={f.shareId || f.url}
            className="overflow-hidden rounded-xl border border-border/50"
          >
            {image ? <SharedFilePreview url={f.url} fileName={f.fileName} /> : null}
            <div className="flex items-center gap-2.5 px-3 py-2.5">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground">
                {image ? (
                  <ImageIcon className="h-4 w-4" />
                ) : (
                  <FileIcon className="h-4 w-4" />
                )}
              </div>
              <div className="min-w-0 flex-1">
                <a
                  href={f.url}
                  target="_blank"
                  rel="noreferrer"
                  className="block truncate text-sm font-medium text-foreground hover:underline"
                  title={f.fileName}
                >
                  {f.fileName}
                </a>
                <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11px] text-muted-foreground">
                  {f.sizeBytes > 0 ? <span>{formatSize(f.sizeBytes)}</span> : null}
                  {f.path ? (
                    onOpenFile ? (
                      <button
                        type="button"
                        className="max-w-[12rem] truncate underline decoration-border underline-offset-2 hover:text-foreground"
                        onClick={() => onOpenFile(f.path)}
                        title="在工作区打开"
                      >
                        {f.path}
                      </button>
                    ) : (
                      <span className="max-w-[12rem] truncate font-mono">{f.path}</span>
                    )
                  ) : null}
                </div>
              </div>
              <Button
                size="icon-compact"
                variant="ghost"
                className="shrink-0"
                aria-label={`下载 ${f.fileName}`}
                title="下载"
                render={
                  <a
                    href={f.url}
                    target="_blank"
                    rel="noreferrer"
                    download={f.fileName}
                  />
                }
              >
                <Download />
              </Button>
            </div>
          </div>
        );
      })}
    </div>
  );
}

const STATUS_LABEL: Record<string, string> = {
  queued: "排队中…",
  retrying: "模型请求正在重试…",
  thinking: "思考中…",
  streaming: "生成中…",
  tool: "使用工具…",
};

function UserMessageBody({ content, context }: { content: string; context?: { prefix?: string; suffix?: string } }) {
  if (!context?.prefix && !context?.suffix) return <div className={USER_BUBBLE_BODY}>{content}</div>;
  return <details className="group/details">
    <summary aria-label="查看消息详情" className={cn(USER_BUBBLE_BODY, "cursor-pointer list-none [&::-webkit-details-marker]:hidden")}>
      {content}<Info className="ml-2 inline size-3 text-muted-foreground" />
    </summary>
    <div className="space-y-3 border-t border-border/50 px-4 py-3 text-xs">
      {([["前置提示", context.prefix], ["后置提示", context.suffix]] as const).map(([label, text]) => text ? <div key={label}>
        <div className="mb-1 font-medium text-muted-foreground">{label}</div>
        <div className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{text}</div>
      </div> : null)}
    </div>
  </details>;
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  if (!text) return null;
  return (
    <Tooltip content={copied ? "已复制" : "复制"}>
      <Button
        size="icon-compact"
        variant="ghost"
        aria-label="复制"
        onClick={() => {
          void navigator.clipboard.writeText(text).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          });
        }}
      >
        <span className="grid size-3.5 place-items-center">
          <Copy
            className={cn(
              "col-start-1 row-start-1 size-3.5 transition-[transform,opacity]! duration-200 ease-overshoot",
              copied ? "scale-50 opacity-0" : "scale-100 opacity-100",
            )}
          />
          <Check
            className={cn(
              "col-start-1 row-start-1 size-3.5 transition-[transform,opacity]! duration-200 ease-overshoot",
              copied ? "scale-100 opacity-100" : "scale-50 opacity-0",
            )}
          />
        </span>
      </Button>
    </Tooltip>
  );
}

function Pager({
  index,
  total,
  onSelect,
  disabled,
}: {
  index: number;
  total: number;
  onSelect: (nextIndex: number) => void;
  disabled?: boolean;
}) {
  if (total <= 1) return null;
  return (
    <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
      {total > 1 ? (
        <>
          <Button
            size="icon-compact"
            variant="ghost"
            disabled={disabled || index <= 0}
            onClick={() => onSelect(index - 1)}
            aria-label="上一个"
          >
            <ChevronLeft />
          </Button>
          <span className="min-w-8 text-center tabular-nums">
            {index + 1}/{total}
          </span>
          <Button
            size="icon-compact"
            variant="ghost"
            disabled={disabled || index >= total - 1}
            onClick={() => onSelect(index + 1)}
            aria-label="下一个"
          >
            <ChevronRight />
          </Button>
        </>
      ) : null}
    </span>
  );
}

function MemoryChip({ items }: { items: TimelineMemoryItem[] }) {
  if (items.length === 0) return null;
  return (
    <Tooltip
      side="top"
      className="max-w-xs"
      content={
        <ul className="list-disc space-y-1 pl-4">
          {items.map((m, i) => (
            <li key={m.id ?? i}>{m.content}</li>
          ))}
        </ul>
      }
    >
      <Button
        size="compact"
        variant="ghost"
        leadingIcon={BookmarkCheck}
        aria-label="已更新记忆"
      >
        已更新记忆
      </Button>
    </Tooltip>
  );
}

/** 回答下方统一操作栏：复制 / 重新生成 / 来源 / 记忆 / 变体切换 */
function AnswerToolbar({
  copyText,
  sources,
  memoryItems,
  canAct,
  runActive,
  showRegenerate,
  variants,
  variantIndex,
  onRegenerate,
  onSelectVariant,
  onOpenSources,
}: {
  copyText: string;
  sources: CloudAgentContextSourceItem[];
  memoryItems: TimelineMemoryItem[];
  canAct: boolean;
  runActive: boolean;
  showRegenerate: boolean;
  variants: string[];
  variantIndex: number;
  onRegenerate: () => void;
  onSelectVariant: (runId: string) => void;
  onOpenSources: () => void;
}) {
  const hasLeft =
    Boolean(copyText) ||
    showRegenerate ||
    sources.length > 0 ||
    memoryItems.length > 0;
  const hasRight = variants.length > 1;
  if (!hasLeft && !hasRight) return null;

  return (
    <div className="flex flex-wrap items-center gap-0.5 pt-1.5">
      <div className="flex flex-wrap items-center gap-0.5">
        <CopyButton text={copyText} />
        {showRegenerate && (
          <Tooltip content="重新生成">
            <Button
              size="icon-compact"
              variant="ghost"
              aria-label="重新生成"
              disabled={!canAct}
              onClick={onRegenerate}
            >
              <RefreshCw />
            </Button>
          </Tooltip>
        )}
        <AnswerSourcesTrigger count={sources.length} onClick={onOpenSources} />
        <MemoryChip items={memoryItems} />
      </div>
      {hasLeft && hasRight ? (
        <Separator orientation="vertical" className="mx-1 h-4" />
      ) : null}
      <Pager
        index={variantIndex}
        total={variants.length}
        disabled={runActive}
        onSelect={(i) => {
          const target = variants[i];
          if (target) onSelectVariant(target);
        }}
      />
    </div>
  );
}

function elicitationContent(
  fields: Array<{ id: string; type: string; required?: boolean }>,
  values: Record<string, string>,
): Record<string, unknown> {
  const content: Record<string, unknown> = {};
  for (const f of fields) {
    const raw = values[f.id] ?? "";
    if (f.type === "boolean") {
      content[f.id] = raw === "true";
      continue;
    }
    if ((f.type === "number" || f.type === "integer") && raw !== "") {
      const n = Number(raw);
      if (!Number.isNaN(n)) content[f.id] = n;
      continue;
    }
    if (raw !== "" || f.required) content[f.id] = raw;
  }
  return content;
}

function ElicitationCard({
  item,
  onElicitation,
}: {
  item: Extract<TimelineItem, { kind: "elicitation" }>;
  onElicitation?: (requestId: string, cancelled?: boolean, content?: unknown) => void;
}) {
  const [values, setValues] = useState<Record<string, string>>({});
  const fields = item.fields ?? [];
  return (
    <div className="my-2 space-y-2 rounded-lg border border-border/50 px-3 py-2.5 text-sm">
      <div className="font-medium">
        {item.message || (item.mode === "url" ? "需要打开链接" : "需要补充信息")}
      </div>
      {item.url ? (
        <a
          href={item.url}
          target="_blank"
          rel="noreferrer"
          className="block truncate text-xs text-primary underline"
        >
          {item.url}
        </a>
      ) : null}
      {item.resolved ? (
        <div className="text-xs text-muted-foreground">
          {item.resolved.completed ? "已完成" : item.resolved.cancelled ? "已取消" : "已提交"}
        </div>
      ) : (
        <>
          {fields.map((f) => {
            // A Switch is a whole clickable row; inside a <label> the label's
            // forwarded click would toggle it a second time.
            const FieldWrap = f.type === "boolean" ? "div" : "label";
            return (
            <FieldWrap key={f.id} className="block space-y-1">
              <span className="block text-xs text-muted-foreground">
                {f.title || f.id}
                {f.required ? " *" : ""}
              </span>
              {f.type === "boolean" ? (
                <Switch
                  size="compact"
                  label={f.title || f.id}
                  checked={values[f.id] === "true"}
                  onToggle={() =>
                    setValues((prev) => ({ ...prev, [f.id]: prev[f.id] === "true" ? "false" : "true" }))
                  }
                  className="w-fit p-0 [&>span:last-child]:sr-only"
                />
              ) : f.options && f.options.length > 0 ? (
                <Select
                  size="compact"
                  value={values[f.id] ?? f.options[0] ?? ""}
                  onValueChange={(v) => {
                    if (v) setValues((prev) => ({ ...prev, [f.id]: v }));
                  }}
                >
                  <SelectTrigger className="w-56" />
                  <SelectContent>
                    {f.options.map((v, i) => (
                      <SelectItem key={v} index={i} value={v}>
                        {v}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : (
                <Input
                  type={f.type === "number" || f.type === "integer" ? "number" : "text"}
                  className="max-w-72"
                  value={values[f.id] ?? ""}
                  onChange={(e) => setValues((prev) => ({ ...prev, [f.id]: e.target.value }))}
                />
              )}
            </FieldWrap>
            );
          })}
          <div className="flex flex-wrap gap-1.5">
            <Button
              type="button"
              size="compact"
              variant="primary"
              onClick={() =>
                onElicitation?.(
                  item.requestId,
                  false,
                  fields.length ? elicitationContent(fields, values) : {},
                )
              }
            >
              {fields.length ? "提交" : "继续"}
            </Button>
            <Button
              type="button"
              size="compact"
              variant="ghost"
              onClick={() => onElicitation?.(item.requestId, true)}
            >
              取消
            </Button>
          </div>
        </>
      )}
    </div>
  );
}

/** 把回合条目渲染为块序列：连续思考+工具合并为一组，正文开始后自动收成首条 */
/** Under a reply the Agent refused (stopReason "refusal"). */
function RefusalLine() {
  return <p className="mt-1 text-xs text-muted-foreground">代理拒绝了这条请求，它不会带入下一轮对话。</p>;
}

function renderRunItems(
  items: TimelineItem[],
  opts: {
    liveNoticeIds?: ReadonlySet<string>;
    showStatus: boolean;
    canAct: boolean;
    onUIContinue?: UIContinue;
    readOnly?: boolean;
    onRetry: () => void;
    onOpenFile?: (path: string) => void;
    agentId?: string | null;
    sessionId?: string | null;
    isBotGroup?: boolean;
    botProfiles?: ReadonlyMap<string, BotProfileMeta>;
    isBotMessageExpanded?: (messageId: string) => boolean;
    onExpandBotMessage?: (messageId: string) => void;
    onBotMessageCollapsibleChange?: (
      messageId: string,
      collapsible: boolean,
    ) => void;
    onPermission?: (requestId: string, optionId?: string, cancelled?: boolean) => void;
    onElicitation?: (requestId: string, cancelled?: boolean, content?: unknown) => void;
    onAskUser?: (input: {
      requestId: string;
      cancelled?: boolean;
      selected?: string[];
      text?: string;
    }) => void;
  },
) {
  const blocks: ReactNode[] = [];
  let stepBuf: ActivityStep[] = [];
  const flushSteps = (key: string, autoCollapse: boolean) => {
    if (stepBuf.length === 0) return;
    blocks.push(
      <ToolActivity
        key={key}
        steps={stepBuf}
        autoCollapse={autoCollapse}
        onOpenFile={opts.onOpenFile}
        agentId={opts.agentId}
        sessionId={opts.sessionId}
      />,
    );
    stepBuf = [];
  };

  let lastStatus: Extract<TimelineItem, { kind: "status" }> | null = null;
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const it = items[i]!;
    if (it.kind === "status") {
      if (it.status !== "completed" && it.status !== "cancelled" && it.status !== "failed") {
        lastStatus = it;
      }
      break;
    }
  }

  // 只有时间线末尾仍是 reasoning（尚未进入工具/正文）时才算活动思考
  let activeReasoningSeq: number | null = null;
  let activeReasoningHasContent = false;
  if (opts.showStatus) {
    for (let i = items.length - 1; i >= 0; i -= 1) {
      const it = items[i]!;
      if (
        it.kind === "status" ||
        it.kind === "sources" ||
        it.kind === "memory" ||
        it.kind === "compaction"
      ) {
        continue;
      }
      if (it.kind === "reasoning") {
        activeReasoningSeq = it.seq;
        activeReasoningHasContent = Boolean(it.content.trim());
      }
      break;
    }
  }

  for (const it of items) {
    if (it.kind === "tool") {
      // 成功的 get_file_url 由 SharedFileCards 以附件样式展示，避免工具行重复
      const baseName = it.call.name.replace(/^re_/, "");
      if (
        baseName === "get_file_url" &&
        it.call.status === "done" &&
        !it.call.isError
      ) {
        continue;
      }
      stepBuf.push({ kind: "tool", call: it.call });
      continue;
    }
    if (it.kind === "reasoning") {
      if (!it.content.trim()) continue;
      stepBuf.push({
        kind: "reasoning",
        id: `${it.id}-${it.seq}`,
        content: it.content,
        active: activeReasoningSeq === it.seq,
      });
      continue;
    }
    if (it.kind === "compaction") {
      stepBuf.push({
        kind: "compaction",
        id: `${it.id}-${it.seq}`,
        active: it.active,
        summary: it.summary,
        beforeChars: it.beforeChars,
        afterChars: it.afterChars,
        droppedMessages: it.droppedMessages,
        keptMessages: it.keptMessages,
        source: it.source,
        durationMs: it.durationMs,
        model: it.model,
        phase: it.phase,
        progress: it.progress,
        failed: it.failed,
        provider: it.provider,
        status: it.status,
        error: it.error,
      });
      continue;
    }
    // sources / memory 由 AnswerToolbar 统一展示
    // 压缩中的 status 已由 compaction 步骤表达，避免底部再叠一条
    // ACP usage reports feed the composer's context meter (with its cost line).
    if (it.kind === "status" || it.kind === "sources" || it.kind === "memory" || it.kind === "usage") continue;
    // Agent notices are live information: shown when they arrive, not replayed from history.
    if (it.kind === "notice" && !opts.liveNoticeIds?.has(it.id)) continue;
    // 正文开始 → 收起刚结束的思考/工具组；历史回合一律收
    const collapseSteps =
      (it.kind === "assistant" && Boolean(it.content.trim())) || !opts.showStatus;
    flushSteps(`steps-${it.seq}`, collapseSteps);
    if (it.kind === "user") {
      // 运行中注入（steer）的用户消息：挂在当前回合时间线上的右对齐气泡
      blocks.push(
        <div
          key={`u-${it.id}-${it.seq}`}
          className="mt-1.5 flex w-full flex-col items-end gap-1.5"
        >
          {it.attachments?.length ? (
            <AttachmentChips agentId={opts.agentId} attachments={it.attachments} onOpenFile={opts.onOpenFile} />
          ) : null}
          <div className={USER_BUBBLE_FRAME}><UserMessageBody content={it.content} context={it.context} /></div>
        </div>,
      );
    } else if (it.kind === "bot") {
      const senderProfile =
        (it.senderAgentId
          ? opts.botProfiles?.get(it.senderAgentId)
          : undefined) ??
        (it.botName ? opts.botProfiles?.get(`name:${it.botName}`) : undefined);
      const senderName = senderProfile?.name || it.botName || "Bot";
      blocks.push(
        <div
          key={`bot-${it.id}`}
          data-bot-collapsible-id={it.id}
          className="my-2 flex max-w-[92%] items-start gap-2.5"
        >
          {opts.isBotGroup ? (
            <AgentCharacter
              mood="idle"
              name={senderName}
              color={senderProfile?.color}
              shape={senderProfile?.shape}
              label={senderName}
              className="mt-0.5 size-7"
              svgClassName="size-7"
            />
          ) : null}
          <div className="min-w-0 space-y-1">
            <div className="text-xs text-muted-foreground">{senderName}<span className="ml-2">{it.platform === "zakurabot" ? "Zakura Bot" : it.platform}</span></div>
            <div className="rounded-[12px] rounded-tl-sm bg-muted/50 px-4 py-2.5 text-[14px] leading-6 text-foreground">
              <BotCollapsibleText
                messageId={it.id}
                text={it.content}
                expanded={
                  opts.isBotMessageExpanded
                    ? opts.isBotMessageExpanded(it.id)
                    : false
                }
                defaultLineHeightPx={24}
                onExpand={(mid) => opts.onExpandBotMessage?.(mid)}
                onCollapsibleChange={opts.onBotMessageCollapsibleChange}
              />
            </div>
            {it.attachments?.length ? <AttachmentChips agentId={opts.agentId} attachments={it.attachments} onOpenFile={opts.onOpenFile} /> : null}
          </div>
        </div>,
      );
    } else if (it.kind === "assistant") {
      blocks.push(
        <div
          key={`a-${it.id}-${it.seq}`}
          className="mt-1.5 flex w-full flex-col items-start"
        >
          <GeneratedUIContent content={it.content} final={it.final} messageId={it.id} runId={it.runId} agentId={opts.agentId} sessionId={opts.sessionId} snapshots={it.uiStates} canSubmit={opts.canAct} readOnly={opts.readOnly} onContinue={opts.onUIContinue} />
          {it.refused ? <RefusalLine /> : null}
        </div>,
      );
    } else if (it.kind === "session_message") {
      if (it.text) blocks.push(<div key={it.id} className="my-1 text-sm text-muted-foreground">
        <span className="text-xs">会话间消息</span>
        <p className="whitespace-pre-wrap wrap-anywhere">{it.text}</p>
      </div>);
    } else if (it.kind === "terminal") {
      blocks.push(<details key={`terminal-${it.id}`} className="my-1 w-full min-w-0 text-xs text-muted-foreground">
        <summary className="cursor-pointer">终端输出</summary>
        <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/60 p-3 font-mono text-foreground">{it.content}</pre>
      </details>);
    } else if (it.kind === "notice") {
      blocks.push(
        <p
          key={`notice-${it.id}`}
          role="status"
          title={it.message}
          className={cn(
            "my-0.5 w-full min-w-0 truncate text-xs",
            it.severity === "error" ? "text-destructive" : "text-muted-foreground",
          )}
        >
          {it.message}
        </p>,
      );
    } else if (it.kind === "subagent") {
      blocks.push(<AcpSubagentRow key={`subagent-${it.childSessionId}`} item={it} agentId={opts.readOnly ? null : opts.agentId} sessionId={opts.sessionId} />);
    } else if (it.kind === "project_switch") {
      // Static row: where the conversation moved to another project directory.
      blocks.push(
        <p key={`project-switch-${it.id}`} role="status" className="my-1 w-full min-w-0 text-xs text-muted-foreground wrap-anywhere">
          {it.notice}
        </p>,
      );
    } else if (it.kind === "refusal") {
      blocks.push(<RefusalLine key={`refusal-${it.id}`} />);
    } else if (it.kind === "plan") {
      if (it.content !== undefined) {
        blocks.push(<div key={`plan-${it.id}`} className="my-2 space-y-1 border-l-2 border-border pl-3">
          <ChatMarkdown content={it.content} final fade={false} variant="compact" />
          {it.path && <button type="button" className="break-all text-left text-xs text-muted-foreground hover:underline" onClick={() => opts.onOpenFile?.(it.path!)}>{it.path}</button>}
        </div>);
        continue;
      }
      blocks.push(
        <ol
          key={`plan-${it.id}`}
          className="my-2 space-y-1 rounded-lg px-1 py-1 text-sm"
        >
          {it.entries.map((e, i) => (
            <li key={`${it.id}-${i}`} className="flex gap-2 text-muted-foreground">
              <span className="shrink-0 text-[11px] text-muted-foreground/60">{e.status ?? "pending"}</span>
              <span className="text-foreground">{e.content}</span>
            </li>
          ))}
        </ol>,
      );
    } else if (it.kind === "permission") {
      blocks.push(
        <div
          key={`perm-${it.id}`}
          className="my-2 space-y-2 rounded-lg border border-border/50 px-3 py-2.5 text-sm"
        >
          <div className="font-medium">{it.title || "需要授权"}</div>
          {it.resolved ? (
            <div className="text-xs text-muted-foreground">
              {it.resolved.outcome === "selected" ? "已选择" : "已取消"}
              {it.resolved.optionName || it.resolved.optionId
                ? ` · ${it.resolved.optionName || it.resolved.optionId}`
                : ""}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">旧授权请求已失效，请重新发起任务。</p>
          )}
        </div>,
      );
    } else if (it.kind === "elicitation" && it.source) {
      blocks.push(
        <McpElicitationCard key={`elic-${it.id}`} item={it} agentId={opts.readOnly ? null : opts.agentId} sessionId={opts.sessionId} />,
      );
    } else if (it.kind === "elicitation") {
      blocks.push(
        <ElicitationCard
          key={`elic-${it.id}`}
          item={it}
          onElicitation={opts.onElicitation}
        />,
      );
    } else if (it.kind === "ask_user") {
      blocks.push(
        <AskUserCard
          key={`ask-${it.id}`}
          item={it}
          onResolve={opts.onAskUser}
        />,
      );
    } else if (it.kind === "tool_approval") {
      // Pending approvals live above the composer; resolved ones stay in the audit log.
      continue;
    } else if (it.kind === "error") {
      blocks.push(
        <div
          key={`e-${it.id}`}
          className="flex items-center justify-between gap-3 rounded-lg border border-border bg-card px-3 py-2 text-sm text-destructive"
        >
          <span className="min-w-0 break-words">{it.message}</span>
          {opts.canAct && (
            <Button size="compact" variant="secondary" className="shrink-0" onClick={opts.onRetry}>
              重试
            </Button>
          )}
        </div>,
      );
    }
  }
  flushSteps("steps-tail", !opts.showStatus);

  if (opts.showStatus && lastStatus) {
    const compactingDetail =
      typeof lastStatus.detail === "string" &&
      /压缩上下文/.test(lastStatus.detail);
    // 活动思考行 / 压缩步骤已自带状态，避免底部再叠
    const skipStatus =
      compactingDetail ||
      (lastStatus.status === "thinking" && activeReasoningHasContent);
    if (!skipStatus) {
      blocks.push(
        <div
          key={`s-${lastStatus.id}`}
          className="flex items-center gap-2 py-1 text-[13px] text-muted-foreground/85"
        >
          <span className="running-halo relative flex size-[18px] items-center justify-center">
            <span
              className="size-3 animate-spin rounded-full border-[1.5px] border-current border-t-transparent"
              aria-hidden
            />
          </span>
          <span className="text-shimmer">
            {STATUS_LABEL[lastStatus.status] ?? `${lastStatus.status}…`}
            {lastStatus.status === "tool" && lastStatus.detail ? (
              <span className="font-mono"> {lastStatus.detail}</span>
            ) : null}
          </span>
        </div>,
      );
    }
  }

  if (blocks.length === 0) return null;
  return <div className="flex min-w-0 flex-col gap-0">{blocks}</div>;
}

function turnAssistantText(items: TimelineItem[]): string {
  let text = "";
  for (const it of items) {
    if (it.kind === "assistant" && it.final && it.content) text = it.content;
  }
  return text;
}

function turnMemoryItems(items: TimelineItem[]): TimelineMemoryItem[] {
  const out: TimelineMemoryItem[] = [];
  for (const it of items) {
    if (it.kind === "memory") out.push(...it.items);
  }
  return out;
}

/** 相对整行限宽，避免 break-words 把中文 min-content 收成单字宽。 */
const USER_BUBBLE_FRAME = "w-max max-w-[min(85%,36rem)]";
const USER_BUBBLE_BODY =
  "surface-2 whitespace-pre-wrap break-words rounded-[12px] px-4 py-2.5 text-[15px] leading-7 tracking-[-0.011em] text-foreground";

export function ChatMessages({
  acpTasks,
  turns,
  runActive,
  activeRunId,
  agentId,
  sessionId,
  isBotGroup,
  botProfiles,
  canAct,
  editingMessageId,
  onRegenerate,
  onEditStart,
  onSelectVariant,
  onSelectBranch,
  onOpenFile,
  onPermission,
  onElicitation,
  onAskUser,
  onUIContinue,
  readOnly,
  liveNoticeIds,
  trailingItems,
  isBotMessageExpanded,
  onExpandBotMessage,
  onBotMessageCollapsibleChange,
}: {
  acpTasks?: ReturnType<typeof acpTasksByMessage>;
  turns: ConversationTurn[];
  runActive: boolean;
  activeRunId?: string | null;
  agentId?: string | null;
  sessionId?: string | null;
  isBotGroup?: boolean;
  botProfiles?: ReadonlyMap<string, BotProfileMeta>;
  isBotMessageExpanded?: (messageId: string) => boolean;
  onExpandBotMessage?: (messageId: string) => void;
  onBotMessageCollapsibleChange?: (
    messageId: string,
    collapsible: boolean,
  ) => void;
  canAct: boolean;
  onUIContinue?: UIContinue;
  readOnly?: boolean;
  /** Agent notices that arrived live in this view (history never replays them). */
  liveNoticeIds?: ReadonlySet<string>;
  /** Background messages and interactive requests without a run. */
  trailingItems?: TimelineItem[];
  /** 正在下方 Composer 编辑的消息 id */
  editingMessageId?: string | null;
  onRegenerate: (messageId: string) => void;
  /** 召回 Composer 编辑（复用附件/换行等完整能力） */
  onEditStart: (
    messageId: string,
    parentKey: string,
    content: string,
    attachments: CloudAgentAttachment[],
  ) => void;
  onSelectVariant: (messageId: string, runId: string) => void;
  onSelectBranch: (parentKey: string, messageId: string) => void;
  onOpenFile?: (path: string) => void;
  onPermission?: (requestId: string, optionId?: string, cancelled?: boolean) => void;
  onElicitation?: (requestId: string, cancelled?: boolean, content?: unknown) => void;
  onAskUser?: (input: {
    requestId: string;
    cancelled?: boolean;
    selected?: string[];
    text?: string;
  }) => void;
}) {
  const viewerId = useMeOptional()?.user?.id;
  const [sourcesFor, setSourcesFor] = useState<{
    messageId: string;
    items: CloudAgentContextSourceItem[];
  } | null>(null);
  const sourcesOpen = sourcesFor != null;
  const activeSources = useMemo(() => sourcesFor?.items ?? [], [sourcesFor]);

  if (turns.length === 0 && !trailingItems?.length) return null;

  const between = placeRunlessItems(turns, trailingItems ?? []);
  function renderBetween(index: number) {
    const items = between[index];
    if (!items?.length) return null;
    return renderRunItems(items, {
      showStatus: false, canAct, onRetry: () => {}, onOpenFile, agentId, sessionId, isBotGroup,
      botProfiles, onPermission, onElicitation, onAskUser, onUIContinue, readOnly, liveNoticeIds,
    });
  }

  return (
    <>
      <div className="mx-auto flex w-full max-w-5xl flex-col gap-7 px-3 py-5 md:px-5 md:py-7">
        {turns.map((turn, ti) => {
          const isLast = ti === turns.length - 1;
          // 锚点用户消息单独渲染；运行中注入（steer）的用户消息保留在 runItems 里按序展示
          const runItems = turn.items.filter(
            (it) => !(it.kind === "user" && it.id === turn.message.id),
          );
          const userItem = turn.items.find(
            (it) => it.kind === "user" && it.id === turn.message.id,
          );
          const attachments =
            userItem?.kind === "user" ? (userItem.attachments ?? []) : [];
          const turnRunning = runActive && turn.activeRunId === activeRunId;
          const editing = editingMessageId === turn.message.id;
          const sources = collectTurnSources(runItems);
          const sharedFiles = collectTurnSharedFiles(runItems);
          const copyText = turnAssistantText(runItems);
          const memoryItems = turnMemoryItems(runItems);
          const renderedRun = renderRunItems(runItems, {
            showStatus: turnRunning,
            canAct,
            onRetry: () => onRegenerate(turn.message.id),
            onOpenFile,
            agentId,
            sessionId,
            isBotGroup,
            botProfiles,
            isBotMessageExpanded,
            onExpandBotMessage,
            onBotMessageCollapsibleChange,
            onPermission,
            onElicitation,
            onAskUser,
            onUIContinue,
            readOnly,
            liveNoticeIds,
          });
          const showActions =
            !turnRunning &&
            (Boolean(copyText) ||
              sources.length > 0 ||
              memoryItems.length > 0 ||
              turn.variants.length > 1 ||
              (isLast && canAct));

          return (
            <div
              key={turn.message.id}
              id={`turn-${turn.message.id}`}
              data-turn-seq={turn.message.seq}
              className="relative grid grid-cols-[minmax(0,1fr)_min(100%,45.5rem)_minmax(0,1fr)] gap-y-3 [&>*]:col-start-2 [&>[data-tool-activity]]:col-span-full"
              style={{ contentVisibility: "auto", containIntrinsicSize: "auto 200px" }}
            >
              {renderBetween(ti)}
              {turn.message.continue ? null : (
                <div
                  className={cn(
                    "group flex w-full flex-col items-end gap-1.5",
                    editing && "opacity-70",
                  )}
                >
                  {editing ? (
                    <div className="flex items-center gap-1.5 px-1 text-xs text-muted-foreground">
                      <Pencil className="size-3 shrink-0" />
                      正在下方输入框编辑
                    </div>
                  ) : null}
                  <AttachmentChips agentId={agentId} attachments={attachments} onOpenFile={onOpenFile} />
                  <div className="flex w-full items-end justify-end gap-1.5">
                    {editing ? null : (
                    <div className="mb-0.5 flex items-center gap-0.5 max-md:opacity-70 md:translate-x-1.5 md:opacity-0 md:transition-[opacity,transform] md:duration-200 md:ease-fluid md:group-hover:translate-x-0 md:group-hover:opacity-100 md:focus-within:translate-x-0 md:focus-within:opacity-100">
                      <CopyButton text={turn.message.content} />
                      <Tooltip content="编辑">
                        <Button
                          size="icon-compact"
                          variant="ghost"
                          aria-label="编辑"
                          disabled={!canAct || runActive}
                          onClick={() =>
                            onEditStart(
                              turn.message.id,
                              turn.message.parentKey,
                              turn.message.content,
                              attachments,
                            )
                          }
                        >
                          <Pencil />
                        </Button>
                      </Tooltip>
                    </div>
                    )}
                    <div className={USER_BUBBLE_FRAME}>
                      <UserMessageBody content={turn.message.content} context={userItem?.kind === "user" ? userItem.context : undefined} />
                    </div>
                      {viewerId && turn.message.userId && turn.message.userId !== viewerId ? (
                        <Tooltip content={turn.message.userName || "成员"}>
                          <button
                            type="button"
                            className="shrink-0 self-end rounded-full"
                            aria-label={turn.message.userName || "发送者"}
                          >
                            <UserAvatar
                              userId={turn.message.userId}
                              name={turn.message.userName}
                              size="sm"
                              className="size-4"
                            />
                          </button>
                        </Tooltip>
                      ) : null}
                  </div>
                  <AcpTaskRecords tasks={acpTasks?.get(turn.message.id)} agentId={canAct && !readOnly ? agentId : null} />
                  {turn.siblings.length > 1 && (
                    <Pager
                      index={turn.siblingIndex}
                      total={turn.siblings.length}
                      disabled={runActive}
                      onSelect={(i) => {
                        const target = turn.siblings[i];
                        if (target) onSelectBranch(turn.message.parentKey, target);
                      }}
                    />
                  )}
                </div>
              )}

              {renderedRun ? (
                turn.variants.length > 1 ? (
                  <div
                    key={`variant:${turn.variantIndex}`}
                    className="min-w-0"
                  >
                    {renderedRun}
                  </div>
                ) : (
                  renderedRun
                )
              ) : null}

              {sharedFiles.length > 0 && (
                <SharedFileCards files={sharedFiles} onOpenFile={onOpenFile} />
              )}

              {showActions && (
                <AnswerToolbar
                  copyText={copyText}
                  sources={sources}
                  memoryItems={memoryItems}
                  canAct={canAct}
                  runActive={runActive}
                  showRegenerate={canAct && !turnRunning && !turn.message.continue}
                  variants={turn.variants}
                  variantIndex={turn.variantIndex}
                  onRegenerate={() => onRegenerate(turn.message.id)}
                  onSelectVariant={(runId) => onSelectVariant(turn.message.id, runId)}
                  onOpenSources={() => setSourcesFor({ messageId: turn.message.id, items: sources })}
                />
              )}
            </div>
          );
        })}
        {between[turns.length]?.length ? (
          <div className="relative grid grid-cols-[minmax(0,1fr)_min(100%,45.5rem)_minmax(0,1fr)] [&>*]:col-start-2">
            {renderBetween(turns.length)}
          </div>
        ) : null}
      </div>

      <AnswerSourcesSheet
        open={sourcesOpen}
        onOpenChange={(open) => {
          if (!open) setSourcesFor(null);
        }}
        items={activeSources}
        onOpenFile={onOpenFile}
      />
    </>
  );
}
