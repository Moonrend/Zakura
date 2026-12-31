"use client";

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type DragEvent,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";
import Link from "next/link";
import {
  ArrowRight,
  ArrowUp,
  File as FileIcon,
  Play,
  Square,
  Upload,
  X,
} from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { ZAKURA_RUNTIME_ID, type ComposerSkillOption, type ComposerToolGroup } from "@zakura/shared";

import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/tooltip";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import type { IconComponentProps } from "@/lib/icon-context";
import { computeComposerMaxHeight } from "@/lib/visual-viewport";
import type { CloudAgentAttachment } from "@/lib/cloud-agent";
import { formatSize } from "@/lib/agent-fs";
import {
  ModelRouteSelector,
  type ModelRouteSelectorItem,
} from "@/components/models/model-route-selector";
import { ContextWindowButton, type ContextWindowInfo } from "./context-window";
import type { AcpSpeed } from "./chat-helpers";
import {
  ComposerPlusMenu,
  SkillRequestChip,
  type ComposerSlashCommand,
} from "./composer-plus-menu";
import { SessionContextBar } from "./session-context-bar";
import { SlashCommandPicker } from "./slash-command-picker";
import {
  applyComposerSlash,
  filterComposerSlashItems,
  parseComposerSlash,
  type ComposerSlashItem,
} from "@/lib/composer-slash";

/** 约 8 行后转为内部滚动 */
const MAX_TEXTAREA_HEIGHT = 208;

/** textarea 与远程 caret 镜像共用，避免换行/字号对不齐 */
const COMPOSER_FIELD_CLASS =
  "box-border px-4 pt-3.5 pb-1 font-sans text-base leading-[1.5] whitespace-pre-wrap md:text-[15px]";

function FilledPlay({ className, ...props }: IconComponentProps) {
  return <Play {...props} className={cn("fill-current", className)} />;
}

/** 粘贴文本超过此阈值时改为附件，避免把大段内容塞进输入框 */
const PASTE_AS_FILE_CHARS = 2000;
const PASTE_AS_FILE_LINES = 40;

function shouldPasteAsFile(text: string): boolean {
  if (text.length >= PASTE_AS_FILE_CHARS) return true;
  let lines = 1;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10) {
      lines += 1;
      if (lines > PASTE_AS_FILE_LINES) return true;
    }
  }
  return false;
}

function pasteTextFile(text: string): File {
  const stamp = new Date()
    .toISOString()
    .replace(/[-:TZ.]/g, "")
    .slice(0, 14);
  return new File([text], `paste-${stamp}.txt`, { type: "text/plain" });
}

export type ComposerModelItem = ModelRouteSelectorItem;

export type ComposerReasoningValue = "default" | "off" | (string & {});

export type ComposerRemoteFlash = Partial<
  Record<
    "model" | "reasoning" | "runtime" | "project" | "extras" | "acpMode" | "acpModel" | "acpReasoning",
    number
  >
>;

function RemoteNudge({
  token,
  className,
  children,
}: {
  token?: number;
  className?: string;
  children: ReactNode;
}) {
  return (
    <span data-nudge={token || undefined} className={cn("inline-flex overflow-hidden", className)}>
      {children}
    </span>
  );
}

const REASONING_LABELS: Record<string, string> = {
  minimal: "Minimal",
  low: "Low",
  medium: "Medium",
  high: "High",
  xhigh: "X-High",
  max: "Max",
};

function reasoningLabel(value: string): string {
  const normalized = value.toLowerCase();
  return (
    REASONING_LABELS[normalized] ??
    value
      .split(/[-_\s]+/)
      .filter(Boolean)
      .map((part) => part.slice(0, 1).toUpperCase() + part.slice(1))
      .join(" ")
  );
}

export function reasoningItemsFromLevels(
  levels?: readonly string[],
): Array<{ value: ComposerReasoningValue; label: string }> {
  if (!levels) return [{ value: "default", label: "默认" }];
  const items: Array<{ value: ComposerReasoningValue; label: string }> = [
    { value: "default", label: "默认" },
  ];
  const seen = new Set<string>(["default"]);
  for (const raw of levels) {
    const value = String(raw).trim();
    if (!value) continue;
    const normalized = value.toLowerCase();
    if (normalized === "none") {
      if (!seen.has("off")) {
        items.push({ value: "off", label: "关闭" });
        seen.add("off");
      }
      continue;
    }
    if (seen.has(normalized)) continue;
    items.push({ value: value as ComposerReasoningValue, label: reasoningLabel(value) });
    seen.add(normalized);
  }
  return items;
}

/** 待发送附件的本地预览地址（图片缩略图），key 为工作区路径 */
export type AttachmentPreviews = Record<string, string>;

/** 上传中的文件；progress 为 0–1 */
export type PendingUpload = {
  id: string;
  name: string;
  size: number;
  progress: number;
};

