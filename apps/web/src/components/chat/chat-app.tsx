"use client";

import { characterMood } from "./agent-character/state";
import { resolveStoredDefaultChatMode } from "@/lib/default-chat-mode";
import { SpaceAgentSwitcher } from "./space-agent-switcher";
import { AnimatePresence, motion } from "framer-motion";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { ComputerSelector } from "@/components/computer-selector";
import { ComputerSessionApproval } from "@/components/computer-session-approval";
import { useRouter } from "next/navigation";
import { chatSessionHref, shouldLetBrowserHandleClick } from "@/lib/nav";
import { toast } from "sonner";
import {
  ArrowDown,
  ArrowLeft,
  Bot,
  Check,
  AlarmClock,
  Ellipsis,
  FileClock,
  FolderKanban,
  FolderOpen,
  LayoutDashboard,
  ListFilter,
  PanelLeft,
  Search,
  Settings2,
  SquarePen,
  Square,
  Loader2,
} from "lucide-react";
import type {
  CloudAgentEvent,
  CloudAgentFollowUpMode,
  CloudAgentRunOptions,
  ComposerCapabilities,
} from "@zakura/shared";
import {
  DEFAULT_CONTEXT_LIMIT_TOKENS,
  estimateEventPayloadTokens,
  estimateTextTokens,
  estimateTokensFromChars,
  ZAKURA_RUNTIME_ID,
  type AcpRuntimeState,
  type AcpRuntimeStatus,
} from "@zakura/shared";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { notifyAcpStartFailed } from "@/components/workspace-image-upgrade-dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { ChatSettingsSheet } from "./chat-settings-sheet";
import { ChatSessionRow } from "./chat-session-row";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { useAutoSave } from "@/hooks/use-auto-save";
import { cn } from "@/lib/utils";
import { useIsMobile } from "@/hooks/use-mobile";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import { api, ApiError } from "@/lib/api";
import { type AgentListItem } from "@/lib/agents";
import { BotThread, type BotProfileMeta, type BotReplyTarget } from "./bot-thread";
import {
  BotFloatingCollapseButton,
  useBotLongMessageCollapse,
} from "./bot-message-content";
import type { BotMessageReaction } from "./bot-message-menu";
import {
  SpaceBotInbox,
  isSpaceBotGroup,
  type SpaceBot,
  type SpaceBotActiveMember,
  type SpaceBotMember,
} from "./space-bot-inbox";
import { fetchSpaces } from "@/lib/spaces";
import { fetchAcpConfig, fetchAcpRuntime, reconnectAcpRuntime, closeAcpRuntime, prepareAcpDraft, resolveAcpPermission, resolveAcpElicitation, setAcpMode, setAcpModel, setAcpConfigOption } from "@/lib/acp";
import { CodexDevicePanel } from "@/components/space-acp-panel";
import {
  buildConversationTurns,
  buildGatewayConversationTurns,
  gatewaySpaceId,
  cancelCloudRun,
  compactCloudSession,
  continueCloudRun,
  createCloudSession,
  fetchComposerCapabilities,
  deleteCloudSession,
  forkCloudSession,
  getCloudConfig,
  getCloudSession,
  interruptWithQueuedMessage,
  lastCancelledRunId,
  listChatModels,
  listCloudSessions,
  regenerateCloudRun,
  removeQueuedMessage,
  resolveAskUser,
  resolveToolApproval,
  saveCloudConfig,
  sendCloudMessage,
  subscribeCloudEvents,
  updateCloudSession,
  SESSION_KIND_LABELS,
  type ChatModelOption,
  type CloudAgentAttachment,
  type CloudAgentQueuedMessage,
  type CloudAgentSessionKind,
  type CloudSearchHit,
  type CloudSession,
  type SessionKindsFilter,
} from "@/lib/cloud-agent";
import { formatSize, fsUploadWithProgress, listAgentProjects, createAgentProject, deleteAgentProject, type AgentProject } from "@/lib/agent-fs";
import { subscribePlatformEvents } from "@/lib/platform-events";
import { useStickToBottom } from "@/hooks/use-stick-to-bottom";
import { ChatMessages } from "./chat-messages";
import { MessageNavigator } from "./message-navigator";
import {
  Composer,
  type ComposerModelItem,
  type ComposerReasoningValue,
  type ComposerRemoteFlash,
  type PendingUpload,
  reasoningItemsFromLevels,
} from "./composer";
import { MessageQueue } from "./message-queue";
import { ToolApprovalTray } from "./tool-approval-card";
import { pendingToolApprovals } from "@/lib/tool-approvals";
import type { ContextWindowInfo } from "./context-window";
import { FilePanel } from "./file-panel";
import { AutomationPanel } from "./automation-panel";
import { RunLogDrawer } from "./run-log-drawer";
import { ProjectListPane, ProjectSettingsPane, NewProjectFields } from "./project-pane";
import { SessionSearchDialog } from "./session-search-dialog";
import { PresenceAvatars } from "./presence-avatars";
import { ChatProjectRow } from "./chat-project-row";
import { UserAvatar } from "@/components/user-avatar";
import { useTenantPresence } from "@/lib/sync/presence";
import { useSessionDoc } from "@/lib/sync/session-doc";
import {
  activeSessionIds,
  othersOnProject,
  othersOnSession,
  type PresenceLocation,
  type PresencePane,
} from "@zakura/shared";

import {
  AGENT_KEY,
  CHAT_MODE_KEY,
  BOT_SPACE_KEY,
  BOT_AGENT_KEY,
  KIND_FILTER_KEY,
  REASONING_KEY,
  DRAFT_KEY_PREFIX,
  DEFAULT_VISIBLE_KINDS,
  ALL_SESSION_KINDS,
  KIND_FILTER_ITEMS,
  normalizeVisibleKinds,
  toggleVisibleKind,
  isDefaultVisibleKinds,
  isAllVisibleKinds,
  matchesVisibleKinds,
  resolveInitialBotMode,
  kindsForSidebar,
  syncChatUrl,
  groupSessions,
  pinViewingSession,
  latestCompaction,
  latestMeasuredPromptTokens,
  buildContextWindowInfo,
} from "./chat-helpers";

type ChatAcpAuthMethod = { id: string; name: string; description?: string; type?: string };
type ChatAcpCommand = { name: string; description?: string; input?: { hint?: string } | null };
type ChatAcpAuthStatus = Omit<AcpRuntimeStatus, "state" | "authMethods" | "availableCommands"> & {
  state: AcpRuntimeState | "auth_required" | "error";
  authMethods?: ChatAcpAuthMethod[];
  availableCommands?: ChatAcpCommand[];
};
type ChatAcpRuntimeView = {
  state?: ChatAcpAuthStatus["state"];
  authMethods?: ChatAcpAuthMethod[];
  authRequired?: boolean;
  mcpReconnectRequired?: boolean;
  error?: string;
  modes?: { currentId?: string; available: Array<{ id: string; name: string }> };
  availableCommands?: ChatAcpCommand[];
  models?: { currentId?: string; available: Array<{ id: string; name: string }>; configId?: string };
  reasoning?: { current?: string; available: Array<{ id: string; name: string }>; configId?: string };
};

function normalizeAcpOptionList(raw: unknown): Array<{ id: string; name: string }> {
  if (!Array.isArray(raw)) return [];
  const out: Array<{ id: string; name: string }> = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const obj = item as Record<string, unknown>;
    const id = String(obj.id ?? obj.value ?? obj.modelId ?? "").trim();
    if (!id) continue;
    const name = String(obj.name ?? obj.title ?? id).trim() || id;
    out.push({ id, name });
  }
  return out;
}

function normalizeAcpCommands(raw: unknown): ChatAcpCommand[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: ChatAcpCommand[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const obj = item as Record<string, unknown>;
    const name = String(obj.name ?? "").trim();
    if (!name) continue;
    const description = typeof obj.description === "string" && obj.description.trim()
      ? obj.description.trim()
      : undefined;
    const rawInput = obj.input;
    let input: { hint?: string } | null | undefined;
    if (rawInput === null) {
      input = null;
    } else if (rawInput && typeof rawInput === "object") {
      const hint = typeof (rawInput as Record<string, unknown>).hint === "string"
        ? String((rawInput as Record<string, unknown>).hint).trim()
        : "";
      input = hint ? { hint } : null;
    }
    out.push({ name, description, ...(input !== undefined ? { input } : {}) });
  }
  return out;
}

function mergeAcpRuntime(
  prev: ChatAcpRuntimeView | null,
  next: Partial<ChatAcpAuthStatus> & { configOptions?: unknown },
  opts?: { authoritative?: boolean },
): ChatAcpRuntimeView {
  const nextModesAvail = normalizeAcpOptionList(next.modes?.available);
  const modes = next.modes
    ? {
        currentId: next.modes.currentId ?? prev?.modes?.currentId,
        available: nextModesAvail.length > 0 ? nextModesAvail : (prev?.modes?.available ?? []),
      }
    : prev?.modes;

  const nextModelsAvail = normalizeAcpOptionList(next.models?.available);
  const models = next.models
    ? {
        currentId: next.models.currentId ?? prev?.models?.currentId,
        available: nextModelsAvail.length > 0 ? nextModelsAvail : (prev?.models?.available ?? []),
        configId: next.models.configId ?? prev?.models?.configId,
      }
    : prev?.models;

  const nextReasoningAvail = normalizeAcpOptionList(next.reasoning?.available);
  const hasExplicitEmptyReasoning =
    opts?.authoritative && !next.reasoning && Array.isArray(next.configOptions);
  const reasoning = next.reasoning
    ? {
        current: next.reasoning.current ?? prev?.reasoning?.current,
        available:
          nextReasoningAvail.length > 0 ? nextReasoningAvail : (prev?.reasoning?.available ?? []),
        configId: next.reasoning.configId ?? prev?.reasoning?.configId,
      }
    : hasExplicitEmptyReasoning
      ? undefined
      : prev?.reasoning;

  const parsedCommands = normalizeAcpCommands(next.availableCommands);
  const availableCommands =
    parsedCommands && (parsedCommands.length > 0 || !prev?.availableCommands?.length)
      ? parsedCommands
      : prev?.availableCommands;

  return {
    ...prev,
    ...(next.state !== undefined ? { state: next.state } : {}),
    ...(next.error !== undefined ? { error: next.error } : next.state === "idle" || next.state === "active" ? { error: undefined } : {}),
    ...(next.authMethods !== undefined ? { authMethods: next.authMethods } : {}),
    ...(next.authRequired !== undefined ? { authRequired: next.authRequired } : {}),
    ...(next.mcpReconnectRequired !== undefined ? { mcpReconnectRequired: next.mcpReconnectRequired } : {}),
    ...(modes ? { modes } : {}),
    ...(models ? { models } : {}),
    reasoning,
    ...(availableCommands ? { availableCommands } : {}),
  };
}

export function ChatApp() {
  const { confirm } = useConfirmDialog();
  const router = useRouter();
  const [authed, setAuthed] = useState(false);
  const [meUser, setMeUser] = useState<{
    id: string;
    name: string;
    email: string;
    avatarRev?: number;
  } | null>(null);
  const [remoteFlash, setRemoteFlash] = useState<ComposerRemoteFlash>({});  const bumpFlash = useCallback((keys: Array<keyof ComposerRemoteFlash>) => {
    if (keys.length === 0) return;
    setRemoteFlash((prev) => {
      const next = { ...prev };
      for (const k of keys) next[k] = (prev[k] ?? 0) + 1;
      return next;
    });
  }, []);
  const liveRef = useRef({
    model: "",
    modelRouteId: null as string | null,
    reasoning: "default" as ComposerReasoningValue,
    runtimeId: ZAKURA_RUNTIME_ID,
    project: null as string | null,
    skills: [] as string[],
    groups: [] as string[],
    acpMode: undefined as string | undefined,
    acpModel: undefined as string | undefined,
    acpReasoning: undefined as string | undefined,
  });
  const [botThreadId, setBotThreadId] = useState<string | null>(null);
  const [activeBotGroup, setActiveBotGroup] = useState<SpaceBot | null>(null);
  const [spaceBotList, setSpaceBotList] = useState<SpaceBot[]>([]);
  const [spaceGroupList, setSpaceGroupList] = useState<SpaceBot[]>([]);
  const [canManageSpaceBots, setCanManageSpaceBots] = useState(false);
  const [createGroupWithBotId, setCreateGroupWithBotId] = useState<string | null>(null);
  const [botInboxRefreshNonce, setBotInboxRefreshNonce] = useState(0);
  const [botGroupMembers, setBotGroupMembers] = useState<SpaceBotMember[]>([]);
  const [botGroupActiveMembers, setBotGroupActiveMembers] = useState<SpaceBotActiveMember[]>([]);
  const [botGroupReactions, setBotGroupReactions] = useState<Record<string, BotMessageReaction[]>>({});
  const [botReplyTarget, setBotReplyTarget] = useState<BotReplyTarget | null>(null);
  const [botAccountOpen, setBotAccountOpen] = useState(false);
  const [botTab, setBotTab] = useState(false);
  const [botSpaceId, setBotSpaceId] = useState<string | null>(null);
  const botTabRef = useRef(botTab);
  botTabRef.current = botTab;
  const botNavigation = useRef(0);
  const lastBotBySpaceRef = useRef<Map<string, string>>(new Map());
  const autoBotFromInitialSessionRef = useRef(false);
  const [agentReloadTick, setAgentReloadTick] = useState(0);
  const [agents, setAgents] = useState<AgentListItem[]>([]);
  const agentsRef = useRef(agents);
  agentsRef.current = agents;
  const [agentId, setAgentId] = useState<string | null>(null);
  const [sessions, setSessions] = useState<CloudSession[]>([]);
  const [projects, setProjects] = useState<AgentProject[]>([]);
  const [newProjectOpen, setNewProjectOpen] = useState(false);
  const [newProjectName, setNewProjectName] = useState("");
  const [newProjectDesc, setNewProjectDesc] = useState("");
  const [newProjectGit, setNewProjectGit] = useState("");
  const [newProjectWithWorkspace, setNewProjectWithWorkspace] = useState(false);
  const [newProjectBusy, setNewProjectBusy] = useState(false);
  const [sessionId, setSessionId] = useState<string | null>(null);
  const [sessionAgentId, setSessionAgentId] = useState<string | null>(null);
  const sessionAgentIdRef = useRef<string | null>(null);
  sessionAgentIdRef.current = sessionAgentId;
  /** 会话类型多选过滤：默认展示日常对话 + ACP 对话；可按需勾选委派/子代理/系统 */
  const [visibleKinds, setVisibleKinds] = useState<CloudAgentSessionKind[]>(() => {
    if (typeof window === "undefined") return [...DEFAULT_VISIBLE_KINDS];
    try {
      const raw = localStorage.getItem(KIND_FILTER_KEY);
      return raw ? normalizeVisibleKinds(JSON.parse(raw)) : [...DEFAULT_VISIBLE_KINDS];
    } catch {
      return [...DEFAULT_VISIBLE_KINDS];
    }
  });
  const [events, setEvents] = useState<CloudAgentEvent[]>([]);
  const [hasMoreHistory, setHasMoreHistory] = useState(false);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const hasMoreHistoryRef = useRef(false);
  const loadingOlderRef = useRef(false);
  const oldestSeqRef = useRef(0);
  /**
   * Session currently being fetched, for UI only.
   *
   * Switching sessions awaits a full round trip. Without this the previous
   * conversation stayed on screen the whole time and the clicked row was not even
   * highlighted, so a slow load was indistinguishable from a frozen app — then the
   * content swapped in one jump. `sessionId` itself is still assigned only after
   * the fetch resolves, so the SSE subscription and draft effects keep their
   * existing ordering guarantees.
   */
  const [pendingSessionId, setPendingSessionId] = useState<string | null>(null);
  const pendingSessionRequestRef = useRef(0);
  const [transcriptSwitchTick, setTranscriptSwitchTick] = useState(0);
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const [agentReady, setAgentReady] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [mainPane, setMainPane] = useState<"chat" | "files" | "tasks" | "projects" | "project-settings">(
    "chat",
  );
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [logOpen, setLogOpen] = useState(false);
  const [contextOpen, setContextOpen] = useState(false);
  const [compactingContext, setCompactingContext] = useState(false);
  const [model, setModel] = useState("");
  const [modelRouteId, setModelRouteId] = useState<string | null>(null);
  const [reasoning, setReasoning] = useState<ComposerReasoningValue>(() => {
    if (typeof window === "undefined") return "default";
    const saved = localStorage.getItem(REASONING_KEY);
    if (saved === "none") return "off";
    if (saved === "default" || saved === "off") return saved;
    if (saved?.trim() && saved.length <= 64) return saved as ComposerReasoningValue;
    return "default";
  });
  /** 运行中再发：steer=下一工具后注入（默认）；queue=整轮结束后再发 */
  const [followUpMode, setFollowUpMode] = useState<CloudAgentFollowUpMode>("steer");
  const [models, setModels] = useState<ChatModelOption[]>([]);
  const [hasChatRoute, setHasChatRoute] = useState(true);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const [activeProject, setActiveProject] = useState<string | null>(null);
  const [settingsProject, setSettingsProject] = useState<string | null>(null);
  const [variantByMessage, setVariantByMessage] = useState<Record<string, string>>({});
  const [branchByParent, setBranchByParent] = useState<Record<string, string>>({});
  const [fileRequest, setFileRequest] = useState<{
    path: string;
    nonce: number;
    dir?: boolean;
  } | null>(null);
  const [collabFile, setCollabFile] = useState<{ path: string; dir?: boolean } | null>(
    null,
  );
  const [attachments, setAttachments] = useState<CloudAgentAttachment[]>([]);
  /** 待发送图片的本地预览地址（object URL），key 为工作区路径 */
  const [attachmentPreviews, setAttachmentPreviews] = useState<Record<string, string>>({});
  /** 正在上传的文件（含进度），用于在输入框里显示占位片 */
  const [uploads, setUploads] = useState<PendingUpload[]>([]);
  const [composerCap, setComposerCap] = useState<ComposerCapabilities>({
    skills: [],
    groups: [],
  });
  const [acpRuntimes, setAcpRuntimes] = useState<Array<{ id: string; label: string }>>([
    { id: ZAKURA_RUNTIME_ID, label: "Zakura" },
  ]);
  const [draftRuntimeId, setDraftRuntimeId] = useState(ZAKURA_RUNTIME_ID);
  const [draftProject, setDraftProject] = useState<string | null>(null);
  const [acpPreparingProfileId, setAcpPreparingProfileId] = useState<string | null>(null);
  const [acpControlPending, setAcpControlPending] = useState<
    "mode" | "model" | "reasoning" | null
  >(null);
  /** 实时事件流断开（正在自动重连）；收到任何事件即恢复 */
  const [realtimeOffline, setRealtimeOffline] = useState(false);
  const defaultRuntimeRef = useRef(ZAKURA_RUNTIME_ID);
  const [acpRuntime, setAcpRuntime] = useState<ChatAcpRuntimeView | null>(null);
  const [acpAuthPending, setAcpAuthPending] = useState(false);
  const [acpAuthDetail, setAcpAuthDetail] = useState<string | null>(null);
  const [acpAuthTerminal, setAcpAuthTerminal] = useState<{
    agentId: string;
    sessionId: string;
    methodId: string;
    methodName: string;
  } | null>(null);
  const acpAuthRefreshRef = useRef(0);
  const acpPreparingProfileIdRef = useRef<string | null>(null);
  acpPreparingProfileIdRef.current = acpPreparingProfileId;
  const acpControlPendingRef = useRef(acpControlPending);
  acpControlPendingRef.current = acpControlPending;
  const acpAuthAgentRef = useRef(agentId);
  acpAuthAgentRef.current = agentId;

  useEffect(() => {
    acpAuthRefreshRef.current += 1;
    setAcpAuthTerminal(null);
    setAcpAuthDetail(null);
    setAcpAuthPending(false);
    return () => { acpAuthRefreshRef.current += 1; };
  }, [agentId, sessionId]);

  // 防止 prepareAcpDraft 返回后 Socket.IO 加入房间前丢失 acp.runtime.updated 事件，
  // 在 starting 状态下做轻量级兜底轮询，就绪或失败后立即停止。
  const acpStarting = acpRuntime?.state === "starting" || Boolean(acpPreparingProfileId);
  useEffect(() => {
    if (!agentId || !sessionId || sessionAgentId !== agentId || !acpStarting || draftRuntimeId === ZAKURA_RUNTIME_ID) return;
    let cancelled = false;
    let timer: number | undefined;
    const aid = agentId;
    const sid = sessionId;
    const poll = async () => {
      try {
        const status = await fetchAcpRuntime(aid, sid);
        if (cancelled || sessionIdRef.current !== sid || acpAuthAgentRef.current !== aid) return;
        setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
        if (status.state !== "starting") {
          setAcpPreparingProfileId(null);
          return;
        }
      } catch {
        // 瞬时网络波动不中断轮询
      }
      if (!cancelled) {
        timer = window.setTimeout(() => void poll(), 1200);
      }
    };
    timer = window.setTimeout(() => void poll(), 900);
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [agentId, sessionId, acpStarting, draftRuntimeId]);

  async function refreshAcpAfterAuthentication(aid: string, sid: string) {
    const generation = ++acpAuthRefreshRef.current;
    const current = () => generation === acpAuthRefreshRef.current
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpAuthDetail("正在确认认证状态…");
    let last: ChatAcpAuthStatus | undefined;
    let lastError: unknown;
    try {
      // Terminal exit zero precedes the server's reconnect; retry only within
      // this bounded window, and never update a different selected session.
      for (const delay of [0, 300, 600, 1000, 1600, 2000]) {
        if (delay) await new Promise<void>((resolve) => window.setTimeout(resolve, delay));
        if (!current()) return;
        try {
          const status: ChatAcpAuthStatus = await fetchAcpRuntime(aid, sid);
          if (!current()) return;
          last = status;
          lastError = undefined;
          setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
          if (!status.authRequired && (status.state === "idle" || status.state === "active")) {
            setAcpAuthDetail(null);
            setAcpAuthTerminal(null);
            return;
          }
        } catch (error) { lastError = error; }
      }
      if (current()) setAcpAuthDetail(lastError
        ? "认证状态获取失败，请刷新状态后重试。"
        : last?.authRequired || last?.state === "auth_required"
          ? "登录命令已结束，Agent 仍需要认证。"
          : "登录命令已结束，尚未确认 Agent 就绪。请刷新状态。");
    } finally {
      if (current()) setAcpAuthPending(false);
    }
  }

  async function handleAcpReconnect() {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid || acpAuthPending) return;
    const generation = ++acpAuthRefreshRef.current;
    const current = () => generation === acpAuthRefreshRef.current
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpAuthDetail("正在以当前身份重连 Agent…");
    try {
      const status = await reconnectAcpRuntime(aid, sid);
      if (current()) {
        setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
        setAcpAuthDetail(null);
      }
    } catch (error) {
      if (current()) setAcpAuthDetail(error instanceof Error ? error.message : String(error));
    } finally {
      if (current()) setAcpAuthPending(false);
    }
  }

  async function handleAcpClose() {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid || acpAuthPending) return;
    const generation = ++acpAuthRefreshRef.current;
    const current = () => generation === acpAuthRefreshRef.current
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpAuthDetail("正在关闭 Agent 进程…");
    try {
      const status = await closeAcpRuntime(aid, sid);
      if (current()) {
        setAcpRuntime(status);
        setAcpAuthDetail("Agent 进程已关闭，对话、凭据和队列已保留；需要时请显式重新连接。");
      }
    } catch (error) {
      if (current()) setAcpAuthDetail(error instanceof Error ? error.message : String(error));
    } finally {
      if (current()) setAcpAuthPending(false);
    }
  }

  async function handleAcpAuthentication(method: ChatAcpAuthMethod) {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid || acpAuthPending) return;
    setAcpAuthDetail(null);
    if (method.type === "terminal") {
      setAcpAuthTerminal({ agentId: aid, sessionId: sid, methodId: method.id, methodName: method.name });
      return;
    }
    if (method.type && method.type !== "agent") return;
    setAcpAuthPending(true);
    try {
      const status = await api<ChatAcpAuthStatus>(`/api/agents/${encodeURIComponent(aid)}/sessions/${encodeURIComponent(sid)}/acp/authenticate`, {
        method: "POST", json: { methodId: method.id },
      });
      if (acpAuthAgentRef.current !== aid || sessionIdRef.current !== sid) return;
      setAcpRuntime(status);
      await refreshAcpAfterAuthentication(aid, sid);
    } catch (error) {
      if (acpAuthAgentRef.current === aid && sessionIdRef.current === sid) setAcpAuthDetail(error instanceof Error ? error.message : String(error));
    } finally {
      if (acpAuthAgentRef.current === aid && sessionIdRef.current === sid) setAcpAuthPending(false);
    }
  }

  function handleAcpAuthTerminalExit(code: number | null) {
    const terminal = acpAuthTerminal;
    if (!terminal || acpAuthAgentRef.current !== terminal.agentId || sessionIdRef.current !== terminal.sessionId) return;
    if (code === 0) {
      void refreshAcpAfterAuthentication(terminal.agentId, terminal.sessionId);
    } else {
      setAcpAuthDetail(code === null ? "终端连接已关闭，未收到退出状态；认证未确认。" : `登录命令退出（code ${code}），认证未完成。`);
    }
  }

  const [selectedSkills, setSelectedSkills] = useState<string[]>([]);
  const [disabledGroupIds, setDisabledGroupIds] = useState<string[]>([]);
  /** 服务端排队的后续消息（queue_update 快照实时同步，跨设备一致） */
  const [queue, setQueue] = useState<CloudAgentQueuedMessage[]>([]);
  /**
   * 正在编辑的已发送消息：编辑一律召回 Composer 复用完整能力（附件/换行/模型选项），
   * 不做行内简易文本框。发送时按 parentKey 建新分支，原消息保留为兄弟变体。
   */
  const [editingTarget, setEditingTarget] = useState<{
    messageId: string;
    parentKey: string;
  } | null>(null);
  type EditStash = {
    input: string;
    attachments: CloudAgentAttachment[];
    previews: Record<string, string>;
    skills: string[];
  };
  const editStashRef = useRef<EditStash | null>(null);
  const [caretSnap, setCaretSnap] = useState(0);
  /** 上传中的请求，用于取消 */
  const uploadAbortsRef = useRef<Map<string, AbortController>>(new Map());
  /** 已应用的队列快照 seq：重放/乱序事件不回退队列 */
  const queueSeqRef = useRef(0);
  /** 发送串行链：多次快速发送按序到达服务端（顺序由服务端队列保证） */
  const sendChainRef = useRef<Promise<unknown>>(Promise.resolve());
  /** 当前会话 id 的同步镜像：串行链内的发送不能读过期的 state */
  const sessionIdRef = useRef<string | null>(null);
  const queueRef = useRef(queue);
  queueRef.current = queue;
  const seqRef = useRef(0);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const fileNonceRef = useRef(1);
  /** 每个会话各自的输入草稿；切换会话不丢已敲的字 */
  const draftsRef = useRef<Map<string, string>>(new Map());
  const draftKeyRef = useRef<string>("__new__");
  const draftAgentRef = useRef<string | null>(null);
  const latestInputRef = useRef("");
  const agentDefaultsRef = useRef<{ model: string; modelRouteId: string | null }>({
    model: "",
    modelRouteId: null,
  });
  /** 预览 object URL 的真实来源，便于在状态更新之外安全释放 */
  const previewsRef = useRef<Record<string, string>>({});
  /** 跨 Agent 打开搜索结果：切换后应加载的目标会话 */
  const pendingSessionRef = useRef<{ agentId: string; sessionId: string } | null>(null);
  /** 引导页等深链：自动发送的首条消息（只消费一次） */
  const pendingPromptRef = useRef<string | null>(null);
  const autoPromptSentRef = useRef(false);
  const focusComposerAfterPromptRef = useRef(false);
  /** 最新类型过滤值（供稳定回调读取，避免依赖引发的重订阅） */
  const visibleKindsRef = useRef<CloudAgentSessionKind[]>(visibleKinds);
  const eventsRef = useRef<CloudAgentEvent[]>([]);
  eventsRef.current = events;

  const isMobile = useIsMobile();
  const { keyboardOpen, viewportHeight } = useVisualViewport();
  const peers = useTenantPresence({
    userId: meUser?.id ?? null,
    agentId,
    project: activeProject,
    sessionId: sessionId && agentId && sessionAgentId === agentId ? sessionId : null,
    pane: mainPane,
    filePath: mainPane === "files" ? (collabFile?.path ?? fileRequest?.path ?? null) : null,
    fileDir: mainPane === "files" ? Boolean(collabFile?.dir ?? fileRequest?.dir) : false,
  });
  const {
    bindValueChange,
    setPaused,
    ready: yjsReady,
  } = useSessionDoc({
    agentId,
    sessionId:
      agentId && sessionId && sessionAgentId === agentId && !gatewaySpaceId(agentId)
        ? sessionId
        : null,
    textareaRef: composerRef,
    onValueChange: setInput,
  });
  const goPane = useCallback((next: PresencePane) => {
    setMainPane(next);
  }, []);
  const workingIds = useMemo(
    () => activeSessionIds(peers, meUser?.id ?? ""),
    [peers, meUser?.id],
  );
  const agent = agents.find((a) => a.id === agentId) ?? null;
  const currentSpaceId = botTab
    ? (botSpaceId ?? agent?.spaceId ?? null)
    : (agent?.spaceId ?? null);
  const switcherSpaces = useMemo(
    () =>
      agents
        .filter((item) => item.id.startsWith("gateway:") && item.spaceId)
        .map((item) => ({
          id: item.spaceId!,
          name: item.spaceName || item.name.replace(/ · AI Gateway$/, ""),
        })),
    [agents],
  );
  const ensureSpaceAgents = useCallback(async (targetSpaceId: string) => {
    try {
      const items = await api<AgentListItem[]>(
        `/api/agents?spaceId=${encodeURIComponent(targetSpaceId)}`,
        { cacheTtlMs: false },
      );
      setAgents((previous) => {
        const kept = previous.filter(
          (item) =>
            item.id.startsWith("gateway:") || item.spaceId !== targetSpaceId,
        );
        return [...items, ...kept];
      });
      return items;
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause));
      return [];
    }
  }, []);
  // Search results and presence links can navigate directly to another Space.
  useEffect(() => {
    if (!agentId || agent) return;
    let cancelled = false;
    void (async () => {
      const [target] = await api<AgentListItem[]>(`/api/agents?ref=${encodeURIComponent(agentId)}`);
      if (!target?.spaceId || cancelled) return;
      const items = await api<AgentListItem[]>(`/api/agents?spaceId=${encodeURIComponent(target.spaceId)}`);
      if (!cancelled) setAgents(previous => [...items, ...previous.filter(item => item.id.startsWith("gateway:"))]);
    })().catch(error => { if (!cancelled) toast.error(error instanceof Error ? error.message : String(error)); });
    return () => { cancelled = true; };
  }, [agentId, agent]);
  const activeConversationTargetId = botTab && activeBotGroup ? activeBotGroup.id : agentId;
  const sessionMatchesAgent = Boolean(
    sessionId && activeConversationTargetId && sessionAgentId === activeConversationTargetId,
  );
  const activeSession = sessionMatchesAgent
    ? (sessions.find((s) => s.id === sessionId) ?? null)
    : null;
  const visibleEvents = useMemo(
    () => (sessionMatchesAgent ? events : []),
    [sessionMatchesAgent, events],
  );
  // Older cloud sessions may have a null/undefined origin after schema
  // migrations. Treat those as ordinary sessions instead of crashing render.
  const isGatewaySession = Boolean(agentId && gatewaySpaceId(agentId)) || activeSession?.origin?.channel === "openai-gateway";
  /**
   * 活跃 Run 优先从事件流推导（有序、无请求竞态）。
   * 引导/出队是「run_end(cancelled) → 立刻 run_start 新回合」的连续事件；
   * 若依赖拉会话列表，两次刷新响应乱序会把「运行中」闪成「已结束」，
   * 让停止按钮消失、重新生成等操作在运行中提前出现。
   * 事件窗口里没有 run_start（刚加载/Gateway 会话）时回退会话快照。
   */
  const activeRunId = useMemo(() => {
    let latest: { runId: string; ended: boolean } | null = null;
    for (const ev of visibleEvents) {
      if (ev.type === "run_start" && ev.runId) {
        latest = { runId: ev.runId, ended: false };
      } else if (ev.type === "run_end" && ev.runId && latest?.runId === ev.runId) {
        latest.ended = true;
      }
    }
    if (latest) return latest.ended ? null : latest.runId;
    return activeSession?.activeRunId ?? null;
  }, [visibleEvents, activeSession?.activeRunId]);
  /**
   * 队列只在运行期存在（停止/完成后服务端自动继续出队），
   * 因此「有排队消息」也按运行中展示，避免出队间隙闪成空闲。
   */
  const mood = useMemo(() => characterMood(visibleEvents, activeRunId), [visibleEvents, activeRunId]);
  const displayMood = realtimeOffline ? "sleeping" : uploads.length ? "uploading" : sending ? "sending" : mood;
  const runActive = Boolean(activeRunId) || queue.length > 0;
  const canContinue =
    Boolean(sessionId) && sessionMatchesAgent && hasChatRoute && !runActive && !sending && Boolean(lastCancelledRunId(visibleEvents));

  // 串行发送链在 state 提交前就可能读取会话 id，保持同步镜像
  useEffect(() => {
    sessionIdRef.current = sessionId;
  }, [sessionId]);
  const turns = useMemo(
    () => isGatewaySession ? buildGatewayConversationTurns(visibleEvents) : buildConversationTurns(visibleEvents, { variantByMessage, branchByParent }),
    [visibleEvents, variantByMessage, branchByParent, isGatewaySession],
  );
  const pendingApprovals = useMemo(() => pendingToolApprovals(visibleEvents), [visibleEvents]);
  const currentModelItem = useMemo(() => {
    if (!models.length) return undefined;
    if (!model) return models.find((m) => m.isDefault) ?? models[0];
    return models.find((m) => m.alias === model) ?? models.find((m) => m.isDefault) ?? models[0];
  }, [model, models]);
  const contextWindow = useMemo(() => {
    if (isGatewaySession) return buildContextWindowInfo(visibleEvents, currentModelItem);
    const runs = new Set(turns.map((turn) => turn.activeRunId).filter(Boolean));
    const users = new Set(turns.map((turn) => turn.message.seq));
    const branchEvents = visibleEvents.filter((ev) => {
      const p = ev.payload as Record<string, unknown>;
      if ((ev.type === "context_compacting" || ev.type === "context_compacted") && typeof p.anchorRunId === "string") return runs.has(p.anchorRunId);
      if (ev.type === "user_message" && p.steer !== true) return users.has(ev.seq);
      return ev.runId ? runs.has(ev.runId) : true;
    });
    return buildContextWindowInfo(branchEvents, currentModelItem);
  }, [events, currentModelItem, turns, isGatewaySession]);
  const itemCount = useMemo(() => turns.reduce((n, t) => n + t.items.length, 0), [turns]);
  const isCurrentBotGroup = Boolean(
    (botTab && activeBotGroup) ||
      agentId?.startsWith("grp_") ||
      Array.isArray(agent?.config?.botGroupMembers) ||
      agent?.description === "Bot group",
  );
  const currentAgentColor =
    agent?.avatarColor ||
    (typeof agent?.config?.avatarColor === "string"
      ? agent.config.avatarColor
      : null);
  const currentAgentShape =
    agent?.avatarShape ||
    (typeof agent?.config?.avatarShape === "string"
      ? agent.config.avatarShape
      : null);
  const botProfiles = useMemo(() => {
    const map = new Map<string, BotProfileMeta>();
    const currentSpaceId = agent?.spaceId;
    for (const item of agents) {
      if (item.id.startsWith("gateway:")) continue;
      const meta: BotProfileMeta = {
        name: item.name,
        color:
          item.avatarColor ||
          (typeof item.config?.avatarColor === "string"
            ? item.config.avatarColor
            : null),
        shape:
          item.avatarShape ||
          (typeof item.config?.avatarShape === "string"
            ? item.config.avatarShape
            : null),
      };
      map.set(item.id, meta);
      if (!currentSpaceId || item.spaceId === currentSpaceId) {
        map.set(`name:${item.name}`, meta);
      }
    }
    return map;
  }, [agents, agent?.spaceId]);
  const syncLoadedBots = useCallback((loadedBots: ReadonlyArray<SpaceBot>) => {
    const realBots = loadedBots.filter((b) => !isSpaceBotGroup(b));
    setSpaceBotList(realBots);
    setAgents((prev) => {
      let changed = false;
      const byId = new Map(realBots.map((b) => [b.id, b]));
      // Remove any legacy fake grp_ items if ever present while updating real bots
      const filteredPrev = prev.filter((item) => {
        if (item.id.startsWith("grp_")) {
          changed = true;
          return false;
        }
        return true;
      });
      const next = filteredPrev.map((item) => {
        const bot = byId.get(item.id);
        if (!bot) return item;
        byId.delete(item.id);
        const nextUrl = bot.avatarUrl || null;
        const nextColor = bot.avatarColor || null;
        const nextShape = bot.avatarShape || null;
        if (
          (item.avatarUrl ?? null) === nextUrl &&
          (item.avatarColor ?? null) === nextColor &&
          (item.avatarShape ?? null) === nextShape &&
          item.name === bot.name
        ) {
          return item;
        }
        changed = true;
        return {
          ...item,
          name: bot.name,
          avatarUrl: nextUrl,
          avatarColor: nextColor,
          avatarShape: nextShape,
        };
      });
      if (byId.size > 0) {
        changed = true;
        for (const bot of byId.values()) {
          next.push({
            ...bot,
            slug: bot.id,
            enableComputer: false,
            enableMemory: true,
          });
        }
      }
      return changed ? next : prev;
    });
  }, []);
  const listedForSidebar = useMemo(() => {
    const matchesKind = (s: CloudSession) =>
      isGatewaySession || matchesVisibleKinds(s, visibleKinds);
    const raw = activeProject
      ? sessions.filter((s) => s.project === activeProject && matchesKind(s))
      : sessions.filter((s) => !s.project && matchesKind(s));
    const viewing = sessionId ? sessions.find((s) => s.id === sessionId) : null;
    return pinViewingSession(
      raw,
      viewing && (matchesKind(viewing) || viewing.id === sessionId) ? viewing : null,
    );
  }, [activeProject, sessions, visibleKinds, sessionId, isGatewaySession]);
  const projectRows = useMemo(() => {
    const by = new Map<string, CloudSession[]>();
    for (const s of sessions) {
      if (!s.project) continue;
      if (!isGatewaySession && !matchesVisibleKinds(s, visibleKinds)) continue;
      const list = by.get(s.project) ?? [];
      list.push(s);
      by.set(s.project, list);
    }
    const slugs = new Set([...projects.map((p) => p.slug), ...by.keys()]);
    return [...slugs]
      .sort((a, b) => {
        const an = projects.find((p) => p.slug === a)?.name ?? a;
        const bn = projects.find((p) => p.slug === b)?.name ?? b;
        return an.localeCompare(bn);
      })
      .map((slug) => {
        const rec = projects.find((p) => p.slug === slug);
        return {
          slug,
          name: rec?.name ?? slug,
          missing: !rec,
          sessions: by.get(slug) ?? [],
        };
      });
  }, [projects, sessions, visibleKinds, isGatewaySession]);
  const listedProjects = useMemo(() => {
    const have = new Set(projects.map((p) => p.slug));
    const extra: AgentProject[] = projectRows
      .filter((r) => !have.has(r.slug))
      .map((r) => ({
        slug: r.slug,
        name: r.name,
        description: "",
        instructions: "",
        hasWorkspace: false,
        path: null,
      }));
    return [...projects, ...extra].sort((a, b) => a.name.localeCompare(b.name));
  }, [projects, projectRows]);
  const sessionCountBySlug = useMemo(() => {
    const m = new Map<string, number>();
    for (const row of projectRows) m.set(row.slug, row.sessions.length);
    return m;
  }, [projectRows]);
  const activeProjectRow = activeProject
    ? (projectRows.find((r) => r.slug === activeProject) ?? null)
    : null;
  const settingsProjectRec = settingsProject
    ? (listedProjects.find((p) => p.slug === settingsProject) ?? null)
    : null;
  const sidebarSessions = useMemo(
    () => groupSessions(listedForSidebar, workingIds),
    [listedForSidebar, workingIds],
  );
  const peersByProject = useMemo(() => {
    const m = new Map<string, PresenceLocation[]>();
    const self = meUser?.id ?? "";
    for (const row of projectRows) m.set(row.slug, othersOnProject(peers, row.slug, self));
    return m;
  }, [meUser?.id, peers, projectRows]);
  /** 尚未开始的对话：输入框上浮到视觉中线，首条消息发出后再流动回底部 */
  const emptyConversation = turns.length === 0;
  /**
   * True while switching to a *different* session. Re-loading the session already
   * on screen (fork, compact, boot restore) keeps the transcript visible so the
   * view does not flash placeholders over content the user is already reading.
   */
  const switchingSession = pendingSessionId !== null && pendingSessionId !== sessionId;
  const isNewSession = !events.some((ev) => ev.type === "user_message");
  const sessionProject = activeSession?.project ?? draftProject;
  liveRef.current = {
    model,
    modelRouteId,
    reasoning,
    runtimeId: draftRuntimeId,
    project: sessionProject,
    skills: selectedSkills,
    groups: disabledGroupIds,
    acpMode: acpRuntime?.modes?.currentId,
    acpModel: acpRuntime?.models?.currentId,
    acpReasoning: acpRuntime?.reasoning?.current,
  };
  useEffect(() => {
    setRemoteFlash({});
  }, [agentId, sessionId]);
  const {
    scrollRef,
    contentRef,
    scrollEl,
    atBottom,
    scrollToBottom,
    sync: syncScroll,
    suppressStickForFrame,
  } = useStickToBottom<HTMLDivElement, HTMLDivElement>(140);

  const agentPaneBotCollapse = useBotLongMessageCollapse({
    sessionKey: `${agentId ?? ""}:${sessionId ?? "draft"}`,
    viewportEl: scrollEl,
    onScrollAnchored: () => {
      suppressStickForFrame();
    },
  });

  // 初始按视口决定：桌面展开，移动端收起（覆盖式抽屉，避免首帧闪现）
  useEffect(() => {
    setSidebarOpen(window.matchMedia("(min-width: 768px)").matches);
  }, []);
  useEffect(() => {
    if (isMobile) setSidebarOpen(false);
  }, [isMobile]);

  /** 移动端在做出选择后自动收起抽屉 */
  const closeNavOnMobile = useCallback(() => {
    if (isMobile) setSidebarOpen(false);
  }, [isMobile]);

  const runOptions = useMemo<CloudAgentRunOptions | undefined>(() => {
    const options: CloudAgentRunOptions = {};
    if (reasoning === "off") options.reasoning = { enabled: false };
    else if (reasoning !== "default") options.reasoning = { enabled: true, effort: reasoning };
    if (selectedSkills.length > 0) options.skills = selectedSkills;
    if (disabledGroupIds.length > 0 && composerCap.groups.length > 0) {
      const disabled = new Set(disabledGroupIds);
      const tools: string[] = [];
      const seen = new Set<string>();
      for (const group of composerCap.groups) {
        if (!disabled.has(group.id)) continue;
        for (const name of group.tools) {
          if (seen.has(name)) continue;
          seen.add(name);
          tools.push(name);
        }
      }
      if (tools.length > 0) options.disabledTools = tools;
    }
    return Object.keys(options).length > 0 ? options : undefined;
  }, [reasoning, selectedSkills, disabledGroupIds, composerCap.groups]);

  // —— 鉴权 + Agent 列表 ——
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
                    const me = await api<{
                      user: { id: string; name?: string | null; email: string; avatarRev?: number };
                      tenant?: { onboardingSteps?: Record<string, unknown> | string };
                    }>("/api/me");
                    const preferredDefaultMode = resolveStoredDefaultChatMode(
                      me.tenant?.onboardingSteps ?? null,
                    );
                    setMeUser({
                      id: me.user.id,
                      name: me.user.name?.trim() || me.user.email,
                      email: me.user.email,
                      avatarRev: me.user.avatarRev ?? 0,
                    });
        const params = new URLSearchParams(window.location.search);
        const rawFromUrl = params.get("agent");
        const fromUrlGroup =
          params.get("group") ||
          (rawFromUrl?.startsWith("grp_") ? rawFromUrl : null);
        const fromUrl = rawFromUrl?.startsWith("grp_") ? null : rawFromUrl;
        const fromUrlMode = params.get("mode");
        const fromUrlSpace = params.get("space");
        const fromUrlSession = params.get("session");
        const fromPrompt = params.get("prompt");
        let hasPendingPrompt = false;
        if (fromPrompt?.trim()) {
          pendingPromptRef.current = fromPrompt.trim();
          autoPromptSentRef.current = false;
          hasPendingPrompt = true;
        } else {
          try {
            const stored = sessionStorage.getItem("zakura_pending_prompt");
            if (stored?.trim()) {
              pendingPromptRef.current = stored.trim();
              autoPromptSentRef.current = false;
              sessionStorage.removeItem("zakura_pending_prompt");
              hasPendingPrompt = true;
            }
          } catch {
            /* ignore */
          }
        }
        const saved = localStorage.getItem(AGENT_KEY);
        const savedMode = localStorage.getItem(CHAT_MODE_KEY);
        const savedBotSpace = localStorage.getItem(BOT_SPACE_KEY);
        const savedBotAgent = localStorage.getItem(BOT_AGENT_KEY);
        const preliminaryBotMode = resolveInitialBotMode({
          urlMode: fromUrlMode,
          urlAgent: fromUrl,
          urlGroup: fromUrlGroup,
          urlSession: fromUrlSession,
          hasPendingPrompt,
          defaultMode: preferredDefaultMode,
          savedMode,
        });
        const initialGroupTarget =
          fromUrlGroup ||
          (preliminaryBotMode && !fromUrl && !fromUrlSpace && savedBotAgent?.startsWith("grp_")
            ? savedBotAgent
            : null);
        const ref = preliminaryBotMode
          ? (fromUrl || (!fromUrlSpace && savedBotAgent && !savedBotAgent.startsWith("grp_") ? savedBotAgent : null))
          : (fromUrl || saved);
        const [spaces, matched, matchedGroup] = await Promise.all([
          fetchSpaces(),
          ref && !ref.startsWith("gateway:") && !ref.startsWith("grp_")
            ? api<AgentListItem[]>(`/api/agents?ref=${encodeURIComponent(ref)}`).catch(() => [])
            : Promise.resolve([]),
          initialGroupTarget
            ? api<{
                group: {
                  id: string;
                  name: string;
                  spaceId: string;
                  description?: string;
                  members?: SpaceBotMember[];
                };
              }>(`/api/zakurabot/groups/${encodeURIComponent(initialGroupTarget)}?limit=1`)
                .then((res) => res.group)
                .catch(() => null)
            : Promise.resolve(null),
        ]);
        const matchedRef = ref
          ? matched.find((item) => item.id === ref || item.slug === ref) ?? null
          : null;
        const initialBotMode = resolveInitialBotMode({
          urlMode: fromUrlMode,
          urlAgent: fromUrl,
          urlGroup: matchedGroup?.id ?? fromUrlGroup,
          urlSession: fromUrlSession,
          hasPendingPrompt,
          defaultMode: preferredDefaultMode,
          savedMode,
          isBotGroup: Boolean(matchedGroup),
        });
        const preferredSpace = initialBotMode
          ? (fromUrlSpace ||
              matchedGroup?.spaceId ||
              (fromUrl && gatewaySpaceId(fromUrl)) ||
              matchedRef?.spaceId ||
              savedBotSpace ||
              null)
          : ((ref && gatewaySpaceId(ref)) || matchedRef?.spaceId || null);
        const space =
          spaces.find((item) => item.id === preferredSpace) ||
          spaces.find((item) => item.isDefault) ||
          spaces[0];
        const agentList = space
          ? await api<AgentListItem[]>(`/api/agents?spaceId=${encodeURIComponent(space.id)}`)
          : [];
        const list: AgentListItem[] = [
          ...agentList.filter((a) => !a.id.startsWith("grp_") && a.description !== "Bot group"),
          ...spaces.map((s) => ({
            id: `gateway:${s.id}`,
            name: `${s.name} · AI Gateway`,
            slug: `gateway:${s.id}`,
            spaceId: s.id,
            spaceName: s.name,
            enableComputer: false,
            enableMemory: false,
          })),
        ];
        if (cancelled) return;
        const isBotGroupItem = (item: AgentListItem) =>
          item.id.startsWith("grp_") ||
          Array.isArray(item.config?.botGroupMembers) ||
          item.description === "Bot group";
        let initial: AgentListItem | null = null;
        if (initialBotMode) {
          if (matchedGroup && (!space || matchedGroup.spaceId === space.id)) {
            if (space) {
              lastBotBySpaceRef.current.set(space.id, matchedGroup.id);
            }
          } else {
            const fromUrlBot =
              fromUrl && !fromUrl.startsWith("gateway:")
                ? list.find(
                    (a) =>
                      (a.id === fromUrl || a.slug === fromUrl) &&
                      (!space || a.spaceId === space.id),
                  ) ?? null
                : null;
            const savedBot =
              !fromUrl &&
              savedBotAgent &&
              !savedBotAgent.startsWith("grp_") &&
              (!fromUrlSpace || fromUrlSpace === space?.id)
                ? list.find(
                    (a) =>
                      a.id === savedBotAgent &&
                      !a.id.startsWith("gateway:") &&
                      (!space || a.spaceId === space.id),
                  ) ?? null
                : null;
            initial = fromUrlBot ?? savedBot;
            if (initial && space) {
              lastBotBySpaceRef.current.set(space.id, initial.id);
            }
            if (
              initial &&
              fromUrlSession &&
              (!fromUrl || initial.id === fromUrl || initial.slug === fromUrl)
            ) {
              pendingSessionRef.current = { agentId: initial.id, sessionId: fromUrlSession };
            }
          }
        } else {
          const normalSpaceAgents = agentList.filter((a) => !isBotGroupItem(a));
          const nonBotGroupList = list.filter((a) => !isBotGroupItem(a));
          initial =
            nonBotGroupList.find((a) => a.id === fromUrl || a.slug === fromUrl) ??
            nonBotGroupList.find((a) => a.id === saved) ??
            normalSpaceAgents[0] ??
            nonBotGroupList.find((item) => item.spaceId === space?.id) ??
            nonBotGroupList[0] ??
            null;
          if (
            initial &&
            fromUrlSession &&
            (!fromUrl || initial.id === fromUrl || initial.slug === fromUrl)
          ) {
            pendingSessionRef.current = { agentId: initial.id, sessionId: fromUrlSession };
          }
        }
        autoBotFromInitialSessionRef.current =
          !initialBotMode &&
          !fromUrlMode &&
          Boolean(initial && fromUrlSession) &&
          !hasPendingPrompt;
        setAgents(list);
        setBotTab(initialBotMode);
        setBotSpaceId(initialBotMode ? (space?.id ?? null) : null);
        setAuthed(true);
        if (initialBotMode && matchedGroup && (!space || matchedGroup.spaceId === space.id)) {
          setActiveBotGroup({
            id: matchedGroup.id,
            kind: "group",
            isGroup: true,
            name: matchedGroup.name,
            description: matchedGroup.description,
            spaceId: matchedGroup.spaceId,
            spaceName: space?.name ?? "",
            members: matchedGroup.members,
          });
          setAgentId(null);
        } else {
          setActiveBotGroup(null);
          setAgentId(initial?.id ?? null);
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          router.replace("/login");
          return;
        }
        toast.error(err instanceof Error ? err.message : String(err));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [router]);

  const refreshSessions = useCallback(async () => {
    if (!agentId || agentId.startsWith("grp_")) return [];
    const targetAgent = agentId;
    const kinds = kindsForSidebar(visibleKindsRef.current);
    const res = await listCloudSessions(targetAgent, { kinds, limit: 200 });
    if (acpAuthAgentRef.current === targetAgent) {
      setSessions(res.sessions);
    }
    return res.sessions;
  }, [agentId]);

  const refreshProjects = useCallback(async () => {
    if (!agentId || gatewaySpaceId(agentId) || agentId.startsWith("grp_")) return;
    try {
      const res = await listAgentProjects(agentId);
      setProjects(res.projects);
    } catch {
      setProjects([]);
    }
  }, [agentId]);

  const mergeEvent = useCallback(
    (ev: CloudAgentEvent) => {
      setRealtimeOffline(false);
      setEvents((prev) => {
        // 事件基本按 seq 顺序到达：尾部追加是 O(1)，只有乱序才走排序兜底。
        const last = prev[prev.length - 1];
        if (!last || ev.seq > last.seq) return [...prev, ev];
        if (prev.some((e) => e.id === ev.id || e.seq === ev.seq)) return prev;
        return [...prev, ev].sort((a, b) => a.seq - b.seq);
      });
      if (ev.seq > seqRef.current) seqRef.current = ev.seq;
      if (ev.type === "queue.authorization_required") {
        setAcpAuthDetail("排队消息的原授权已无法确认；请移除该消息，再以当前身份重新发送。重连不会自动重发。");
      }
      if (ev.type === "acp.runtime.updated") {
        const payload = ev.payload as ChatAcpAuthStatus;
        setAcpRuntime((prev) => mergeAcpRuntime(prev, payload, { authoritative: true }));
        if (payload.state !== "starting") setAcpPreparingProfileId(null);
      }
      if ((ev.type === "run_error" || ev.type === "run_end") && liveRef.current.runtimeId !== ZAKURA_RUNTIME_ID) {
        const aid = acpAuthAgentRef.current;
        const sid = ev.sessionId;
        if (aid) void fetchAcpRuntime(aid, sid).then((status) => {
          if (acpAuthAgentRef.current === aid && sessionIdRef.current === sid) {
            setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
          }
        }).catch(() => { /* The persisted run error remains visible. */ });
      }
      // 服务端队列快照：全量替换（只认更新的 seq，重放不回退）
      if (ev.type === "queue_update") {
        const p = ev.payload as { items?: CloudAgentQueuedMessage[] };
        if (ev.seq >= queueSeqRef.current) {
          queueSeqRef.current = ev.seq;
          setQueue(Array.isArray(p.items) ? p.items : []);
        }
      }
      if (ev.type === "session_update") {
        const p = ev.payload as {
          acpState?: AcpRuntimeState;
          acpError?: string;
          acpCommands?: ChatAcpCommand[];
          acpModeId?: string;
          acpModes?: { currentId?: string; available: Array<{ id: string; name: string }> };
          acpModels?: {
            currentId?: string;
            available: Array<{ id: string; name: string }>;
            configId?: string;
          };
          acpReasoning?: {
            current?: string;
            available: Array<{ id: string; name: string }>;
            configId?: string;
          };
        };
        if (
          p.acpState ||
          p.acpError ||
          p.acpCommands ||
          p.acpModeId ||
          p.acpModes ||
          p.acpModels ||
          p.acpReasoning
        ) {
          setAcpRuntime((prev) =>
            mergeAcpRuntime(prev, {
              ...(p.acpState ? { state: p.acpState } : {}),
              ...(p.acpError ? { error: p.acpError, state: "closed" as const } : {}),
              ...(p.acpCommands ? { availableCommands: p.acpCommands } : {}),
              ...(p.acpModes
                ? { modes: p.acpModes }
                : p.acpModeId
                  ? {
                      modes: {
                        currentId: p.acpModeId,
                        available: prev?.modes?.available ?? [],
                      },
                    }
                  : {}),
              ...(p.acpModels ? { models: p.acpModels } : {}),
              ...(p.acpReasoning ? { reasoning: p.acpReasoning } : {}),
            }),
          );
          if (!acpControlPendingRef.current) {
            const live = liveRef.current;
            const flashes: Array<keyof ComposerRemoteFlash> = [];
            if (p.acpModels?.currentId && p.acpModels.currentId !== live.acpModel) {
              flashes.push("acpModel");
              live.acpModel = p.acpModels.currentId;
            }
            if (p.acpReasoning?.current && p.acpReasoning.current !== live.acpReasoning) {
              flashes.push("acpReasoning");
              live.acpReasoning = p.acpReasoning.current;
            }
            const nextMode = p.acpModes?.currentId ?? p.acpModeId;
            if (nextMode && nextMode !== live.acpMode) {
              flashes.push("acpMode");
              live.acpMode = nextMode;
            }
            bumpFlash(flashes);
          }
        }
        if (p.acpError) {
          setAcpPreparingProfileId(null);
          toast.error(`Agent 启动失败：${p.acpError}`);
          // Agent 启动失败常因工作区镜像过旧（未预装 CLI）。触发一次镜像
          // 检查，若有落后镜像则弹出升级对话框引导用户去刷新重建。
          notifyAcpStartFailed();
        } else if (p.acpState === "idle" || p.acpState === "active") {
          if (acpPreparingProfileIdRef.current) toast.success("Agent 已就绪");
          setAcpPreparingProfileId(null);
        }
      }
      // session_update 不触发列表刷新：ACP 会话里模型/命令更新频繁，
      // 且列表元数据变化已有 platform cloud_session_changed 事件覆盖。
      if (
        ev.type === "run_start" ||
        ev.type === "run_end" ||
        ev.type === "run_error" ||
        ev.type === "user_message"
      ) {
        void refreshSessions();
      }
    },
    [refreshSessions, bumpFlash],
  );

  const loadSessionInner = useCallback(
    async (aid: string, sid: string, requestId: number) => {
      if (aid.startsWith("grp_") || sid.startsWith("grp_")) {
        const res = await api<{
          group: {
            id: string;
            name: string;
            spaceId: string;
            description?: string;
            members?: SpaceBotMember[];
          };
          events: CloudAgentEvent[];
          hasMore?: boolean;
          activeMembers?: SpaceBotActiveMember[];
          reactions?: Record<string, BotMessageReaction[]>;
        }>(`/api/zakurabot/groups/${encodeURIComponent(sid)}`, {
          cacheTtlMs: false,
        });
        if (requestId !== pendingSessionRequestRef.current) return;
        const prevSid = sessionIdRef.current;
        if (prevSid !== null && prevSid !== sid) {
          setTranscriptSwitchTick((n) => n + 1);
        }
        setBotThreadId(sid);
        setBotGroupMembers(res.group.members ?? []);
        setBotGroupActiveMembers(res.activeMembers ?? []);
        setBotGroupReactions(res.reactions ?? {});
        setBotReplyTarget(null);
        setSessionId(sid);
        setSessionAgentId(aid);
        sessionIdRef.current = sid;
        setEvents(res.events);
        const hasMore = Boolean(res.hasMore);
        setHasMoreHistory(hasMore);
        hasMoreHistoryRef.current = hasMore;
        oldestSeqRef.current = res.events[0]?.seq ?? 0;
        setAcpRuntime(null);
        setVariantByMessage({});
        setBranchByParent({});
        setEditingTarget(null);
        const maxSeq = res.events.reduce((m, e) => Math.max(m, e.seq), 0);
        seqRef.current = maxSeq;
        setQueue([]);
        queueSeqRef.current = maxSeq;
        return;
      }
      setBotGroupMembers([]);
      setBotGroupActiveMembers([]);
      setBotGroupReactions({});
      setBotReplyTarget(null);
      const res = await getCloudSession(aid, sid, 0);
      if (requestId !== pendingSessionRequestRef.current) return;
      const isZakuraBot = res.session.origin?.platform === "zakurabot";
      setBotThreadId(isZakuraBot ? sid : null);
      if (autoBotFromInitialSessionRef.current) {
        autoBotFromInitialSessionRef.current = false;
        if (isZakuraBot) {
          const matchedAgent = agentsRef.current.find((a) => a.id === aid);
          if (matchedAgent?.spaceId) {
            setBotSpaceId(matchedAgent.spaceId);
            lastBotBySpaceRef.current.set(matchedAgent.spaceId, aid);
          }
          setBotTab(true);
        }
      }
      const prevSid = sessionIdRef.current;
      if (prevSid !== null && prevSid !== sid) {
        setTranscriptSwitchTick((n) => n + 1);
      }
      setSessionId(sid);
      setSessionAgentId(aid);
      sessionIdRef.current = sid;
      setEvents(res.events);
      const hasMore = Boolean(res.hasMore);
      setHasMoreHistory(hasMore);
      hasMoreHistoryRef.current = hasMore;
      oldestSeqRef.current = res.events[0]?.seq ?? 0;
      const sessionHasModel = Boolean(res.session.model);
      // ACP models belong to the selected adapter. Keep them out of the
      // Zakura catalog state so a later render cannot show the wrong list.
      setModel(res.session.kind === "acp"
        ? ""
        : sessionHasModel
          ? res.session.model!
          : agentDefaultsRef.current.model);
      setModelRouteId(res.session.kind === "acp"
        ? null
        : sessionHasModel
          ? res.session.modelRouteId
          : agentDefaultsRef.current.modelRouteId);
      if (res.session.reasoning) {
        setReasoning(res.session.reasoning as ComposerReasoningValue);
      } else {
        const legacy = localStorage.getItem(REASONING_KEY);
        setReasoning(
          legacy === "none"
            ? "off"
            : legacy === "default" || legacy === "off" || (legacy && legacy.length <= 64)
              ? (legacy as ComposerReasoningValue)
              : "default",
        );
      }
      draftsRef.current.set(`${aid}:${sid}`, res.session.draftText ?? "");
      setDraftRuntimeId(
        res.session.kind === "acp" && res.session.origin?.acpProfileId
          ? res.session.origin.acpProfileId
          : ZAKURA_RUNTIME_ID,
      );
      if (res.session.kind === "acp") {
        let hydrated: ChatAcpRuntimeView = {};
        for (const ev of res.events) {
          if (ev.type === "acp.runtime.updated") {
            hydrated = mergeAcpRuntime(hydrated, ev.payload as ChatAcpAuthStatus, {
              authoritative: true,
            });
            continue;
          }
          if (ev.type !== "session_update") continue;
          const p = ev.payload as {
            acpState?: AcpRuntimeState;
            acpError?: string;
            acpCommands?: ChatAcpCommand[];
            acpModeId?: string;
            acpModes?: { currentId?: string; available: Array<{ id: string; name: string }> };
            acpModels?: ChatAcpRuntimeView["models"];
            acpReasoning?: ChatAcpRuntimeView["reasoning"];
          };
          hydrated = mergeAcpRuntime(hydrated, {
            ...(p.acpState ? { state: p.acpState } : {}),
            ...(p.acpError ? { error: p.acpError, state: "closed" as const } : {}),
            ...(p.acpCommands ? { availableCommands: p.acpCommands } : {}),
            ...(p.acpModes
              ? { modes: p.acpModes }
              : p.acpModeId
                ? { modes: { currentId: p.acpModeId, available: hydrated.modes?.available ?? [] } }
                : {}),
            ...(p.acpModels ? { models: p.acpModels } : {}),
            ...(p.acpReasoning ? { reasoning: p.acpReasoning } : {}),
          });
        }
        setAcpRuntime(hydrated);
        void fetchAcpRuntime(aid, sid)
          .then((status) => {
            if (requestId !== pendingSessionRequestRef.current || sessionIdRef.current !== sid) {
              return;
            }
            setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
            if (status.state === "idle" || status.state === "active") {
              setAcpPreparingProfileId(null);
            }
            if (status.error) {
              toast.error(`Agent 启动失败：${status.error}`);
              notifyAcpStartFailed();
            }
          })
          .catch((err) => {
            if (requestId !== pendingSessionRequestRef.current || sessionIdRef.current !== sid) {
              return;
            }
            console.warn("[acp runtime]", err);
            const msg = err instanceof Error ? err.message : String(err);
            if (!/^HTTP 5\d\d$/.test(msg)) {
              toast.error(`Agent 状态获取失败：${msg}`);
            }
          });
      } else {
        setAcpRuntime(null);
      }
      setVariantByMessage({});
      setBranchByParent({});
      if (prevSid === sid) {
        const stash = editStashRef.current;
        editStashRef.current = null;
        setPaused(false);
        if (stash) {
          setAttachments(stash.attachments);
          previewsRef.current = stash.previews;
          setAttachmentPreviews({ ...stash.previews });
          setSelectedSkills(stash.skills);
        }
      }
      setEditingTarget(null);
      const maxSeq = res.events.reduce((m, e) => Math.max(m, e.seq), 0);
      seqRef.current = maxSeq;
      // 服务端队列随会话加载（其它设备排的消息也在这里）
      setQueue(res.queue ?? []);
      queueSeqRef.current = maxSeq;
      setSessions((prev) => {
        const others = prev.filter((s) => s.id !== sid);
        return [res.session, ...others].sort(
          (a, b) => +new Date(b.updatedAt) - +new Date(a.updatedAt),
        );
        });
    },
    [setPaused],
  );

  /**
   * Session switch with a visible pending state and a real failure path.
   *
   * Callers used to `void loadSession(...)`, so a rejected fetch was an unhandled
   * promise: the old transcript simply stayed on screen with no error and no way to
   * tell it had failed. The request counter drops stale responses when the user
   * clicks through several sessions quickly.
   */
  const loadSession = useCallback(
    async (aid: string, sid: string) => {
      const requestId = ++pendingSessionRequestRef.current;
      setPendingSessionId(sid);
      setMainPane("chat");
      try {
        await loadSessionInner(aid, sid, requestId);
      } catch (err) {
        if (requestId === pendingSessionRequestRef.current) {
          toast.error(
            `会话加载失败：${err instanceof Error ? err.message : String(err)}`,
          );
        }
      } finally {
        if (requestId === pendingSessionRequestRef.current) {
          setPendingSessionId(null);
        }
      }
    },
    [loadSessionInner],
  );

  const loadOlderMessages = useCallback(async () => {
    const aid = botTab && activeBotGroup ? activeBotGroup.id : agentId;
    const sid = sessionIdRef.current;
    const beforeSeq = oldestSeqRef.current;
    if (!aid || !sid || sessionAgentIdRef.current !== aid || beforeSeq <= 0) return;
    if (loadingOlderRef.current || !hasMoreHistoryRef.current) return;
    loadingOlderRef.current = true;
    setLoadingOlder(true);
    const prevHeight = scrollEl?.scrollHeight ?? 0;
    const prevTop = scrollEl?.scrollTop ?? 0;
    try {
      const res = aid.startsWith("grp_") || sid.startsWith("grp_")
        ? await api<{
            events: CloudAgentEvent[];
            hasMore?: boolean;
            reactions?: Record<string, BotMessageReaction[]>;
          }>(
            `/api/zakurabot/groups/${encodeURIComponent(sid)}?beforeSeq=${encodeURIComponent(String(beforeSeq))}&limit=100`,
            { cacheTtlMs: false },
          )
        : await getCloudSession(aid, sid, { beforeSeq });
      if (sessionIdRef.current !== sid) return;
      if ("reactions" in res && res.reactions) {
        const olderReactions = res.reactions;
        setBotGroupReactions((prev) => ({ ...olderReactions, ...prev }));
      }
      const hasMore = Boolean(res.hasMore) && res.events.length > 0;
      hasMoreHistoryRef.current = hasMore;
      setHasMoreHistory(hasMore);
      if (res.events.length === 0) return;
      setEvents((prev) => {
        const seen = new Set(prev.map((e) => e.seq));
        const older = res.events.filter((e) => !seen.has(e.seq));
        if (older.length === 0) {
          hasMoreHistoryRef.current = false;
          setHasMoreHistory(false);
          return prev;
        }
        const merged = [...older, ...prev];
        oldestSeqRef.current = merged[0]?.seq ?? beforeSeq;
        return merged;
      });
      requestAnimationFrame(() => {
        if (!scrollEl) return;
        scrollEl.scrollTop = prevTop + (scrollEl.scrollHeight - prevHeight);
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "加载更早消息失败");
    } finally {
      loadingOlderRef.current = false;
      setLoadingOlder(false);
    }
  }, [agentId, botTab, activeBotGroup, scrollEl]);

  const resetConversationEvents = useCallback(() => {
    setEvents([]);
    setHasMoreHistory(false);
    hasMoreHistoryRef.current = false;
    oldestSeqRef.current = 0;
  }, []);

  /** 点侧栏/顶栏头像：跳到对方正在看的位置（只跳一次，不持续跟随） */
  const applyPeerLocation = useCallback(
    (peer: PresenceLocation) => {
      setMainPane(peer.pane);
      setActiveProject(peer.project);
      if (peer.pane === "files" && peer.filePath) {
        const dir = Boolean(peer.fileDir);
        setCollabFile({ path: peer.filePath, dir });
        setFileRequest((prev) => {
          if (prev?.path === peer.filePath && Boolean(prev?.dir) === dir) return prev;
          fileNonceRef.current += 1;
          return { path: peer.filePath!, nonce: fileNonceRef.current, dir };
        });
      }
      if (!peer.sessionId || !peer.agentId) return;
      if (botTabRef.current) {
        setBotTab(false);
        setBotThreadId(null);
      }
      if (peer.agentId === agentId) {
        if (peer.sessionId !== sessionId) void loadSession(peer.agentId, peer.sessionId);
        return;
      }
      pendingSessionRequestRef.current += 1;
      setPendingSessionId(null);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setSessions([]);
      setProjects([]);
      setAcpRuntime(null);
      resetConversationEvents();
      pendingSessionRef.current = { agentId: peer.agentId, sessionId: peer.sessionId };
      setAgentId(peer.agentId);
    },
    [agentId, loadSession, resetConversationEvents, sessionId],
  );

  const goToPeer = useCallback(
    (userId: string) => {
      const peer = peers.find((p) => p.userId === userId);
      if (!peer) return;
      closeNavOnMobile();
      applyPeerLocation(peer);
    },
    [applyPeerLocation, closeNavOnMobile, peers],
  );

  useEffect(() => {
    if (!scrollEl) return;
    const onScroll = () => {
      if (scrollEl.scrollTop < 120) void loadOlderMessages();
    };
    scrollEl.addEventListener("scroll", onScroll, { passive: true });
    return () => scrollEl.removeEventListener("scroll", onScroll);
  }, [scrollEl, loadOlderMessages]);

  // 首屏未撑满视口时继续回拉，避免「还有历史但滚不到顶」
  useEffect(() => {
    if (!scrollEl || !hasMoreHistory || loadingOlder) return;
    // 切换会话期间跳过：此时视口里是骨架屏，高度必然「没撑满」，
    // 会立刻对着上一个会话的 hasMoreHistory 再发一次回拉请求，
    // 和正在进行的切换抢带宽、抢渲染。
    if (switchingSession) return;
    if (scrollEl.scrollHeight <= scrollEl.clientHeight + 48) {
      void loadOlderMessages();
    }
  }, [
    scrollEl,
    hasMoreHistory,
    loadingOlder,
    switchingSession,
    events.length,
    loadOlderMessages,
  ]);

  // —— Bot 群聊房间加载：群聊不是 Agent，独立于 agentId 加载 ——
  useEffect(() => {
    if (!authed || !botTab || !activeBotGroup) return;
    let cancelled = false;
    const targetGroupId = activeBotGroup.id;
    setAgentReady(false);
    try {
      localStorage.setItem(BOT_AGENT_KEY, targetGroupId);
    } catch {
      /* ignore */
    }
    (async () => {
      try {
        const chatModels = await listChatModels();
        if (cancelled) return;
        setHasChatRoute(chatModels.length > 0);
        setModels(chatModels);
        if (sessionIdRef.current !== targetGroupId) {
          await loadSession(targetGroupId, targetGroupId);
        }
        if (!cancelled) setAgentReady(true);
      } catch (err) {
        if (!cancelled) {
          toast.error(err instanceof Error ? err.message : String(err));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [authed, botTab, activeBotGroup?.id, loadSession]);

  // —— 切换 Agent：加载会话/配置/模型 ——
  useEffect(() => {
    if (!agentId || !authed) return;
    const inBotMode = botTabRef.current;
    setAgentReady(false);
    try {
      if (inBotMode) {
        if (!gatewaySpaceId(agentId)) localStorage.setItem(BOT_AGENT_KEY, agentId);
      } else {
        localStorage.setItem(AGENT_KEY, agentId);
      }
    } catch {
      /* ignore */
    }
    // 切换目标 Agent 时立刻清掉上一个 Agent 的会话状态，避免异步加载窗口内任何请求带着旧 sessionId 命中 404
    if (sessionAgentIdRef.current !== agentId) {
      pendingSessionRequestRef.current += 1;
      setPendingSessionId(null);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setBotThreadId(null);
      setBotGroupMembers([]);
      setBotGroupActiveMembers([]);
      setBotGroupReactions({});
      setBotReplyTarget(null);
      setAcpRuntime(null);
      resetConversationEvents();
      setQueue([]);
      seqRef.current = 0;
      queueSeqRef.current = 0;
      if (!inBotMode) {
        setSessions([]);
        setProjects([]);
      }
    }
    for (const url of Object.values(previewsRef.current)) URL.revokeObjectURL(url);
    previewsRef.current = {};
    setAttachmentPreviews({});
    setAttachments([]);
    setSelectedSkills([]);
    setDisabledGroupIds([]);
    setComposerCap({ skills: [], groups: [] });
    setFileRequest(null);
    const reqAtStart = pendingSessionRequestRef.current;
    let cancelled = false;
    (async () => {
      try {
        if (inBotMode) {
          if (agentId.startsWith("grp_")) {
            const chatModels = await listChatModels();
            if (cancelled) return;
            setHasChatRoute(chatModels.length > 0);
            setModels(chatModels);
            const pending = pendingSessionRef.current;
            pendingSessionRef.current = null;
            const targetSid = pending && pending.agentId === agentId ? pending.sessionId : agentId;
            if (sessionIdRef.current !== targetSid) {
              await loadSession(agentId, targetSid);
            }
            if (!cancelled) setAgentReady(true);
            return;
          }
          const [cfg, chatModels] = await Promise.all([
            getCloudConfig(agentId),
            listChatModels(),
          ]);
          if (cancelled) return;
          setHasChatRoute(cfg.hasChatRoute);
          setModel(cfg.cloud.model ?? "");
          setModelRouteId(cfg.cloud.modelRouteId ?? null);
          agentDefaultsRef.current = {
            model: cfg.cloud.model ?? "",
            modelRouteId: cfg.cloud.modelRouteId ?? null,
          };
          setFollowUpMode(cfg.cloud.followUpMode === "queue" ? "queue" : "steer");
          setModels(chatModels);
          const pending = pendingSessionRef.current;
          pendingSessionRef.current = null;
          if (pending && pending.agentId === agentId) {
            if (sessionIdRef.current !== pending.sessionId) {
              await loadSession(agentId, pending.sessionId);
            }
          }
          if (!cancelled) setAgentReady(true);
          return;
        }
        const [list, cfg, chatModels, projectRes] = await Promise.all([
          listCloudSessions(agentId, {
            kinds: kindsForSidebar(visibleKindsRef.current),
            limit: 200,
          }).then((r) => r.sessions),
          getCloudConfig(agentId),
          listChatModels(),
          gatewaySpaceId(agentId) ? Promise.resolve({ projects: [] as AgentProject[] }) : listAgentProjects(agentId).catch(() => ({ projects: [] as AgentProject[] })),
        ]);
        if (cancelled) return;
        void (gatewaySpaceId(agentId) ? Promise.resolve({ skills: [], groups: [] } as ComposerCapabilities) : fetchComposerCapabilities(agentId))
          .then((cap) => {
            if (!cancelled) setComposerCap(cap);
          })
          .catch(() => {});
        if (gatewaySpaceId(agentId)) {
          setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }]);
          defaultRuntimeRef.current = ZAKURA_RUNTIME_ID;
          setDraftRuntimeId(ZAKURA_RUNTIME_ID);
          setAcpRuntime(null);
        }
        if (!gatewaySpaceId(agentId)) void fetchAcpConfig(agentId)
          .then((res) => {
            if (cancelled) return;
            const extras = Object.values(res.config.agents)
              .filter((a) => a.enabled)
              .map((a) => ({
                id: a.id,
                label:
                  a.displayName ||
                  res.profiles.find((p) => p.id === a.id)?.displayName ||
                  a.id,
              }));
            setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }, ...extras]);
            const def = res.config.defaultRuntime || ZAKURA_RUNTIME_ID;
            defaultRuntimeRef.current = extras.some((e) => e.id === def) || def === ZAKURA_RUNTIME_ID
              ? def
              : ZAKURA_RUNTIME_ID;
            if (!sessionIdRef.current) setDraftRuntimeId(defaultRuntimeRef.current);
          })
          .catch(() => {
            if (!cancelled) setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }]);
          });
        setSessions(list);
        setProjects(projectRes.projects);
        setActiveProject(null);
        setSettingsProject(null);
        setHasChatRoute(cfg.hasChatRoute);
        setModel(cfg.cloud.model ?? "");
        setModelRouteId(cfg.cloud.modelRouteId ?? null);
        agentDefaultsRef.current = {
          model: cfg.cloud.model ?? "",
          modelRouteId: cfg.cloud.modelRouteId ?? null,
        };
        setFollowUpMode(cfg.cloud.followUpMode === "queue" ? "queue" : "steer");
        setModels(chatModels);
        const pending = pendingSessionRef.current;
        pendingSessionRef.current = null;
        // 有待发送 prompt 时开新会话草稿，避免挂在旧对话上
        if (pendingPromptRef.current && !gatewaySpaceId(agentId)) {
          setSessionId(null);
          setSessionAgentId(null);
          resetConversationEvents();
          seqRef.current = 0;
          setSessions(list);
        } else if (pending && pending.agentId === agentId) {
          if (sessionIdRef.current !== pending.sessionId) {
            await loadSession(agentId, pending.sessionId);
          }
        } else if (pendingSessionRequestRef.current === reqAtStart) {
          setSessionId(null);
          setSessionAgentId(null);
          setAcpRuntime(null);
          resetConversationEvents();
          seqRef.current = 0;
        }
        if (!cancelled) setAgentReady(true);
      } catch (err) {
        if (!cancelled) {
          toast.error(err instanceof Error ? err.message : String(err));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [agentId, authed, agentReloadTick, loadSession, resetConversationEvents]);

  useEffect(() => {
    if (!authed) return;
    try {
      localStorage.setItem(CHAT_MODE_KEY, botTab ? "bot" : "agent");
      if (botTab && currentSpaceId) {
        localStorage.setItem(BOT_SPACE_KEY, currentSpaceId);
      }
    } catch {
      /* ignore */
    }
  }, [authed, botTab, currentSpaceId]);

  // agentReady 后再同步 URL，避免首屏加载深链 session 前被清掉；Bot 模式空 Space（无 agentId）也同步
  useEffect(() => {
    if (!authed) return;
    if (!agentReady && !(botTab && currentSpaceId && !agentId && !activeBotGroup)) return;
    syncChatUrl(agentId, sessionId, {
      botMode: botTab,
      spaceId: botTab ? currentSpaceId : null,
      groupId: botTab && activeBotGroup ? activeBotGroup.id : null,
    });
  }, [authed, agentReady, agentId, sessionId, botTab, currentSpaceId, activeBotGroup]);

  // 引导深链：Agent 就绪后自动发送首条消息
  useEffect(() => {
    if (!agentId || gatewaySpaceId(agentId) || !authed || !agentReady || autoPromptSentRef.current) return;
    const prompt = pendingPromptRef.current;
    if (!prompt) return;
    autoPromptSentRef.current = true;
    pendingPromptRef.current = null;
    setInput(prompt);
    void (async () => {
      setSending(true);
      try {
        const created = await createCloudSession(agentId);
        setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
        setSessionId(created.id);
        setSessionAgentId(agentId);
        seqRef.current = 0;
        resetConversationEvents();
        await sendCloudMessage(agentId, created.id, prompt, null);
        await refreshSessions();
        await loadSession(agentId, created.id);
        focusComposerAfterPromptRef.current = true;
        // 清掉 URL 上的 prompt，避免刷新重复发送
        try {
          const url = new URL(window.location.href);
          url.searchParams.delete("prompt");
          window.history.replaceState({}, "", url.pathname + url.search);
        } catch {
          /* ignore */
        }
      } catch (err) {
        autoPromptSentRef.current = false;
        pendingPromptRef.current = prompt;
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        setSending(false);
        bindValueChange("");
      }
    })();
  }, [agentId, agentReady, authed, loadSession, refreshSessions, resetConversationEvents]);

  useEffect(() => {
    if (sending || !focusComposerAfterPromptRef.current) return;
    focusComposerAfterPromptRef.current = false;
    requestAnimationFrame(() => {
      scrollToBottom("smooth");
      composerRef.current?.focus({ preventScroll: true });
    });
  }, [sending, sessionId, scrollToBottom]);

  // —— 类型过滤变化：持久化并重载列表（不打断当前正在查看的对话） ——
  useEffect(() => {
    const prevKey = visibleKindsRef.current.join(",");
    const nextKey = visibleKinds.join(",");
    visibleKindsRef.current = visibleKinds;
    try {
      localStorage.setItem(KIND_FILTER_KEY, JSON.stringify(visibleKinds));
    } catch {
      /* ignore */
    }
    if (prevKey === nextKey || !agentId || !authed || botTabRef.current || gatewaySpaceId(agentId)) return;
    const targetAgent = agentId;
    let cancelled = false;
    void (async () => {
      try {
        await refreshSessions();
      } catch (err) {
        if (!cancelled && acpAuthAgentRef.current === targetAgent) {
          toast.error(err instanceof Error ? err.message : String(err));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅响应过滤变化
  }, [visibleKinds]);

  // —— 会话事件订阅（重连与 afterSeq 续传由传输层处理）——
  useEffect(() => {
    const targetId = botTab && activeBotGroup ? activeBotGroup.id : agentId;
    if (!sessionId || !targetId || sessionAgentId !== targetId) {
      setRealtimeOffline(false);
      return;
    }
    setRealtimeOffline(false);
    return subscribeCloudEvents(targetId, sessionId, seqRef.current, {
      onEvent: mergeEvent,
      onReady: () => setRealtimeOffline(false),
      onError: (msg) => {
        console.warn("[chat realtime]", msg);
        setRealtimeOffline(true);
      },
    });
  }, [agentId, botTab, activeBotGroup, sessionId, sessionAgentId, mergeEvent]);

  // —— 平台事件：其它会话新建/更新（含 Gateway）同步侧栏 ——
  useEffect(() => {
    if (!agentId || !authed) return;
    return subscribePlatformEvents(
      (ev) => {
        if (ev.type === "cloud_session_changed" && ev.agentId === agentId) {
          void refreshSessions().then((list) => {
            const cur = list.find((s) => s.id === sessionIdRef.current);
            if (!cur) return;
            const live = liveRef.current;
            const flashes: Array<keyof ComposerRemoteFlash> = [];
            if (cur.kind !== "acp") {
              if (cur.model) {
                if (cur.model !== live.model || cur.modelRouteId !== live.modelRouteId) {
                  flashes.push("model");
                  live.model = cur.model;
                  live.modelRouteId = cur.modelRouteId;
                }
                setModel(cur.model);
                setModelRouteId(cur.modelRouteId);
              }
            }
            if (cur.reasoning) {
              if (cur.reasoning !== live.reasoning) {
                flashes.push("reasoning");
                live.reasoning = cur.reasoning as ComposerReasoningValue;
              }
              setReasoning(cur.reasoning as ComposerReasoningValue);
            }
            if (sessionIdRef.current === cur.id) {
              const nextProject = cur.project ?? null;
              if (nextProject !== live.project) {
                flashes.push("project");
                live.project = nextProject;
              }
              setDraftProject(nextProject);
            }
            bumpFlash(flashes);
          });
        }
        if (ev.type === "agent_fs_changed" && ev.agentId === agentId) {
          if (ev.path === "/projects" || ev.path.startsWith("/projects/")) {
            void refreshProjects();
          }
        }
        if (ev.type === "agent_config_changed" && ev.agentId === agentId) {
          void getCloudConfig(agentId)
            .then((cfg) => {
              setHasChatRoute(cfg.hasChatRoute);
                            agentDefaultsRef.current = {
                model: cfg.cloud.model ?? "",
                modelRouteId: cfg.cloud.modelRouteId ?? null,
              };
              if (!sessionIdRef.current) {
                const nextModel = cfg.cloud.model ?? "";
                const nextRoute = cfg.cloud.modelRouteId ?? null;
                const live = liveRef.current;
                if (nextModel !== live.model || nextRoute !== live.modelRouteId) {
                  live.model = nextModel;
                  live.modelRouteId = nextRoute;
                  bumpFlash(["model"]);
                }
                setModel(nextModel);
                setModelRouteId(nextRoute);
              }
                                                        setFollowUpMode(cfg.cloud.followUpMode === "queue" ? "queue" : "steer");
                          })
            .catch(() => {});
        }
      },
      () => {
        void refreshSessions();
        void refreshProjects();
        void getCloudConfig(agentId)
          .then((cfg) => {
            setHasChatRoute(cfg.hasChatRoute);
                        agentDefaultsRef.current = {
              model: cfg.cloud.model ?? "",
              modelRouteId: cfg.cloud.modelRouteId ?? null,
            };
            if (!sessionIdRef.current) {
              setModel(cfg.cloud.model ?? "");
              setModelRouteId(cfg.cloud.modelRouteId ?? null);
            }
                                                setFollowUpMode(cfg.cloud.followUpMode === "queue" ? "queue" : "steer");
                      })
          .catch(() => {});
      },
    );
  }, [agentId, authed, refreshSessions, refreshProjects, bumpFlash]);

  // 新内容到达时跟随到底部（用户已向上翻阅时不打扰）
  useEffect(() => {
    syncScroll("smooth");
  }, [itemCount, runActive, syncScroll]);

  // 切换会话：直接落到底部，不做动画
  useEffect(() => {
    if (!sessionId) return;
    requestAnimationFrame(() => scrollToBottom("auto"));
  }, [sessionId, scrollToBottom]);

  useEffect(() => {
    latestInputRef.current = input;
  }, [input]);

  useLayoutEffect(() => {
    if (caretSnap === 0) return;
    const el = composerRef.current;
    if (!el) return;
    el.focus({ preventScroll: true });
    const n = el.value.length;
    el.setSelectionRange(n, n);
    el.scrollTop = el.scrollHeight;
  }, [caretSnap]);

  // 草稿即时落本地，随后同步到服务端，保证刷新和多设备打开都能恢复。
  useEffect(() => {
    if (!agentId || isGatewaySession) return;
    const expectedKey = sessionId ?? "__new__";
    // 会话或 Agent 刚切换但恢复 effect 尚未执行时，不能把旧会话的输入写到新 key 或发到新 Agent。
    if (draftKeyRef.current !== expectedKey || draftAgentRef.current !== agentId) return;
    const persistText = editStashRef.current?.input ?? input;
    const key = `${DRAFT_KEY_PREFIX}:${agentId}:${draftKeyRef.current}`;
    try {
      if (persistText) localStorage.setItem(key, persistText);
      else localStorage.removeItem(key);
    } catch {
      // 存储空间不足时，服务端同步仍然继续。
    }
    // 只有 session 明确归属当前 agentId 时才同步到服务端，杜绝切换瞬间用旧 sessionId 命中 404
    if (!sessionId || !sessionMatchesAgent) return;
    if (yjsReady) return;
    const targetAgent = agentId;
    const targetSession = sessionId;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      if (cancelled) return;
      void updateCloudSession(targetAgent, targetSession, { draftText: persistText }).catch((err) => {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 404) return;
        toast.error(err instanceof Error ? err.message : String(err));
      });
    }, 350);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [agentId, input, sessionId, sessionMatchesAgent, yjsReady, editingTarget, isGatewaySession]);

  useEffect(() => {
    if (!sessionId) return;
    setDraftProject(activeSession?.project ?? null);
  }, [sessionId, activeSession?.project]);

  // 切换会话或 Agent 时把当前草稿存起来，并恢复目标会话的草稿
  useEffect(() => {
    const nextKey = sessionId ?? "__new__";
    if (draftKeyRef.current === nextKey && draftAgentRef.current === agentId) return;
    const stash = editStashRef.current;
    const pending = stash ? stash.input : latestInputRef.current;
    const prevDraftSlot = `${draftAgentRef.current ?? ""}:${draftKeyRef.current}`;
    if (pending.trim()) draftsRef.current.set(prevDraftSlot, pending);
    else draftsRef.current.delete(prevDraftSlot);
    if (stash) {
      editStashRef.current = null;
      setPaused(false);
      setEditingTarget(null);
    }
    draftKeyRef.current = nextKey;
    draftAgentRef.current = agentId;
    const nextDraftSlot = `${agentId ?? ""}:${nextKey}`;
    let restored = draftsRef.current.get(nextDraftSlot) ?? "";
    if (!restored && agentId) {
      try {
        restored = localStorage.getItem(`${DRAFT_KEY_PREFIX}:${agentId}:${nextKey}`) ?? "";
      } catch {
        // Ignore unavailable local storage.
      }
    }
    latestInputRef.current = restored;
    setInput(restored);
  }, [agentId, sessionId, setPaused]);

  // 卸载时释放尚未发送的图片预览地址
  useEffect(() => {
    const previews = previewsRef;
    return () => {
      for (const url of Object.values(previews.current)) URL.revokeObjectURL(url);
      previews.current = {};
    };
  }, []);

  // —— 搜索弹框：⌘K / Ctrl+K ——
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSearchOpen(true);
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  async function openSearchHit(hit: CloudSearchHit) {
    autoBotFromInitialSessionRef.current = false;
    botNavigation.current++;
    if (botTab) {
      setBotTab(false);
      setBotThreadId(null);
    }
    setActiveProject(hit.project ?? null);
    setDraftProject(hit.project ?? null);
    setMainPane("chat");
    if (hit.agentId !== agentId) {
      pendingSessionRequestRef.current += 1;
      setPendingSessionId(null);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setSessions([]);
      setProjects([]);
      setAcpRuntime(null);
      resetConversationEvents();
      pendingSessionRef.current = { agentId: hit.agentId, sessionId: hit.id };
      setAgentId(hit.agentId);
    } else {
      await loadSession(hit.agentId, hit.id);
    }
  }

  /** 进入「新对话」草稿态：不落库，发消息时再创建会话 */
  function handleNewSession(project: string | null = activeProject) {
    if (!agentId) return;
    const sid = sessionIdRef.current;
    const current = sessions.find((s) => s.id === sid);
    // prepareAcpDraft 预创建的会话若始终没有发过消息，视为未使用直接删掉，
    // 避免侧栏堆积一堆「ACP · xxx」空会话。
    if (sid && current?.kind === "acp" && !events.some((e) => e.type === "user_message")) {
      void discardUnusedAcpDraft(agentId, sid);
    }
    pendingSessionRequestRef.current += 1;
    setPendingSessionId(null);
    setAcpPreparingProfileId(null);
    if (sid !== null) {
      setTranscriptSwitchTick((n) => n + 1);
    }
    setSessionId(null);
    setSessionAgentId(null);
    sessionIdRef.current = null;
    resetConversationEvents();
    setVariantByMessage({});
    setBranchByParent({});
    seqRef.current = 0;
    queueSeqRef.current = 0;
    setQueue([]);
    setEditingTarget(null);
    setAcpRuntime(null);
    setDraftRuntimeId(defaultRuntimeRef.current);
    setDraftProject(project);
    clearAttachments();
    setSelectedSkills([]);
    setMainPane("chat");
    composerRef.current?.focus();
  }

  function handleSelectSwitcherTarget(_spaceId: string, nextAgentId: string) {
    autoBotFromInitialSessionRef.current = false;
    botNavigation.current++;
    setBotAccountOpen(false);
    const wasBotTab = botTab;
    if (!wasBotTab && nextAgentId === agentId) {
      closeNavOnMobile();
      return;
    }
    // 切换 Agent / 退出 Bot 模式时同步清空当前会话状态，二者互不对应、互不串台
    pendingSessionRequestRef.current += 1;
    pendingSessionRef.current = null;
    setPendingSessionId(null);
    setBotTab(false);
    setBotSpaceId(null);
    setBotThreadId(null);
    setActiveBotGroup(null);
    setSessionId(null);
    setSessionAgentId(null);
    sessionIdRef.current = null;
    setActiveProject(null);
    setSettingsProject(null);
    setDraftProject(null);
    setAcpPreparingProfileId(null);
    setAcpRuntime(null);
    setEditingTarget(null);
    resetConversationEvents();
    setVariantByMessage({});
    setBranchByParent({});
    setQueue([]);
    seqRef.current = 0;
    queueSeqRef.current = 0;
    clearAttachments();
    setSelectedSkills([]);
    setSessions([]);
    setProjects([]);
    goPane("chat");
    setTranscriptSwitchTick((n) => n + 1);
    if (nextAgentId !== agentId) {
      setAgentId(nextAgentId);
    } else {
      // Bot 模式中恰好选中过同 ID 的 Bot 时，切回 Agent 模式必须重新拉取完整 Agent 会话与配置
      setAgentReloadTick((n) => n + 1);
    }
    closeNavOnMobile();
  }

  function handleSelectSwitcherBot(targetSpaceId: string) {
    autoBotFromInitialSessionRef.current = false;
    setBotAccountOpen(false);
    goPane("chat");
    setSidebarOpen(true);
    if (botTab && currentSpaceId === targetSpaceId) {
      return;
    }
    // Bot 模式与 Agent 模式彼此独立：进入 Bot 模式只绑定目标 Space，不沿用 Agent 模式的会话或 Agent 选中态
    botNavigation.current++;
    pendingSessionRequestRef.current += 1;
    pendingSessionRef.current = null;
    setPendingSessionId(null);
    setBotTab(true);
    setBotSpaceId(targetSpaceId);
    setBotThreadId(null);
    setActiveBotGroup(null);
    setSessionId(null);
    setSessionAgentId(null);
    sessionIdRef.current = null;
    setAgentId(null);
    setAgentReady(false);
    setSessions([]);
    setProjects([]);
    setActiveProject(null);
    setSettingsProject(null);
    setDraftProject(null);
    setAcpPreparingProfileId(null);
    setAcpRuntime(null);
    setEditingTarget(null);
    resetConversationEvents();
    setVariantByMessage({});
    setBranchByParent({});
    setQueue([]);
    seqRef.current = 0;
    queueSeqRef.current = 0;
    clearAttachments();
    setSelectedSkills([]);
    setTranscriptSwitchTick((n) => n + 1);
  }

  function enterProject(slug: string) {
    setActiveProject(slug);
    const current = sessions.find((s) => s.id === sessionId);
    if (!current || current.project !== slug) {
      handleNewSession(slug);
    } else {
      setDraftProject(slug);
      setMainPane("chat");
    }
  }

  function leaveProject() {
    setActiveProject(null);
    const current = sessions.find((s) => s.id === sessionId);
    if (!current) setDraftProject(null);
  }

  async function discardUnusedAcpDraft(aid: string, sid: string) {
    try {
      await deleteCloudSession(aid, sid);
      setSessions((prev) => prev.filter((s) => s.id !== sid));
    } catch {
      // 删除失败就保留，用户仍可手动删除。
    }
  }

  /** 新建 Routine：开新对话，让 Agent 用 create_routine 创建 */
  function handleAskAgentCreateSchedule(goal: string) {
    if (!agentId || sending || runActive) return;
    const prompt = [
      "请用 create_routine 为我创建定时或事件任务（Routine）。",
      "根据下面描述自行决定名称、触发方式（cron / @every / CRON_TZ=…，或 Slack/GitHub/webhook listener）和任务意图，创建后用一两句话确认。",
      "任务说明写成意图，不要写死某次工具调用。能听事件就不要用短间隔轮询。",
      "若任务会写文件，create_routine 必须带 project（工作区项目 slug）。",
      projects.length
        ? `当前项目：${projects.map((p) => `${p.name}（${p.slug}）`).join("、")}`
        : "还没有项目时，可先在主页创建项目。写文件的任务再绑有工作区的项目。",
      "",
      goal.trim(),
    ].join("\n");
    setMainPane("chat");
    handleNewSession();
    closeNavOnMobile();
    void (async () => {
      setSending(true);
      setInput(prompt);
      try {
        const created = await createCloudSession(agentId);
        setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
        draftKeyRef.current = created.id;
        setSessionId(created.id);
        setSessionAgentId(agentId);
        sessionIdRef.current = created.id;
        seqRef.current = 0;
        resetConversationEvents();
        await sendCloudMessage(agentId, created.id, prompt, null, undefined, runOptions);
        await refreshSessions();
        focusComposerAfterPromptRef.current = true;
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        setSending(false);
        bindValueChange("");
      }
    })();
  }

  async function handleDeleteSession(sid: string) {
    if (!agentId) return;
    if (!(await confirm({ title: "删除该对话？", confirmLabel: "删除" }))) return;
    try {
      await deleteCloudSession(agentId, sid);
      const next = sessions.filter((s) => s.id !== sid);
      setSessions(next);
      if (sessionId === sid) {
        if (next[0]) await loadSession(agentId, next[0].id);
        else {
          setSessionId(null);
          setSessionAgentId(null);
          resetConversationEvents();
          seqRef.current = 0;
        }
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleArchiveSession(sid: string) {
    if (!agentId) return;
    try {
      await updateCloudSession(agentId, sid, { status: "archived" });
      const next = sessions.filter((s) => s.id !== sid);
      setSessions(next);
      if (sessionId === sid) {
        if (next[0]) await loadSession(agentId, next[0].id);
        else {
          setSessionId(null);
          setSessionAgentId(null);
          resetConversationEvents();
          seqRef.current = 0;
        }
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleForkSession(sid: string) {
    if (!agentId) return;
    try {
      const result = await forkCloudSession(agentId, sid);
      const forked = result.session;
      if (!forked) throw new Error("Fork 会话创建成功，但无法读取新会话");
      setSessions((prev) => [forked, ...prev.filter((s) => s.id !== forked.id)]);
      await loadSession(agentId, forked.id);
      toast.success("已从该会话 Fork，新会话不会修改原会话");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  /** 锁定会话（Gateway）操作前自动 Fork，返回可写会话 id */
  async function forkToWritableSession(sourceSid: string): Promise<string> {
    if (!agentId) throw new Error("未选择 Agent");
    const result = await forkCloudSession(agentId, sourceSid);
    const forked = result.session;
    if (!forked) throw new Error("Fork 成功，但无法读取新会话");
    setSessions((prev) => [forked, ...prev.filter((s) => s.id !== forked.id)]);
    await loadSession(agentId, forked.id);
    toast.success("已自动 Fork，在新会话中继续");
    return forked.id;
  }

  async function commitRename() {
    const sid = renamingId;
    const title = renameValue.trim();
    setRenamingId(null);
    if (!sid || !title || !agentId) return;
    const current = sessions.find((s) => s.id === sid);
    if (current?.title === title) return;
    try {
      const updated = await updateCloudSession(agentId, sid, { title });
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, ...updated } : s)));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleMoveSession(sid: string, project: string | null) {
    if (!agentId) return;
    try {
      const updated = await updateCloudSession(agentId, sid, { project });
      setSessions((prev) => prev.map((s) => (s.id === sid ? updated : s)));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleSessionProjectChange(next: string | null) {
    setDraftProject(next);
    setActiveProject(next);
    liveRef.current.project = next;
    const sid = sessionIdRef.current;
    if (!agentId || !sid) return;
    const current = sessions.find((s) => s.id === sid);
    const unusedAcp =
      current?.kind === "acp" && !events.some((e) => e.type === "user_message");
    if (unusedAcp && draftRuntimeId !== ZAKURA_RUNTIME_ID) {
      try {
        setAcpPreparingProfileId(draftRuntimeId);
        await discardUnusedAcpDraft(agentId, sid);
        const prepared = await prepareAcpDraft(agentId, draftRuntimeId, next);
        const created = prepared.session;
        setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
        setSessionId(created.id);
        setSessionAgentId(agentId);
        sessionIdRef.current = created.id;
        draftKeyRef.current = created.id;
        setAcpRuntime(prepared.runtime);
        resetConversationEvents();
        seqRef.current = 0;
        queueSeqRef.current = 0;
        setQueue([]);
        if (prepared.runtime.state !== "starting") {
          setAcpPreparingProfileId(null);
        }
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
        setAcpPreparingProfileId(null);
      }
      return;
    }
    await handleMoveSession(sid, next);
  }

  async function submitNewProject() {
    if (!agentId) return;
    const name = newProjectName.trim();
    if (!name) {
      toast.error("请填写项目名");
      return;
    }
    setNewProjectBusy(true);
    try {
      const res = await createAgentProject(agentId, {
        name,
        description: newProjectDesc.trim() || undefined,
        withWorkspace: newProjectWithWorkspace || Boolean(newProjectGit.trim()),
        ...(newProjectGit.trim() ? { gitUrl: newProjectGit.trim() } : {}),
      });
      if (res.cloneError) toast.error(`项目已创建，克隆失败：${res.cloneError}`);
      else toast.success("已创建项目");
      setNewProjectOpen(false);
      setNewProjectName("");
      setNewProjectDesc("");
      setNewProjectGit("");
      setNewProjectWithWorkspace(false);
      await refreshProjects();
      enterProject(res.project.slug);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setNewProjectBusy(false);
    }
  }

  async function handleDeleteProject(slug: string) {
    if (!agentId) return;
    const rec = projects.find((p) => p.slug === slug);
    const ok = await confirm({
      title: `删除项目 ${rec?.name ?? slug}？`,
      description: rec?.hasWorkspace
        ? `将删除项目记录和工作区目录 ${rec.path}。该项目下的对话（含子代理）和定时任务会解绑，不会被删掉。`
        : "将删除项目记录。该项目下的对话（含子代理）和定时任务会解绑，不会被删掉。",
      confirmLabel: "删除",
      destructive: true,
    });
    if (!ok) return;
    try {
      await deleteAgentProject(agentId, slug);
      setProjects((prev) => prev.filter((p) => p.slug !== slug));
      setSessions((prev) => prev.map((s) => (s.project === slug ? { ...s, project: null } : s)));
      if (activeProject === slug) setActiveProject(null);
      if (settingsProject === slug) {
        setSettingsProject(null);
        setMainPane("projects");
      }
      toast.success("已删除项目");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  function openProjectDir(slug: string) {
    goPane("files");
    fileNonceRef.current += 1;
    const path = `/projects/${slug}`;
    setFileRequest({ path, nonce: fileNonceRef.current, dir: true });
    setCollabFile({ path, dir: true });
  }

  function parentForSend(): string | null | undefined {
    const last = turns[turns.length - 1];
    if (!last) return null;
    return last.activeRunId ?? undefined;
  }

  /** 稳定引用：工具行会以它作为 memo 依赖，重建会让缓存全部失效 */
  const openFileInPanel = useCallback((path: string) => {
    goPane("files");
    fileNonceRef.current += 1;
    setFileRequest({ path, nonce: fileNonceRef.current });
    setCollabFile({ path, dir: false });
  }, [goPane]);

  /** 图片附件的本地预览：object URL 由 previewsRef 统一持有并释放 */
  function dropPreview(path: string) {
    const url = previewsRef.current[path];
    if (!url) return;
    URL.revokeObjectURL(url);
    const next = { ...previewsRef.current };
    delete next[path];
    previewsRef.current = next;
    setAttachmentPreviews(next);
  }

  function clearAttachments() {
    for (const url of Object.values(previewsRef.current)) URL.revokeObjectURL(url);
    previewsRef.current = {};
    setAttachmentPreviews({});
    setAttachments([]);
  }

  /**
   * 编辑排队消息：从服务端队列摘回主输入框（保留换行与附件），
   * 复用完整输入能力（图片/文件/模型选项），改完再发送即可。
   */
  function handleQueuedEdit(messageId: string) {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid) return;
    const item = queueRef.current.find((m) => m.messageId === messageId);
    if (!item) return;
    if (editingTarget) {
      toast.error("正在编辑历史消息，先发送或取消后再改排队消息");
      return;
    }
    if (latestInputRef.current.trim() || attachments.length > 0) {
      toast.error("输入框还有未发送的内容，先发送或清空后再编辑排队消息");
      return;
    }
    setQueue((prev) => prev.filter((m) => m.messageId !== messageId));
    bindValueChange(item.content);
    latestInputRef.current = item.content;
    if (item.attachments?.length) setAttachments(item.attachments);
    void removeQueuedMessage(aid, sid, messageId).catch((err) => {
      toast.error(err instanceof Error ? err.message : String(err));
    });
    setCaretSnap((n) => n + 1);
  }

  function handleQueuedRemove(messageId: string) {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid) return;
    setQueue((prev) => prev.filter((m) => m.messageId !== messageId));
    void removeQueuedMessage(aid, sid, messageId).catch((err) => {
      toast.error(err instanceof Error ? err.message : String(err));
    });
  }

  /** 立即发送：打断当前 Run，只用这一条马上开新回合 */
  function handleQueuedInterrupt(messageId: string) {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid) return;
    // 立刻出队：服务端 claim 后 queue_update 也会收敛；先消掉等待感
    setQueue((prev) => prev.filter((m) => m.messageId !== messageId));
    void interruptWithQueuedMessage(aid, sid, messageId).catch((err) => {
      toast.error(err instanceof Error ? err.message : String(err));
    });
  }

  /** 空输入框按 ↑：召回最近排队的消息进输入框编辑（Codex edit_queued_message） */
  function handleRecallQueued() {
    const last = queueRef.current[queueRef.current.length - 1];
    if (!last) return;
    handleQueuedEdit(last.messageId);
  }

  function leaveEditMode(restore: boolean) {
    const stash = editStashRef.current;
    editStashRef.current = null;
    setPaused(false);
    setEditingTarget(null);
    if (!restore || !stash) return;
    setAttachments(stash.attachments);
    previewsRef.current = stash.previews;
    setAttachmentPreviews({ ...stash.previews });
    setSelectedSkills(stash.skills);
  }

  /**
   * 编辑已发送消息：召回 Composer（复用附件/换行/模型选项等完整能力）。
   * 原消息不删除 —— 发送后按 parentKey 成为兄弟分支变体。
   * 草稿留在 Yjs 里，不覆盖其他人正在输入的内容。
   */
  function handleEditStart(
    messageId: string,
    parentKey: string,
    content: string,
    msgAttachments: CloudAgentAttachment[],
  ) {
    if (runActive) return;
    if (!editStashRef.current) {
      editStashRef.current = {
        input: latestInputRef.current,
        attachments: attachments,
        previews: { ...previewsRef.current },
        skills: selectedSkills,
      };
    }
    setPaused(true);
    setEditingTarget({ messageId, parentKey });
    setInput(content);
    latestInputRef.current = content;
    setAttachments(msgAttachments);
    setSelectedSkills([]);
    setCaretSnap((n) => n + 1);
  }

  /** 取消编辑：恢复进入前的草稿，不写空进协同文档 */
  function handleEditCancel() {
    leaveEditMode(true);
    setCaretSnap((n) => n + 1);
  }

  function removeAttachment(path: string) {
    dropPreview(path);
    setAttachments((prev) => prev.filter((a) => a.path !== path));
  }

  /** 单个附件上限；服务端 multipart 也按这个量级设限 */
  const MAX_UPLOAD_BYTES = (sessionId && botThreadId === sessionId ? 16 : 32) * 1024 * 1024;
  /** 一条消息最多挂多少个附件 */
  const MAX_ATTACHMENTS = 10;

  /**
   * 附件先上传到工作区 /uploads，发送时把元数据挂在消息上。
   * 每个文件独立并发上传：一个失败不影响其余文件，也不必排队等前一个传完。
   */
  async function handleAttachFiles(files: File[]) {
    const uploadTargetId = botTab && activeBotGroup ? activeBotGroup.id : agentId;
    if (files.length === 0 || !uploadTargetId) return;
    if (!activeBotGroup && !agent?.enableComputer && !(sessionId && botThreadId === sessionId)) {
      toast.error("该 Agent 未开启电脑环境，无法上传文件");
      return;
    }

    const accepted: File[] = [];
    for (const f of files) {
      if (f.size === 0) {
        toast.error(`${f.name}：空文件，已跳过`);
        continue;
      }
      if (f.size > MAX_UPLOAD_BYTES) {
        toast.error(`${f.name}：超过 ${formatSize(MAX_UPLOAD_BYTES)} 上限`);
        continue;
      }
      accepted.push(f);
    }
    if (accepted.length === 0) return;

    const room = MAX_ATTACHMENTS - attachments.length - uploads.length;
    if (room <= 0) {
      toast.error(`一条消息最多 ${MAX_ATTACHMENTS} 个附件`);
      return;
    }
    if (accepted.length > room) {
      toast.error(`一条消息最多 ${MAX_ATTACHMENTS} 个附件，已保留前 ${room} 个`);
      accepted.length = room;
    }

    await Promise.all(accepted.map((f) => uploadOne(uploadTargetId, f)));
  }

  async function uploadOne(targetAgentId: string, file: File) {
    const id = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
    const controller = new AbortController();
    uploadAbortsRef.current.set(id, controller);
    setUploads((prev) => [...prev, { id, name: file.name, size: file.size, progress: 0 }]);

    try {
      const safeName = file.name.replace(/[\\/:*?"<>|]+/g, "_");
      const form = new FormData();
      form.append("file", file);
      const uploadEndpoint = targetAgentId.startsWith("grp_")
        ? `/api/zakurabot/groups/${encodeURIComponent(targetAgentId)}/files`
        : `/api/zakurabot/agents/${encodeURIComponent(targetAgentId)}/files`;
      const botFile = sessionId && botThreadId === sessionId
        ? (await api<{file: {id: string; path: string}}>(uploadEndpoint, {method: "POST", body: form, signal: controller.signal})).file : null;
      const res = botFile ?? await fsUploadWithProgress(
        targetAgentId,
        `/uploads/${id}-${safeName}`,
        file,
        {
          signal: controller.signal,
          onProgress: (ratio) =>
            setUploads((prev) =>
              prev.map((u) => (u.id === id ? { ...u, progress: ratio } : u)),
            ),
        },
      );
      const isImage = file.type.startsWith("image/");
      setAttachments((prev) => [
        ...prev,
        {
          name: file.name,
          path: res.path,
          ...(botFile ? { id: botFile.id } : {}),
          mime: file.type || "application/octet-stream",
          size: file.size,
          kind: isImage ? "image" : "file",
        },
      ]);
      if (isImage) {
        const next = { ...previewsRef.current, [res.path]: URL.createObjectURL(file) };
        previewsRef.current = next;
        setAttachmentPreviews(next);
      }
    } catch (err) {
      // 用户主动取消不是错误，不弹提示
      if (!(err instanceof DOMException && err.name === "AbortError")) {
        toast.error(`${file.name}：${err instanceof Error ? err.message : String(err)}`);
      }
    } finally {
      uploadAbortsRef.current.delete(id);
      setUploads((prev) => prev.filter((u) => u.id !== id));
    }
  }

  const cancelUpload = useCallback((id: string) => {
    uploadAbortsRef.current.get(id)?.abort();
  }, []);

  // 离开页面时中止在途上传
  useEffect(() => {
    const aborts = uploadAbortsRef.current;
    return () => {
      for (const controller of aborts.values()) controller.abort();
      aborts.clear();
    };
  }, []);

  /**
   * 真正打 API 发一条消息（串行链内执行）。会话不存在则先创建；
   * 服务端根据运行状态决定：空闲直接开 Run，运行中/有排队则入服务端队列
   * （steer 项在下一工具批后注入，queue 项等回合结束按 FIFO 发出）。
   */
  async function dispatchOutbound(
    content: string,
    sentAttachments: CloudAgentAttachment[],
    parentRunId: string | null | undefined,
    sentPreviews: Record<string, string>,
    sentSkills: string[],
    sentReplyTo?: BotReplyTarget | null,
  ) {
    const groupTargetId = botTab && activeBotGroup ? activeBotGroup.id : (agentId?.startsWith("grp_") ? agentId : null);
    if (!groupTargetId && !agentId) return;
    setSending(true);
    try {
      if (groupTargetId) {
        const groupAtts = (
          sentAttachments as Array<CloudAgentAttachment & { id?: string }>
        )
          .filter((item): item is CloudAgentAttachment & { id: string } =>
            typeof item.id === "string" && item.id.length > 0,
          )
          .map((item) => ({ fileId: item.id }));
        await api(`/api/zakurabot/groups/${encodeURIComponent(groupTargetId)}/messages`, {
          method: "POST",
          json: {
            content,
            ...(sentReplyTo?.messageId ? { replyToMessageId: sentReplyTo.messageId } : {}),
            ...(groupAtts.length > 0 ? { attachments: groupAtts } : {}),
          },
        });
        scrollToBottom("smooth");
        for (const url of Object.values(sentPreviews)) URL.revokeObjectURL(url);
        return;
      }
      if (!agentId) return;
      let sid = sessionIdRef.current;
      if (sid && sessions.find((s) => s.id === sid)?.origin?.channel === "openai-gateway") {
        sid = await forkToWritableSession(sid);
      }
      if (!sid) {
        const acpProfile =
          draftRuntimeId !== ZAKURA_RUNTIME_ID ? draftRuntimeId : undefined;
        const created = await createCloudSession(
          agentId,
          undefined,
          {
            ...(draftProject ? { project: draftProject } : {}),
            ...(acpProfile
              ? {
                  kind: "acp" as const,
                  origin: { runtime: "acp" as const, acpProfileId: acpProfile },
                }
              : {}),
          },
        );
        setSessions((prev) => [created, ...prev]);
        await updateCloudSession(agentId, created.id, {
          // ACP 会话的模型/思考强度由所选 Agent 自己管理，
          // 写入 Zakura 的值会在下次加载时误导 composer。
          ...(acpProfile ? {} : { model: model || null, modelRouteId, reasoning }),
          draftText: "",
        });
        draftKeyRef.current = created.id;
        setSessionId(created.id);
        setSessionAgentId(agentId);
        sessionIdRef.current = created.id;
        seqRef.current = 0;
        queueSeqRef.current = 0;
        resetConversationEvents();
        setQueue([]);
        sid = created.id;
      }
      const res = await sendCloudMessage(
        agentId,
        sid,
        content,
        parentRunId,
        sentAttachments,
        runOptions,
      );
      if (draftRuntimeId !== ZAKURA_RUNTIME_ID) {
        const targetSid = sid;
        void fetchAcpRuntime(agentId, targetSid)
          .then((status) => {
            if (sessionIdRef.current !== targetSid) return;
            setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
          })
          .catch((err) => {
            console.warn("[acp runtime]", err);
          });
      }
      // 服务端入队：乐观补一条占位，快照事件到达后全量对齐
      if (res.queued && res.messageId) {
        const mid = res.messageId;
        setQueue((prev) =>
          prev.some((m) => m.messageId === mid)
            ? prev
            : [
                ...prev,
                {
                  messageId: mid,
                  content,
                  attachments: sentAttachments,
                  mode: res.mode === "queue" ? "queue" : "steer",
                  createdAt: new Date().toISOString(),
                },
              ],
        );
      }
      await refreshSessions();
      scrollToBottom("smooth");
      for (const url of Object.values(sentPreviews)) URL.revokeObjectURL(url);
    } catch (err) {
      // 还原输入与附件（含图片预览），用户可修改后重发
      bindValueChange(content);
      latestInputRef.current = content;
      setAttachments(sentAttachments);
      previewsRef.current = { ...previewsRef.current, ...sentPreviews };
      setAttachmentPreviews({ ...previewsRef.current });
      setSelectedSkills(sentSkills);
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSending(false);
    }
  }

  /**
   * 发送：内容立即离开输入框，实际 POST 走串行链保证到达顺序。
   * 运行中无需特判——服务端统一决定注入 / 排队 / 直接开新回合。
   */
  function handleSend() {
    if (!agentId && !(botTab && activeBotGroup)) return;
    const content = input.trim();
    if ((!content && attachments.length === 0) || uploads.length > 0) return;
    const sentAttachments = attachments;
    const sentPreviews = previewsRef.current;
    const sentSkills = selectedSkills;
    const sentReplyTo = botReplyTarget;
    const parentRunId = parentForSend();

    // 编辑态：不追加新回合，而是按 parentKey 建分支变体；草稿仍留在协同文档里
    const editing = editingTarget;
    if (editing) {
      leaveEditMode(true);
      sendChainRef.current = sendChainRef.current
        .catch(() => {})
        .then(() => handleEditSend(editing.parentKey, content, sentAttachments));
      return;
    }

    bindValueChange("");
    latestInputRef.current = "";
    draftsRef.current.delete(`${draftAgentRef.current ?? ""}:${draftKeyRef.current}`);
    previewsRef.current = {};
    setAttachmentPreviews({});
    setAttachments([]);
    setSelectedSkills([]);
    setBotReplyTarget(null);

    sendChainRef.current = sendChainRef.current
      .catch(() => {})
      .then(() =>
        dispatchOutbound(content, sentAttachments, parentRunId, sentPreviews, sentSkills, sentReplyTo),
      );
  }

  async function handleRegenerate(messageId: string) {
    if (!agentId || !sessionId || runActive) return;
    try {
      let sid = sessionId;
      if (isGatewaySession) {
        sid = await forkToWritableSession(sessionId);
      }
      await regenerateCloudRun(agentId, sid, messageId, runOptions);
      setVariantByMessage((prev) => {
        const next = { ...prev };
        delete next[messageId];
        return next;
      });
      await refreshSessions();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleEditSend(
    parentKey: string,
    content: string,
    sentAttachments: CloudAgentAttachment[] = [],
  ) {
    if (!agentId || !sessionId || runActive) return;
    if (!content.trim() && sentAttachments.length === 0) return;
    try {
      let sid = sessionId;
      if (isGatewaySession) {
        sid = await forkToWritableSession(sessionId);
      }
      await sendCloudMessage(
        agentId,
        sid,
        content.trim(),
        parentKey === "" ? null : parentKey,
        sentAttachments.length > 0 ? sentAttachments : undefined,
        runOptions,
        undefined,
        undefined,
        turns.find((turn) => turn.message.id === editingTarget?.messageId)?.items.filter((item) => item.kind === "user").find((item) => item.id === editingTarget?.messageId)?.context,
      );
      setBranchByParent((prev) => {
        const next = { ...prev };
        delete next[parentKey];
        return next;
      });
      await refreshSessions();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleCancel() {
    const groupTargetId = botTab && activeBotGroup ? activeBotGroup.id : (agentId?.startsWith("grp_") ? agentId : null);
    if (groupTargetId) {
      try {
        await api(`/api/zakurabot/groups/${encodeURIComponent(groupTargetId)}/stop`, { method: "POST" });
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      }
      return;
    }
    if (!agentId || !sessionId) return;
    try {
      await cancelCloudRun(agentId, sessionId);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleContinue() {
    if (!agentId || !sessionId || runActive || sending) return;
    setSending(true);
    try {
      let sid = sessionId;
      if (isGatewaySession) {
        sid = await forkToWritableSession(sessionId);
      }
      await continueCloudRun(agentId, sid, runOptions);
      await refreshSessions();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSending(false);
    }
  }

  async function handleCompactContext() {
    if (!agentId || !sessionId || runActive || compactingContext) return;
    setCompactingContext(true);
    try {
      const result = await compactCloudSession(agentId, sessionId);
      await loadSession(agentId, sessionId);
      const saved = Math.max(0, result.beforeTokens - result.afterTokens);
      toast.success(
        !result.compacted
          ? "当前上下文无需压缩"
          : saved > 0
            ? `已压缩上下文，约释放 ${saved.toLocaleString("zh-CN")} tokens`
            : "已压缩上下文",
      );
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCompactingContext(false);
    }
  }

  async function handleModelSelection(value: string | null, routeId: string | null) {
    if (!agentId || !value) return;
    setModel(value);
    setModelRouteId(routeId);
    liveRef.current.model = value;
    liveRef.current.modelRouteId = routeId;
    try {
      if (sessionId && sessionMatchesAgent) {
        await updateCloudSession(agentId, sessionId, {
          model: value,
          modelRouteId: routeId || null,
        });
      } else {
        await saveCloudConfig(agentId, {
          model: value,
          modelRouteId: routeId || null,
        });
        agentDefaultsRef.current = { model: value, modelRouteId: routeId };
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  function handleReasoningChange(value: ComposerReasoningValue) {
    setReasoning(value);
    liveRef.current.reasoning = value;
    if (sessionId && agentId && sessionMatchesAgent) {
      void updateCloudSession(agentId, sessionId, { reasoning: value }).catch((err) => {
        if (err instanceof ApiError && err.status === 404) return;
        toast.error(err instanceof Error ? err.message : String(err));
      });
    } else {
      localStorage.setItem(REASONING_KEY, value);
    }
  }

  type ChatSettingsPatch = { followUpMode?: CloudAgentFollowUpMode };

  const persistChatSettings = useCallback(
    async (patch: ChatSettingsPatch) => {
      if (!agentId) return;
      const body: Parameters<typeof saveCloudConfig>[1] = {};
      if (patch.followUpMode !== undefined) body.followUpMode = patch.followUpMode;
      await saveCloudConfig(agentId, body);
    },
    [agentId],
  );

  const {
    status: settingsSaveStatus,
    error: settingsSaveError,
    saveNow: saveSettingsNow,
  } = useAutoSave(persistChatSettings, { debounceMs: 550 });

  const modelItems = useMemo<ComposerModelItem[]>(() => {
    const items: ComposerModelItem[] = models.map((m) => ({
      value: m.alias,
      label: m.name,
      hint: m.upstream,
      keywords: [m.alias, m.upstream ?? ""].filter(Boolean),
      reasoning: m.reasoning,
      reasoningLevels: m.reasoningLevels,
      defaultReasonLevel: m.defaultReasonLevel,
      providers: m.providers,
    }));
    // 配置里存着的模型可能已从模型列表里下线，仍要能显示当前选中项
    if (model && !models.some((m) => m.alias === model)) {
      items.push({ value: model, label: model });
    }
    return items;
  }, [models, model]);

  /** 空 model 时展示团队默认（或列表首项），不引入「默认模型」哨兵项 */
  const displayModel = useMemo(() => {
    if (model) return model;
    return models.find((m) => m.isDefault)?.alias ?? models[0]?.alias ?? "";
  }, [model, models]);

  const selectedModelItem = useMemo(
    () => modelItems.find((item) => item.value === displayModel) ?? null,
    [modelItems, displayModel],
  );
  const reasoningItems = useMemo(
    () => reasoningItemsFromLevels(selectedModelItem?.reasoningLevels),
    [selectedModelItem?.reasoningLevels],
  );

  useEffect(() => {
    if (reasoningItems.length === 0) return;
    if (!reasoningItems.some((item) => item.value === reasoning)) {
      // 只改本地展示：对端改模型时本端列表会短暂对不上，写回会把对端的思考等级打掉
      setReasoning("default");
    }
  }, [reasoning, reasoningItems]);

  if (!authed) {
    return <PageLoading />;
  }

  /** 侧边栏会话行：把 ChatApp 的状态与操作绑到独立的展示组件上 */
  function sessionRow(s: CloudSession) {
    return (
      <ChatSessionRow
        key={s.id}
        session={s}
        agentId={agentId}
        sessionId={sessionId}
        pendingSessionId={pendingSessionId}
        acpRuntimes={acpRuntimes}
        projects={projects}
        renamingId={renamingId}
        renameValue={renameValue}
        onRenameValueChange={setRenameValue}
        onRenamingIdChange={setRenamingId}
        onCommitRename={commitRename}
        onLoadSession={loadSession}
        onCloseNav={closeNavOnMobile}
        onFork={handleForkSession}
        onMove={handleMoveSession}
        onArchive={handleArchiveSession}
        onDelete={handleDeleteSession}
        peers={othersOnSession(peers, s.id, meUser?.id ?? "")}
        onPickUser={goToPeer}
        listProject={activeProject}
      />
    );
  }

  return (
    <div
      data-keyboard-open={keyboardOpen ? "true" : undefined}
      className="chat-shell fixed inset-x-0 top-[var(--vv-offset-top,0px)] flex h-[var(--vv-height,100dvh)] overflow-hidden bg-background text-foreground"
    >
      {/* ===== 侧边栏（桌面内联收展；移动端覆盖式抽屉） ===== */}
      {sidebarOpen && (
        <div
          className="absolute inset-0 z-40 bg-black/40 md:hidden"
          aria-hidden
          onClick={() => setSidebarOpen(false)}
        />
      )}
      <aside
        className={cn(
          "chat-sidebar flex h-full shrink-0 flex-col border-r border-border/40",
          "md:transition-[width] md:duration-200",
          "max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-50 max-md:w-[290px] max-md:shadow-surface-6 max-md:transition-transform max-md:duration-200",
          botTab && "max-md:w-full md:dark:bg-[#141414]",
          sidebarOpen
            ? "w-[264px] max-md:translate-x-0"
            : "w-0 overflow-hidden border-r-0 max-md:-translate-x-full",
        )}
      >
        {/* Space & Agent 两级悬浮切换器（子菜单含 Bot 切换） */}
        <div className={cn("p-2 pb-0", botTab && currentSpaceId && !botAccountOpen && "max-md:hidden")}>
          <SpaceAgentSwitcher
            spaces={switcherSpaces}
            agents={agents}
            currentSpaceId={currentSpaceId}
            currentAgentId={agentId}
            isBotTab={botTab}
            onEnsureSpaceAgents={ensureSpaceAgents}
            onSelectTarget={handleSelectSwitcherTarget}
            onSelectBot={handleSelectSwitcherBot}
          />
        </div>
        <AnimatePresence mode="wait" initial={false}>
        {botTab ? (
          <motion.div
            key={`sidebar-bots:${currentSpaceId ?? "none"}`}
            initial={{ opacity: 0, x: 10 }}
            animate={{ opacity: 1, x: 0 }}
            exit={{ opacity: 0, x: 10 }}
            transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
            className="flex min-h-0 flex-1 flex-col"
          >
            {currentSpaceId && <SpaceBotInbox selectedMood={displayMood} key={currentSpaceId} space={currentSpaceId} preferred={lastBotBySpaceRef.current.get(currentSpaceId) ?? null} onBotsLoaded={syncLoadedBots} onGroupsLoaded={setSpaceGroupList} onCanManageLoaded={setCanManageSpaceBots} createWithBotId={createGroupWithBotId} onClearCreateWithBot={() => setCreateGroupWithBotId(null)} refreshNonce={botInboxRefreshNonce} mobileAccount={<button type="button" aria-label="账户与聊天模式" aria-expanded={botAccountOpen} className="bot-round" onClick={() => setBotAccountOpen(value => !value)}>{meUser ? <UserAvatar userId={meUser.id} name={meUser.name} email={meUser.email} avatarRev={meUser.avatarRev} size="sm" className="size-9"/> : <span>我</span>}</button>} selected={sessionMatchesAgent && (botThreadId === sessionId || activeSession?.origin?.platform === "zakurabot") ? activeConversationTargetId : null} open={async (bot, options) => {
              const navigation = ++botNavigation.current;
              const isGroupConversation = isSpaceBotGroup(bot);
              if (isGroupConversation) {
                lastBotBySpaceRef.current.set(bot.spaceId, bot.id);
                setBotSpaceId(bot.spaceId);
                pendingSessionRequestRef.current += 1;
                pendingSessionRef.current = null;
                setPendingSessionId(null);
                setAgentId(null);
                setActiveBotGroup(bot);
                if (sessionIdRef.current === bot.id) {
                  await loadSession(bot.id, bot.id);
                } else {
                  setSessionId(null);
                  setSessionAgentId(null);
                  sessionIdRef.current = null;
                  setBotThreadId(null);
                  resetConversationEvents();
                }
                goPane("chat");
                if (!options?.auto) closeNavOnMobile();
                return;
              }
              const { session } = await api<{ session: { sessionId: string } }>(`/api/zakurabot/sessions/${encodeURIComponent(bot.id)}`, { method: "POST", json: { action: "start" } });
              if (navigation !== botNavigation.current || !botTabRef.current) return;
              lastBotBySpaceRef.current.set(bot.spaceId, bot.id);
              setBotSpaceId(bot.spaceId);
              setActiveBotGroup(null);
              if (bot.id === agentId) {
                await loadSession(bot.id, session.sessionId);
              } else {
                pendingSessionRequestRef.current += 1;
                setPendingSessionId(null);
                setSessionId(null);
                setSessionAgentId(null);
                sessionIdRef.current = null;
                setBotThreadId(null);
                resetConversationEvents();
                if (!agentsRef.current.some(item => item.id === bot.id)) {
                  setAgents(items => [...items, { ...bot, slug: bot.id, enableComputer: false, enableMemory: true }]);
                }
                pendingSessionRef.current = { agentId: bot.id, sessionId: session.sessionId };
                setAgentId(bot.id);
              }
              goPane("chat");
              if (!options?.auto) closeNavOnMobile();
            }} />}
          </motion.div>
        ) : (
          <motion.div
            key="sidebar-conversations"
            initial={{ opacity: 0, x: -10 }}
            animate={{ opacity: 1, x: 0 }}
            exit={{ opacity: 0, x: -10 }}
            transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
            className="flex min-h-0 flex-1 flex-col"
          >
        {/* 新对话 + 搜索 */}
        <div className="flex flex-col gap-1 p-2">
          <AnimatePresence initial={false}>
            {activeProject ? (
              <motion.div
                key={`project-bar:${activeProject}`}
                initial={{ height: 0, opacity: 0 }}
                animate={{ height: "auto", opacity: 1 }}
                exit={{ height: 0, opacity: 0 }}
                transition={{ duration: 0.2, ease: [0.32, 0.72, 0, 1] }}
                className="overflow-hidden"
              >
                <div className="flex items-center gap-1 pb-0.5">
                  <button
                    type="button"
                    onClick={leaveProject}
                    className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-muted-foreground transition-colors duration-150 ease-fluid hover:bg-hover hover:text-foreground"
                  >
                    <ArrowLeft className="h-4 w-4 shrink-0" />
                    <span className="min-w-0 truncate">
                      {activeProjectRow?.name ?? activeProject}
                    </span>
                  </button>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label="项目设置"
                    className="shrink-0 text-muted-foreground"
                    onClick={() => {
                      setSettingsProject(activeProject);
                      goPane("project-settings");
                    }}
                  >
                    <Settings2 className="h-4 w-4" />
                  </Button>
                </div>
              </motion.div>
            ) : null}
          </AnimatePresence>
          {!isGatewaySession && <button
            type="button"
            onClick={() => {
              handleNewSession(activeProject);
              closeNavOnMobile();
            }}
            className={cn(
              "press group/new flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm transition-colors duration-150 ease-fluid",
              sessionId === null
                ? "text-foreground"
                : "text-foreground/80 hover:bg-muted/40 hover:text-foreground",
            )}
          >
            <SquarePen className="h-4 w-4 transition-transform duration-300 ease-overshoot group-hover/new:-rotate-12" />
            新对话
          </button>}
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={() => setSearchOpen(true)}
              className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-muted-foreground hover:bg-muted/40 hover:text-foreground"
            >
              <Search className="h-4 w-4 shrink-0" />
              <span className="min-w-0 flex-1 truncate text-left">搜索对话</span>
              <kbd className="hidden shrink-0 rounded border border-border/60 px-1 text-[10px] text-muted-foreground/80 md:inline">
                {typeof navigator !== "undefined" && /Mac|iPhone/.test(navigator.userAgent)
                  ? "⌘K"
                  : "Ctrl+K"}
              </kbd>
            </button>
            {!isGatewaySession && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <button
                      type="button"
                      aria-label="对话类型筛选"
                      title={
                        isAllVisibleKinds(visibleKinds)
                          ? "对话类型：全部"
                          : `对话类型：${visibleKinds.map((k) => SESSION_KIND_LABELS[k]).join("、")}`
                      }
                      className={cn(
                        "relative shrink-0 rounded-lg p-1.5 transition-colors duration-150 ease-fluid",
                        !isDefaultVisibleKinds(visibleKinds)
                          ? "bg-muted text-foreground hover:bg-muted/80"
                          : "text-muted-foreground hover:bg-muted/60 hover:text-foreground",
                      )}
                    />
                  }
                >
                  <ListFilter className="h-4 w-4" />
                  {!isDefaultVisibleKinds(visibleKinds) ? (
                    <span
                      aria-hidden="true"
                      className="absolute top-1 right-1 size-1.5 rounded-full bg-foreground"
                    />
                  ) : null}
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" side="bottom" sideOffset={6} className="w-44">
                  <DropdownMenuGroup>
                    <DropdownMenuLabel>显示对话类型</DropdownMenuLabel>
                    {KIND_FILTER_ITEMS.filter((item) => item.group === "primary").map((item) => {
                      const checked = visibleKinds.includes(item.value);
                      const isLastChecked = checked && visibleKinds.length === 1;
                      return (
                        <DropdownMenuCheckboxItem
                          key={item.value}
                          checked={checked}
                          disabled={isLastChecked}
                          title={item.description}
                          onCheckedChange={() =>
                            setVisibleKinds((prev) => toggleVisibleKind(prev, item.value))
                          }
                        >
                          {item.label}
                        </DropdownMenuCheckboxItem>
                      );
                    })}
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuGroup>
                    {KIND_FILTER_ITEMS.filter((item) => item.group === "secondary").map((item) => {
                      const checked = visibleKinds.includes(item.value);
                      const isLastChecked = checked && visibleKinds.length === 1;
                      return (
                        <DropdownMenuCheckboxItem
                          key={item.value}
                          checked={checked}
                          disabled={isLastChecked}
                          title={item.description}
                          onCheckedChange={() =>
                            setVisibleKinds((prev) => toggleVisibleKind(prev, item.value))
                          }
                        >
                          {item.label}
                        </DropdownMenuCheckboxItem>
                      );
                    })}
                  </DropdownMenuGroup>
                  {!isAllVisibleKinds(visibleKinds) || !isDefaultVisibleKinds(visibleKinds) ? (
                    <>
                      <DropdownMenuSeparator />
                      {!isAllVisibleKinds(visibleKinds) ? (
                        <DropdownMenuItem
                          onClick={() => setVisibleKinds([...ALL_SESSION_KINDS])}
                        >
                          显示全部
                        </DropdownMenuItem>
                      ) : null}
                      {!isDefaultVisibleKinds(visibleKinds) ? (
                        <DropdownMenuItem
                          onClick={() => setVisibleKinds([...DEFAULT_VISIBLE_KINDS])}
                        >
                          恢复默认
                        </DropdownMenuItem>
                      ) : null}
                    </>
                  ) : null}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
          {!isGatewaySession && !isDefaultVisibleKinds(visibleKinds) ? (
            <div className="flex items-center justify-between gap-2 px-2 pt-0.5 text-xs text-muted-foreground">
              <span className="min-w-0 truncate">
                {isAllVisibleKinds(visibleKinds)
                  ? "已显示全部类型"
                  : visibleKinds.map((k) => SESSION_KIND_LABELS[k]).join(" · ")}
              </span>
              <button
                type="button"
                onClick={() => setVisibleKinds([...DEFAULT_VISIBLE_KINDS])}
                className="shrink-0 underline-offset-4 hover:text-foreground hover:underline"
              >
                重置
              </button>
            </div>
          ) : null}
        </div>

        {/* 会话列表 */}
        <ScrollArea className="min-h-0 flex-1">
          <div
            key={`${agentId ?? "none"}:${activeProject ?? "__all__"}`}
            className="animate-session-switch flex flex-col gap-3 p-2 pt-0"
          >
            {sidebarSessions.length === 0 && (activeProject || projectRows.length === 0) ? (
              <div className="px-2 py-3 text-xs text-muted-foreground">
                {activeProject ? "这个项目还没有对话" : "还没有对话"}
              </div>
            ) : (
              <>
                {!activeProject && projectRows.length > 0 ? (
                  <div>
                    <div className="px-2 pb-0.5 pt-1 text-[11px] text-muted-foreground/60">
                      项目
                    </div>
                    <FluidList className="flex flex-col">
                      {projectRows.map((row) => (
                        <FluidItem key={row.slug}>
                          <ChatProjectRow
                            slug={row.slug}
                            name={row.name}
                            sessionCount={row.sessions.length}
                            peers={othersOnProject(peers, row.slug, meUser?.id ?? "")}
                            onOpen={enterProject}
                            onPickUser={goToPeer}
                          />
                        </FluidItem>
                      ))}
                    </FluidList>
                  </div>
                ) : null}
                {sidebarSessions.map((g) => (
                <div key={g.label}>
                  <div className="px-2 pb-0.5 pt-1 text-[11px] text-muted-foreground/60">
                    {g.label}
                  </div>
                  <div className="flex flex-col">
                    <FluidList>
                      {g.items.map((s) => (
                        <FluidItem key={s.id}>{sessionRow(s)}</FluidItem>
                      ))}
                    </FluidList>
                  </div>
                </div>
                ))}
              </>
            )}
          </div>
        </ScrollArea>
          </motion.div>
        )}
        </AnimatePresence>
        {/* 底部 */}
        <div className={cn("border-t border-sidebar-border p-2", botTab && currentSpaceId && !botAccountOpen && "max-md:hidden")}>
          {meUser ? (
            <Link
              href="/dashboard/settings/account"
              className="mb-1 flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-foreground/80 hover:bg-hover hover:text-foreground"
            >
              <UserAvatar
                userId={meUser.id}
                name={meUser.name}
                email={meUser.email}
                avatarRev={meUser.avatarRev}
                size="sm"
                className="size-6"
              />
              <span className="min-w-0 flex-1 truncate">{meUser.name}</span>
            </Link>
          ) : null}
          <Link
            href="/dashboard/spaces"
            className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-muted-foreground hover:bg-muted/40 hover:text-foreground"
          >
            <LayoutDashboard className="h-4 w-4" />
            控制台
          </Link>
        </div>
      </aside>

      {botTab && sessionId && (botThreadId === sessionId || activeSession?.origin?.platform === "zakurabot") && mainPane === "chat" ? <BotThread sessionKey={`${activeConversationTargetId ?? ""}:${sessionMatchesAgent ? sessionId : "pending"}`} mood={displayMood} agentId={activeConversationTargetId ?? ""} viewer={meUser?.id} name={(isCurrentBotGroup ? activeBotGroup?.name : agent?.name) ?? "Bot"} avatar={isCurrentBotGroup ? activeBotGroup?.avatarUrl : agent?.avatarUrl} color={isCurrentBotGroup ? (activeBotGroup?.avatarColor ?? null) : currentAgentColor} shape={isCurrentBotGroup ? (activeBotGroup?.avatarShape ?? null) : currentAgentShape} botProfiles={botProfiles} group={isCurrentBotGroup} groupMembers={botGroupMembers} initialActiveMembers={botGroupActiveMembers} initialReactions={botGroupReactions} replyTarget={botReplyTarget} onReplyTargetChange={setBotReplyTarget} sharedGroups={!isCurrentBotGroup ? spaceBotList.find((b) => b.id === agentId)?.sharedGroups : undefined} allSpaceBots={spaceBotList} canManageGroup={canManageSpaceBots} onOpenBotDM={(targetBotId) => {
        const matchedBot = spaceBotList.find((b) => b.id === targetBotId);
        const space = currentSpaceId ?? activeBotGroup?.spaceId ?? "";
        void (async () => {
          const navigation = ++botNavigation.current;
          const { session } = await api<{ session: { sessionId: string } }>(`/api/zakurabot/sessions/${encodeURIComponent(targetBotId)}`, { method: "POST", json: { action: "start" } });
          if (navigation !== botNavigation.current || !botTabRef.current) return;
          if (space) {
            lastBotBySpaceRef.current.set(space, targetBotId);
            setBotSpaceId(space);
          }
          setActiveBotGroup(null);
          if (targetBotId === agentId) {
            await loadSession(targetBotId, session.sessionId);
          } else {
            pendingSessionRequestRef.current += 1;
            setPendingSessionId(null);
            setSessionId(null);
            setSessionAgentId(null);
            sessionIdRef.current = null;
            setBotThreadId(null);
            resetConversationEvents();
            if (matchedBot && !agentsRef.current.some((item) => item.id === matchedBot.id)) {
              setAgents((items) => [...items, { ...matchedBot, slug: matchedBot.id, enableComputer: false, enableMemory: true }]);
            }
            pendingSessionRef.current = { agentId: targetBotId, sessionId: session.sessionId };
            setAgentId(targetBotId);
          }
        })().catch((err) => toast.error(err instanceof Error ? err.message : String(err)));
      }} onOpenGroup={(targetGroupId) => {
        const matchedGrp = spaceGroupList.find((g) => g.id === targetGroupId);
        const nextGrp: SpaceBot = matchedGrp ?? {
          id: targetGroupId,
          kind: "group",
          isGroup: true,
          name: "群聊",
          spaceId: currentSpaceId ?? "",
          spaceName: "",
        };
        botNavigation.current += 1;
        if (nextGrp.spaceId) {
          lastBotBySpaceRef.current.set(nextGrp.spaceId, nextGrp.id);
          setBotSpaceId(nextGrp.spaceId);
        }
        pendingSessionRequestRef.current += 1;
        pendingSessionRef.current = null;
        setPendingSessionId(null);
        setAgentId(null);
        setActiveBotGroup(nextGrp);
        setSessionId(null);
        setSessionAgentId(null);
        sessionIdRef.current = null;
        setBotThreadId(null);
        resetConversationEvents();
      }} onCreateGroupWithBot={(targetBotId) => {
        setSidebarOpen(true);
        setCreateGroupWithBotId(targetBotId);
      }} onUpdateGroup={isCurrentBotGroup && activeBotGroup ? async (nextName, nextMemberIds) => {
        const updated = await api<{
          group: {
            id: string;
            name: string;
            description?: string;
            members?: SpaceBotMember[];
          };
        }>(`/api/zakurabot/groups/${encodeURIComponent(activeBotGroup.id)}`, {
          method: "PATCH",
          json: { name: nextName, members: nextMemberIds },
        });
        setActiveBotGroup((prev) =>
          prev
            ? {
                ...prev,
                name: updated.group.name,
                description: updated.group.description,
                members: updated.group.members ?? prev.members,
              }
            : prev,
        );
        if (updated.group.members) {
          setBotGroupMembers(updated.group.members);
        }
        setBotInboxRefreshNonce((n) => n + 1);
      } : undefined} events={visibleEvents} hasMore={sessionMatchesAgent && hasMoreHistory} loadingOlder={loadingOlder} onLoadOlder={() => void loadOlderMessages()} value={input} change={bindValueChange} send={handleSend} attach={handleAttachFiles} attachments={attachments} removeAttachment={removeAttachment} active={activeRunId} pending={sending || uploads.length > 0} inboxOpen={sidebarOpen} openInbox={() => setSidebarOpen(v => !v)} keyboardOpen={keyboardOpen} /> : <>
      {/* ===== 主区 ===== */}
      <div className="relative flex h-full min-w-0 flex-1 flex-col">
        {mainPane === "chat" ? (
          <MessageNavigator turns={turns} scrollEl={scrollEl ?? null} />
        ) : null}
        <header className="flex h-11 shrink-0 items-center gap-1.5 px-3">
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label="侧边栏"
            onClick={() => setSidebarOpen((v) => !v)}
          >
            <PanelLeft className="h-4 w-4" />
          </Button>
          <AnimatePresence mode="wait" initial={false}>
            {mainPane === "chat" ? (
              <motion.div
                key="header-chat"
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
                transition={{ duration: 0.15, ease: [0.32, 0.72, 0, 1] }}
                className="flex min-w-0 items-center"
              >
                <SpaceAgentSwitcher
                  variant="header"
                  headerLabel={
                    botTab
                      ? undefined
                      : activeProjectRow
                        ? `${agent?.name ?? ""} · ${activeProjectRow.name}`
                        : agent?.name
                  }
                  spaces={switcherSpaces}
                  agents={agents}
                  currentSpaceId={currentSpaceId}
                  currentAgentId={agentId}
                  isBotTab={botTab}
                  onEnsureSpaceAgents={ensureSpaceAgents}
                  onSelectTarget={handleSelectSwitcherTarget}
                  onSelectBot={handleSelectSwitcherBot}
                />
              </motion.div>
            ) : (
              <motion.span
                key={`header-${mainPane}`}
                initial={{ opacity: 0, y: 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -4 }}
                transition={{ duration: 0.15, ease: [0.32, 0.72, 0, 1] }}
                className="min-w-0 truncate px-2 text-sm text-foreground/90"
              >
                {mainPane === "files"
                  ? "文件"
                  : mainPane === "tasks"
                    ? "任务"
                    : mainPane === "projects"
                      ? "项目"
                      : (settingsProjectRec?.name ?? "项目设置")}
              </motion.span>
            )}
          </AnimatePresence>
          <PresenceAvatars
            peers={othersOnSession(peers, sessionId, meUser?.id ?? "")}
            onPick={goToPeer}
          />
          {realtimeOffline ? (
            <span
              role="status"
              className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground"
              title="实时事件流已断开，正在自动重连；重连后会从断点继续同步"
            >
              <Loader2 className="size-3 animate-spin" />
              重连中
            </span>
          ) : null}
          <div className="flex-1" />
          <DropdownMenu>
            <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" className="size-11 rounded-full data-popup-open:bg-muted md:size-9" aria-label="更多操作" title="更多操作" />}>
              <Ellipsis className="size-5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" sideOffset={6} aria-label="会话操作" className="w-48 rounded-xl p-1.5 **:data-[slot=dropdown-menu-item]:min-h-11 md:**:data-[slot=dropdown-menu-item]:min-h-9">
              {([
                ["projects", "项目", FolderKanban],
                ["files", "文件", FolderOpen],
                ["tasks", "任务", AlarmClock],
              ] as const).map(([pane, label, Icon]) => {
                const current = mainPane === pane || (pane === "projects" && mainPane === "project-settings");
                return <DropdownMenuItem key={pane} disabled={isGatewaySession} aria-current={current ? "page" : undefined} onClick={() => {
                  if (pane === "projects") setSettingsProject(null);
                  goPane(mainPane === pane ? "chat" : pane);
                }}>
                  <Icon />{label}{current && <Check className="ml-auto size-3.5 text-muted-foreground" />}
                </DropdownMenuItem>;
              })}
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => setLogOpen(true)}><FileClock />运行日志</DropdownMenuItem>
              <DropdownMenuItem disabled={isGatewaySession} onClick={() => setSettingsOpen(true)}><Settings2 />设置</DropdownMenuItem>
              {agentId && sessionId && !isNewSession && draftRuntimeId !== ZAKURA_RUNTIME_ID && (
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger className="min-h-11 md:min-h-9"><Bot />Agent 进程</DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="min-w-40 **:data-[slot=dropdown-menu-item]:min-h-11 md:**:data-[slot=dropdown-menu-item]:min-h-9">
                    <DropdownMenuItem disabled={acpAuthPending} onClick={() => void refreshAcpAfterAuthentication(agentId, sessionId)}>刷新进程状态</DropdownMenuItem>
                    <DropdownMenuItem disabled={acpAuthPending || Boolean(activeRunId) || sending} onClick={() => void handleAcpReconnect()}>重新连接</DropdownMenuItem>
                    <DropdownMenuItem disabled={acpAuthPending || Boolean(activeRunId) || sending || acpRuntime?.state === "closed"} onClick={() => void handleAcpClose()}>关闭进程</DropdownMenuItem>
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              )}
              {runActive && !isGatewaySession && mainPane === "chat" && <>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onClick={() => void handleCancel()}><Square />停止生成</DropdownMenuItem>
              </>}
            </DropdownMenuContent>
          </DropdownMenu>
        </header>

        <div
          className={cn(
            "relative flex min-h-0 flex-1 flex-col",
            mainPane === "chat" ? "animate-session-switch" : "hidden",
          )}
        >
        {botTab ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-sm text-muted-foreground">
            <Bot className="size-7 text-muted-foreground/60" />
            <p>{agentId ? "正在载入 Bot 对话…" : "从左侧选择一个 Bot 开始对话"}</p>
          </div>
        ) : <>
        <div
          ref={scrollRef}
          className="relative min-h-0 flex-1 overflow-y-auto overscroll-contain"
        >
          <div ref={contentRef} className="flex min-h-full flex-col">
            {switchingSession ? (
              <PageLoading />
            ) : (
              <>
            {(loadingOlder || hasMoreHistory) && !emptyConversation && (
              <div className="flex items-center justify-center gap-2 py-3 text-xs text-muted-foreground">
                {loadingOlder ? (
                  <>
                    <Loader2 className="size-3.5 animate-spin" />
                    加载更早消息…
                  </>
                ) : (
                  "上滑加载更早消息"
                )}
              </div>
            )}
            <div
              key={transcriptSwitchTick}
              className="animate-session-switch flex flex-1 flex-col"
            >
            <ChatMessages
              turns={turns}
              runActive={runActive}
              activeRunId={activeRunId}
              agentName={agent?.name}
              agentId={agentId}
              sessionId={sessionId}
              isBotGroup={isCurrentBotGroup}
              botProfiles={botProfiles}
              isBotMessageExpanded={agentPaneBotCollapse.isExpanded}
              onExpandBotMessage={agentPaneBotCollapse.expandMessage}
              onBotMessageCollapsibleChange={
                agentPaneBotCollapse.registerCollapsible
              }
              canAct={!isGatewaySession && (hasChatRoute || draftRuntimeId !== ZAKURA_RUNTIME_ID) && !runActive && !sending}
              editingMessageId={editingTarget?.messageId ?? null}
              readOnly={isGatewaySession}
              keyboardOpen={keyboardOpen}
              onUIContinue={(message, state, source) => {
                const targetAgent = agentId;
                const targetSession = sessionId;
                if (!targetAgent || !targetSession || runActive || sending || isGatewaySession) return Promise.reject(new Error("当前会话暂时无法提交"));
                const parentRunId = source.runId ?? parentForSend();
                const task = sendChainRef.current.catch(() => {}).then(async () => {
                  const content = `${message}\n\n表单内容：\n${JSON.stringify(state, null, 2)}`;
                  await sendCloudMessage(targetAgent, targetSession, content, parentRunId, undefined, runOptions, undefined, source.submissionId);
                  if (sessionIdRef.current === targetSession) { await refreshSessions(); scrollToBottom("smooth"); }
                });
                sendChainRef.current = task.catch(() => {});
                return task;
              }}
              onRegenerate={(mid) => void handleRegenerate(mid)}
              onEditStart={handleEditStart}
              onSelectVariant={(mid, runId) =>
                setVariantByMessage((prev) => ({ ...prev, [mid]: runId }))
              }
              onSelectBranch={(parentKey, mid) =>
                setBranchByParent((prev) => ({ ...prev, [parentKey]: mid }))
              }
              onOpenFile={openFileInPanel}
              onPermission={(requestId, optionId, cancelled) => {
                if (!agentId || !sessionId) return;
                void resolveAcpPermission(agentId, sessionId, {
                  requestId,
                  optionId,
                  cancelled,
                }).catch((err) =>
                  toast.error(err instanceof Error ? err.message : String(err)),
                );
              }}
              onElicitation={(requestId, cancelled, content) => {
                if (!agentId || !sessionId) return;
                void resolveAcpElicitation(agentId, sessionId, {
                  requestId,
                  cancelled,
                  content,
                }).catch((err) =>
                  toast.error(err instanceof Error ? err.message : String(err)),
                );
              }}
              onAskUser={(input) => {
                if (!agentId || !sessionId) return;
                void resolveAskUser(agentId, sessionId, input).catch((err) =>
                  toast.error(err instanceof Error ? err.message : String(err)),
                );
              }}
            />
            </div>
              </>
            )}
          </div>
        </div>

        {/* 组合器：排队列表贴在输入框上方连成一块 */}
        <div
          className={cn(
            "relative shrink-0 px-2.5 pt-1 md:px-4 md:pb-4",
            keyboardOpen
              ? "pb-2"
              : "pb-[max(var(--vv-safe-bottom,env(safe-area-inset-bottom)),0.625rem)]",
          )}
        >
          {agentId && sessionId && !switchingSession && !isGatewaySession ? <ToolApprovalTray
            key={`${agentId}:${sessionId}`}
            items={pendingApprovals}
            onResolve={async input => {
              try { await resolveToolApproval(agentId, sessionId, input); }
              catch (err) {
                toast.error(err instanceof Error ? err.message : String(err));
                throw err;
              }
            }}
          /> : null}
          <div className="pointer-events-none absolute top-0 left-1/2 z-10 flex -translate-x-1/2 -translate-y-[calc(100%+0.375rem)] items-center gap-2">
            <BotFloatingCollapseButton
              visible={agentPaneBotCollapse.activeExpandedMessageId !== null}
              onClick={agentPaneBotCollapse.collapseActiveMessage}
            />
            <AnimatePresence>
              {!atBottom && !emptyConversation ? (
                <motion.div
                  key="scroll-to-bottom"
                  initial={{ opacity: 0, y: 8, scale: 0.92 }}
                  animate={{ opacity: 1, y: 0, scale: 1 }}
                  exit={{ opacity: 0, y: 6, scale: 0.92 }}
                  transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
                  className="pointer-events-auto"
                >
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => scrollToBottom("smooth")}
                    className="h-auto gap-1 rounded-full border-border/60 bg-popover px-3 py-1.5 text-xs font-normal text-muted-foreground shadow-surface-3 hover:text-foreground"
                  >
                    <ArrowDown className="size-3.5" />
                    回到底部
                  </Button>
                </motion.div>
              ) : null}
            </AnimatePresence>
          </div>
          {agentId && sessionId && !isNewSession && !isGatewaySession && agent?.spaceId && (
            <div className="mx-auto mb-2 max-w-3xl">
              <ComputerSessionApproval agentId={agentId} sessionId={sessionId} spaceId={agent.spaceId} />
            </div>
          )}
          {agentId && sessionId && draftRuntimeId !== ZAKURA_RUNTIME_ID
            && (acpRuntime?.authRequired || acpRuntime?.state === "auth_required" || acpRuntime?.state === "closed" || acpRuntime?.state === "error" || acpRuntime?.mcpReconnectRequired || acpAuthDetail) && (
            <div className="mx-auto mb-2 max-w-3xl space-y-1.5 text-xs">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span className="text-muted-foreground" role="status">{acpAuthDetail || (acpRuntime?.mcpReconnectRequired ? "工具授权已失效，请以当前身份重新连接。" : acpRuntime?.error || "Agent 需要认证")}</span>
                {(acpRuntime?.authMethods ?? [])
                  .filter((method) => !method.type || method.type === "agent" || method.type === "terminal")
                  .map((method) => (
                    <Button key={method.id} type="button" variant="ghost" size="sm"
                      className="h-7 px-2 text-xs" title={method.description}
                      disabled={acpAuthPending || runActive || sending}
                      onClick={() => void handleAcpAuthentication(method)}>
                      {method.name}{method.type === "terminal" ? " · 终端" : ""}
                    </Button>
                  ))}
                <Button type="button" variant="ghost" size="sm" className="h-7 px-2 text-xs"
                  disabled={acpAuthPending}
                  onClick={() => void refreshAcpAfterAuthentication(agentId, sessionId)}>
                  {acpAuthPending ? <Loader2 className="size-3 animate-spin" /> : null}刷新状态
                </Button>
                <Button type="button" variant="ghost" size="sm" className="h-7 px-2 text-xs"
                  disabled={acpAuthPending || Boolean(activeRunId) || sending}
                  title="关闭旧进程，以当前身份重载会话；不会自动重发队列消息"
                  onClick={() => void handleAcpReconnect()}>
                  重新连接
                </Button>
                <Button type="button" variant="ghost" size="sm" className="h-7 px-2 text-xs"
                  disabled={acpAuthPending || Boolean(activeRunId) || sending || acpRuntime?.state === "closed"}
                  title="仅关闭当前 Agent 进程，保留对话、凭据和队列；不会重新启动"
                  onClick={() => void handleAcpClose()}>
                  关闭进程
                </Button>
              </div>
              {draftRuntimeId === "codex"
                && (acpRuntime?.authRequired
                  || acpRuntime?.state === "auth_required"
                  || (acpRuntime?.state === "error" && acpRuntime?.error?.includes("another profile authentication is active"))) ? (
                <CodexDevicePanel
                  agentId={agentId}
                  onCompleted={() => void handleAcpReconnect()}
                />
              ) : null}
            </div>
          )}
          {acpAuthTerminal && (
            <WorkspaceTerminalDialog
              open
              ticketPath={`/api/agents/${encodeURIComponent(acpAuthTerminal.agentId)}/sessions/${encodeURIComponent(acpAuthTerminal.sessionId)}/acp/terminal-ticket`}
              ticketBody={{ methodId: acpAuthTerminal.methodId }}
              request={{ profileName: acpAuthTerminal.methodName }}
              onExit={handleAcpAuthTerminalExit}
              onOpenChange={(open) => { if (!open) setAcpAuthTerminal(null); }}
            />
          )}
          {isGatewaySession ? (
            <div className="mx-auto max-w-3xl py-3 text-sm text-muted-foreground" role="status">
              AI Gateway {runActive ? "正在同步" : ""}
              {activeSession?.origin?.clientSessionKey && <div className="mt-1 break-all font-mono text-xs">{activeSession.origin.clientSessionKey}</div>}
              <div className="mt-1 text-xs">此对话来自您的客户端 {activeSession?.origin?.harness || "外部客户端"} 的调用</div>
            </div>
          ) : <Composer
            value={input}
            onValueChange={bindValueChange}
            remoteFlash={remoteFlash}
            onSend={() => void handleSend()}
            onStop={() => void handleCancel()}
            showContinue={canContinue}
            onContinue={() => void handleContinue()}
            textareaRef={composerRef}
            keyboardOpen={keyboardOpen}
            viewportHeight={viewportHeight}
            routeReady={hasChatRoute || draftRuntimeId !== ZAKURA_RUNTIME_ID}
            runtimes={acpRuntimes}
            runtimeId={draftRuntimeId}
            runtimeDisabled={
              Boolean(sessionId && !isNewSession) || Boolean(acpPreparingProfileId)
            }
            runtimeLoading={
              Boolean(acpPreparingProfileId)
              || acpRuntime?.state === "starting"
              || Boolean(acpControlPending)
            }
            runtimeDisabledHint={
              acpPreparingProfileId
                ? "正在启动 Agent…"
                : "对话已绑定执行方，不能切换；请新建对话后再选"
            }
            projects={projects.map((p) => p.slug)}
            project={sessionProject}
            isNewSession={isNewSession}
            onProjectChange={(next) => void handleSessionProjectChange(next)}
            onRuntimeChange={(id) => {
              void (async () => {
                if (sessionId && !isNewSession) {
                  toast.message("当前对话已绑定 Agent，不能切换；请新建对话");
                  return;
                }
                const previousSessionId = sessionIdRef.current;
                const previousUnused =
                  previousSessionId &&
                  sessions.find((s) => s.id === previousSessionId)?.kind === "acp" &&
                  !events.some((e) => e.type === "user_message");
                setDraftRuntimeId(id);
                liveRef.current.runtimeId = id;
                if (id === ZAKURA_RUNTIME_ID) {
                  setAcpRuntime(null);
                  if (agentId && previousSessionId && previousUnused) {
                    await discardUnusedAcpDraft(agentId, previousSessionId);
                    setSessionId(null);
                    setSessionAgentId(null);
                    sessionIdRef.current = null;
                    resetConversationEvents();
                    seqRef.current = 0;
                    queueSeqRef.current = 0;
                    setQueue([]);
                    setEditingTarget(null);
                  }
                  return;
                }
                if (agentId) {
                  setAcpPreparingProfileId(id);
                  try {
                    if (previousSessionId && previousUnused) {
                      await discardUnusedAcpDraft(agentId, previousSessionId);
                      setSessionId(null);
                      setSessionAgentId(null);
                      sessionIdRef.current = null;
                    }
                    const prepared = await prepareAcpDraft(agentId, id, draftProject);
                    const created = prepared.session;
                    setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
                    setSessionId(created.id);
                    setSessionAgentId(agentId);
                    sessionIdRef.current = created.id;
                    draftKeyRef.current = created.id;
                    setAcpRuntime(prepared.runtime);
                    resetConversationEvents();
                    // 新会话 seq 从 1 开始；游标不重置会让订阅按旧 seq 续传，
                    // 服务端回放会跳过新会话的首批事件（首条消息不显示）。
                    seqRef.current = 0;
                    queueSeqRef.current = 0;
                    setQueue([]);
                    if (prepared.runtime.state !== "starting") {
                      setAcpPreparingProfileId(null);
                    }
                  } catch (err) {
                    setDraftRuntimeId(ZAKURA_RUNTIME_ID);
                    liveRef.current.runtimeId = ZAKURA_RUNTIME_ID;
                    setAcpRuntime(null);
                    setAcpPreparingProfileId(null);
                    toast.error(err instanceof Error ? err.message : String(err));
                  }
                }
              })();
            }}
            // ACP model selection must come from the selected Agent's
            // session/new response. Never fall back to Zakura's own catalog.
            hideZakuraModel={draftRuntimeId !== ZAKURA_RUNTIME_ID}
            acpModes={acpRuntime?.modes}
            acpCommands={acpRuntime?.availableCommands}
            acpModels={acpRuntime?.models}
            acpReasoning={acpRuntime?.reasoning}
            acpControlPending={acpControlPending}
            onAcpModeChange={(modeId) => {
              if (!agentId || !sessionId || acpControlPending) return;
              const targetSid = sessionId;
              const prevSnapshot = acpRuntime;
              liveRef.current.acpMode = modeId;
              setAcpControlPending("mode");
              setAcpRuntime((prev) =>
                prev?.modes
                  ? { ...prev, modes: { ...prev.modes, currentId: modeId } }
                  : prev,
              );
              void setAcpMode(agentId, targetSid, modeId)
                .then((status) => {
                  if (sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                })
                .catch((err) => {
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpMode = prevSnapshot?.modes?.currentId;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => setAcpControlPending(null));
            }}
            onAcpModelChange={(modelId) => {
              if (!agentId || !sessionId || acpControlPending) return;
              const targetSid = sessionId;
              const prevSnapshot = acpRuntime;
              liveRef.current.acpModel = modelId;
              setAcpControlPending("model");
              setAcpRuntime((prev) =>
                prev?.models
                  ? { ...prev, models: { ...prev.models, currentId: modelId } }
                  : prev,
              );
              void setAcpModel(agentId, targetSid, modelId)
                .then((status) => {
                  if (sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                  if (status.modelChange === "restart") {
                    toast.success("模型已切换，Agent 已自动重启并创建新会话");
                  }
                })
                .catch((err) => {
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpModel = prevSnapshot?.models?.currentId;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => setAcpControlPending(null));
            }}
            onAcpReasoningChange={(value) => {
              if (!agentId || !sessionId || acpControlPending) return;
              const configId = acpRuntime?.reasoning?.configId;
              if (!configId) return;
              const targetSid = sessionId;
              const prevSnapshot = acpRuntime;
              liveRef.current.acpReasoning = value;
              setAcpControlPending("reasoning");
              setAcpRuntime((prev) =>
                prev?.reasoning
                  ? { ...prev, reasoning: { ...prev.reasoning, current: value } }
                  : prev,
              );
              void setAcpConfigOption(agentId, targetSid, configId, value)
                .then((status) => {
                  if (sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                })
                .catch((err) => {
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpReasoning = prevSnapshot?.reasoning?.current;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => setAcpControlPending(null));
            }}
            sending={sending}
            runActive={runActive}
            runSendHint={followUpMode === "steer" ? "注入当前回合" : "加入队列"}
            computerSlot={
              agentId && sessionId && !isNewSession ? (
                <ComputerSelector
                  key={`${agentId}:${sessionId}`}
                  selectionUrl={`/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(sessionId)}/computer`}
                  catalogUrl={`/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(sessionId)}/computers`}
                  label="选择执行电脑"
                  hint="切换仅影响后续运行，不会移动文件或改变当前运行的电脑。"
                />
              ) : null
            }
            queueSlot={
              <MessageQueue
                items={queue}
                onEdit={handleQueuedEdit}
                onRemove={handleQueuedRemove}
                onInterrupt={handleQueuedInterrupt}
              />
            }
            canRecallQueued={queue.length > 0}
            onRecallQueued={handleRecallQueued}
            editing={Boolean(editingTarget)}
            onCancelEdit={handleEditCancel}
            attachments={attachments}
            attachmentPreviews={attachmentPreviews}
            uploads={uploads}
            canAttach={Boolean(agent?.enableComputer || (sessionId && botThreadId === sessionId))}
            attachHint={
              agent?.enableComputer
                ? "上传文件"
                : "需要开启电脑环境"
            }
            onAttachFiles={(files) => void handleAttachFiles(files)}
            onRemoveAttachment={removeAttachment}
            onCancelUpload={cancelUpload}
            skills={composerCap.skills}
            selectedSkills={selectedSkills}
            onToggleSkill={(name) => {
              const current = liveRef.current.skills ?? [];
              const next = current.includes(name) ? current.filter(s => s !== name) : [...current, name];
              liveRef.current.skills = next;
              setSelectedSkills(next);
            }}
            toolGroups={composerCap.groups}
            disabledGroupIds={disabledGroupIds}
            onToggleGroup={(id) => {
              const current = liveRef.current.groups ?? [];
              const next = current.includes(id) ? current.filter(value => value !== id) : [...current, id];
              liveRef.current.groups = next;
              setDisabledGroupIds(next);
            }}
            models={modelItems}
            model={displayModel}
            modelRouteId={modelRouteId}
            onModelSelection={(v, routeId) => void handleModelSelection(v, routeId)}
            reasoning={reasoning}
            reasoningItems={reasoningItems}
            onReasoningChange={handleReasoningChange}
            contextWindow={contextWindow}
            contextWindowOpen={contextOpen}
            compactingContext={compactingContext}
            onContextWindowOpenChange={setContextOpen}
            onCompactContext={() => void handleCompactContext()}
          />}
        </div>

        {/* 空会话时输入框浮到视觉中线；首条消息发出后或手机弹出键盘时 flex-grow 归零，输入框贴合底部 */}
        <div
          aria-hidden
          className={cn(
            "shrink-0 transition-[flex-grow] duration-[520ms] ease-fluid",
            emptyConversation && !keyboardOpen ? "grow-[0.82]" : "grow-0",
          )}
        />
        </>}
      </div>

      <AnimatePresence mode="wait">
      {agentId && mainPane === "files" ? (
        <motion.div
          key="pane-files"
          initial={{ opacity: 0, y: 8 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: 6 }}
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          transformTemplate={(_, generated) =>
            generated === "none" || generated === "translateY(0px)" ? "none" : generated
          }
          className="flex min-h-0 flex-1 flex-col"
        >
          <FilePanel
            agentId={agentId}
            fsEnabled={Boolean(agent?.enableComputer)}
            openRequest={fileRequest}
            projectPath={activeSession?.project ?? null}
            layout="page"
            onClose={() => goPane("chat")}
            onOpenPath={(path, dir) => {
              setCollabFile(path ? { path, dir } : null);
            }}
          />
        </motion.div>
      ) : null}

      {mainPane === "tasks" ? (
        <motion.div
          key="pane-tasks"
          initial={{ opacity: 0, y: 8 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: 6 }}
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          transformTemplate={(_, generated) =>
            generated === "none" || generated === "translateY(0px)" ? "none" : generated
          }
          className="flex min-h-0 flex-1 flex-col"
        >
          <AutomationPanel
            agentId={agentId}
            projects={projects.map((p) => p.slug)}
            layout="page"
            className="h-full"
            onAskAgentCreate={(goal) => {
              goPane("chat");
              handleAskAgentCreateSchedule(goal);
            }}
            onOpenSession={(sid) => {
              if (!agentId) return;
              goPane("chat");
              setVisibleKinds((prev) =>
                prev.includes("system") ? prev : normalizeVisibleKinds([...prev, "system"]),
              );
              void loadSession(agentId, sid);
              closeNavOnMobile();
            }}
          />
        </motion.div>
      ) : null}

      {mainPane === "projects" ? (
        <motion.div
          key="pane-projects"
          initial={{ opacity: 0, y: 8 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: 6 }}
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          transformTemplate={(_, generated) =>
            generated === "none" || generated === "translateY(0px)" ? "none" : generated
          }
          className="min-h-0 flex-1 overflow-y-auto"
        >
          <ProjectListPane
            projects={listedProjects}
            sessionCountBySlug={sessionCountBySlug}
            onOpen={(slug) => {
              enterProject(slug);
              closeNavOnMobile();
            }}
            onSettings={(slug) => {
              setSettingsProject(slug);
              goPane("project-settings");
            }}
            onCreate={() => setNewProjectOpen(true)}
            peersByProject={peersByProject}
            onPickUser={goToPeer}
          />
        </motion.div>
      ) : null}

      {mainPane === "project-settings" && agentId && settingsProjectRec ? (
        <motion.div
          key={`pane-project-settings:${settingsProjectRec.slug}`}
          initial={{ opacity: 0, y: 8 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: 6 }}
          transition={{ duration: 0.18, ease: [0.32, 0.72, 0, 1] }}
          transformTemplate={(_, generated) =>
            generated === "none" || generated === "translateY(0px)" ? "none" : generated
          }
          className="min-h-0 flex-1 overflow-y-auto"
        >
          <ProjectSettingsPane
            agentId={agentId}
            project={settingsProjectRec}
            onSaved={(next) => {
              setProjects((prev) =>
                prev
                  .map((p) => (p.slug === settingsProjectRec.slug ? next : p))
                  .sort((a, b) => a.name.localeCompare(b.name)),
              );
              if (settingsProject !== next.slug) setSettingsProject(next.slug);
              if (activeProject === settingsProjectRec.slug) setActiveProject(next.slug);
            }}
            onOpenDir={openProjectDir}
            onDelete={(slug) => void handleDeleteProject(slug)}
          />
        </motion.div>
      ) : null}
      </AnimatePresence>
      </div>

      </>}
      <Dialog open={newProjectOpen} onOpenChange={setNewProjectOpen}>
        <DialogContent className="overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="text-base">新建项目</DialogTitle>
          </DialogHeader>
          <NewProjectFields
            name={newProjectName}
            onNameChange={setNewProjectName}
            description={newProjectDesc}
            onDescriptionChange={setNewProjectDesc}
            gitUrl={newProjectGit}
            onGitUrlChange={setNewProjectGit}
            withWorkspace={newProjectWithWorkspace}
            onWithWorkspaceChange={setNewProjectWithWorkspace}
          />
          <DialogFooter className="gap-2">
            <Button variant="outline" onClick={() => setNewProjectOpen(false)}>
              取消
            </Button>
            <Button onClick={() => void submitNewProject()} disabled={newProjectBusy}>
              {newProjectBusy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
              创建
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <SessionSearchDialog
        open={searchOpen}
        onOpenChange={setSearchOpen}
        agentId={agentId}
        agentName={agent?.name}
        sessions={sessions}
        onPick={(hit) => {
          closeNavOnMobile();
          void openSearchHit(hit);
        }}
      />

      <RunLogDrawer open={logOpen} onOpenChange={setLogOpen} events={events} />

      <ChatSettingsSheet
        open={settingsOpen}
        onOpenChange={setSettingsOpen}
        agentName={agent?.name}
        agentId={agentId}
        saveStatus={settingsSaveStatus}
        saveError={settingsSaveError}
        spaceId={agent?.spaceId}
        followUpMode={followUpMode}
        onFollowUpModeChange={(v) => {
          setFollowUpMode(v);
          saveSettingsNow({ followUpMode: v });
        }}
        onAgentUpdated={(patch) => {
          if (!agentId) return;
          setAgents((prev) =>
            prev.map((a) => (a.id === agentId ? { ...a, ...patch } : a)),
          );
        }}
        onAgentDeleted={(deletedId) => {
          setAgents((prev) => {
            const next = prev.filter((a) => a.id !== deletedId);
            if (agentId === deletedId) setAgentId(next[0]?.id ?? null);
            return next;
          });
        }}
      />
    </div>
  );
}