function AttachmentChip({
  attachment,
  preview,
  onRemove,
}: {
  attachment: CloudAgentAttachment;
  preview?: string;
  onRemove: () => void;
}) {
  const isImage = attachment.kind === "image" && preview;
  return (
    <span
      title={attachment.path}
      className={cn(
        "group/chip relative flex items-center gap-2 rounded-lg py-1 pr-1 pl-1",
        "transition-colors duration-200 ease-fluid hover:bg-muted/50",
      )}
    >
      <span className="flex size-7 shrink-0 items-center justify-center overflow-hidden rounded-md">
        {isImage ? (
          /* eslint-disable-next-line @next/next/no-img-element */
          <img src={preview} alt="" className="size-full object-cover" />
        ) : (
          <FileIcon className="size-3.5 text-muted-foreground" />
        )}
      </span>
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="max-w-40 truncate text-xs text-foreground">{attachment.name}</span>
        {attachment.size > 0 ? (
          <span className="text-[10px] tabular-nums text-muted-foreground">
            {formatSize(attachment.size)}
          </span>
        ) : null}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="icon-compact"
        aria-label={`移除 ${attachment.name}`}
        onClick={onRemove}
      >
        <X />
      </Button>
    </span>
  );
}

/** 上传中的片：进度以底色从左往右填过去，可中途取消 */
function UploadingChip({
  upload,
  onCancel,
}: {
  upload: PendingUpload;
  onCancel: () => void;
}) {
  const percent = Math.round(Math.min(1, Math.max(0, upload.progress)) * 100);
  return (
    <span
      title={upload.name}
      className="relative flex items-center gap-2 overflow-hidden rounded-lg py-1 pr-1 pl-1"
    >
      <span
        aria-hidden
        className="absolute inset-y-0 left-0 bg-muted/70 transition-[width] duration-200 ease-fluid"
        style={{ width: `${percent}%` }}
      />
      <span className="relative flex size-7 shrink-0 items-center justify-center rounded-md">
        <Upload className="size-3.5 text-muted-foreground" />
      </span>
      <span className="relative flex min-w-0 flex-col leading-tight">
        <span className="max-w-40 truncate text-xs text-foreground">{upload.name}</span>
        <span className="text-[10px] tabular-nums text-muted-foreground">
          {percent}% · {formatSize(upload.size)}
        </span>
      </span>
      <Button
        type="button"
        variant="ghost"
        size="icon-compact"
        aria-label={`取消上传 ${upload.name}`}
        onClick={onCancel}
      >
        <X />
      </Button>
    </span>
  );
}

export function Composer({
  value,
  onValueChange,
  onSend,
  onStop,
  textareaRef,
  routeReady,
  switching,
  preparing,
  sending,
  runActive,
  /** 运行中发送按钮的提示（注入 / 排队） */
  runSendHint,
  attachments,
  attachmentPreviews,
  uploads,
  canAttach,
  attachHint,
  onAttachFiles,
  onRemoveAttachment,
  onCancelUpload,
  skills,
  selectedSkills,
  onToggleSkill,
  toolGroups,
  disabledGroupIds,
  onToggleGroup,
  runtimes,
  runtimeId,
  runtimeDisabled,
  runtimeLoading,
  runtimeDisabledHint,
  onRuntimeChange,
  projects,
  project,
  onProjectChange,
  isNewSession,
  models,
  modelControlsHeld = false,
  modelPickerOpen,
  onModelPickerOpenChange,
  model,
  modelRouteId,
  onModelSelection,
  reasoning,
  reasoningItems,
  onReasoningChange,
  acpModes,
  onAcpModeChange,
  acpCommands,
  acpModels,
  onAcpModelChange,
  acpReasoning,
  onAcpReasoningChange,
  acpControlPending,
  acpSpeed,
  onAcpSpeedChange,
  acpPicksDeferred = false,
  hideZakuraModel,
  contextWindow,
  contextWindowOpen,
  compactingContext,
  onContextWindowOpenChange,
  onCompactContext,
  queueSlot,
  computerSlot,
  runtimeNotice,
  sendBlocked = false,
  projectDisabledHint = null,
  canRecallQueued,
  onRecallQueued,
  editing,
  onCancelEdit,
  showContinue,
  onContinue,
  keyboardOpen = false,
  viewportHeight = null,
  className,
  remoteFlash,
}: {
  value: string;
  onValueChange: (value: string) => void;
  onSend: () => void;
  onStop: () => void;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  /** 是否已配置 chat 模型路由 */
  routeReady: boolean;
  switching?: boolean;
  preparing?: boolean;
  sending: boolean;
  runActive: boolean;
  /** 运行中且有内容时，发送按钮的 tooltip */
  runSendHint?: string;
  attachments: CloudAgentAttachment[];
  attachmentPreviews: AttachmentPreviews;
  uploads: PendingUpload[];
  canAttach: boolean;
  attachHint: string;
  onAttachFiles: (files: File[]) => void;
  onRemoveAttachment: (path: string) => void;
  onCancelUpload: (id: string) => void;
  skills: ComposerSkillOption[];
  selectedSkills: string[];
  onToggleSkill: (name: string) => void;
  toolGroups: ComposerToolGroup[];
  disabledGroupIds: string[];
  onToggleGroup: (id: string) => void;
  runtimes?: Array<{ id: string; label: string }>;
  runtimeId?: string;
  runtimeDisabled?: boolean;
  runtimeLoading?: boolean;
  runtimeDisabledHint?: string;
  onRuntimeChange?: (id: string) => void;
  projects?: string[];
  project?: string | null;
  onProjectChange?: (project: string | null) => void;
  isNewSession?: boolean;
  models: ComposerModelItem[];
  /** The model controls show the previous Agent's state while the new config loads. */
  modelControlsHeld?: boolean;
  /** Controlled open state of the model picker (opened from the resource notice). */
  modelPickerOpen?: boolean;
  onModelPickerOpenChange?: (open: boolean) => void;
  model: string;
  modelRouteId?: string | null;
  onModelSelection: (value: string | null, routeId: string | null) => void;
  reasoning: ComposerReasoningValue;
  reasoningItems: Array<{ value: ComposerReasoningValue; label: string }>;
  onReasoningChange: (value: ComposerReasoningValue) => void;
  acpModes?: { currentId?: string; available: Array<{ id: string; name: string }> };
  onAcpModeChange?: (modeId: string) => void;
  acpCommands?: ComposerSlashCommand[];
  acpModels?: { currentId?: string; available: Array<{ id: string; name: string }> };
  onAcpModelChange?: (modelId: string) => void;
  acpReasoning?: { current?: string; available: Array<{ id: string; name: string }> };
  onAcpReasoningChange?: (value: string) => void;
  acpControlPending?: "mode" | "model" | "reasoning" | "speed" | null;
  /** The Agent's speed option: a 快速 toggle or a menu. */
  acpSpeed?: AcpSpeed;
  onAcpSpeedChange?: (value: string | boolean) => void;
  /** Picks are remembered and applied once the runtime is ready: keep the controls usable while it starts. */
  acpPicksDeferred?: boolean;
  hideZakuraModel?: boolean;
  contextWindow: ContextWindowInfo;
  contextWindowOpen: boolean;
  compactingContext: boolean;
  onContextWindowOpenChange: (open: boolean) => void;
  onCompactContext: () => void;
  /** 贴在输入卡片上方的排队列表 */
  queueSlot?: ReactNode;
  /** 底部工具栏中的电脑选择 */
  computerSlot?: ReactNode;
  /** A line next to the runtime selector (a failed Agent preparation and its one action). */
  runtimeNotice?: ReactNode;
  /** Sending is not possible right now (the chosen runtime isn't prepared). */
  sendBlocked?: boolean;
  /** The project control is locked (an ACP Agent is mid-turn), with the reason as its tooltip. */
  projectDisabledHint?: string | null;
  /** 输入框为空时按 ↑ 可把最近排队的消息召回编辑（Codex edit_queued_message） */
  canRecallQueued?: boolean;
  onRecallQueued?: () => void;
  /** 编辑已发送消息：内容在 Composer 里改，发送后成兄弟分支 */
  editing?: boolean;
  onCancelEdit?: () => void;
  /** 上次 Run 中途停止：在输入卡片左上角显示「继续」chip */
  showContinue?: boolean;
  onContinue?: () => void;
  /** 移动端虚拟键盘当前是否展开 */
  keyboardOpen?: boolean;
  /** 当前可用视觉视口高度（px），用于键盘弹出时按比例限制输入框最大高度 */
  viewportHeight?: number | null;
  className?: string;
  remoteFlash?: ComposerRemoteFlash;
}) {
  const fileInputRef = useRef<HTMLInputElement>(null);
  /** 输入法组字期间的回车属于「选词」，不能当发送 */
  const composingRef = useRef(false);
  const dragDepthRef = useRef(0);
  const [dragging, setDragging] = useState(false);
  const [focused, setFocused] = useState(false);
  const [slashIndex, setSlashIndex] = useState(0);
  const [slashDismissed, setSlashDismissed] = useState(false);

  const isAcpRuntime = Boolean(runtimeId && runtimeId !== ZAKURA_RUNTIME_ID);
  const slashDraft = parseComposerSlash(value);
  const slashItems = useMemo<ComposerSlashItem[]>(() => {
    const commands: ComposerSlashItem[] = (acpCommands ?? []).map((c) => ({
      id: `cmd:${c.name}`,
      name: c.name,
      description: c.description,
      input: c.input,
      kind: "command",
    }));
    const skillItems: ComposerSlashItem[] = isAcpRuntime
      ? []
      : skills.map((s) => ({
          id: `skill:${s.name}`,
          name: s.name,
          description: s.description || s.title,
          kind: "skill",
        }));
    return filterComposerSlashItems([...commands, ...skillItems], slashDraft?.query ?? "");
  }, [acpCommands, isAcpRuntime, skills, slashDraft?.query]);
  const slashOpen = Boolean(slashDraft) && !slashDismissed && (slashItems.length > 0 || Boolean(slashDraft?.query));

  useEffect(() => {
    setSlashDismissed(false);
    setSlashIndex(0);
  }, [slashDraft?.query, slashDraft?.from]);

  useEffect(() => {
    if (slashIndex >= slashItems.length) setSlashIndex(0);
  }, [slashIndex, slashItems.length]);

  function applySlashItem(item: ComposerSlashItem) {
    const draft = parseComposerSlash(value);
    if (!draft) return;
    if (item.kind === "skill") {
      onToggleSkill(item.name);
      onValueChange(value.slice(0, draft.from) + value.slice(draft.to));
    } else {
      onValueChange(applyComposerSlash(value, draft, item.name, item.input !== null));
    }
    setSlashDismissed(true);
    requestAnimationFrame(() => textareaRef.current?.focus());
  }

  const uploading = uploads.length > 0;
  // 不因 sending 禁用：首条 POST 进行中也可把下一句入队
  const canSend =
    !switching && !preparing && !sendBlocked && routeReady && !uploading && (value.trim().length > 0 || attachments.length > 0);

  const maxTextareaHeight = useMemo(
    () => computeComposerMaxHeight(viewportHeight, keyboardOpen, MAX_TEXTAREA_HEIGHT),
    [viewportHeight, keyboardOpen],
  );

  /**
   * 自动高度。不依赖 CSS `field-sizing: content`（Firefox / Safari 尚未支持），
   * 统一用测量法，超过上限转内部滚动。
   */
  const resize = useCallback(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    const next = Math.min(el.scrollHeight, maxTextareaHeight);
    el.style.height = `${next}px`;
    el.style.overflowY = el.scrollHeight > maxTextareaHeight ? "auto" : "hidden";
  }, [textareaRef, maxTextareaHeight]);

  useLayoutEffect(() => {
    resize();
  }, [value, attachments.length, maxTextareaHeight, resize]);

  // 容器宽度变化（收展侧栏、旋屏）会改变换行，需要重新测量。
  // 只在宽度真的变了时才重算：容器高度本就随输入框变化，否则会自己触发自己。
  useEffect(() => {
    const parent = textareaRef.current?.parentElement;
    if (!parent || typeof ResizeObserver === "undefined") return;
    let lastWidth = parent.clientWidth;
    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width ?? lastWidth;
      if (Math.abs(width - lastWidth) < 1) return;
      lastWidth = width;
      resize();
    });
    observer.observe(parent);
    return () => observer.disconnect();
  }, [resize, textareaRef]);

  /** 运行中有内容时改为「入队」；无内容时仍是停止 */
  const showStop = !switching && runActive && !canSend;
  // While the runtime starts, picks are remembered and applied once it's ready.
  const acpControlsDisabled = acpPicksDeferred
    ? Boolean(runActive || sending || acpControlPending)
    : Boolean(runtimeLoading || runActive || sending || acpControlPending);

  function handleKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (slashOpen) {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        setSlashIndex((i) => (slashItems.length ? (i + 1) % slashItems.length : 0));
        return;
      }
      if (e.key === "ArrowUp") {
        e.preventDefault();
        setSlashIndex((i) =>
          slashItems.length ? (i - 1 + slashItems.length) % slashItems.length : 0,
        );
        return;
      }
      if (e.key === "Tab") {
        const item = slashItems[slashIndex];
        if (item) {
          e.preventDefault();
          applySlashItem(item);
        }
        return;
      }
      if (e.key === "Enter" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const item = slashItems[slashIndex];
        if (item) {
          e.preventDefault();
          applySlashItem(item);
          return;
        }
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setSlashDismissed(true);
        return;
      }
    }
    if (e.key === "Escape") {
      if (editing) {
        e.preventDefault();
        onCancelEdit?.();
        return;
      }
      e.currentTarget.blur();
      return;
    }
    // 中日韩输入法组字中：按键（候选导航/回车选词）都交给输入法
    if (composingRef.current || e.nativeEvent.isComposing || e.keyCode === 229) return;
    // 空输入框按 ↑：把最近排队的消息召回输入框编辑（不与光标移动冲突）
    if (
      e.key === "ArrowUp" &&
      canRecallQueued &&
      !editing &&
      value === "" &&
      !e.shiftKey &&
      !e.altKey &&
      !e.ctrlKey &&
      !e.metaKey
    ) {
      e.preventDefault();
      onRecallQueued?.();
      return;
    }
    if (e.key !== "Enter") return;
    // Ctrl/⌘+Enter：始终发送（与换行、系统快捷键不冲突）
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault();
      if (canSend) onSend();
      return;
    }
    if (e.shiftKey || e.altKey) return; // 换行
    e.preventDefault();
    // 运行中也可发送：服务端入队，当前回合结束后按序发出
    if (canSend) onSend();
  }

  function handlePaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    const files = Array.from(e.clipboardData?.files ?? []);
    if (files.length > 0) {
      // 即使当前不能上传也要拦下来，交给上层给出「未开启电脑环境」的提示
      e.preventDefault();
      onAttachFiles(files);
      return;
    }
    if (!canAttach) return;
    const text = e.clipboardData?.getData("text/plain") ?? "";
    if (!shouldPasteAsFile(text)) return;
    e.preventDefault();
    onAttachFiles([pasteTextFile(text)]);
  }

  function hasFiles(e: DragEvent): boolean {
    return Array.from(e.dataTransfer?.types ?? []).includes("Files");
  }

  function handleDragEnter(e: DragEvent<HTMLDivElement>) {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    setDragging(true);
  }

  function handleDragLeave(e: DragEvent<HTMLDivElement>) {
    if (!dragging) return;
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setDragging(false);
  }

  function handleDrop(e: DragEvent<HTMLDivElement>) {
    if (!hasFiles(e)) return;
    // 不拦截的话浏览器会直接打开被拖入的文件，当前页面连同草稿一起丢失
    e.preventDefault();
    dragDepthRef.current = 0;
    setDragging(false);
    const files = Array.from(e.dataTransfer.files);
    if (files.length > 0) onAttachFiles(files);
  }

  const showRuntime = isAcpRuntime || runtimeLoading || (runtimes?.length ?? 0) > 1;
  const showContext = Boolean(runtimes?.length && onRuntimeChange && (showRuntime || project || projects?.length));
  const showAttachmentRow = attachments.length > 0 || uploading || selectedSkills.length > 0;

  return (
    <div className={cn("mx-auto w-full max-w-3xl", className)}>
      <div className="flex flex-col">
        {/* 排队区：输入卡片上方 */}
        {queueSlot}

        <div className="relative">
        {showContinue && !editing ? (
          <div className="absolute top-0 left-0 z-20 -translate-y-[calc(100%+0.375rem)]">
            <Button
              type="button"
              variant="tertiary"
              size="compact"
              leadingIcon={FilledPlay}
              disabled={switching || !routeReady}
              onClick={() => onContinue?.()}
              className="bg-background"
            >
              继续
            </Button>
          </div>
        ) : null}

        <div className="rounded-[6px]">
        <div className="relative">
        <AnimatePresence>
          {slashOpen ? (
            <motion.div
              key="slash-command-picker"
              initial={{ opacity: 0, y: 6, scale: 0.97 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{
                opacity: 0,
                y: 4,
                scale: 0.97,
                transition: { duration: 0.14, ease: [0.32, 0.72, 0, 1] },
              }}
              transition={{
                type: "spring",
                stiffness: 520,
                damping: 36,
                mass: 0.7,
              }}
              style={{ transformOrigin: "bottom left" }}
              className="absolute inset-x-0 bottom-full z-30 mb-1.5"
            >
              <SlashCommandPicker
                items={slashItems}
                activeIndex={slashIndex}
                onHover={setSlashIndex}
                onSelect={applySlashItem}
              />
            </motion.div>
          ) : null}
        </AnimatePresence>

        <div
          onDragEnter={handleDragEnter}
          onDragOver={(e) => {
            if (hasFiles(e)) e.preventDefault();
          }}
          onDragLeave={handleDragLeave}
          onDrop={handleDrop}
          className={cn(
            "relative z-10 overflow-hidden rounded-[12px] border bg-card",
            "transition-colors duration-200 ease-fluid",
            focused || editing || dragging ? "border-foreground/30" : "border-border",
          )}
        >
        {/* 顶部内置横向无限滚动加载条 */}
        <AnimatePresence>
          {runtimeLoading ? (
            <motion.div
              key="composer-indeterminate-bar"
              role="progressbar"
              aria-busy="true"
              aria-label={
                acpControlPending === "model"
                  ? "正在切换模型"
                  : acpControlPending === "mode"
                    ? "正在切换模式"
                    : acpControlPending === "reasoning"
                      ? "正在更新思考强度"
                      : "Agent 正在启动"
              }
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
              className="pointer-events-none absolute inset-x-0 top-0 z-20 h-[2px] overflow-hidden bg-foreground/[0.07]"
            >
              <span className="composer-indeterminate-primary absolute inset-y-0 left-0 w-2/3 rounded-full bg-gradient-to-r from-transparent via-foreground/65 to-transparent" />
              <span className="composer-indeterminate-secondary absolute inset-y-0 left-0 w-1/2 rounded-full bg-gradient-to-r from-transparent via-foreground/45 to-transparent" />
            </motion.div>
          ) : null}
        </AnimatePresence>
        {/* 拖放覆盖层 */}
        <AnimatePresence>
          {dragging ? (
            <motion.div
              key="composer-drag-overlay"
              initial={{ opacity: 0, scale: 0.985 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.985 }}
              transition={{ duration: 0.15, ease: [0.32, 0.72, 0, 1] }}
              className="absolute inset-0 z-20 flex items-center justify-center gap-2 rounded-[inherit] border border-dashed border-foreground/30 bg-background/95 text-sm text-foreground"
            >
              <Upload className="size-4" />
              {canAttach ? "松开即可上传到工作区" : "该 Agent 未开启电脑环境"}
            </motion.div>
          ) : null}
        </AnimatePresence>

        <AnimatePresence initial={false}>
          {editing ? (
            <motion.div
              key="composer-edit-banner"
              initial={{ height: 0, opacity: 0 }}
              animate={{ height: "auto", opacity: 1 }}
              exit={{ height: 0, opacity: 0 }}
              transition={{ duration: 0.2, ease: [0.32, 0.72, 0, 1] }}
              className="overflow-hidden"
            >
              <div className="flex items-center justify-between gap-2 border-b border-border/60 px-3 py-2">
                <span className="text-xs text-muted-foreground">
                  编辑消息 · 发送后成为新分支
                </span>
                <Button
                  type="button"
                  size="compact"
                  variant="ghost"
                  shortcut="Esc"
                  onClick={() => onCancelEdit?.()}
                >
                  取消
                </Button>
              </div>
            </motion.div>
          ) : !routeReady ? (
            <motion.div
              key="composer-no-route-banner"
              initial={{ height: 0, opacity: 0 }}
              animate={{ height: "auto", opacity: 1 }}
              exit={{ height: 0, opacity: 0 }}
              transition={{ duration: 0.2, ease: [0.32, 0.72, 0, 1] }}
              className="overflow-hidden"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 px-3 py-2">
                <span className="text-xs text-muted-foreground">
                  尚未连接模型
                </span>
                <Button
                  size="compact"
                  variant="ghost"
                  trailingIcon={ArrowRight}
                  render={<Link href="/dashboard/models/upstreams" />}
                  className="text-foreground"
                >
                  连接模型
                </Button>
              </div>
            </motion.div>
          ) : null}
        </AnimatePresence>

        {/* 待发送附件 */}
        <div className="disclosure" data-open={showAttachmentRow ? "" : undefined}>
          <div className="disclosure-inner">
            <div className="flex flex-wrap gap-1.5 px-3 pt-3">
              {selectedSkills.map((name) => {
                const skill = skills.find((s) => s.name === name);
                return (
                  <SkillRequestChip
                    key={name}
                    name={name}
                    title={skill?.title}
                    onRemove={() => onToggleSkill(name)}
                  />
                );
              })}
              {attachments.map((a) => (
                <AttachmentChip
                  key={a.path}
                  attachment={a}
                  preview={attachmentPreviews[a.path]}
                  onRemove={() => onRemoveAttachment(a.path)}
                />
              ))}
              {uploads.map((u) => (
                <UploadingChip key={u.id} upload={u} onCancel={() => onCancelUpload(u.id)} />
              ))}
            </div>
          </div>
        </div>

        <div className="relative">
        <textarea
          ref={textareaRef}
          aria-label={editing ? "编辑消息" : "消息"}
          value={value}
          rows={1}
          /* 发送中不禁用输入框：禁用会抢走焦点，且用户常要接着敲下一句 */
          disabled={!switching && !routeReady}
          placeholder={
            switching ? "可先编辑，加载完成后发送…"
              : preparing ? "正在准备，可先编辑…"
              : !routeReady
              ? undefined
              : editing
                ? "编辑消息…"
                : runActive
                  ? "补充消息…"
                  : isNewSession
                    ? "输入消息"
                    : "发送消息…"
          }
          onChange={(e) => onValueChange(e.target.value)}
          onKeyDown={handleKeyDown}
          onPaste={handlePaste}
          onCompositionStart={() => {
            composingRef.current = true;
          }}
          onCompositionEnd={() => {
            composingRef.current = false;
          }}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          style={{ maxHeight: `${maxTextareaHeight}px` }}
          className={cn(
            "block w-full resize-none bg-transparent outline-none",
            COMPOSER_FIELD_CLASS,
            keyboardOpen ? "min-h-11 pt-2.5" : "min-h-16",
            "placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-60",
          )}
        />
        </div>

        {/* 工具行：添加 · 模型 ————— 发送 */}
        <div className="flex items-end gap-0.5 px-2 py-1.5">
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              const files = Array.from(e.target.files ?? []);
              if (files.length > 0) onAttachFiles(files);
              e.target.value = "";
            }}
          />
          <ComposerPlusMenu
            nudgeToken={remoteFlash?.extras}
            canAttach={canAttach}
            attachHint={attachHint}
            onUpload={() => fileInputRef.current?.click()}
            skills={skills}
            selectedSkills={selectedSkills}
            onToggleSkill={onToggleSkill}
            groups={toolGroups}
            disabledGroupIds={disabledGroupIds}
            onToggleGroup={onToggleGroup}
            commands={acpCommands}
            runtimeId={runtimeId}
            onCommand={(cmd) => {
              const suffix = cmd.input === null ? "" : " ";
              onValueChange(value.trim() ? `${value.replace(/\s+$/, "")}\n/${cmd.name}${suffix}` : `/${cmd.name}${suffix}`);
              requestAnimationFrame(() => textareaRef.current?.focus());
            }}
          />

          <div
            inert={modelControlsHeld || undefined}
            aria-busy={modelControlsHeld || undefined}
            className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1 gap-y-1"
          >
          {acpModes && acpModes.available.length > 0 && onAcpModeChange ? (
            <RemoteNudge token={remoteFlash?.acpMode} className="min-w-0 rounded-md">
              <Select
                size="compact"
                value={
                  acpModes.available.some((m) => m.id === acpModes.currentId)
                    ? acpModes.currentId!
                    : acpModes.available[0]?.id
                }
                onValueChange={(v) => {
                  if (v && v !== acpModes.currentId) onAcpModeChange(v);
                }}
                disabled={acpControlsDisabled}
              >
                <SelectTrigger
                  variant="borderless"
                  aria-label="ACP 模式"
                  className={cn(
                    "max-w-36 min-w-0 text-muted-foreground hover:text-foreground",
                    acpControlPending === "mode" && "opacity-65",
                  )}
                />
                <SelectContent>
                  {acpModes.available.map((m, i) => (
                    <SelectItem key={m.id} index={i} value={m.id}>
                      {m.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </RemoteNudge>
          ) : null}

          {hideZakuraModel ? (
            <>
              {/* 适配器未通过 session/new 公告模型列表时（如靠启动参数定模型的
                  CLI），不渲染死占位；模型到设置页的 profile 里配置。 */}
              {acpModels && acpModels.available.length > 0 && onAcpModelChange ? (
                <RemoteNudge token={remoteFlash?.acpModel} className="min-w-0 rounded-md">
                <ModelRouteSelector
                  variant="quiet"
                  items={acpModels.available.map((m) => ({ value: m.id, label: m.name }))}
                  value={
                    acpModels.available.some((m) => m.id === acpModels.currentId)
                      ? acpModels.currentId!
                      : acpModels.available[0]?.id
                  }
                  onSelectionChange={(v) => {
                    if (v && v !== acpModels.currentId) onAcpModelChange(v);
                  }}
                  disabled={acpControlsDisabled}
                  side="top"
                  className={cn(
                    "max-w-[min(14rem,46vw)] rounded-md px-2 text-xs transition-opacity duration-200",
                    acpControlPending === "model" && "opacity-65",
                  )}
                />
                </RemoteNudge>
              ) : null}
              {acpReasoning && acpReasoning.available.length > 0 && onAcpReasoningChange ? (
                <RemoteNudge token={remoteFlash?.acpReasoning} className="min-w-0 rounded-md">
                <Select
                  size="compact"
                  value={
                    acpReasoning.available.some((m) => m.id === acpReasoning.current)
                      ? acpReasoning.current!
                      : acpReasoning.available[0]?.id
                  }
                  onValueChange={(v) => {
                    if (v && v !== acpReasoning.current) onAcpReasoningChange(v);
                  }}
                  disabled={acpControlsDisabled}
                >
                  <SelectTrigger
                    variant="borderless"
                    aria-label="ACP 思考强度"
                    className={cn(
                      "max-w-28 min-w-0 text-muted-foreground hover:text-foreground",
                      acpControlPending === "reasoning" && "opacity-65",
                    )}
                  />
                  <SelectContent>
                    {acpReasoning.available.map((m, i) => (
                      <SelectItem key={m.id} index={i} value={m.id}>
                        {m.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                </RemoteNudge>
              ) : null}
              {acpSpeed && onAcpSpeedChange ? (
                acpSpeed.type === "boolean" ? (
                  <Button
                    size="compact"
                    variant="ghost"
                    aria-pressed={acpSpeed.current}
                    active={acpSpeed.current}
                    disabled={acpControlsDisabled}
                    className={cn("text-muted-foreground", acpControlPending === "speed" && "opacity-65")}
                    onClick={() => onAcpSpeedChange(!acpSpeed.current)}
                  >
                    快速
                  </Button>
                ) : (
                  <Select
                    size="compact"
                    value={acpSpeed.currentId ?? acpSpeed.available[0]?.id}
                    onValueChange={(v) => {
                      if (v && v !== acpSpeed.currentId) onAcpSpeedChange(v);
                    }}
                    disabled={acpControlsDisabled}
                  >
                    <SelectTrigger
                      variant="borderless"
                      aria-label="速度"
                      className={cn("max-w-28 min-w-0 text-muted-foreground hover:text-foreground", acpControlPending === "speed" && "opacity-65")}
                    />
                    <SelectContent>
                      {acpSpeed.available.map((m, i) => (
                        <SelectItem key={m.id} index={i} value={m.id}>{m.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )
              ) : null}
            </>
          ) : (
            <>
              {models.length > 0 && (
                <RemoteNudge token={remoteFlash?.model} className="min-w-0 rounded-md">
                  <ModelRouteSelector
                    variant="quiet"
                    items={models}
                    value={model}
                    routeId={modelRouteId}
                    onSelectionChange={onModelSelection}
                    open={modelPickerOpen}
                    onOpenChange={onModelPickerOpenChange}
                    side="top"
                    className={cn("max-w-[min(13rem,45vw)] rounded-md px-2 text-xs", remoteFlash?.model && "animate-remote-nudge")}
                  />
                </RemoteNudge>
              )}
              {routeReady && reasoningItems.length > 1 && (
                <RemoteNudge token={remoteFlash?.reasoning} className="min-w-0 rounded-md">
                  <Select
                    size="compact"
                    value={reasoning}
                    onValueChange={(v) => {
                      if (v) onReasoningChange(v as ComposerReasoningValue);
                    }}
                  >
                    <SelectTrigger
                      variant="borderless"
                      aria-label="思考强度"
                      className={cn(
                        "max-w-28 min-w-0 text-muted-foreground hover:text-foreground",
                        remoteFlash?.reasoning && "animate-remote-nudge",
                      )}
                    />
                    <SelectContent>
                      {reasoningItems.map((item, i) => (
                        <SelectItem key={item.value} index={i} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </RemoteNudge>
              )}
            </>
          )}

          </div>

          {/* ACP Agents get the meter once they report usage; they compact on their own. */}
          {(!hideZakuraModel && routeReady) || (hideZakuraModel && contextWindow.source === "measured") ? (
            <ContextWindowButton
              info={contextWindow}
              open={contextWindowOpen}
              disabled={switching || (!hideZakuraModel && !routeReady)}
              compacting={compactingContext}
              onOpenChange={onContextWindowOpenChange}
              onCompact={onCompactContext}
              compactable={!hideZakuraModel}
            />
          ) : null}

          <Tooltip
            content={
              showStop
                ? "停止生成"
                : uploading
                  ? "等待附件上传完成"
                  : editing
                    ? "发送编辑 · Esc 取消"
                    : runActive
                      ? (runSendHint ?? "发送到当前回合")
                      : "发送 · Shift+Enter 换行"
            }
          >
            <span className="relative inline-flex shrink-0">
              {/* 发送 / 入队 / 停止：有内容时优先发送（运行中=入队），空内容且运行中才是停止 */}
              <Button
                size="icon"
                variant={showStop ? "secondary" : "primary"}
                aria-label={
                  showStop ? "停止生成" : editing ? "发送编辑" : runActive ? "加入队列" : "发送"
                }
                disabled={showStop ? false : !canSend}
                onClick={() => (showStop ? onStop() : onSend())}
                className="rounded-full"
              >
                <span className="grid size-4 place-items-center">
                  <ArrowUp
                    className={cn(
                      "col-start-1 row-start-1 size-4 transition-[transform,opacity]! duration-300 ease-overshoot",
                      showStop ? "rotate-90 scale-50 opacity-0" : "rotate-0 scale-100 opacity-100",
                    )}
                  />
                  <Square
                    className={cn(
                      "col-start-1 row-start-1 size-3! transition-[transform,opacity]! duration-300 ease-overshoot",
                      showStop ? "rotate-0 scale-100 opacity-100" : "-rotate-90 scale-50 opacity-0",
                    )}
                  />
                </span>
              </Button>
              {showStop && (
                <svg
                  viewBox="0 0 36 36"
                  aria-hidden
                  className="pointer-events-none absolute inset-0 size-full animate-spin text-foreground opacity-45 [animation-duration:1.8s]"
                >
                  <circle
                    cx="18"
                    cy="18"
                    r="16"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1.5"
                    strokeDasharray="24 76"
                    strokeLinecap="round"
                  />
                </svg>
              )}
            </span>
          </Tooltip>
        </div>
        </div>
        </div>

        {computerSlot || showContext || runtimeNotice ? (
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 px-2 py-1">
            {computerSlot}
            {showContext && runtimes && onRuntimeChange ? (
              <SessionContextBar
                project={project ?? null}
                projects={projects ?? []}
                onProjectChange={(next) => onProjectChange?.(next)}
                runtimes={showRuntime ? runtimes : []}
                runtimeId={runtimeId ?? "zakura"}
                runtimeDisabled={runtimeDisabled}
                runtimeLoading={runtimeLoading}
                runtimeDisabledHint={runtimeDisabledHint}
                onRuntimeChange={onRuntimeChange}
                flashProject={remoteFlash?.project}
                flashRuntime={remoteFlash?.runtime}
                projectDisabled={Boolean(projectDisabledHint)}
                projectDisabledHint={projectDisabledHint ?? undefined}
              />
            ) : null}
            {runtimeNotice}
          </div>
        ) : null}
        </div>
        </div>
      </div>
    </div>
  );
}
