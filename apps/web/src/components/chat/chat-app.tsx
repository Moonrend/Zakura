"use client";

import { characterMood } from "./agent-character/state";
import { resolveStoredDefaultChatMode } from "@/lib/default-chat-mode";
import { SpaceAgentSwitcher } from "./space-agent-switcher";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { spring } from "@/lib/springs";
import Link from "next/link";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { AcpSessionDialog } from "./acp-session-dialog";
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
  MoreHorizontal,
  Settings2,
  SquarePen,
  Square,
  Loader2,
  Monitor,
  SquareTerminal,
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
import { botEditTarget } from "./bot-edit-target";
import { ChatSettingsSheet } from "./chat-settings-sheet";
import { ChatSessionRow } from "./chat-session-row";
import { FadeCover, SessionListSkeleton, TranscriptSkeleton } from "./transcript-skeleton";
import { SwapCrossfade } from "./swap-crossfade";
import { SelectionGlide } from "./selection-glide";
import { SessionResourceBar } from "./session-resource-bar";
import { EditableSessionTitle } from "./editable-session-title";
import { OpenConversationContext } from "./chat-navigation";
import { AcpAccessPrompt } from "./acp-access-prompt";
import { acpAccessIssue, acpLoginChoices, legacyAcpState } from "@/lib/acp-access";
import { AcpStatusLines } from "./acp-status-lines";
import { useMeOptional, type MeInfo } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { useAcpDraftOptions } from "./use-acp-draft-options";
import { useConversationComputer } from "./use-conversation-computer";
import {
  ComputerDesktopPane,
  ComputerTerminalPane,
  WORKBENCH_LABELS,
  WorkbenchPanel,
  readWorkbenchTab,
  workbenchChannelOffered,
  writeWorkbenchTab,
  type WorkbenchTab,
} from "./workbench-panel";
import { Tooltip, TooltipGroup } from "@/components/ui/tooltip";
import { apiErrorCode, isSessionResourceEvent } from "@/lib/session-resources";
import {
  acpAgentSettingsHref,
  acpDeviceHref,
  classifyAcpDraftError,
  describeStandbyReason,
  isAcpStartFailure,
  newAcpDraftRequestId,
  ACP_RETRY_LATER_CODES,
  ACP_RETRY_LATER_MS,
  type AcpStartFailure,
} from "@/lib/acp-start-errors";
import { HeldContent, HeldRender, useHeldValue, useRevealAfterDelay } from "./use-switch-hold";
import { chatDialogViewportClass } from "./dialog-viewport";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { cn } from "@/lib/utils";
import { useIsMobile } from "@/hooks/use-mobile";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import { api, ApiError } from "@/lib/api";
import { startBotMain } from "@/lib/bot-work";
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
import {
  checkAcpAccount, closeAcpRuntime, fetchAcpConfig, fetchAcpRuntime, prepareAcpDraft,
  acceptAcpLoginLink, readAcpLogin, reconnectAcpRuntime, resolveAcpElicitation, resolveAcpPermission,
  setAcpConfigOption, setAcpMode, setAcpModel, startAcpLogin, type AcpDeviceAttempt,
} from "@/lib/acp";
import { CodexDevicePanel } from "@/components/space-acp-panel";
import { acpAdapterId } from "@zakura/shared";
import { codexLoginMode } from "@/lib/codex-node-login";
import { replayACPHistory } from "@/lib/acp-history";
import { classifyAcpAuthError, describeAcpAuthError, describeAcpRouteWarning } from "@/lib/acp-auth-errors";
import { acpLoginProgress, loginFailure, watchAcpLogin } from "@/lib/acp-login";
import {
  buildConversationTurns,
  runlessInteractiveItems,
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
import { activeRun, mergeEvents, sessionFeed } from "@/lib/session-feed";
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
import { acpTasksByMessage, approvalSession } from "@/lib/acp-tasks";
import { pendingToolApprovals } from "@/lib/tool-approvals";
import type { ContextWindowInfo } from "./context-window";
import { FilePanel } from "./file-panel";
import { AutomationPanel } from "./automation-panel";
import { RunLogDrawer } from "./run-log-drawer";
import { ProjectListPane, ProjectSettingsPane, NewProjectFields } from "./project-pane";
import { SessionSearchDialog } from "./session-search-dialog";
import { PresenceAvatars } from "./presence-avatars";
import { ChatProjectRow } from "./chat-project-row";
import { SidebarResizeHandle, useSidebarWidth } from "./sidebar-resize-handle";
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
  newDraftKey,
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
  sessionsForSidebar,
  latestCompaction,
  latestMeasuredPromptTokens,
  buildContextWindowInfo,
  acpComposerBar,
  newConversationRuntime,
  mergeAcpRuntime,
  isLikelyAcpImageUpgradeError,
  displaySessionTitle,
  type ChatAcpAuthMethod,
  type ChatAcpCommand,
  type ChatAcpAuthStatus,
  type ChatAcpRuntimeView,
} from "./chat-helpers";

const SIDEBAR_RECENT_PROJECTS = 3;

/** A default changed elsewhere is picked up on focus after this long. */
const ACP_CONFIG_STALE_MS = 60_000;

export function ChatApp() {
  const { confirm } = useConfirmDialog();
  const router = useRouter();
  const [authed, setAuthed] = useState(false);
  const [chatViewer, setChatViewer] = useState<Pick<MeInfo, "role" | "permissions" | "isPlatformAdmin"> | null>(null);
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
    acpReconnect: false,
    runActive: false,
  });
  const [botThreadId, setBotThreadId] = useState<string | null>(null);
  // The filtered Agent sidebar may not include Bot sessions, even when viewing one.
  const [botProject, setBotProject] = useState<string | null>(null);
  const [botFiles, setBotFiles] = useState<Record<string, CloudAgentAttachment[]>>({});
  const [activeBotGroup, setActiveBotGroup] = useState<SpaceBot | null>(null);
  const [spaceBotList, setSpaceBotList] = useState<SpaceBot[]>([]);
  const [spaceGroupList, setSpaceGroupList] = useState<SpaceBot[]>([]);
  const [managedBotSpace, setManagedBotSpace] = useState<string | null>(null);
  const [createGroupWithBotId, setCreateGroupWithBotId] = useState<string | null>(null);
  const [botInboxRefreshNonce, setBotInboxRefreshNonce] = useState(0);
  const [botGroupMembers, setBotGroupMembers] = useState<SpaceBotMember[]>([]);
  const [groupActivitySeq, setGroupActivitySeq] = useState(0);
  const [groupRunning, setGroupRunning] = useState(false);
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
  const historyRequest = useRef<AbortController | null>(null);
  const olderRequest = useRef<AbortController | null>(null);
  const feedRef = useRef<ReturnType<typeof sessionFeed> | null>(null);
  const [syncNotice, setSyncNotice] = useState<string | null>(null);
  const retryStream = useRef(false);
  const [streamAttempt, setStreamAttempt] = useState(0);
  const [checkedRun, setCheckedRun] = useState<{ sid: string; seq: number; id: string | null } | null>(null);
  const [transcriptSwitchTick, setTranscriptSwitchTick] = useState(0);
  // Computer / model problems of the open conversation (SessionResourceBar).
  const [computerMenuOpen, setComputerMenuOpen] = useState(false);
  const [computerReleaseTick, setComputerReleaseTick] = useState(0);
  const [modelPickerOpen, setModelPickerOpen] = useState(false);
  const [resourceTick, setResourceTick] = useState(0);
  // Agent notices (run_log "acp-notice") that arrived over the live stream.
  const [liveNoticeIds, setLiveNoticeIds] = useState<ReadonlySet<string>>(() => new Set());
  const [input, setInput] = useState("");
  // Do not edit the previous session's Y.Doc while its replacement is loading.
  const [openingDrafts, setOpeningDrafts] = useState<Record<string, string>>({});
  const [sending, setSending] = useState(false);
  const [bootError, setBootError] = useState<string | null>(null);
  const [bootAttempt, setBootAttempt] = useState(0);
  const [historyError, setHistoryError] = useState<{ aid: string; sid: string; message: string } | null>(null);
  const [configError, setConfigError] = useState(false);
  const [agentReady, setAgentReady] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const sidebarWidth = useSidebarWidth();
  /** The side panel beside the conversation (文件 | 电脑 | 终端). */
  const [workbench, setWorkbench] = useState<{ open: boolean; tab: WorkbenchTab }>({ open: false, tab: "files" });
  const [mainPane, setMainPane] = useState<"chat" | "files" | "tasks" | "projects" | "project-settings">(
    "chat",
  );
  const [settingsTarget, setSettingsTarget] = useState<string | null>(null);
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
  const [spaceModel, setSpaceModel] = useState("");
  const [spaceRouteId, setSpaceRouteId] = useState<string | null>(null);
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
  type AcpRuntimeChoice = { id: string; label: string; custom?: boolean; codexLogin?: ReturnType<typeof codexLoginMode> };
  const [acpRuntimes, setAcpRuntimes] = useState<AcpRuntimeChoice[]>([
    { id: ZAKURA_RUNTIME_ID, label: "Zakura" },
  ]);
  const [draftRuntimeId, setDraftRuntimeId] = useState(ZAKURA_RUNTIME_ID);
  const [draftProject, setDraftProject] = useState<string | null>(null);
  const [draftComputerId, setDraftComputerId] = useState("");
  // Only the composer owns the execution choice. Keep a sidebar override local
  // to this conversation, including its transition from draft to first turn.
  const [workbenchView, setWorkbenchView] = useState<{ agentId: string; sessionId: string | null; computerId: string } | null>(null);
  const [draftRevision, setDraftRevision] = useState(0);
  const unusedAcpDraft = useRef<{ agentId: string; id: string } | null>(null);
  const [acpSessionPanel, setAcpSessionPanel] = useState<"remote" | "projects" | "options" | null>(null);
  const [preparingDraft, setPreparingDraft] = useState(false);
  const [acpPreparingProfileId, setAcpPreparingProfileId] = useState<string | null>(null);
  /** Retain the attempt id for safe retries from the Agent dialog. */
  const [acpPrepareFailure, setAcpPrepareFailure] = useState<{ agentId: string; profileId: string; failure: AcpStartFailure; requestId: string } | null>(null);
  const [acpControlPending, setAcpControlPending] = useState<
    "mode" | "model" | "reasoning" | "speed" | null
  >(null);
  /** 实时事件流断开（正在自动重连）；收到任何事件即恢复 */
  const [realtimeOffline, setRealtimeOffline] = useState(false);
  const defaultRuntimeRef = useRef(ZAKURA_RUNTIME_ID);
  /** The Space default executor is disabled or gone: a new conversation fell back to Zakura. */
  const [defaultFallback, setDefaultFallback] = useState(false);
  /** The user chose this draft's executor in the picker: a late config must not override it. */
  const userPickedRuntimeRef = useRef(false);
  /** When the ACP config (default executor, enabled profiles) was last read, and the read in flight. */
  const acpConfigRef = useRef<{ agentId: string; at: number; promise: Promise<void> } | null>(null);
  const [acpRuntime, setAcpRuntime] = useState<ChatAcpRuntimeView | null>(null);
  const [acpAuthPending, setAcpAuthPending] = useState(false);
  const [acpAuthDetail, setAcpAuthDetail] = useState<string | null>(null);
  const [acpAuthTerminal, setAcpAuthTerminal] = useState<{
    agentId: string;
    sessionId: string;
    methodId?: string;
    profileId?: string;
    methodName: string;
  } | null>(null);
  const acpAuthRefreshRef = useRef(0);
  const acpAuthRequest = useRef<AbortController | null>(null);
  const [acpLogin, setAcpLogin] = useState<{
    method: ChatAcpAuthMethod;
    attempt: AcpDeviceAttempt;
    cancelling: boolean;
  } | null>(null);
  const [challengeError, setChallengeError] = useState<{ attemptId: string; challengeId: string; message: string } | null>(null);
  const [acpRetry, setAcpRetry] = useState<{ methodId?: string; allowed: boolean; detail?: string; cancelUnconfirmed?: boolean } | null>(null);
  const [acpReconnecting, setAcpReconnecting] = useState(false);
  const [acpReconnectError, setAcpReconnectError] = useState<string | null>(null);
  const acpReconnectRef = useRef<{ sid: string; done: Promise<boolean> } | null>(null);
  const acpRouteWarning = describeAcpRouteWarning(acpRuntime?.routeWarning);
  const [deviceLoginTarget, setDeviceLoginTarget] = useState<string | null>(null);
  const accessTarget = JSON.stringify([agentId, sessionId, draftRuntimeId]);
  const acpDeviceLogin = deviceLoginTarget === accessTarget;
  const acpProfile = acpRuntimes.find(r => r.id === draftRuntimeId);
  const acpTerminalMethods = acpRuntime?.authMethods?.filter(method => method.type === "terminal") ?? [];
  const activePrepareFailure = acpPrepareFailure
    && acpPrepareFailure.agentId === agentId
    && acpPrepareFailure.profileId === draftRuntimeId
    && !sessionId
    ? acpPrepareFailure
    : null;
  const acpBar = acpComposerBar(acpRuntime, {
    label: acpProfile?.label ?? "Agent",
    detail: acpAuthDetail,
    signingIn: Boolean(acpLogin),
    reconnectError: acpReconnectError,
  });
  const acpPreparingProfileIdRef = useRef<string | null>(null);
  acpPreparingProfileIdRef.current = acpPreparingProfileId;
  const acpControlPendingRef = useRef(acpControlPending);
  acpControlPendingRef.current = acpControlPending;
  const acpAuthAgentRef = useRef(agentId);
  acpAuthAgentRef.current = agentId;

  useEffect(() => {
    acpAuthRefreshRef.current += 1;
    setDeviceLoginTarget(null);
    setAcpAuthTerminal(null);
    setAcpAuthDetail(null);
    setAcpAuthPending(false);
    setAcpLogin(null);
    setAcpRetry(null);
    setAcpReconnecting(false);
    setAcpReconnectError(null);
    setAcpPrepareFailure((current) => (current && current.agentId === agentId && !sessionId ? current : null));
    return () => {
      acpAuthRefreshRef.current += 1;
      acpAuthRequest.current?.abort();
      acpAuthRequest.current = null;
    };
  }, [agentId, sessionId, draftRuntimeId]);

  const [acpCheck, setAcpCheck] = useState(0);
  const acpRevision = useRef(0);
  const acpStarting = acpRuntime?.state === "starting";
  // A live runtime update supersedes any status read already in flight. Check
  // once on entry, then back off while starting rather than polling forever at 1 Hz.
  useEffect(() => {
    if (!agentId || !sessionId || sessionAgentId !== agentId || draftRuntimeId === ZAKURA_RUNTIME_ID) return;
    let cancelled = false;
    let timer: number | undefined;
    const controller = new AbortController();
    const revision = acpRevision.current;
    const poll = async (attempt: number) => {
      if (cancelled || revision !== acpRevision.current) return;
      try {
        const status = await fetchAcpRuntime(agentId, sessionId, controller.signal);
        if (cancelled || sessionIdRef.current !== sessionId || revision !== acpRevision.current) return;
        setAcpReconnectError(null);
        setAcpRuntime(prev => mergeAcpRuntime(prev, status, { authoritative: true }));
        if (status.state !== "starting") {
          setAcpPreparingProfileId(null);
          return;
        }
      } catch (error) {
        if (cancelled || sessionIdRef.current !== sessionId || revision !== acpRevision.current) return;
        if (apiErrorCode(error) === "node_offline") {
          reportAcpOffline();
          return;
        }
        if (attempt >= 3) return;
      }
      timer = window.setTimeout(() => void poll(attempt + 1), Math.min(15000, 1200 * 2 ** attempt));
    };
    void poll(0);
    return () => {
      cancelled = true;
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [agentId, sessionId, sessionAgentId, draftRuntimeId, acpCheck]);

  function reportAcpOffline() {
    acpRevision.current++;
    setAcpLogin(null);
    setAcpRetry(null);
    setAcpReconnectError(null);
    setAcpAuthDetail(null);
    setAcpPreparingProfileId(null);
    setAcpRuntime(prev => mergeAcpRuntime(prev, { state: "error", code: "node_offline", error: "运行设备离线" }));
  }

  async function handleAcpLoginSaved(aid: string, sid: string, reconnect = false) {
    if (acpAuthAgentRef.current !== aid || sessionIdRef.current !== sid) return;
    setAcpLogin(null);
    setAcpAuthTerminal(null);
    setAcpRetry(null);
    setAcpAuthDetail(null);
    setDeviceLoginTarget(null);
    toast.success("登录配置已保存");
    // Device login retires the old process. Terminal and protocol logins
    // already have a live session, so only refresh its runtime snapshot.
    if (reconnect) await handleAcpReconnect(true);
    else setAcpCheck(n => n + 1);
  }

  async function handleAcpAccountCheck(aid: string, sid: string) {
    if (acpAuthAgentRef.current !== aid || sessionIdRef.current !== sid) return;
    const generation = ++acpAuthRefreshRef.current;
    acpAuthRequest.current?.abort();
    const controller = new AbortController();
    acpAuthRequest.current = controller;
    const current = () => generation === acpAuthRefreshRef.current && !controller.signal.aborted
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpAuthDetail("正在检查 Agent 登录状态…");
    try {
      const { runtime, signedIn } = await checkAcpAccount(aid, sid, true, controller.signal);
      if (!current()) return;
      acpRevision.current++;
      setAcpPreparingProfileId(null);
      setAcpRuntime(prev => mergeAcpRuntime(prev, { ...runtime, mcpReconnectRequired: false }, { authoritative: true }));
      setAcpLogin(null);
      setAcpAuthTerminal(null);
      setAcpReconnectError(null);
      // A successful explicit reconnect has passed the server's profile fence.
      setAcpRetry(null);
      if (signedIn === true) {
        setAcpAuthDetail(null);
        toast.success("Agent 已登录");
      } else if (signedIn === false) {
        setAcpAuthDetail("当前空间还没有登录这个 Agent。");
      } else {
        setAcpAuthDetail("这个 Agent 未提供账号状态，暂时无法确认登录结果。");
      }
    } catch (error) {
      if (!current()) return;
      const failure = classifyAcpAuthError(error);
      if (failure.kind === "node_offline") return reportAcpOffline();
      if (!failure.retryable) setAcpRetry({ allowed: false });
      setAcpAuthDetail(`未能确认登录。${failure.message}`);
    } finally {
      if (acpAuthRequest.current === controller) acpAuthRequest.current = null;
      if (current()) setAcpAuthPending(false);
    }
  }

  // Resolves to whether the server replaced the process. A send that needs the
  // Agent joins a reconnect already in flight instead of racing it.
  function handleAcpReconnect(afterLogin = false): Promise<boolean> {
    const aid = agentId;
    const sid = sessionIdRef.current;
    const inFlight = acpReconnectRef.current;
    if (inFlight && inFlight.sid === sid) return inFlight.done;
    if (!aid || !sid || (acpAuthPending && !afterLogin)) return Promise.resolve(false);
    const generation = ++acpAuthRefreshRef.current;
    const current = () => generation === acpAuthRefreshRef.current
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpReconnecting(true);
    setAcpAuthDetail(null);
    setAcpRetry(null);
    setAcpReconnectError(null);
    const entry = { sid, done: Promise.resolve(false) };
    entry.done = (async () => {
      try {
        const status = await reconnectAcpRuntime(aid, sid);
        if (current()) {
          acpRevision.current++;
          if (status.state === "starting") setAcpCheck(n => n + 1);
          else {
            setAcpLogin(null);
            setAcpRetry(null);
          }
          // The replacement process carries a fresh tool grant.
          setAcpRuntime((prev) => mergeAcpRuntime(prev, { ...status, mcpReconnectRequired: false }, { authoritative: true }));
          setAcpAuthDetail(null);
        }
        return true;
      } catch (error) {
        if (current() && apiErrorCode(error) === "node_offline") {
          reportAcpOffline();
        } else if (current() && (afterLogin || apiErrorCode(error) === "acp_workspace_trust_required")) {
          // The previous runtime was signed out. A failure opening its replacement
          // must not send the user through the same successful sign-in again.
          const failure = classifyAcpDraftError(error);
          acpRevision.current++;
          setAcpRuntime(prev => mergeAcpRuntime(prev, {
            state: "error", code: failure.code || "acp_start_failed", error: failure.message,
            errorDetail: failure.detail, mcpReconnectRequired: false,
          }, { authoritative: true }));
        } else if (current()) setAcpReconnectError(describeAcpAuthError(error));
        return false;
      } finally {
        if (acpReconnectRef.current === entry) {
          acpReconnectRef.current = null;
          setAcpReconnecting(false);
        }
        if (current()) setAcpAuthPending(false);
      }
    })();
    acpReconnectRef.current = entry;
    return entry.done;
  }

  async function handleAcpClose() {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid || acpAuthPending) return;
    const generation = ++acpAuthRefreshRef.current;
    const current = () => generation === acpAuthRefreshRef.current
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    setAcpAuthPending(true);
    setAcpAuthDetail("正在关闭 Agent…");
    try {
      const status = await closeAcpRuntime(aid, sid);
      if (current()) {
        acpRevision.current++;
        setAcpPreparingProfileId(null);
        setAcpRuntime(status);
        setAcpAuthDetail(null);
        toast.success("Agent 已关闭，下次发消息时会自动启动");
      }
    } catch (error) {
      if (current()) setAcpAuthDetail(error instanceof Error ? error.message : String(error));
    } finally {
      if (current()) setAcpAuthPending(false);
    }
  }

  async function openAcpTerminal(method?: ChatAcpAuthMethod) {
    const aid = agentId;
    const sid = sessionIdRef.current;
    if (!aid || !sid || (!method && !acpProfile) || acpAuthTerminal) return;
    const generation = ++acpAuthRefreshRef.current;
    acpAuthRequest.current?.abort();
    acpAuthRequest.current = null;
    const workspace = !method && acpProfile?.custom;
    // Workspace shells have no profile ticket of their own. Stop the pending
    // writer first. Managed login tickets already replace it on issuance.
    if (workspace && acpLogin) {
      setAcpAuthPending(true);
      setAcpLogin({ ...acpLogin, cancelling: true });
      setAcpAuthDetail("正在结束上一次登录…");
      const controller = new AbortController();
      acpAuthRequest.current = controller;
      try {
        const cancelled = await readAcpLogin(aid, sid, acpLogin.attempt.attemptId, "cancel", controller.signal);
        if (cancelled.status === "pending") {
          await watchAcpLogin(cancelled, controller.signal, () => {},
            id => readAcpLogin(aid, sid, id, "poll", controller.signal));
        }
      } catch (error) {
        if (generation !== acpAuthRefreshRef.current) return;
        setAcpLogin({ ...acpLogin, cancelling: false });
        setAcpAuthPending(false);
        setAcpAuthDetail(describeAcpAuthError(error));
        return;
      }
      if (generation !== acpAuthRefreshRef.current) return;
    }
    setAcpAuthPending(false);
    setAcpLogin(null);
    setAcpRetry(null);
    setAcpAuthDetail(null);
    setAcpAuthTerminal({ agentId: aid, sessionId: sid, methodId: method?.id,
      profileId: method || workspace ? undefined : draftRuntimeId,
      methodName: acpProfile?.label ?? draftRuntimeId });
  }

  function answerAcpChallenge(action: "accept" | "decline") {
    if (!agentId || !sessionId || !acpLogin?.attempt.challengeId) return;
    const { attemptId, challengeId } = acpLogin.attempt;
    const generation = acpAuthRefreshRef.current;
    setChallengeError(null);
    void acceptAcpLoginLink(agentId, sessionId, attemptId, challengeId, action).then(() => {
      if (generation !== acpAuthRefreshRef.current) return;
      setAcpLogin(current => current?.attempt.challengeId === challengeId && current.attempt.attemptId === attemptId
        ? { ...current, attempt: { ...current.attempt, challengeId: undefined, verificationUri: action === "accept" ? current.attempt.verificationUri : undefined } }
        : current);
    }).catch(error => {
      if (generation === acpAuthRefreshRef.current) setChallengeError({ attemptId, challengeId, message: describeAcpAuthError(error) });
    });
  }

  async function handleAcpAuthentication(method: ChatAcpAuthMethod, action: "start" | "poll" | "cancel" = "start") {
    const aid = agentId;
    const sid = sessionIdRef.current;
    const replacing = action === "start" && acpLogin && !acpLogin.cancelling;
    if (!aid || !sid || (action !== "cancel" && acpAuthPending && !replacing)) return;
    if (method.type === "terminal") {
      await openAcpTerminal(method);
      return;
    }
    if (method.type && method.type !== "agent") return;
    const id = acpLogin?.attempt.attemptId;
    if (action !== "start" && !id) return;
    const generation = ++acpAuthRefreshRef.current;
    acpAuthRequest.current?.abort();
    const controller = new AbortController();
    acpAuthRequest.current = controller;
    const current = () => generation === acpAuthRefreshRef.current && !controller.signal.aborted
      && acpAuthAgentRef.current === aid && sessionIdRef.current === sid;
    const cancelling = action === "cancel";
    setChallengeError(null);
    setAcpAuthPending(true);
    setAcpRetry(null);
    if (action === "start") setAcpLogin(null);
    if (cancelling && acpLogin) setAcpLogin({ ...acpLogin, cancelling: true });
    setAcpAuthDetail(cancelling ? "正在取消登录…" : action === "start" ? "正在发起登录…" : "正在查询登录…");
    try {
      const initial = action === "start"
        ? await startAcpLogin(aid, sid, method.id, controller.signal)
        : await readAcpLogin(aid, sid, id!, action, controller.signal);
      if (!current()) return;
      if (action !== "start" && initial.attemptId !== id) throw new Error("登录记录已变更，请重新检查登录。");
      const result = await watchAcpLogin(initial, controller.signal, attempt => {
        if (!current()) return;
        setAcpLogin({ method, attempt, cancelling });
        if (!cancelling) setAcpAuthDetail(acpLoginProgress(method, attempt, acpTerminalMethods.length > 0 || Boolean(acpProfile && (!acpProfile.custom || terminalAvailable))));
      }, attemptId => readAcpLogin(aid, sid, attemptId, "poll", controller.signal));
      if (!current()) return;
      setAcpLogin(null);
      if (result.status === "success") {
        await handleAcpLoginSaved(aid, sid, result.reconnect === true);
      } else if (cancelling && result.code === "auth_cancelled") {
        setAcpAuthDetail(null);
      } else {
        const failure = loginFailure(result);
        if (failure.kind === "node_offline") return reportAcpOffline();
        setAcpRetry({ methodId: method.id, allowed: failure.retryable, detail: failure.detail });
        setAcpAuthDetail(failure.message);
      }
    } catch (error) {
      if (!current()) return;
      const failure = classifyAcpAuthError(error);
      if (failure.kind === "node_offline") return reportAcpOffline();
      setAcpLogin(prev => prev && failure.retryable ? { ...prev, cancelling: false } : null);
      setAcpAuthDetail(cancelling ? "尚未确认取消结果。" : failure.message);
      setAcpRetry({ methodId: method.id, allowed: failure.retryable, detail: failure.detail, cancelUnconfirmed: cancelling });
    } finally {
      if (acpAuthRequest.current === controller) acpAuthRequest.current = null;
      if (current()) setAcpAuthPending(false);
    }
  }

  function handleAcpAuthTerminalExit(code: number | null) {
    const terminal = acpAuthTerminal;
    if (!terminal || acpAuthAgentRef.current !== terminal.agentId || sessionIdRef.current !== terminal.sessionId) return;
    if (!terminal.methodId) {
      // Closing a manual shell says nothing about authentication. Ask the
      // newly initialized adapter instead of announcing a successful login.
      if (code === 0) {
        setAcpAuthTerminal(null);
        void handleAcpReconnect(true);
      } else setAcpAuthDetail("终端已断开，请重新打开终端完成登录。");
    } else if (code === 0) {
      void handleAcpLoginSaved(terminal.agentId, terminal.sessionId);
    } else {
      setAcpAuthDetail(code === null ? "终端已断开，未能确认登录结果。" : `登录命令已退出（退出码 ${code}），请重试。`);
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
  const cancelling = useRef(false);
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
  const draftKey = sessionId ?? newDraftKey(draftProject);
  const draftKeyRef = useRef<string>(draftKey);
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
  const filesOpen = workbench.open && workbench.tab === "files" && !botTab;
  const peers = useTenantPresence({
    userId: meUser?.id ?? null,
    agentId,
    project: activeProject,
    sessionId: sessionId && agentId && sessionAgentId === agentId ? sessionId : null,
    // Files now open in the side panel; to peers that is still the "files" location.
    pane: filesOpen ? "files" : mainPane,
    // Presence carries a path without a computer ID. Don't publish an
    // independent sidebar path as a file on the conversation computer.
    filePath: filesOpen && !workbenchView ? (collabFile?.path ?? fileRequest?.path ?? null) : null,
    fileDir: filesOpen && !workbenchView && Boolean(collabFile?.dir ?? fileRequest?.dir),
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
  // A locally created session inherits the current composer. Seed its new
  // Y.Text before the first sync ACK can replace early edits with an empty doc.
  const createdDraftRef = useRef<string | null>(null);
  useEffect(() => {
    if (!sessionId || sessionId !== createdDraftRef.current || agentId !== sessionAgentId) return;
    createdDraftRef.current = null;
    if (input) bindValueChange(input);
  }, [agentId, sessionId, sessionAgentId, input, bindValueChange]);

  function carryDraftTo(sid: string) {
    createdDraftRef.current = sid;
    setWorkbenchView(view => view && view.agentId === agentId && !view.sessionId ? { ...view, sessionId: sid } : view);
    if (agentId && draftKeyRef.current.startsWith("__new__")) {
      const slot = `${agentId}:${draftKeyRef.current}`;
      draftsRef.current.delete(slot);
      try { localStorage.removeItem(`${DRAFT_KEY_PREFIX}:${slot}`); } catch { /* storage unavailable */ }
    }
    draftKeyRef.current = sid;
  }

  // 文件 opens in the side panel beside the conversation; the other panes replace it.
  const goPane = useCallback((next: PresencePane) => {
    if (next === "files") {
      setWorkbench({ open: true, tab: "files" });
      return;
    }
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
    () => (sessionMatchesAgent ? replayACPHistory(events) : []),
    [sessionMatchesAgent, events],
  );
  // Older cloud sessions may have a null/undefined origin after schema
  // migrations. Treat those as ordinary sessions instead of crashing render.
  const isGatewaySession = Boolean(agentId && gatewaySpaceId(agentId)) || activeSession?.origin?.channel === "openai-gateway";
  const isAcpConversation = !botTab && (activeSession?.kind === "acp" || draftRuntimeId !== ZAKURA_RUNTIME_ID);
  const computerSessionId = sessionId && sessionAgentId === agentId ? sessionId : null;
  const viewedComputerId = workbenchView?.agentId === agentId && workbenchView.sessionId === sessionId ? workbenchView.computerId : null;
  if (workbenchView && !viewedComputerId) setWorkbenchView(null);
  const { computer: conversationComputer, refresh: refreshConversationComputer } = useConversationComputer({
    agentId,
    sessionId: computerSessionId,
    draftComputerId: !sessionId && !isAcpConversation ? draftComputerId : "",
    viewedComputerId,
    spaceId: agent?.spaceId ?? null,
    enabled: !botTab && !isGatewaySession && Boolean(agentId) && (!sessionId || !!computerSessionId),
  });
  const workbenchComputerId = "computerId" in conversationComputer ? conversationComputer.computerId : null;
  const workbenchTarget = useMemo(() => agentId && agent?.spaceId && workbenchComputerId ? {
    spaceId: agent.spaceId, agentId, sessionId: computerSessionId, computerId: workbenchComputerId,
  } : null, [agent?.spaceId, agentId, computerSessionId, workbenchComputerId]);
  const workbenchKey = workbenchTarget ? JSON.stringify(workbenchTarget) : "";
  const [previousWorkbench, setPreviousWorkbench] = useState({ key: workbenchKey, request: fileRequest });
  if (previousWorkbench.key !== workbenchKey || previousWorkbench.request !== fileRequest) {
    // A link can switch computers and request a new path in the same render.
    // Only discard paths that belonged to the previous view.
    const stale = previousWorkbench.key && previousWorkbench.key !== workbenchKey && previousWorkbench.request === fileRequest;
    setPreviousWorkbench({ key: workbenchKey, request: stale ? null : fileRequest });
    if (stale) {
      setFileRequest(null);
      setCollabFile(null);
    }
  }
  // Keep the active tab while the new computer's access is being checked.
  const computerLoading = conversationComputer.kind === "loading";
  const workbenchTabs: WorkbenchTab[] = botTab || isGatewaySession || !agentId
    ? []
    : [
        "files",
        ...(computerLoading || workbenchChannelOffered(conversationComputer, "desktop") ? ["computer" as const] : []),
        ...(computerLoading || workbenchChannelOffered(conversationComputer, "terminal") ? ["terminal" as const] : []),
      ];
  const workbenchTab: WorkbenchTab = workbenchTabs.includes(workbench.tab) ? workbench.tab : "files";
  const workbenchOpen = workbench.open && workbenchTabs.length > 0;
  useEffect(() => {
    if (workbenchOpen) refreshConversationComputer();
  }, [workbenchOpen, refreshConversationComputer]);
  const toggleWorkbench = useCallback((tab: WorkbenchTab) => {
    setWorkbench((prev) => (prev.open && prev.tab === tab ? { ...prev, open: false } : { open: true, tab }));
  }, []);
  // The last tab is remembered per user.
  useEffect(() => {
    const stored = readWorkbenchTab(meUser?.id);
    if (stored) setWorkbench((prev) => (prev.open ? prev : { ...prev, tab: stored }));
  }, [meUser?.id]);
  useEffect(() => {
    if (workbench.open) writeWorkbenchTab(meUser?.id, workbench.tab);
  }, [workbench.open, workbench.tab, meUser?.id]);
  // ⌃` toggles the terminal (as in VS Code and OpenCode); ⌘K stays the search.
  const terminalAvailable = workbenchTabs.includes("terminal");
  useEffect(() => {
    if (!terminalAvailable) return;
    const onKey = (e: KeyboardEvent) => {
      if (!e.ctrlKey || e.metaKey || e.altKey || e.code !== "Backquote") return;
      e.preventDefault();
      toggleWorkbench("terminal");
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [terminalAvailable, toggleWorkbench]);
  /**
   * 活跃 Run 优先从事件流推导（有序、无请求竞态）。
   * 引导/出队是「run_end(cancelled) → 立刻 run_start 新回合」的连续事件；
   * 若依赖拉会话列表，两次刷新响应乱序会把「运行中」闪成「已结束」，
   * 让停止按钮消失、重新生成等操作在运行中提前出现。
   * 事件窗口里没有 run_start（刚加载/Gateway 会话）时回退会话快照。
   */
  const activeRunId = useMemo(() => {
    if (checkedRun && checkedRun.sid === sessionId && checkedRun.seq >= (visibleEvents.at(-1)?.seq ?? 0)) {
      return checkedRun.id;
    }
    return activeRun(visibleEvents, activeSession?.activeRunId ?? null);
  }, [visibleEvents, activeSession?.activeRunId, checkedRun, sessionId]);
  /**
   * 队列只在运行期存在（停止/完成后服务端自动继续出队），
   * 因此「有排队消息」也按运行中展示，避免出队间隙闪成空闲。
   */
  const mood = useMemo(() => characterMood(visibleEvents, activeRunId), [visibleEvents, activeRunId]);
  const displayMood = realtimeOffline ? "sleeping" : uploads.length ? "uploading" : sending ? "sending" : mood;
  const runActive = Boolean(activeRunId) || queue.length > 0;
  const canContinue =
    Boolean(sessionId) && sessionMatchesAgent && (hasChatRoute || draftRuntimeId !== ZAKURA_RUNTIME_ID) && !runActive && !sending && Boolean(lastCancelledRunId(visibleEvents));

  // 串行发送链在 state 提交前就可能读取会话 id，保持同步镜像
  useEffect(() => {
    sessionIdRef.current = sessionId;
  }, [sessionId]);

  // Coming back to the chat rereads the runtime. The server renews the tool
  // grant for the original login, and a grant held elsewhere is known before
  // the next send takes it over.
  useEffect(() => {
    if (!agentId || !sessionId || draftRuntimeId === ZAKURA_RUNTIME_ID || acpAuthPending || acpDeviceLogin || acpAuthTerminal) return;
    const refresh = () => {
      if (document.visibilityState === "visible") setAcpCheck(n => n + 1);
    };
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    return () => {
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
    };
  }, [agentId, sessionId, draftRuntimeId, acpAuthPending, acpDeviceLogin, acpAuthTerminal]);

  // A later snapshot can confirm sign-in even after this tab lost its poll.
  useEffect(() => {
    const state = acpRuntime?.authStatus?.state;
    if (acpRuntime?.state !== "idle" && acpRuntime?.state !== "active") return;
    if (acpAuthPending || acpRuntime.authRequired || (state !== "authenticated" && state !== "not_required")) return;
    if (acpRetry) {
      setAcpLogin(null);
      setAcpRetry(null);
      setAcpAuthDetail(null);
    }
  }, [acpRuntime, acpAuthPending, acpRetry]);

  // A lapsed grant reconnects once on the user's behalf. A grant held by another
  // login waits for a send from this one, so an idle tab never evicts a device
  // that is still in use.
  const acpAutoReconnectRef = useRef<string | null>(null);
  useEffect(() => {
    if (!acpRuntime?.mcpGrantExpired) {
      acpAutoReconnectRef.current = null;
      return;
    }
    if (!agentId || !sessionId || draftRuntimeId === ZAKURA_RUNTIME_ID || acpAutoReconnectRef.current === sessionId) return;
    if (acpAuthPending || acpLogin || acpAuthTerminal || acpDeviceLogin || runActive || sending) return;
    acpAutoReconnectRef.current = sessionId;
    void handleAcpReconnect();
  }, [acpRuntime?.mcpGrantExpired, agentId, sessionId, draftRuntimeId, acpAuthPending, acpLogin, acpAuthTerminal, acpDeviceLogin, runActive, sending]);
  const turns = useMemo(
    () => isGatewaySession ? buildGatewayConversationTurns(visibleEvents) : buildConversationTurns(visibleEvents, { variantByMessage, branchByParent }),
    [visibleEvents, variantByMessage, branchByParent, isGatewaySession],
  );
  const acpTasks = useMemo(() => acpTasksByMessage(visibleEvents), [visibleEvents]);
  const pendingApprovals = useMemo(() => pendingToolApprovals(visibleEvents), [visibleEvents]);
  // Keep background output and interactions separate from foreground replies.
  const trailingItems = useMemo(() => runlessInteractiveItems(visibleEvents), [visibleEvents]);
  const displayRouteId = modelRouteId || (!model ? spaceRouteId : null);
  const currentModelItem = useMemo(() => {
    if (!models.length) return undefined;
    if (displayRouteId) {
      const item = models.find((m) => m.providers.some((p) => p.id === displayRouteId));
      if (!item) return undefined;
      return { ...item, contextLimit: item.providers.find((p) => p.id === displayRouteId)?.contextLimit };
    }
    if (model || spaceModel) return models.find((m) => m.alias === (model || spaceModel));
    return models.length === 1 ? models[0] : undefined;
  }, [model, models, spaceModel, displayRouteId]);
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
  const botSessionId = botTab && sessionMatchesAgent && (sessionId === botThreadId || activeSession?.origin?.platform === "zakurabot")
    ? sessionId
    : null;
  const canManageSpaceBots = !!currentSpaceId && managedBotSpace === currentSpaceId;
  const editableBotId = botSessionId && botEditTarget({
    agent,
    conversationId: activeConversationTargetId,
    spaceId: currentSpaceId,
    managedSpace: managedBotSpace,
    bots: spaceBotList,
    group: isCurrentBotGroup,
    gateway: isGatewaySession,
  });
  const settingsAgentId = botTab
    ? editableBotId
    : !isGatewaySession && !isCurrentBotGroup ? agent?.id : null;
  const settingsKey = settingsAgentId ? `${currentSpaceId}:${settingsAgentId}:${botSessionId ?? "agent"}` : null;
  useEffect(() => {
    if (settingsTarget && settingsTarget !== settingsKey) setSettingsTarget(null);
  }, [settingsKey, settingsTarget]);
  // During the render before the restore effect, never display another main's draft.
  const botInput = botSessionId && draftKeyRef.current !== botSessionId
    ? draftsRef.current.get(`${agentId ?? ""}:${botSessionId}`) ?? ""
    : input;
  const botAttachments = botSessionId && !botProject ? botFiles[botSessionId] ?? [] : [];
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
  const listedForSidebar = useMemo(
    () => sessionsForSidebar(sessions, activeProject, sessionId, visibleKinds, isGatewaySession),
    [activeProject, sessions, visibleKinds, sessionId, isGatewaySession],
  );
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
  /** 侧栏只放最近活跃的几个项目，其余去项目页查看 */
  const recentProjectRows = useMemo(() => {
    const lastActive = (row: (typeof projectRows)[number]) =>
      row.sessions.reduce((max, s) => {
        const t = Date.parse(s.updatedAt);
        return Number.isFinite(t) && t > max ? t : max;
      }, 0);
    return projectRows
      .map((row, index) => ({ row, index, at: lastActive(row) }))
      .sort((a, b) => b.at - a.at || a.index - b.index)
      .slice(0, SIDEBAR_RECENT_PROJECTS)
      .map(({ row }) => row);
  }, [projectRows]);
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
  /** A slow switch (over 300ms) shows one stable loading state; a fast one shows none. */
  const switchingRevealed = useRevealAfterDelay(switchingSession);
  const transcriptCover = switchingRevealed && !botTab;
  const transcriptHeld = switchingSession || transcriptCover;
  const prefersReducedMotion = Boolean(useReducedMotion());
  // Identity of the conversation the transcript shows; a change is a switch and
  // crossfades. A draft that becomes a session by sending its first message is
  // the same conversation, so it keeps the key.
  const viewAgent = sessionAgentId ?? agentId ?? "";
  const viewSession = sessionId ?? null;
  const [transcriptView, setTranscriptView] = useState({ agent: viewAgent, session: viewSession, key: 0, heldSince: false });
  if (switchingSession) {
    // The transcript is held: the key may only change at the swap.
    if (!transcriptView.heldSince) setTranscriptView({ ...transcriptView, heldSince: true });
  } else if (transcriptView.agent !== viewAgent || transcriptView.session !== viewSession) {
    const materialized = transcriptView.session === null && !transcriptView.heldSince && transcriptView.agent === viewAgent;
    setTranscriptView({
      agent: viewAgent,
      session: viewSession,
      key: materialized ? transcriptView.key : transcriptView.key + 1,
      heldSince: false,
    });
  } else if (transcriptView.heldSince) {
    setTranscriptView({ ...transcriptView, heldSince: false });
  }
  const transcriptViewKey = transcriptView.key;
  // The header shows the target's title as soon as the switch starts (it is in the
  // session list); when it isn't listed yet, the current title stays until the swap.
  const pendingSession = switchingSession ? sessions.find((s) => s.id === pendingSessionId) : undefined;
  const pendingSessionTitle = pendingSession ? displaySessionTitle(pendingSession.title) : undefined;
  const liveSessionTitle = activeSession ? displaySessionTitle(activeSession.title) : undefined;
  const shownSessionTitle = useHeldValue(
    switchingSession && !pendingSessionTitle,
    pendingSessionTitle ?? liveSessionTitle,
  );
  const openingKey = !botTab && agentId && (switchingSession || (!sessionId && historyError))
    ? `${agentId}:${pendingSessionId ?? historyError?.sid}` : null;
  const isNewSession = !events.some((ev) => ev.type === "user_message");
  const sessionProject = activeSession?.project ?? draftProject;
  function computerSelector(workbench: boolean) {
    if (botTab || isGatewaySession || !agentId || !agent?.spaceId || (sessionId && !computerSessionId) || openingKey) return null;
    const base = computerSessionId
      ? `/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(computerSessionId)}`
      : `/api/spaces/${encodeURIComponent(agent.spaceId)}`;
    const catalogUrl = `${base}/computers`;
    const key = computerSessionId ? base : `draft:${agent.id}:${draftRevision}`;
    if (workbench) {
      return <ComputerSelector
        key={key}
        catalogUrl={catalogUrl}
        refreshKey={computerReleaseTick}
        workbench={{
          selectedId: viewedComputerId ?? workbenchComputerId,
          select: computerId => setWorkbenchView({ agentId, sessionId, computerId }),
        }}
        label="切换查看的电脑"
        hint="只切换侧边栏的文件、桌面和终端，不影响对话执行。"
      />;
    }
    if (isAcpConversation) return null;
    if (computerSessionId) {
      return <ComputerSelector
        key={key}
        refreshKey={computerReleaseTick}
        selectionUrl={`${base}/computer`}
        catalogUrl={catalogUrl}
        label="选择执行电脑"
        hint="切换仅影响后续运行，不会移动文件或改变当前运行的电脑。"
        open={computerMenuOpen}
        onOpenChange={setComputerMenuOpen}
      />;
    }
    return <ComputerSelector
      key={key}
      draft={{ value: draftComputerId, select: setDraftComputerId, sending }}
      catalogUrl={catalogUrl}
      label="选择执行电脑"
      hint="第一条消息就会使用所选电脑，之后可随时切换。"
    />;
  }
  // The directory can't change mid-turn or while the Agent starts (the server answers acp_busy).
  // Model / reasoning / speed / mode show as soon as an ACP executor is picked:
  // from the runtime once it's ready, before that from the draft options.
  const acpReady = Boolean(sessionId) && (acpRuntime?.state === "idle" || acpRuntime?.state === "active");
  const acpDraftOptions = useAcpDraftOptions({
    agentId,
    profileId: isAcpConversation && draftRuntimeId !== ZAKURA_RUNTIME_ID ? draftRuntimeId : null,
    project: sessionProject ?? null,
    sessionId: isNewSession ? null : sessionId,
    enabled: isAcpConversation && !acpReady,
  });
  // Sign-in state: the runtime's once it runs, before that the Space standby's.
  const acpAuthStatus = acpRuntime?.authStatus ?? (acpReady ? undefined : acpDraftOptions?.standby?.authStatus);
  const standbyOutcome = isAcpConversation && !sessionId && acpDraftOptions?.standby?.state === "unavailable"
    ? describeStandbyReason(acpDraftOptions.standby.reason)
    : null;
  const acpOffline = acpBar?.action === "devices" || (standbyOutcome?.kind === "failure" && standbyOutcome.failure.action === "devices");
  const acpNeedsLogin = isAcpConversation && !acpOffline && (
    !!acpBar?.needsLogin || !!acpLogin || acpDeviceLogin ||
    (!sessionId && (acpAuthStatus?.state === "unauthenticated" || standbyOutcome?.kind === "login"))
  );
  // Subscription logins belong to the Space: only members who may manage Agents sign in.
  const meInfo = useMeOptional() ?? chatViewer;
  const { can: canPermission } = usePermissions(chatViewer);
  const acpDeviceLink = acpDeviceHref(Boolean(meInfo?.isPlatformAdmin) || canPermission("devices.manage"), agent?.runtimeNodeId);
  const canManageAcpLogin = (sessionId ? undefined : acpDraftOptions?.standby?.canManage)
    ?? (Boolean(meInfo?.isPlatformAdmin) || canPermission("agents.manage"));
  // The standby couldn't start the default Agent: say so before anything is sent.
  const standbyFailure: AcpStartFailure | null = standbyOutcome?.kind === "failure" ? standbyOutcome.failure : null;
  const acpLabel = acpProfile?.label || draftRuntimeId || "Agent";
  const acpIssue = acpAccessIssue({
    draft: activePrepareFailure?.failure,
    standby: standbyFailure,
    bar: sessionId && (!acpAuthPending || acpBar?.failed || acpNeedsLogin) ? acpBar : null,
    needsLogin: acpNeedsLogin, canManage: canManageAcpLogin,
    retryLogin: !!acpRetry?.methodId || !!acpRuntime?.error?.includes("another profile authentication is active"),
    imageMissing: isLikelyAcpImageUpgradeError(acpRuntime?.error),
  });
  const acpChoices = acpLoginChoices(sessionId ? acpRuntime?.authMethods ?? [] : [],
    !!acpProfile?.codexLogin, !!sessionId && !!acpProfile && (!acpProfile.custom || terminalAvailable),
    acpProfile && !acpProfile.custom ? acpAdapterId(acpProfile.id) : undefined);

  function retryAcpAccess() {
    if (!agentId) return;
    if (sessionId) { void handleAcpReconnect(); return; }
    if (!activePrepareFailure) { void ensureAcpDraft(false); return; }
    // Replay an uncertain draft with its original id, never create a duplicate.
    const requestId = activePrepareFailure.failure.kind === "unknown_outcome" ? activePrepareFailure.requestId : undefined;
    void prepareAcpRuntimeDraft(agentId, activePrepareFailure.profileId, pendingSessionRequestRef.current, { requestId });
  }
  // The default profile is gone or disabled: this new conversation uses Zakura, said quietly.
  const standbyFallback = standbyOutcome?.kind === "fallback" && !userPickedRuntimeRef.current;
  useEffect(() => {
    if (!standbyFallback) return;
    setDefaultFallback(true);
    setDraftRuntimeId(ZAKURA_RUNTIME_ID);
  }, [standbyFallback]);
  /** Picks made before the runtime was ready, applied once it is (per executor). */
  const [acpPicks, setAcpPicks] = useState<{ profileId: string; model?: string; reasoning?: string; speed?: string | boolean; mode?: string } | null>(null);
  const picks = acpPicks && acpPicks.profileId === draftRuntimeId ? acpPicks : null;
  const acpDisplay = useMemo(() => {
    const fallback = acpReady ? null : acpDraftOptions;
    const models = acpRuntime?.models?.available.length ? acpRuntime.models : fallback?.models;
    const reasoning = acpRuntime?.reasoning?.available.length ? acpRuntime.reasoning : fallback?.reasoning;
    const modes = acpRuntime?.modes?.available.length ? acpRuntime.modes : fallback?.modes;
    const speed = acpRuntime?.speed ?? fallback?.speed;
    return {
      models: models && picks?.model ? { ...models, currentId: picks.model } : models,
      reasoning: reasoning && picks?.reasoning ? { ...reasoning, current: picks.reasoning } : reasoning,
      modes: modes && picks?.mode ? { ...modes, currentId: picks.mode } : modes,
      speed: speed && picks?.speed !== undefined
        ? (speed.type === "boolean" ? { ...speed, current: picks.speed === true } : { ...speed, currentId: String(picks.speed) })
        : speed,
    };
  }, [acpRuntime?.models, acpRuntime?.reasoning, acpRuntime?.modes, acpRuntime?.speed, acpReady, acpDraftOptions, picks]);
  // Only a new conversation defers picks; an existing one whose Agent is
  // closed applies them through the runtime as before.
  const acpPicksDeferred = isAcpConversation && !acpReady && (!sessionId || isNewSession);
  // Let standby report login, fallback or startup problems before creating a session.
  // History, automatic prompts and explicit picker changes own their own requests.
  const loadingDefaultAcp = agentReady && mainPane === "chat" && isAcpConversation && !isGatewaySession
    && !sessionId && !pendingSessionId && !historyError && !sending && !preparingDraft
    && draftRuntimeId !== ZAKURA_RUNTIME_ID && draftRuntimeId === defaultRuntimeRef.current && !userPickedRuntimeRef.current
    && !activePrepareFailure && !acpNeedsLogin && !standbyFailure && !standbyFallback;
  const prepareDefaultAcp = loadingDefaultAcp && acpDraftOptions !== undefined;
  useEffect(() => {
    if (!prepareDefaultAcp || pendingPromptRef.current) return;
    void ensureAcpDraft();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- share the request with send, once per draft
  }, [prepareDefaultAcp, agentId, draftRuntimeId, draftProject, draftRevision]);

  // Fall back to live setters for agents without session/options and picks
  // made after draft creation started.
  useEffect(() => {
    if (!acpReady || !picks || !agentId || !sessionId) return;
    const sid = sessionId;
    const p = picks;
    const runtime = acpRuntime;
    const sent = runtime?.initialConfig;
    setAcpPicks(null);
    void (async () => {
      let status: AcpRuntimeStatus | null = null;
      try {
        if (p.mode && p.mode !== sent?.mode && p.mode !== runtime?.modes?.currentId) status = await setAcpMode(agentId, sid, p.mode);
        if (p.model && p.model !== sent?.model && p.model !== runtime?.models?.currentId) status = await setAcpModel(agentId, sid, p.model);
        const configs: Array<[string | undefined, string | boolean | undefined, unknown]> = [
          [runtime?.reasoning?.configId, p.reasoning, runtime?.reasoning?.current],
          [runtime?.speed?.configId, p.speed, runtime?.speed?.type === "boolean" ? runtime.speed.current : runtime?.speed?.currentId],
        ];
        for (const [configId, value, current] of configs) {
          if (configId && value !== undefined && value !== sent?.[configId] && value !== current) status = await setAcpConfigOption(agentId, sid, configId, value);
        }
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err));
      }
      if (status && sessionIdRef.current === sid) {
        const applied = status;
        setAcpRuntime((prev) => mergeAcpRuntime(prev, applied, { authoritative: true }));
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs when the runtime becomes ready
  }, [acpReady, picks, agentId, sessionId]);
  const rememberAcpPick = useCallback((pick: { model?: string; reasoning?: string; speed?: string | boolean; mode?: string }) => {
    setAcpPicks((prev) => ({ ...(prev && prev.profileId === draftRuntimeId ? prev : {}), profileId: draftRuntimeId, ...pick }));
  }, [draftRuntimeId]);
  const acpProjectLocked = isAcpConversation && Boolean(sessionId) && !isNewSession && (Boolean(activeRunId) || acpStarting);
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
    acpReconnect: Boolean(acpRuntime?.mcpReconnectRequired),
    runActive,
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
        setBootError(null);
        const me = await api<Pick<MeInfo, "role" | "permissions" | "isPlatformAdmin"> & {
          user: { id: string; name?: string | null; email: string; avatarRev?: number };
          tenant?: { onboardingSteps?: Record<string, unknown> | string };
        }>("/api/me", { timeoutMs: 12000 });
        if (cancelled) return;
        setChatViewer({ role: me.role, permissions: me.permissions, isPlatformAdmin: me.isPlatformAdmin });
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
            ? api<AgentListItem[]>(`/api/agents?ref=${encodeURIComponent(ref)}`, { timeoutMs: 12000 }).catch(error => {
                if (fromUrl && fromUrlSession) throw error;
                return [];
              })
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
              }>(`/api/zakurabot/groups/${encodeURIComponent(initialGroupTarget)}?limit=1`, { timeoutMs: 12000 })
                .then((res) => res.group)
                .catch(error => {
                  if (fromUrlGroup) throw error;
                  return null;
                })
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
          ? await api<AgentListItem[]>(`/api/agents?spaceId=${encodeURIComponent(space.id)}`, { timeoutMs: 12000 })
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
        if (fromUrl && fromUrlSession && !pendingSessionRef.current && !hasPendingPrompt) {
          throw new Error("无法访问链接中的对话，请检查 Agent 和权限。");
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
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 401) {
          router.replace("/login");
          return;
        }
        setBootError(err instanceof Error ? err.message : String(err));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [router, bootAttempt]);

  const listRevision = useRef(0);
  /** Agent whose session list has arrived; until then the sidebar keeps the previous list. */
  const [listedAgentId, setListedAgentId] = useState<string | null>(null);
  const sessionsListPending = Boolean(
    !botTab && agentId && !agentId.startsWith("grp_") && listedAgentId !== agentId,
  );
  const sessionsListRevealed = useRevealAfterDelay(sessionsListPending);
  const [sidebarBodyEl, setSidebarBodyEl] = useState<HTMLDivElement | null>(null);
  const [sessionListEl, setSessionListEl] = useState<HTMLDivElement | null>(null);
  // The sidebar body keeps the previous Agent's (or the Bot inbox's) content
  // until the new session list has arrived, then crossfades to it.
  const sidebarBodyHeld = sessionsListPending;
  const liveSidebarMode = botTab ? "bot" : "agent";
  const shownSidebarMode = useHeldValue(sidebarBodyHeld, liveSidebarMode);
  const shownSidebarScope = useHeldValue(sidebarBodyHeld, botTab ? currentSpaceId ?? "" : agentId ?? "");
  const sidebarViewKey = `${shownSidebarMode}:${shownSidebarScope}`;
  const lastSidebarMode = useRef(shownSidebarMode);
  const sidebarModeChanged = lastSidebarMode.current !== shownSidebarMode;
  useLayoutEffect(() => {
    lastSidebarMode.current = shownSidebarMode;
  });
  // Into Bot mode the new content comes from the right, back to Agents from the left.
  const sidebarSwapMotion = sidebarModeChanged
    ? { x: shownSidebarMode === "bot" ? 12 : -12, zIndex: 6, reduced: prefersReducedMotion }
    : { y: 6, zIndex: 6, reduced: prefersReducedMotion };
  /** Space whose Bot inbox finished its first load (and auto-open decision). */
  const [botInboxSettledSpace, setBotInboxSettledSpace] = useState<string | null>(null);
  // Each time the inbox mounts (entering Bot mode or another Space) it loads and
  // auto-opens again, so the previous "settled" mark no longer applies.
  const inboxMountKey = botTab ? currentSpaceId : null;
  const [seenInboxMountKey, setSeenInboxMountKey] = useState(inboxMountKey);
  if (seenInboxMountKey !== inboxMountKey) {
    setSeenInboxMountKey(inboxMountKey);
    setBotInboxSettledSpace(null);
  }
  const botInboxPending = Boolean(botTab && currentSpaceId && botInboxSettledSpace !== currentSpaceId);
  // Opening a Bot (or entering Bot mode before the inbox picked one): the main
  // area keeps what it shows now until the Bot's thread is ready.
  const botMainHeld = Boolean(botTab && !botSessionId && (pendingSessionId !== null || botInboxPending));
  const botMainRevealed = useRevealAfterDelay(botMainHeld);
  const [shellEl, setShellEl] = useState<HTMLDivElement | null>(null);
  const liveMainKey = botSessionId && mainPane === "chat" ? `bot:${botSessionId}` : "agent";
  const shownMainKey = useHeldValue(botMainHeld, liveMainKey);
  const lastMainKey = useRef(shownMainKey);
  const mainModeChanged = lastMainKey.current.startsWith("bot:") !== shownMainKey.startsWith("bot:");
  useLayoutEffect(() => {
    lastMainKey.current = shownMainKey;
  });
  const mainSwapMotion = mainModeChanged
    ? { x: shownMainKey.startsWith("bot:") ? 12 : -12, slideSelector: "[data-switch-slide]", zIndex: 30, reduced: prefersReducedMotion }
    : { y: 6, slideSelector: "[data-switch-slide]", zIndex: 30, reduced: prefersReducedMotion };
  const mainHoldState = useMemo(() => ({
    busy: botMainHeld || botMainRevealed,
    cover: <FadeCover show={botMainRevealed} className="z-[35]"><TranscriptSkeleton /></FadeCover>,
  }), [botMainHeld, botMainRevealed]);
  const refreshSessions = useCallback(async () => {
    if (!agentId || agentId.startsWith("grp_")) return [];
    const revision = ++listRevision.current;
    const targetAgent = agentId;
    const kinds = kindsForSidebar(visibleKindsRef.current);
    let res: Awaited<ReturnType<typeof listCloudSessions>>;
    try {
      res = await listCloudSessions(targetAgent, { kinds, limit: 200 });
    } catch (err) {
      // A failed list still ends the sidebar's loading state for this Agent.
      if (revision === listRevision.current) setListedAgentId(targetAgent);
      throw err;
    }
    if (revision !== listRevision.current || acpAuthAgentRef.current !== targetAgent) return [];
    setListedAgentId(targetAgent);
    const server = res.sessions.find(item => item.id === sessionIdRef.current);
    if (server) feedRef.current?.advanced(server.lastSeq);
    setSessions((prev) => {
      // A slow sidebar response must not remove a deep-linked session or roll back its metadata.
      const current = prev.find(item => item.id === sessionIdRef.current);
      if (!current) return res.sessions;
      const listed = res.sessions.find(item => item.id === current.id);
      if (!listed) return [current, ...res.sessions];
      return listed.lastSeq < current.lastSeq
        ? res.sessions.map(item => item.id === current.id ? current : item) : res.sessions;
    });
    return res.sessions;
  }, [agentId]);

  /** Agent whose cloud config (default model, route) has landed in state. */
  const [configAgentId, setConfigAgentId] = useState<string | null>(null);
  const refreshConfig = useCallback(async (flash = false) => {
    if (!agentId || botTabRef.current) return;
    try {
      const cfg = await getCloudConfig(agentId);
      if (acpAuthAgentRef.current !== agentId || botTabRef.current) return;
      setConfigError(false);
      setHasChatRoute(cfg.hasChatRoute);
      setSpaceModel(cfg.spaceDefaults?.model ?? "");
      setSpaceRouteId(cfg.spaceDefaults?.modelRouteId || null);
      const defaults = { model: cfg.cloud.model ?? "", modelRouteId: cfg.cloud.modelRouteId ?? null };
      agentDefaultsRef.current = defaults;
      const live = liveRef.current;
      if (!sessionIdRef.current || (live.runtimeId === ZAKURA_RUNTIME_ID && !live.model)) {
        if (flash && (live.model !== defaults.model || live.modelRouteId !== defaults.modelRouteId)) bumpFlash(["model"]);
        setModel(defaults.model);
        setModelRouteId(defaults.modelRouteId);
      }
      setFollowUpMode(cfg.cloud.followUpMode === "queue" ? "queue" : "steer");
      setConfigAgentId(agentId);
    } catch {
      if (acpAuthAgentRef.current === agentId && !botTabRef.current) {
        setConfigError(true);
        setConfigAgentId(agentId);
      }
    }
  }, [agentId, bumpFlash]);

  const refreshProjects = useCallback(async () => {
    if (!agentId || gatewaySpaceId(agentId) || agentId.startsWith("grp_")) return;
    try {
      const res = await listAgentProjects(agentId);
      if (acpAuthAgentRef.current === agentId && !botTabRef.current) setProjects(res.projects);
    } catch {
      if (acpAuthAgentRef.current === agentId) setProjects([]);
    }
  }, [agentId]);

  // user_message, run_start, run_end and the POST response can arrive together.
  const refreshTimer = useRef<number | undefined>(undefined);
  const scheduleList = useCallback(() => {
    if (botTabRef.current || !agentId || acpAuthAgentRef.current !== agentId) return;
    window.clearTimeout(refreshTimer.current);
    refreshTimer.current = window.setTimeout(() => void refreshSessions().catch(() => {}), 250);
  }, [agentId, refreshSessions]);
  useEffect(() => () => window.clearTimeout(refreshTimer.current), [agentId]);

  const mergeEvent = useCallback(
    (ev: CloudAgentEvent) => {
      if (ev.seq <= seqRef.current) return;
      seqRef.current = ev.seq;
      if (isSessionResourceEvent(ev.type) || ev.type === "run_end" || ev.type === "run_error") setResourceTick(n => n + 1);
      if (ev.type === "computer.selection_released") {
        // Re-read the current choice in case another client already switched again.
        setComputerReleaseTick(n => n + 1);
        refreshConversationComputer();
      }
      if (ev.type === "run_log" && (ev.payload as { data?: { source?: unknown } }).data?.source === "acp-notice") {
        setLiveNoticeIds((prev) => new Set(prev).add(ev.id));
      }
      if (ev.type === "queue.authorization_required") {
        setAcpAuthDetail("排队中的消息已失效，请删除后重新发送。");
      }
      if (ev.type === "acp.runtime.updated") {
        const payload = ev.payload as ChatAcpAuthStatus;
        acpRevision.current++;
        // Any newer server state supersedes the outcome of an earlier reconnect.
        setAcpReconnectError(null);
        if (payload.state === "starting") setAcpCheck(n => n + 1);
        setAcpRuntime((prev) => mergeAcpRuntime(prev, payload, { authoritative: true }));
        if (payload.state !== "starting") setAcpPreparingProfileId(null);
      }
      if ((ev.type === "run_error" || ev.type === "run_end") && liveRef.current.runtimeId !== ZAKURA_RUNTIME_ID) {
        setAcpCheck(n => n + 1);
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
              ...legacyAcpState(prev, p.acpState, p.acpError),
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
        if (p.acpState || p.acpError) {
          acpRevision.current++;
          if (p.acpState === "starting") setAcpCheck(n => n + 1);
        }
        if (p.acpError) {
          setAcpPreparingProfileId(null);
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
        ev.type === "user_message" ||
        ev.type === "session_title"
      ) {
        scheduleList();
      }
    },
    [scheduleList, bumpFlash, refreshConversationComputer],
  );

  const loadSessionInner = useCallback(
    async (aid: string, sid: string, requestId: number, signal: AbortSignal) => {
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
          cacheTtlMs: false, signal, timeoutMs: 12000,
        });
        if (requestId !== pendingSessionRequestRef.current) return;
        if (!Array.isArray(res.events) || res.group?.id !== sid) throw new Error("群聊记录不完整");
        const prevSid = sessionIdRef.current;
        if (prevSid !== null && prevSid !== sid) {
          setTranscriptSwitchTick((n) => n + 1);
        }
        setBotThreadId(sid);
        setBotProject(null);
        setBotGroupMembers(res.group.members ?? []);
        setBotGroupActiveMembers(res.activeMembers ?? []);
        setGroupActivitySeq(res.events.at(-1)?.seq ?? 0);
        setBotGroupReactions(res.reactions ?? {});
        setBotReplyTarget(null);
        setSessionId(sid);
        setSessionAgentId(aid);
        sessionIdRef.current = sid;
        setEvents(prev => prevSid === sid ? mergeEvents(prev, res.events) : res.events);
        const hasMore = Boolean(res.hasMore);
        setHasMoreHistory(hasMore);
        hasMoreHistoryRef.current = hasMore;
        oldestSeqRef.current = res.events[0]?.seq ?? 0;
        setAcpRuntime(null);
        setVariantByMessage({});
        setBranchByParent({});
        setEditingTarget(null);
        const maxSeq = Math.max(prevSid === sid ? seqRef.current : 0, res.events.at(-1)?.seq ?? 0);
        seqRef.current = maxSeq;
        setQueue([]);
        queueSeqRef.current = maxSeq;
        return;
      }
      const res = await getCloudSession(aid, sid, { signal });
      if (requestId !== pendingSessionRequestRef.current) return;
      if (!Array.isArray(res.events) || res.session?.id !== sid) throw new Error("会话记录不完整");
      setBotGroupMembers([]);
      setBotGroupActiveMembers([]);
      setBotGroupReactions({});
      setBotReplyTarget(null);
      const isZakuraBot = res.session.origin?.platform === "zakurabot";
      // A deep link may not carry the project's slug. Open its sidebar with the transcript.
      if (!isZakuraBot && !botTabRef.current) setActiveProject(res.session.project || null);
      setBotThreadId(isZakuraBot ? sid : null);
      setBotProject(isZakuraBot ? res.session.project || null : null);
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
      if (prevSid !== sid) {
        clearAttachments();
        setSelectedSkills([]);
      }
      setSessionId(sid);
      setSessionAgentId(aid);
      sessionIdRef.current = sid;
      setEvents(prev => prevSid === sid ? mergeEvents(prev, res.events) : res.events);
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
      // A quick return can beat the debounced server write. Even an empty local
      // draft is intentional (for example just after sending a message).
      const slot = `${aid}:${sid}`;
      if (!draftsRef.current.has(slot)) {
        let draft = res.session.draftText ?? "";
        if (isZakuraBot) {
          try {
            draft = localStorage.getItem(`${DRAFT_KEY_PREFIX}:${slot}`) ?? draft;
          } catch { /* fall back to server */ }
        }
        draftsRef.current.set(slot, draft);
      }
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
            ...legacyAcpState(hydrated, p.acpState, p.acpError),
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
      const maxSeq = Math.max(prevSid === sid ? seqRef.current : 0, res.events.at(-1)?.seq ?? 0);
      seqRef.current = maxSeq;
      // 服务端队列随会话加载（其它设备排的消息也在这里）
      if (prevSid !== sid || queueSeqRef.current <= (res.events.at(-1)?.seq ?? 0)) setQueue(res.queue ?? []);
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
  const invalidateSelection = useCallback(() => {
    pendingSessionRequestRef.current++;
    setDraftComputerId("");
    historyRequest.current?.abort();
    olderRequest.current?.abort();
    loadingOlderRef.current = false;
    setLoadingOlder(false);
    setHistoryError(null);
    setPreparingDraft(false);
    setCompactingContext(false);
    setAcpPreparingProfileId(null);
    setAcpControlPending(null);
    setSending(false);
    cancelling.current = false;
    for (const controller of uploadAbortsRef.current.values()) controller.abort();
    setUploads([]);
    sendChainRef.current = Promise.resolve();
  }, []);
  useEffect(() => () => {
    pendingSessionRequestRef.current++;
    historyRequest.current?.abort();
    olderRequest.current?.abort();
  }, []);

  const loadSession = useCallback(
    async (aid: string, sid: string) => {
      invalidateSelection();
      const requestId = pendingSessionRequestRef.current;
      const controller = new AbortController();
      historyRequest.current = controller;
      setPendingSessionId(sid);
      setMainPane("chat");
      try {
        await loadSessionInner(aid, sid, requestId, controller.signal);
      } catch (err) {
        if (requestId === pendingSessionRequestRef.current) {
          const message = err instanceof Error && err.name === "TimeoutError" ? "请求超时，请检查网络" : err instanceof Error ? err.message : String(err);
          setHistoryError({ aid, sid, message });
        }
      } finally {
        if (requestId === pendingSessionRequestRef.current) {
          setPendingSessionId(null);
        }
      }
    },
    [invalidateSelection, loadSessionInner],
  );

  const loadOlderMessages = useCallback(async () => {
    const aid = botTab && activeBotGroup ? activeBotGroup.id : agentId;
    const sid = sessionIdRef.current;
    const beforeSeq = oldestSeqRef.current;
    if (switchingSession || !aid || !sid || sessionAgentIdRef.current !== aid || beforeSeq <= 0) return;
    if (loadingOlderRef.current || !hasMoreHistoryRef.current) return;
    const controller = new AbortController();
    olderRequest.current = controller;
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
            { cacheTtlMs: false, timeoutMs: 12000, signal: controller.signal },
          )
        : await getCloudSession(aid, sid, { beforeSeq, signal: controller.signal });
      if (controller.signal.aborted || sessionIdRef.current !== sid) return;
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
        if (!scrollEl || controller.signal.aborted) return;
        scrollEl.scrollTop = prevTop + (scrollEl.scrollHeight - prevHeight);
      });
    } catch (err) {
      if (!controller.signal.aborted) {
        hasMoreHistoryRef.current = false;
        setHasMoreHistory(false);
        toast.error("加载更早消息失败", { action: { label: "重试", onClick: () => {
          if (controller.signal.aborted) return;
          hasMoreHistoryRef.current = true;
          setHasMoreHistory(true);
          void loadOlderMessages();
        } } });
      }
    } finally {
      if (!controller.signal.aborted) {
        loadingOlderRef.current = false;
        setLoadingOlder(false);
      }
    }
  }, [agentId, botTab, activeBotGroup, scrollEl, switchingSession]);

  const resetConversationEvents = useCallback(() => {
    setEvents([]);
    setHasMoreHistory(false);
    hasMoreHistoryRef.current = false;
    oldestSeqRef.current = 0;
  }, []);

  /** 点侧栏/顶栏头像：跳到对方正在看的位置（只跳一次，不持续跟随） */
  const applyPeerLocation = useCallback(
    (peer: PresenceLocation) => {
      if (peer.pane === "files") {
        setMainPane("chat");
        setWorkbench({ open: true, tab: "files" });
      } else {
        setMainPane(peer.pane);
      }
      setActiveProject(peer.project);
      if (peer.pane === "files" && peer.filePath) {
        setWorkbenchView(null);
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
      invalidateSelection();
      // Marks the target as opening from this frame on, so the transcript keeps
      // the current conversation until the other Agent's session is loaded.
      setPendingSessionId(peer.sessionId);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setSessions([]);
      setListedAgentId(null);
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
    if (!hasMoreHistory || loadingOlder) return;
    // 切换会话期间跳过：此时视口里是骨架屏，高度必然「没撑满」，
    // 会立刻对着上一个会话的 hasMoreHistory 再发一次回拉请求，
    // 和正在进行的切换抢带宽、抢渲染。
    if (switchingSession) return;
    // A streamed turn can span several pages. Its anchor may be older than
    // the tail page, in which case the empty view has no scroll container.
    if ((emptyConversation && !botTab && !isGatewaySession) || (scrollEl && scrollEl.scrollHeight <= scrollEl.clientHeight + 48)) {
      void loadOlderMessages();
    }
  }, [
    scrollEl,
    hasMoreHistory,
    emptyConversation,
    botTab,
    isGatewaySession,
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
    setConfigError(false);
    void loadSession(targetGroupId, targetGroupId).then(() => {
      if (!cancelled) setAgentReady(true);
    });
    return () => {
      cancelled = true;
    };
  }, [authed, botTab, activeBotGroup?.id, loadSession]);

  /**
   * Reads the Agent's ACP config: the enabled executors and the Space default
   * for new conversations. A fresh draft the user hasn't picked for takes the
   * default; a disabled or deleted default falls back to Zakura.
   */
  const loadAcpConfig = useCallback((aid: string, isCancelled: () => boolean = () => false) => {
    const promise = fetchAcpConfig(aid)
      .then((res) => {
        if (isCancelled() || acpAuthAgentRef.current !== aid) return;
        const extras = Object.values(res.config.agents)
          .filter((a) => a.enabled)
          .map<AcpRuntimeChoice>((a) => ({
            id: a.id,
            custom: Boolean(a.command?.trim()),
            codexLogin: codexLoginMode(a),
            label: a.displayName || res.profiles.find((p) => p.id === a.id)?.displayName || a.id,
          }));
        setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }, ...extras]);
        const next = newConversationRuntime(res.config.defaultRuntime, extras.map((e) => e.id), ZAKURA_RUNTIME_ID);
        defaultRuntimeRef.current = next.runtimeId;
        setDefaultFallback(next.fallback);
        if (!sessionIdRef.current && !acpPreparingProfileIdRef.current && !userPickedRuntimeRef.current) {
          setDraftRuntimeId(next.runtimeId);
        }
      })
      .catch(() => {
        if (!isCancelled()) setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }]);
      })
      .finally(() => {
        if (acpConfigRef.current?.promise === promise) acpConfigRef.current = { agentId: aid, at: Date.now(), promise };
      });
    acpConfigRef.current = { agentId: aid, at: Date.now(), promise };
    return promise;
  }, []);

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
      invalidateSelection();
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
        setListedAgentId(null);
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
    let cancelled = false;
    const pending = pendingSessionRef.current;
    pendingSessionRef.current = null;
    const sid = pending?.agentId === agentId ? pending.sessionId : inBotMode && agentId.startsWith("grp_") ? agentId : null;
    const willOpen = Boolean(sid && !pendingPromptRef.current && sessionIdRef.current !== sid);
    // A cross-Agent jump marks its target as opening before this effect runs;
    // when nothing is loaded after all, clear that mark.
    if (!willOpen && pending) setPendingSessionId(null);
    const opening = willOpen && sid ? loadSession(agentId, sid) : Promise.resolve();
    void opening.then(() => { if (!cancelled) setAgentReady(true); });

    // History, sidebar and optional capabilities are independent. Never gate a
    // conversation on workspace I/O, model discovery or ACP startup.
    setConfigError(false);
    setHasChatRoute(true);
    // The chat model catalog is per user, not per Agent: keep it while the new
    // Agent loads so the composer's model selector doesn't vanish and come back.
    agentDefaultsRef.current = { model: "", modelRouteId: null };
    setSpaceModel("");
    setSpaceRouteId(null);
    setModel("");
    setModelRouteId(null);
    if (!sessionIdRef.current) setDraftRuntimeId(ZAKURA_RUNTIME_ID);
    if (!inBotMode) void listChatModels().then(models => {
      if (!cancelled) setModels(models);
    });
    if (!inBotMode) {
      void refreshConfig();
      setActiveProject(null);
      setSettingsProject(null);
      void refreshSessions().catch(() => {
        if (!cancelled) toast.error("侧栏会话加载失败", { action: { label: "重试", onClick: scheduleList } });
      });
      setAcpRuntimes([{ id: ZAKURA_RUNTIME_ID, label: "Zakura" }]);
      defaultRuntimeRef.current = ZAKURA_RUNTIME_ID;
      userPickedRuntimeRef.current = false;
      if (!gatewaySpaceId(agentId)) {
        void refreshProjects();
        void fetchComposerCapabilities(agentId).then(cap => {
          if (!cancelled) setComposerCap(cap);
        }).catch(() => {});
        void loadAcpConfig(agentId, () => cancelled);
      }
    }
    return () => {
      cancelled = true;
      listRevision.current++;
    };
  }, [agentId, authed, agentReloadTick, loadSession, resetConversationEvents, invalidateSelection, refreshSessions, refreshProjects, refreshConfig, scheduleList, loadAcpConfig]);

  // A default changed in settings reaches an open chat without a reload: on
  // focus or visibility, read the config again only when the last read is stale.
  useEffect(() => {
    if (!agentId || botTab || gatewaySpaceId(agentId)) return;
    const refresh = () => {
      if (document.hidden) return;
      const last = acpConfigRef.current;
      if (last && last.agentId === agentId && Date.now() - last.at < ACP_CONFIG_STALE_MS) return;
      void loadAcpConfig(agentId);
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [agentId, botTab, loadAcpConfig]);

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
    if (historyError || pendingSessionId) return;
    if (!agentReady && !(botTab && currentSpaceId && !agentId && !activeBotGroup)) return;
    syncChatUrl(agentId, sessionId, {
      botMode: botTab,
      spaceId: botTab ? currentSpaceId : null,
      groupId: botTab && activeBotGroup ? activeBotGroup.id : null,
    });
  }, [authed, agentReady, agentId, sessionId, botTab, currentSpaceId, activeBotGroup, historyError, pendingSessionId]);

  // 引导深链：Agent 就绪后自动发送首条消息
  useEffect(() => {
    if (!agentId || gatewaySpaceId(agentId) || !authed || !agentReady || autoPromptSentRef.current) return;
    const prompt = pendingPromptRef.current;
    if (!prompt) return;
    autoPromptSentRef.current = true;
    pendingPromptRef.current = null;
    const selection = pendingSessionRequestRef.current;
    const url = new URL(window.location.href);
    url.searchParams.delete("prompt");
    window.history.replaceState({}, "", url.pathname + url.search);
    setInput(prompt);
    void (async () => {
      setSending(true);
      try {
        // The prompt starts a conversation like any other: with the Space default executor.
        const config = acpConfigRef.current;
        if (config?.agentId === agentId) await config.promise;
        if (selection !== pendingSessionRequestRef.current) return;
        let sid: string;
        const def = defaultRuntimeRef.current;
        if (def !== ZAKURA_RUNTIME_ID && !userPickedRuntimeRef.current) {
          const prepared = await prepareAcpRuntimeDraft(agentId, def, selection, { quiet: true });
          if (!prepared || selection !== pendingSessionRequestRef.current) return;
          sid = prepared;
        } else {
          const created = await createCloudSession(agentId);
          if (selection !== pendingSessionRequestRef.current) return;
          setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
          setSessionId(created.id);
          setSessionAgentId(agentId);
          sessionIdRef.current = created.id;
          seqRef.current = 0;
          resetConversationEvents();
          sid = created.id;
        }
        draftKeyRef.current = sid;
        await sendCloudMessage(agentId, sid, prompt, null);
        if (selection !== pendingSessionRequestRef.current) return;
        feedRef.current?.confirm(0);
        scheduleList();
        focusComposerAfterPromptRef.current = true;
        if (latestInputRef.current === prompt) bindValueChange("");
      } catch (err) {
        if (selection !== pendingSessionRequestRef.current) return;
        void feedRef.current?.check();
        toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        if (selection === pendingSessionRequestRef.current) setSending(false);
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- prepareAcpRuntimeDraft reads refs; runs once per prompt
  }, [agentId, agentReady, authed, scheduleList, resetConversationEvents, bindValueChange]);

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

  // Keep one subscription per conversation, not per group object or render.
  useEffect(() => {
    const target = activeConversationTargetId;
    setRealtimeOffline(false);
    setSyncNotice(null);
    setCheckedRun(null);
    if (!target || !sessionId || target !== sessionAgentId) return;
    const feed = sessionFeed({
      sessionId,
      afterSeq: seqRef.current,
      read: async (afterSeq, signal) => {
        if (!sessionId.startsWith("grp_")) return getCloudSession(target, sessionId, { afterSeq, signal });
        const result = await api<{ events: CloudAgentEvent[]; activeMembers?: SpaceBotActiveMember[]; reactions?: Record<string, BotMessageReaction[]> }>(
          `/api/zakurabot/groups/${encodeURIComponent(sessionId)}?afterSeq=${afterSeq}&limit=100`,
          { signal, timeoutMs: 12000, cacheTtlMs: false },
        );
        const end = result.events.at(-1)?.seq ?? afterSeq;
        if (!signal.aborted && sessionIdRef.current === sessionId && end >= seqRef.current) {
          setGroupActivitySeq(end);
          setBotGroupActiveMembers(result.activeMembers ?? []);
          setBotGroupReactions(prev => ({ ...prev, ...result.reactions }));
        }
        return { events: result.events, hasMoreAfter: afterSeq > 0 && result.events.length === 100 };
      },
      append: batch => {
        if (sessionIdRef.current !== sessionId) return;
        setEvents(prev => mergeEvents(prev, batch));
        for (const event of batch) mergeEvent(event);
      },
      snapshot: (page, seq) => {
        if (sessionIdRef.current !== sessionId || seq < seqRef.current) return;
        if (page.queue && seq >= queueSeqRef.current) {
          queueSeqRef.current = seq;
          setQueue(page.queue);
        }
        // The server may read session metadata before the events in this same GET.
        // Do not let a pre-terminal snapshot hide an end/error or a newer start.
        if (page.session && page.session.lastSeq >= seq) {
          setCheckedRun({ sid: sessionId, seq, id: page.session.activeRunId ?? null });
        }
      },
      notice: setSyncNotice,
    });
    feedRef.current = feed;
    const unsubscribe = subscribeCloudEvents(target, sessionId, seqRef.current, {
      onEvent: feed.event,
      onReady: ack => { setRealtimeOffline(false); feed.ready(ack); },
      onDisconnect: () => {
        setRealtimeOffline(true);
        feed.disconnected("实时连接已断开，正在重连。");
      },
      onError: () => {
        setRealtimeOffline(true);
        feed.disconnected("无法订阅会话，请检查权限或重新连接。");
      },
    });
    if (retryStream.current) {
      retryStream.current = false;
      void feed.check();
    }
    const offline = () => {
      setRealtimeOffline(true);
      feed.disconnected("网络已断开，将在恢复后同步。");
    };
    const online = () => {
      setRealtimeOffline(false);
      feed.online();
      if (liveRef.current.runtimeId !== ZAKURA_RUNTIME_ID) setAcpCheck(n => n + 1);
    };
    window.addEventListener("offline", offline);
    window.addEventListener("online", online);
    const onVisible = () => {
      if (document.visibilityState === "visible") void feed.check();
    };
    document.addEventListener("visibilitychange", onVisible);
    if (!navigator.onLine) offline();
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("offline", offline);
      window.removeEventListener("online", online);
      feed.close();
      feedRef.current = null;
      unsubscribe();
    };
  }, [activeConversationTargetId, sessionId, sessionAgentId, mergeEvent, streamAttempt]);

  useEffect(() => {
    feedRef.current?.setActive(runActive || Boolean(activeBotGroup && groupRunning));
  }, [runActive, activeBotGroup?.id, groupRunning, sessionId, sessionAgentId, streamAttempt]);

  // —— 平台事件：其它会话新建/更新（含 Gateway）同步侧栏 ——
  useEffect(() => {
    if (!agentId || !authed) return;
    return subscribePlatformEvents(
      (ev) => {
        if (ev.type === "cloud_session_changed" && ev.agentId === agentId && !botTabRef.current) {
          window.clearTimeout(refreshTimer.current);
          const selection = pendingSessionRequestRef.current;
          void refreshSessions().then((list) => {
            if (selection !== pendingSessionRequestRef.current) return;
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
          }).catch(() => {});
        }
        if (ev.type === "agent_fs_changed" && ev.agentId === agentId) {
          if (!botTabRef.current && (ev.path === "/projects" || ev.path.startsWith("/projects/"))) {
            void refreshProjects();
          }
        }
        if (ev.type === "agent_config_changed" && ev.agentId === agentId && !botTabRef.current) {
          void refreshConfig(true);
        }
      },
      () => {
        if (botTabRef.current) return;
        scheduleList();
        void refreshProjects();
        void refreshConfig();
      },
    );
  }, [agentId, authed, refreshSessions, refreshProjects, refreshConfig, bumpFlash, scheduleList]);

  // 新内容到达时跟随到底部（用户已向上翻阅时不打扰）
  useEffect(() => {
    syncScroll("smooth");
  }, [itemCount, runActive, syncScroll]);

  // Menus opened from the resource notice, and live Agent notices, belong to
  // the conversation they came with.
  useEffect(() => {
    setComputerMenuOpen(false);
    setModelPickerOpen(false);
    setLiveNoticeIds(new Set());
  }, [agentId, sessionId]);

  // 切换会话：在绘制前落到底部，新对话的第一帧就是最终位置；下一帧再校正一次（图片等晚到的高度）
  useLayoutEffect(() => {
    if (!sessionId) return;
    scrollToBottom("instant");
    const frame = requestAnimationFrame(() => scrollToBottom("instant"));
    return () => cancelAnimationFrame(frame);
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
    // 会话或 Agent 刚切换但恢复 effect 尚未执行时，不能把旧会话的输入写到新 key 或发到新 Agent。
    if (draftKeyRef.current !== draftKey || draftAgentRef.current !== agentId) return;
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
  }, [agentId, input, draftKey, sessionId, sessionMatchesAgent, yjsReady, editingTarget, isGatewaySession]);

  useEffect(() => {
    if (!sessionId) return;
    setDraftProject(activeSession?.project ?? null);
  }, [sessionId, activeSession?.project]);

  // 切换会话或 Agent 时把当前草稿存起来，并恢复目标会话的草稿
  useEffect(() => {
    const nextKey = draftKey;
    if (draftKeyRef.current === nextKey && draftAgentRef.current === agentId) return;
    const stash = editStashRef.current;
    const pending = stash ? stash.input : latestInputRef.current;
    const prevDraftSlot = `${draftAgentRef.current ?? ""}:${draftKeyRef.current}`;
    if (pending.trim() || !draftKeyRef.current.startsWith("__new__")) draftsRef.current.set(prevDraftSlot, pending);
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
    if (!restored && agentId && (!botSessionId || !draftsRef.current.has(nextDraftSlot))) {
      try {
        restored = localStorage.getItem(`${DRAFT_KEY_PREFIX}:${agentId}:${nextKey}`) ?? "";
      } catch {
        // Ignore unavailable local storage.
      }
    }
    const typed = openingDrafts[nextDraftSlot];
    if (typed) {
      // The independent draft will be reconciled with the remote Yjs state
      // by sync:sub. Do not copy the previous session's text into this doc.
      bindValueChange(typed);
      setOpeningDrafts(prev => {
        const next = { ...prev };
        delete next[nextDraftSlot];
        return next;
      });
    } else setInput(restored);
    latestInputRef.current = typed || restored;
  }, [agentId, draftKey, botSessionId, setPaused, bindValueChange, openingDrafts]);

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

  async function openBotMain(targetId: string, space: string) {
    const navigation = ++botNavigation.current;
    // Invalidate any pending GET immediately, not after the next start POST.
    invalidateSelection();
    pendingSessionRef.current = null;
    setPendingSessionId(null);
    const current = () => navigation === botNavigation.current && botTabRef.current;
    setPendingSessionId(targetId);
    try {
      const sid = await startBotMain(targetId);
      if (!current()) return;
      lastBotBySpaceRef.current.set(space, targetId);
      setBotSpaceId(space);
      setActiveBotGroup(null);
      goPane("chat");
      if (targetId === agentId) {
        if (sessionIdRef.current !== sid) await loadSession(targetId, sid);
        else setPendingSessionId(null);
        return;
      }
      setAgentReady(false);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setBotThreadId(null);
      resetConversationEvents();
      pendingSessionRef.current = { agentId: targetId, sessionId: sid };
      setAgentId(targetId);
    } catch (err) {
      if (current()) {
        setPendingSessionId(null);
        toast.error("无法打开 Bot 对话，请重新选择。");
      }
    }
  }

  async function openBotConversation(bot: SpaceBot, options?: { auto?: boolean }) {
    // The inbox and configuration load in parallel. A deep link (including a
    // project main) must win even before its first page has finished loading.
    if (options?.auto && (historyError || pendingSessionRef.current || pendingSessionId || sessionIdRef.current || activeBotGroup)) return;
    if (isSpaceBotGroup(bot)) {
      botNavigation.current++;
      lastBotBySpaceRef.current.set(bot.spaceId, bot.id);
      setBotSpaceId(bot.spaceId);
      invalidateSelection();
      pendingSessionRef.current = null;
      // The room loads in an effect after this render; mark it as opening now so
      // the main area keeps the current thread instead of flashing an empty state.
      // Only when the effect will run (a different room).
      setPendingSessionId(activeBotGroup?.id !== bot.id || sessionIdRef.current === bot.id ? bot.id : null);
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
    } else {
      await openBotMain(bot.id, bot.spaceId);
    }
    if (!options?.auto) closeNavOnMobile();
  }

  async function openSearchHit(hit: CloudSearchHit) {
    await openConversation(hit.agentId, hit.id, hit.project ?? null);
  }

  /** Opens a conversation of this or another Agent in place (search hits, child-conversation links, history). */
  async function openConversation(targetAgentId: string, targetSessionId: string, project: string | null) {
    const hit = { agentId: targetAgentId, id: targetSessionId };
    autoBotFromInitialSessionRef.current = false;
    botNavigation.current++;
    if (botTab) {
      setBotTab(false);
      setBotThreadId(null);
    }
    setActiveProject(project);
    setDraftProject(project);
    setMainPane("chat");
    if (hit.agentId !== agentId) {
      invalidateSelection();
      // Same as a peer jump: hold the current transcript until the hit is loaded.
      setPendingSessionId(hit.id);
      setSessionId(null);
      setSessionAgentId(null);
      sessionIdRef.current = null;
      setSessions([]);
      setListedAgentId(null);
      setProjects([]);
      setAcpRuntime(null);
      resetConversationEvents();
      pendingSessionRef.current = { agentId: hit.agentId, sessionId: hit.id };
      setAgentId(hit.agentId);
    } else {
      await loadSession(hit.agentId, hit.id);
    }
  }

  // In-app navigation to another conversation: a history entry per link click,
  // and the back/forward buttons open what the URL names. One stable callback.
  const openConversationRef = useRef(openConversation);
  openConversationRef.current = openConversation;
  const newConversationRef = useRef(() => handleNewSession());
  newConversationRef.current = () => handleNewSession();
  const openConversationFromLink = useCallback((targetAgentId: string, targetSessionId: string) => {
    window.history.pushState({}, "", chatSessionHref(targetAgentId, targetSessionId));
    void openConversationRef.current(targetAgentId, targetSessionId, null);
  }, []);
  useEffect(() => {
    const onPopState = () => {
      const params = new URLSearchParams(window.location.search);
      const targetAgent = params.get("agent");
      const targetSession = params.get("session");
      if (!targetSession) {
        // Back to a URL without a conversation: a new one, with the Space default.
        if (sessionIdRef.current && (!targetAgent || targetAgent === acpAuthAgentRef.current)) newConversationRef.current();
        return;
      }
      if (!targetAgent || targetSession === sessionIdRef.current) return;
      void openConversationRef.current(targetAgent, targetSession, null);
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  /** 进入「新对话」草稿态，默认 ACP 执行方会提前准备会话。 */
  function handleNewSession(project: string | null = activeProject) {
    if (!agentId) return;
    const sid = sessionIdRef.current;
    invalidateSelection();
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
    // Every way into a new conversation lands here: the Space default executor.
    userPickedRuntimeRef.current = false;
    setDraftRevision(n => n + 1);
    setWorkbenchView(null);
    setAcpPrepareFailure(null);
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
    invalidateSelection();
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
    setListedAgentId(null);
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
    invalidateSelection();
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
    setListedAgentId(null);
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
    handleNewSession(null);
  }

  /**
   * Prepares a conversation on an ACP runtime (composer runtime picker and its
   * 重试). A known failure keeps the choice selected and says what happened next
   * to the selector. An unknown outcome (timeout, reset connection, server
   * restarting) or a busy Agent is resent once with the same requestId, which
   * the server replays; only when that retry can't reach the server either is
   * the session list checked for a draft the first request created.
   */
  async function prepareAcpRuntimeDraft(
    aid: string,
    profileId: string,
    selection: number,
    { discard, project = draftProject, requestId = newAcpDraftRequestId(), quiet = false }: {
      discard?: string | null;
      project?: string | null;
      requestId?: string;
      /** Background preparation keeps the composer usable. */
      quiet?: boolean;
    },
  ): Promise<string | null> {
    const stale = () => selection !== pendingSessionRequestRef.current;
    if (!quiet) {
      setPreparingDraft(true);
      setAcpPreparingProfileId(profileId);
    }
    setAcpPrepareFailure(null);
    const wait = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));
    // The request is idempotent per requestId, so resending can't make a second draft.
    const initial = picks?.profileId === profileId ? { model: picks.model, reasoning: picks.reasoning, mode: picks.mode, speed: picks.speed } : undefined;
    const request = () => prepareAcpDraft(aid, profileId, project, requestId, { initialOptions: initial });
    try {
      if (discard) {
        await discardUnusedAcpDraft(aid, discard);
        if (stale()) return null;
        draftKeyRef.current = newDraftKey(project);
        setDraftProject(project);
        setAcpRuntime(null);
        resetConversationEvents();
        setSessionId(null);
        setSessionAgentId(null);
        sessionIdRef.current = null;
      }
      let prepared: { session: CloudSession; runtime: AcpRuntimeStatus | null; adopted?: boolean } | null = null;
      try {
        prepared = await request();
      } catch (err) {
        let failure = classifyAcpDraftError(err);
        if (stale()) throw failure;
        const busy = failure.kind === "known" && ACP_RETRY_LATER_CODES.has(failure.code);
        if (failure.kind === "known" && !busy) throw failure;
        // Unknown outcome (timeout, reset, server restarting) or a busy Agent:
        // wait a moment and resend the same request once.
        await wait(busy ? ACP_RETRY_LATER_MS : 1500);
        if (stale()) return null;
        try {
          prepared = await request();
        } catch (again) {
          failure = classifyAcpDraftError(again);
          if (failure.kind === "known" || !failure.unreachable) throw failure;
          prepared = await findCreatedAcpDraft(aid, profileId, project, requestId);
          if (!prepared) throw failure;
        }
      }
      const created = prepared.session;
      if (stale()) {
        if (created.origin?.acpDraftRequestId === requestId && created.id !== sessionIdRef.current
          && !created.activeRunId && !created.draftText && !created.lastSeq) {
          void discardUnusedAcpDraft(aid, created.id);
        }
        return null;
      }
      if (!created.lastSeq && created.origin?.acpDraftRequestId === requestId) {
        unusedAcpDraft.current = { agentId: aid, id: created.id };
      }
      setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
      setSessionId(created.id);
      setSessionAgentId(aid);
      sessionIdRef.current = created.id;
      carryDraftTo(created.id);
      setAcpRuntime(prepared.runtime && mergeAcpRuntime(null, prepared.runtime, { authoritative: true }));
      resetConversationEvents();
      // 新会话 seq 从 1 开始；游标不重置会让订阅按旧 seq 续传，
      // 服务端回放会跳过新会话的首批事件（首条消息不显示）。
      seqRef.current = 0;
      queueSeqRef.current = 0;
      setQueue([]);
      // An adopted standby is already ready: never show "starting" for it.
      if (prepared.adopted || prepared.runtime?.state !== "starting") setAcpPreparingProfileId(null);
      return created.id;
    } catch (raw) {
      if (stale()) return null;
      const failure = isAcpStartFailure(raw) ? raw : classifyAcpDraftError(raw);
      // Keep the user's choice selected; nothing can be sent until it's prepared.
      setAcpRuntime(null);
      setAcpPreparingProfileId(null);
      setAcpPrepareFailure({ agentId: aid, profileId, failure, requestId });
      scheduleList();
      return null;
    } finally {
      if (!stale() && !quiet) setPreparingDraft(false);
    }
  }

  /** Opening a new conversation and sending its first message share a single draft. */
  const acpDraftPromiseRef = useRef<{ key: string; promise: Promise<string | null> } | null>(null);
  function ensureAcpDraft(quiet = true): Promise<string | null> {
    if (sessionIdRef.current) return Promise.resolve(sessionIdRef.current);
    if (!agentId || draftRuntimeId === ZAKURA_RUNTIME_ID) return Promise.resolve(null);
    const key = `${agentId}\u0000${draftRuntimeId}\u0000${pendingSessionRequestRef.current}`;
    if (acpDraftPromiseRef.current?.key === key) return acpDraftPromiseRef.current.promise;
    const promise = prepareAcpRuntimeDraft(agentId, draftRuntimeId, pendingSessionRequestRef.current, { quiet });
    acpDraftPromiseRef.current = { key, promise };
    void promise.finally(() => {
      if (acpDraftPromiseRef.current?.promise === promise) acpDraftPromiseRef.current = null;
    });
    return promise;
  }

  /** Other tabs and projects can prepare the same profile at the same time. */
  async function findCreatedAcpDraft(aid: string, profileId: string, project: string | null, requestId: string) {
    try {
      const { sessions: list } = await listCloudSessions(aid, { kinds: ["acp"], limit: 50 });
      const adopt = list.find(s => s.origin?.acpDraftRequestId === requestId && s.origin.acpProfileId === profileId
        && (s.project || null) === project && !s.activeRunId && !s.draftText);
      if (!adopt) return null;
      const runtime = await fetchAcpRuntime(aid, adopt.id).catch(() => null);
      return { session: adopt, runtime };
    } catch {
      return null;
    }
  }

  const discardUnusedAcpDraft = useCallback(async (aid: string, sid: string) => {
    if (unusedAcpDraft.current?.id === sid) unusedAcpDraft.current = null;
    try {
      await deleteCloudSession(aid, sid);
      setSessions((prev) => prev.filter((s) => s.id !== sid));
    } catch {
      // 删除失败就保留，用户仍可手动删除。
    }
  }, []);

  // Only reclaim a fresh draft created here. A historical conversation can also
  // have a default title and no user message on the currently loaded page.
  useEffect(() => {
    const draft = unusedAcpDraft.current;
    if (!draft) return;
    if (draft.id !== sessionId || draft.agentId !== agentId) {
      void discardUnusedAcpDraft(draft.agentId, draft.id);
    } else if (input || sending || !isNewSession || activeSession?.draftText || activeSession?.activeRunId
      || displaySessionTitle(activeSession?.title) !== "新对话") {
      unusedAcpDraft.current = null;
    }
  }, [agentId, sessionId, activeSession, input, sending, isNewSession, discardUnusedAcpDraft]);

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
    const selection = pendingSessionRequestRef.current;
    closeNavOnMobile();
    void (async () => {
      setSending(true);
      setInput(prompt);
      try {
        const created = await createCloudSession(agentId);
        if (selection !== pendingSessionRequestRef.current) return;
        setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
        draftKeyRef.current = created.id;
        setSessionId(created.id);
        setSessionAgentId(agentId);
        sessionIdRef.current = created.id;
        seqRef.current = 0;
        resetConversationEvents();
        await sendCloudMessage(agentId, created.id, prompt, null, undefined, runOptions);
        if (selection !== pendingSessionRequestRef.current) return;
        feedRef.current?.confirm(0);
        scheduleList();
        focusComposerAfterPromptRef.current = true;
        if (latestInputRef.current === prompt) bindValueChange("");
      } catch (err) {
        if (selection === pendingSessionRequestRef.current) toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        if (selection === pendingSessionRequestRef.current) setSending(false);
      }
    })();
  }

  async function handleDeleteSession(sid: string) {
    if (!agentId) return;
    const selection = pendingSessionRequestRef.current;
    if (!(await confirm({ title: "删除该对话？", confirmLabel: "删除" }))) return;
    try {
      await deleteCloudSession(agentId, sid);
      if (unusedAcpDraft.current?.id === sid) unusedAcpDraft.current = null;
      if (acpAuthAgentRef.current !== agentId) return;
      const next = listedForSidebar.filter((s) => s.id !== sid);
      setSessions(prev => prev.filter(s => s.id !== sid));
      if (sessionIdRef.current === sid && selection === pendingSessionRequestRef.current) {
        if (next[0]) await loadSession(agentId, next[0].id);
        else {
          // Nothing left: a new conversation with the Space default.
          sessionIdRef.current = null;
          handleNewSession(activeProject);
        }
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleArchiveSession(sid: string) {
    const selection = pendingSessionRequestRef.current;
    if (!agentId) return;
    try {
      await updateCloudSession(agentId, sid, { status: "archived" });
      if (unusedAcpDraft.current?.id === sid) unusedAcpDraft.current = null;
      if (acpAuthAgentRef.current !== agentId) return;
      const next = listedForSidebar.filter((s) => s.id !== sid);
      setSessions(prev => prev.filter(s => s.id !== sid));
      if (sessionIdRef.current === sid && selection === pendingSessionRequestRef.current) {
        if (next[0]) await loadSession(agentId, next[0].id);
        else {
          // Nothing left: a new conversation with the Space default.
          sessionIdRef.current = null;
          handleNewSession(activeProject);
        }
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleForkSession(sid: string) {
    if (!agentId) return;
    try {
      const selection = pendingSessionRequestRef.current;
      const result = await forkCloudSession(agentId, sid);
      if (selection !== pendingSessionRequestRef.current) return;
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
    const selection = pendingSessionRequestRef.current;
    const result = await forkCloudSession(agentId, sourceSid);
    if (selection !== pendingSessionRequestRef.current) throw new Error("已切换对话");
    const forked = result.session;
    if (!forked) throw new Error("Fork 成功，但无法读取新会话");
    setSessions((prev) => [forked, ...prev.filter((s) => s.id !== forked.id)]);
    await loadSession(agentId, forked.id);
    if (pendingSessionRequestRef.current !== selection + 1 || sessionIdRef.current !== forked.id) throw new Error("无法打开新会话");
    toast.success("已自动 Fork，在新会话中继续");
    return forked.id;
  }

  /**
   * The one rename path (sidebar row and header title): shows the new title at
   * once, then keeps the server's answer or rolls back and rejects. Empty or
   * unchanged titles do nothing.
   */
  async function renameSession(target: { agentId: string; sessionId: string }, raw: string) {
    const title = raw.trim();
    const sid = target.sessionId;
    const current = sessions.find((s) => s.id === sid);
    if (!title || (current && (current.title === title || displaySessionTitle(current.title) === title))) return;
    const previous = current?.title;
    setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, title } : s)));
    try {
      const updated = await updateCloudSession(target.agentId, sid, { title });
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, ...updated } : s)));
    } catch (err) {
      // Only undo our own optimistic title, not a newer one.
      if (previous !== undefined) {
        setSessions((prev) => prev.map((s) => (s.id === sid && s.title === title ? { ...s, title: previous } : s)));
      }
      throw err;
    }
  }

  async function commitRename() {
    const sid = renamingId;
    setRenamingId(null);
    if (!sid || !agentId) return;
    try {
      await renameSession({ agentId, sessionId: sid }, renameValue);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleMoveSession(sid: string, project: string | null) {
    if (!agentId) return;
    // Shown at once; the server's answer replaces it, a refusal rolls it back.
    const previous = sessions.find((s) => s.id === sid)?.project ?? null;
    setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, project } : s)));
    try {
      const updated = await updateCloudSession(agentId, sid, { project });
      setSessions((prev) => prev.map((s) => (s.id === sid ? updated : s)));
    } catch (err) {
      setSessions((prev) => prev.map((s) => (s.id === sid && s.project === project ? { ...s, project: previous } : s)));
      if (sid === sessionIdRef.current) {
        setActiveProject(previous);
        setDraftProject(previous);
        liveRef.current.project = previous;
      }
      // An ACP Agent mid-turn (or starting) can't move to another directory yet.
      toast.error(apiErrorCode(err) === "acp_busy"
        ? "Agent 运行中，结束后再换项目"
        : err instanceof Error ? err.message : String(err));
    }
  }

  async function handleSessionProjectChange(next: string | null) {
    if (openingKey || preparingDraft || acpPreparingProfileId || acpProjectLocked) return;
    setDraftProject(next);
    setActiveProject(next);
    liveRef.current.project = next;
    const sid = sessionIdRef.current;
    if (!sid && next !== draftProject) {
      // The composer picker moves the current draft. Sidebar navigation opens a different draft.
      if (input) draftKeyRef.current = newDraftKey(next);
      pendingSessionRequestRef.current++;
      setAcpPrepareFailure(null);
    }
    if (!agentId || !sid) return;
    const current = sessions.find((s) => s.id === sid);
    const unusedAcp =
      current?.kind === "acp" && !events.some((e) => e.type === "user_message");
    if (unusedAcp && draftRuntimeId !== ZAKURA_RUNTIME_ID) {
      await prepareAcpRuntimeDraft(agentId, draftRuntimeId, pendingSessionRequestRef.current, { discard: sid, project: next });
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
    if (agentId && conversationComputer.kind === "remote") {
      setWorkbenchView({ agentId, sessionId, computerId: conversationComputer.access.serverComputerId });
    }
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
    // Transcript links refer to the conversation, not an independently viewed host.
    setWorkbenchView(null);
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
    if (botSessionId) {
      setBotFiles((prev) => ({ ...prev, [botSessionId]: prev[botSessionId]?.filter((a) => a.path !== path) ?? [] }));
      return;
    }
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
    if (openingKey || files.length === 0 || !uploadTargetId || (botSessionId && botProject)) return;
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

    const room = MAX_ATTACHMENTS - (botSessionId ? botAttachments : attachments).length - uploads.length;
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
      const isImage = file.type.startsWith("image/");
      if (botSessionId) {
        const { file: uploaded } = await api<{ file: { id: string; path: string } }>(uploadEndpoint, {
          method: "POST", body: form, signal: controller.signal,
        });
        // The upload may finish after navigation. Only add it to the originating draft.
        const attachment = {
          id: uploaded.id, path: uploaded.path, name: file.name, size: file.size,
          mime: file.type || "application/octet-stream", kind: isImage ? "image" as const : "file" as const,
        };
        setBotFiles((prev) => ({ ...prev, [botSessionId]: [...(prev[botSessionId] ?? []), attachment] }));
        return;
      }
      const res = await fsUploadWithProgress(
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
      if (controller.signal.aborted) return;
      setAttachments((prev) => [
        ...prev,
        {
          id,
          name: file.name,
          path: res.path,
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
    selection: number,
    content: string,
    sentAttachments: CloudAgentAttachment[],
    parentRunId: string | null | undefined,
    sentPreviews: Record<string, string>,
    sentSkills: string[],
    sentReplyTo?: BotReplyTarget | null,
  ) {
    const groupTargetId = botTab && activeBotGroup ? activeBotGroup.id : (agentId?.startsWith("grp_") ? agentId : null);
    if (!groupTargetId && !agentId) return;
    const current = () => selection === pendingSessionRequestRef.current;
    const slot = `${agentId ?? ""}:${botSessionId ?? draftKey}`;
    const releasePreviews = () => Object.values(sentPreviews).forEach(url => URL.revokeObjectURL(url));
    if (!current()) {
      // This item was still waiting behind a previous POST when navigation won.
      draftsRef.current.set(slot, [content, draftsRef.current.get(slot)].filter(Boolean).join("\n"));
      releasePreviews();
      toast.message("已切换对话，未发送的文本已保留在原草稿。");
      return;
    }
    let before = seqRef.current;
    let submitted = false;
    let reportedByAgentDialog = false;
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
        submitted = true;
        await api(`/api/zakurabot/groups/${encodeURIComponent(groupTargetId)}/messages`, {
          method: "POST", timeoutMs: 30000,
          json: {
            content,
            ...(sentReplyTo?.messageId ? { replyToMessageId: sentReplyTo.messageId } : {}),
            ...(groupAtts.length > 0 ? { attachments: groupAtts } : {}),
          },
        });
        releasePreviews();
        if (!current()) return;
        feedRef.current?.confirm(before);
        scrollToBottom("smooth");
        return;
      }
      if (!agentId) return;
      // The serialized send may run after a project switch; never retarget a Bot message.
      let sid = botSessionId ?? sessionId ?? sessionIdRef.current;
      if (sid && sessions.find((s) => s.id === sid)?.origin?.channel === "openai-gateway") {
        sid = await forkToWritableSession(sid);
        selection = pendingSessionRequestRef.current;
        before = seqRef.current;
      }
      if (!sid && draftRuntimeId !== ZAKURA_RUNTIME_ID) {
        // The first send can arrive while the default Agent is still loading.
        const prepared = await ensureAcpDraft();
        if (!current()) throw new Error("对话已切换，消息未发送");
        if (!prepared) {
          reportedByAgentDialog = true;
          throw new Error("Agent 还没准备好，消息未发送");
        }
        sid = prepared;
        before = 0;
      }
      if (!sid) {
        const acpProfile =
          draftRuntimeId !== ZAKURA_RUNTIME_ID ? draftRuntimeId : undefined;
        const created = await createCloudSession(
          agentId,
          undefined,
          {
            ...(draftProject ? { project: draftProject } : {}),
            ...(!acpProfile && !botTab && draftComputerId ? { initialComputerId: draftComputerId } : {}),
            ...(acpProfile
              ? {
                  kind: "acp" as const,
                  origin: { runtime: "acp" as const, acpProfileId: acpProfile },
                }
              : {}),
          },
        );
        if (!current()) throw new Error("对话已切换，消息未发送");
        setSessions((prev) => [created, ...prev]);
        carryDraftTo(created.id);
        setSessionId(created.id);
        setSessionAgentId(agentId);
        sessionIdRef.current = created.id;
        seqRef.current = 0;
        queueSeqRef.current = 0;
        resetConversationEvents();
        setQueue([]);
        sid = created.id;
        before = 0;
        // New sessions already have an empty draft. Only persist actual
        // overrides before the first turn; ACP owns its model and reasoning.
        if (!acpProfile && (model || modelRouteId || reasoning !== "default")) {
          await updateCloudSession(agentId, created.id, { model: model || null, modelRouteId, reasoning });
          if (!current()) throw new Error("对话已切换，消息未发送");
        }
      }
      // Sending from this login takes the Agent over, so nobody reconnects by hand.
      const live = liveRef.current;
      if (live.runtimeId !== ZAKURA_RUNTIME_ID && sid === sessionIdRef.current
        && (acpReconnectRef.current?.sid === sid || (live.acpReconnect && !live.runActive))) {
        if (!(await handleAcpReconnect())) {
          reportedByAgentDialog = true;
          throw new Error("Agent 启动失败，消息未发送");
        }
        if (!current()) throw new Error("对话已切换，消息未发送");
      }
      submitted = true;
      if (unusedAcpDraft.current?.id === sid) unusedAcpDraft.current = null;
      const res = await sendCloudMessage(
        agentId,
        sid,
        content,
        parentRunId,
        sentAttachments,
        runOptions,
      );
      releasePreviews();
      if (!current() || sessionIdRef.current !== sid) return;
      feedRef.current?.confirm(before);
      // A queue snapshot may already have dequeued this item before POST returned.
      if (res.queued && res.messageId && queueSeqRef.current <= before) {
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
      scheduleList();
      scrollToBottom("smooth");
    } catch (err) {
      const uncertain = submitted && (!(err instanceof ApiError) || err.status >= 500);
      if (!current()) {
        if (!uncertain) draftsRef.current.set(slot, [content, draftsRef.current.get(slot)].filter(Boolean).join("\n"));
        releasePreviews();
        toast.error(uncertain ? "原对话的发送结果未知，请先检查历史。" : "原对话发送失败，文本已保留。");
        return;
      }
      if (uncertain) {
        feedRef.current?.confirm(before);
        void feedRef.current?.check();
        toast.error("发送结果未知，请先同步历史，避免重复发送。");
        const visible = eventsRef.current.some(e => e.seq > before && e.type === "user_message" &&
          (e.payload as { content?: string }).content === content);
        if (visible) { releasePreviews(); return; }
      } else if (!reportedByAgentDialog) toast.error(err instanceof Error ? err.message : String(err));
      // Preserve anything typed while waiting for the failed request.
      const recovered = [content, latestInputRef.current].filter(Boolean).join("\n");
      bindValueChange(recovered);
      latestInputRef.current = recovered;
      if (botSessionId) {
        draftsRef.current.set(slot, recovered);
        setBotReplyTarget(sentReplyTo ?? null);
        setBotFiles(prev => ({ ...prev, [botSessionId]: [...sentAttachments, ...(prev[botSessionId] ?? [])] }));
      } else {
        setAttachments(prev => [...sentAttachments, ...prev]);
        previewsRef.current = { ...previewsRef.current, ...sentPreviews };
        setAttachmentPreviews({ ...previewsRef.current });
        setSelectedSkills(sentSkills);
      }
    } finally {
      if (current()) setSending(false);
    }
  }

  /**
   * 发送：内容立即离开输入框，实际 POST 走串行链保证到达顺序。
   * 运行中无需特判——服务端统一决定注入 / 排队 / 直接开新回合。
   */
  function handleSend() {
    if (openingKey || switchingSession || preparingDraft) return;
    // Never send with a half-prepared ACP runtime.
    if (acpPrepareFailure && acpPrepareFailure.profileId === draftRuntimeId && !sessionIdRef.current) return;
    if (acpNeedsLogin) return;
    const selection = pendingSessionRequestRef.current;
    if (!agentId && !(botTab && activeBotGroup)) return;
    if (botTab && (!botSessionId || draftKeyRef.current !== botSessionId)) return;
    const content = input.trim();
    const sentAttachments = botSessionId ? botAttachments : attachments;
    if ((!content && sentAttachments.length === 0) || uploads.length > 0) return;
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
        .then(() => selection === pendingSessionRequestRef.current ? handleEditSend(editing.parentKey, content, sentAttachments) : undefined);
      return;
    }

    bindValueChange("");
    latestInputRef.current = "";
    const slot = `${draftAgentRef.current ?? ""}:${draftKeyRef.current}`;
    if (botSessionId) {
      draftsRef.current.set(slot, "");
      if (sentAttachments.length) setBotFiles((prev) => ({ ...prev, [botSessionId]: [] }));
    } else {
      draftsRef.current.delete(slot);
    }
    previewsRef.current = {};
    setAttachmentPreviews({});
    setAttachments([]);
    setSelectedSkills([]);
    setBotReplyTarget(null);

    sendChainRef.current = sendChainRef.current
      .catch(() => {})
      .then(() =>
        dispatchOutbound(selection, content, sentAttachments, parentRunId, sentPreviews, sentSkills, sentReplyTo),
      );
  }

  async function handleRegenerate(messageId: string) {
    if (!agentId || !sessionId || runActive) return;
    try {
      let sid = sessionId;
      if (isGatewaySession) {
        sid = await forkToWritableSession(sessionId);
      }
      const before = seqRef.current;
      await regenerateCloudRun(agentId, sid, messageId, runOptions);
      if (sessionIdRef.current !== sid) return;
      feedRef.current?.confirm(before);
      setVariantByMessage((prev) => {
        const next = { ...prev };
        delete next[messageId];
        return next;
      });
      scheduleList();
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
      const before = seqRef.current;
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
      if (sessionIdRef.current !== sid) return;
      feedRef.current?.confirm(before);
      setBranchByParent((prev) => {
        const next = { ...prev };
        delete next[parentKey];
        return next;
      });
      scheduleList();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleCancel() {
    if (switchingSession || cancelling.current || !sessionId || !activeConversationTargetId) return;
    const selection = pendingSessionRequestRef.current;
    cancelling.current = true;
    try {
      if (isCurrentBotGroup) {
        await api(`/api/zakurabot/groups/${encodeURIComponent(sessionId)}/stop`, { method: "POST", timeoutMs: 15000 });
      } else {
        await cancelCloudRun(activeConversationTargetId, sessionId, activeRunId ?? undefined);
      }
    } catch (err) {
      if (selection === pendingSessionRequestRef.current) toast.error(`停止未确认：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      if (selection === pendingSessionRequestRef.current) {
        cancelling.current = false;
        void feedRef.current?.check();
      }
    }
  }

  async function handleContinue() {
    if (!agentId || !sessionId || runActive || sending) return;
    const selection = pendingSessionRequestRef.current;
    setSending(true);
    try {
      let sid = sessionId;
      if (isGatewaySession) {
        sid = await forkToWritableSession(sessionId);
      }
      const before = seqRef.current;
      await continueCloudRun(agentId, sid, runOptions);
      if (sessionIdRef.current !== sid) return;
      feedRef.current?.confirm(before);
      scheduleList();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      if (selection === pendingSessionRequestRef.current) setSending(false);
    }
  }

  async function handleCompactContext() {
    if (!agentId || !sessionId || runActive || compactingContext) return;
    const selection = pendingSessionRequestRef.current;
    setCompactingContext(true);
    try {
      const result = await compactCloudSession(agentId, sessionId);
      if (selection !== pendingSessionRequestRef.current) return;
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
      if (selection === pendingSessionRequestRef.current) setCompactingContext(false);
    }
  }

  async function handleModelSelection(value: string | null, routeId: string | null) {
    if (!agentId || !value || openingKey) return;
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

  /** 只展示继承的模型，不把 Space 默认值写成会话覆盖。 */
  const displayModel = useMemo(() => {
    if (model || spaceModel) return model || spaceModel;
    return models.find((m) => m.isDefault)?.alias ?? models[0]?.alias ?? "";
  }, [model, models, spaceModel]);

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

  // After an Agent switch the model state is reset and refilled from that Agent's
  // config. Until it lands the composer keeps the previous controls, not usable,
  // and swaps to the new Agent's model in one frame.
  const modelControlsHeld = Boolean(!botTab && agentId && configAgentId !== agentId);
  const composerModelControls = useHeldValue(modelControlsHeld, {
    models: modelItems,
    model: displayModel,
    routeId: displayRouteId,
    reasoning,
    reasoningItems,
  });

  if (!authed) {
    if (!bootError) return <PageLoading />;
    return (
      <main className="mx-auto flex min-h-dvh max-w-md flex-col items-start justify-center gap-4 px-4">
        <h1 className="text-[28px] font-normal sm:text-[34px]">无法加载对话</h1>
        <p role="alert" className="wrap-anywhere text-sm text-muted-foreground">{bootError}</p>
        <Button variant="primary" onClick={() => setBootAttempt(n => n + 1)}>重试</Button>
      </main>
    );
  }

  const sessionTitle = !botTab ? shownSessionTitle : null;
  const connectionStatus = historyError || syncNotice || configError || (switchingRevealed && botSessionId) ? (
    <div role="status" className="flex shrink-0 flex-wrap items-center justify-center gap-2 px-4 py-1 wrap-anywhere text-sm text-muted-foreground">
      {historyError ? <>
        会话加载失败：{historyError.message}
        <Button size="compact" variant="ghost" onClick={() => void loadSession(historyError.aid, historyError.sid)}>重试</Button>
      </> : switchingRevealed && botSessionId ? "正在切换对话…" : syncNotice ? <>
        {syncNotice}
        <Button size="compact" variant="ghost" onClick={() => {
          if (realtimeOffline) {
            retryStream.current = true;
            setStreamAttempt(n => n + 1);
          } else void feedRef.current?.check();
        }}>{realtimeOffline ? "重新连接" : "立即同步"}</Button>
      </> : <>
        对话配置加载失败
        <Button size="compact" variant="ghost" onClick={() => void refreshConfig()}>重试</Button>
      </>}
    </div>
  ) : null;

  /** 侧边栏会话行：把 ChatApp 的状态与操作绑到独立的展示组件上 */
  function sessionRow(s: CloudSession) {
    return (
      <ChatSessionRow
        key={s.id}
        session={s}
        agentId={agentId}
        sessionId={sessionId}
        pendingSessionId={pendingSessionId}
        pendingRevealed={switchingRevealed}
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
      ref={setShellEl}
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
        data-state={sidebarOpen ? "open" : "closed"}
        style={{ "--chat-sidebar-w": `${sidebarWidth.width}px` } as CSSProperties}
        className={cn(
          "chat-sidebar flex h-full shrink-0 flex-col border-r border-border/40 md:relative md:border-r-0",
          !sidebarWidth.resizing && "md:transition-[width] md:duration-200",
          "max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-50 max-md:w-[290px] max-md:shadow-surface-6 max-md:transition-transform max-md:duration-200",
          botTab && "max-md:w-full",
          sidebarOpen
            ? "md:w-[var(--chat-sidebar-w)] max-md:translate-x-0"
            : "w-0 overflow-hidden border-r-0 max-md:-translate-x-full",
        )}
      >
        {sidebarOpen ? (
          <SidebarResizeHandle
            width={sidebarWidth.width}
            onWidthChange={sidebarWidth.setWidth}
            onCommit={sidebarWidth.commit}
            resizing={sidebarWidth.resizing}
            onResizingChange={sidebarWidth.setResizing}
          />
        ) : null}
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
        {/* 侧栏主体：切换 Agent 时保留当前内容直到新列表到达；换模式 / Agent 时新旧内容交叉淡入 */}
        <div ref={setSidebarBodyEl} className="relative flex min-h-0 flex-1 flex-col">
        <HeldRender hold={sidebarBodyHeld} state={null} render={() => botTab ? (
          <div
            className="flex min-h-0 flex-1 flex-col"
          >
            {currentSpaceId && <SpaceBotInbox selectedMood={displayMood} key={currentSpaceId} space={currentSpaceId} preferred={lastBotBySpaceRef.current.get(currentSpaceId) ?? null} onBotsLoaded={syncLoadedBots} onSettled={() => setBotInboxSettledSpace(currentSpaceId)} onGroupsLoaded={setSpaceGroupList} onCanManageLoaded={(allowed) => setManagedBotSpace(allowed ? currentSpaceId : null)} createWithBotId={createGroupWithBotId} onClearCreateWithBot={() => setCreateGroupWithBotId(null)} refreshNonce={botInboxRefreshNonce} mobileAccount={<button type="button" aria-label="账户与聊天模式" aria-expanded={botAccountOpen} className="bot-round" onClick={() => setBotAccountOpen(value => !value)}>{meUser ? <UserAvatar userId={meUser.id} name={meUser.name} email={meUser.email} avatarRev={meUser.avatarRev} size="sm" className="size-9"/> : <span>我</span>}</button>} selected={
              botSessionId || activeBotGroup || pendingSessionId || pendingSessionRef.current
                ? activeConversationTargetId
                : null
            } open={openBotConversation} />}
          </div>
        ) : (
          <div
            className="flex min-h-0 flex-1 flex-col"
          >
        {/* 新对话 + 搜索 */}
        <div className="flex flex-col gap-1 p-2">
          {activeProject ? (
              <div>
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
                    size="icon-compact"
                    variant="ghost"
                    aria-label="项目设置"
                    className="shrink-0"
                    onClick={() => {
                      setSettingsProject(activeProject);
                      goPane("project-settings");
                    }}
                  >
                    <Settings2 />
                  </Button>
                </div>
              </div>
            ) : null}
          {!isGatewaySession && <button
            type="button"
            onClick={() => {
              handleNewSession(activeProject);
              closeNavOnMobile();
            }}
            className={cn(
              "press group/new flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm hover:transition-colors hover:duration-150 hover:ease-fluid",
              sessionId === null
                ? "text-foreground"
                : "text-foreground/80 hover:bg-hover hover:text-foreground",
            )}
          >
            <SquarePen className="h-4 w-4 transition-transform duration-300 ease-overshoot group-hover/new:-rotate-12" />
            新对话
          </button>}
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={() => setSearchOpen(true)}
              className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-muted-foreground transition-colors duration-150 ease-fluid hover:bg-hover hover:text-foreground"
            >
              <Search className="h-4 w-4 shrink-0" />
              <span className="min-w-0 flex-1 truncate text-left">搜索对话</span>
              <kbd className="hidden shrink-0 rounded-md bg-background px-1.5 py-0.5 font-sans text-[10px] leading-none text-muted-foreground shadow-[0_0_0_1px_var(--border)] md:inline">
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
                          ? "bg-background text-foreground shadow-[0_0_0_1px_var(--border)]"
                          : "text-muted-foreground hover:bg-hover hover:text-foreground",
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
            ref={setSessionListEl}
            inert={sessionsListPending || undefined}
            aria-busy={sessionsListPending || undefined}
            className="relative flex flex-col gap-3 p-2 pt-0"
          >
            {/* 唯一的选中底色：点另一行时从旧行滑到新行 */}
            <SelectionGlide
              container={sessionListEl}
              selectedKey={pendingSessionId ?? sessionId}
              className="rounded-lg bg-background shadow-[0_0_0_1px_var(--border)]"
            >
              <span className="absolute top-1/2 left-0 h-4 w-[2.5px] -translate-y-1/2 rounded-full bg-foreground/65" />
            </SelectionGlide>
            <HeldContent hold={sessionsListPending}>
            {sessionsListPending ? null : sidebarSessions.length === 0 && (activeProject || projectRows.length === 0) ? (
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
                      {recentProjectRows.map((row) => (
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
                    {projectRows.length > recentProjectRows.length ? (
                      <button
                        type="button"
                        onClick={() => {
                          setSettingsProject(null);
                          goPane("projects");
                          closeNavOnMobile();
                        }}
                        aria-current={mainPane === "projects" ? "page" : undefined}
                        className={cn(
                          "flex min-h-9 w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm hover:transition-colors hover:duration-150 hover:ease-fluid",
                          "focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none",
                          mainPane === "projects"
                            ? "bg-background text-foreground shadow-[0_0_0_1px_var(--border)]"
                            : "text-muted-foreground hover:bg-hover hover:text-foreground",
                        )}
                      >
                        <MoreHorizontal className="h-4 w-4 shrink-0" aria-hidden />
                        <span className="min-w-0 flex-1 truncate">查看全部项目</span>
                        <span className="shrink-0 text-xs tabular-nums">{projectRows.length}</span>
                      </button>
                    ) : null}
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
            </HeldContent>
          </div>
        </ScrollArea>
          </div>
        )} />
        <FadeCover show={sessionsListRevealed} className="z-[5] bg-[var(--chat-sidebar)]"><SessionListSkeleton /></FadeCover>
        </div>
        <SwapCrossfade
          swapKey={sidebarViewKey}
          motion={sidebarSwapMotion}
          resolve={() => sidebarBodyEl ? { viewport: sidebarBodyEl, content: sidebarBodyEl, host: sidebarBodyEl.parentElement ?? sidebarBodyEl } : null}
        />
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
            className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-muted-foreground transition-colors duration-150 ease-fluid hover:bg-hover hover:text-foreground"
          >
            <LayoutDashboard className="h-4 w-4" />
            控制台
          </Link>
        </div>
      </aside>

      {/* 打开另一个 Bot 或进入 Bot 模式时，主区保留当前画面直到目标就绪，再一帧换上 */}
      <HeldRender hold={botMainHeld} state={mainHoldState} render={({ busy, cover }) => botSessionId && mainPane === "chat" ? <BotThread
        busy={busy}
        cover={cover}
        key={botSessionId}
        connectionStatus={connectionStatus}
        initialActivitySeq={groupActivitySeq}
        onGroupRunning={setGroupRunning}
        sessionKey={`${activeConversationTargetId}:${botSessionId}`}
        onEditBot={editableBotId ? () => setSettingsTarget(settingsKey) : undefined}
        main={!isCurrentBotGroup && agentId && currentSpaceId ? {
          sessionId: botSessionId,
          allowAttachments: !botProject,
        } : undefined}
        mood={displayMood} agentId={activeConversationTargetId ?? ""} viewer={meUser?.id} name={(isCurrentBotGroup ? activeBotGroup?.name : agent?.name) ?? "Bot"} avatar={isCurrentBotGroup ? activeBotGroup?.avatarUrl : agent?.avatarUrl} color={isCurrentBotGroup ? (activeBotGroup?.avatarColor ?? null) : currentAgentColor} shape={isCurrentBotGroup ? (activeBotGroup?.avatarShape ?? null) : currentAgentShape} botProfiles={botProfiles} group={isCurrentBotGroup} groupMembers={botGroupMembers} initialActiveMembers={botGroupActiveMembers} initialReactions={botGroupReactions} replyTarget={botReplyTarget} onReplyTargetChange={setBotReplyTarget} sharedGroups={!isCurrentBotGroup ? spaceBotList.find((b) => b.id === agentId)?.sharedGroups : undefined} allSpaceBots={spaceBotList} canManageGroup={canManageSpaceBots} onOpenBotDM={(targetBotId) => {
        void openBotMain(targetBotId, currentSpaceId ?? activeBotGroup?.spaceId ?? "");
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
        void openBotConversation(nextGrp);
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
      } : undefined} events={visibleEvents} hasMore={sessionMatchesAgent && hasMoreHistory} loadingOlder={loadingOlder} onLoadOlder={() => void loadOlderMessages()} value={botInput} change={bindValueChange} send={handleSend} attach={handleAttachFiles} attachments={botAttachments} removeAttachment={removeAttachment} active={activeRunId} pending={switchingSession || sending || uploads.length > 0} inboxOpen={sidebarOpen} openInbox={() => setSidebarOpen(v => !v)} keyboardOpen={keyboardOpen} /> : <>
      {/* ===== 主区 ===== */}
      <div
        inert={busy || undefined}
        aria-busy={busy || undefined}
        className="chat-main relative flex h-full min-w-0 flex-1 flex-col"
      >
        {cover}
        {mainPane === "chat" ? (
          <MessageNavigator turns={turns} scrollEl={scrollEl ?? null} />
        ) : null}
        <header data-switch-slide className="flex h-11 shrink-0 items-center gap-1.5 px-3">
          <Button
            size="icon-compact"
            variant="ghost"
            aria-label="侧边栏"
            aria-expanded={sidebarOpen}
            onClick={() => setSidebarOpen((v) => !v)}
          >
            <PanelLeft />
          </Button>
            {mainPane === "chat" ? (
              <div className="flex min-w-0 items-center">
                {!sidebarOpen && (
                  <SpaceAgentSwitcher
                    variant="header"
                    className={sessionTitle ? "max-w-full shrink-0" : undefined}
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
                )}
                {sessionTitle ? (
                  <EditableSessionTitle
                    title={sessionTitle}
                    isDefaultTitle={sessionTitle === "新对话"}
                    target={agentId && sessionId && !switchingSession ? { agentId, sessionId } : null}
                    canRename={Boolean(
                      agentId && sessionId && activeSession && !switchingSession &&
                      !isNewSession && !isGatewaySession && !botTab,
                    )}
                    onRename={renameSession}
                  >
                    {/* 换对话时新旧标题在同一格里交叉淡入淡出，不留空白 */}
                    <AnimatePresence initial={false}>
                      <motion.span
                        key={sessionTitle}
                        className="col-start-1 row-start-1 min-w-0 truncate"
                        initial={{ opacity: 0 }}
                        animate={{ opacity: 1 }}
                        exit={{ opacity: 0, transition: spring.moderate.exit }}
                        transition={spring.moderate}
                      >
                        {sessionTitle}
                      </motion.span>
                    </AnimatePresence>
                  </EditableSessionTitle>
                ) : sidebarOpen && !botTab && activeProjectRow ? (
                  <span className="truncate px-2 text-sm">{activeProjectRow.name}</span>
                ) : null}
              </div>
            ) : (
              <span className="min-w-0 truncate px-2 text-sm text-foreground/90">
                {mainPane === "files"
                  ? "文件"
                  : mainPane === "tasks"
                    ? "任务"
                    : mainPane === "projects"
                      ? "项目"
                      : (settingsProjectRec?.name ?? "项目设置")}
              </span>
            )}
          {!botTab && (
            <PresenceAvatars
              peers={othersOnSession(peers, sessionId, meUser?.id ?? "")}
              onPick={goToPeer}
            />
          )}
          <div className="flex-1" />
          {/* 侧边面板开关：文件 / 电脑 / 终端，按下状态 = 该标签正在面板里打开 */}
          {workbenchTabs.length > 0 ? (
            <TooltipGroup>
              <div className="hidden items-center md:flex">
                {workbenchTabs.map((t) => {
                  const Icon = t === "files" ? FolderOpen : t === "computer" ? Monitor : SquareTerminal;
                  const pressed = workbenchOpen && workbenchTab === t;
                  return (
                    <Tooltip key={t} content={WORKBENCH_LABELS[t]} shortcut={t === "terminal" ? "⌃`" : undefined}>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={WORKBENCH_LABELS[t]}
                        aria-pressed={pressed}
                        active={pressed}
                        // Keep focus in the composer, like OpenCode's panel toggles.
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => toggleWorkbench(t)}
                      >
                        <Icon />
                      </Button>
                    </Tooltip>
                  );
                })}
              </div>
            </TooltipGroup>
          ) : null}
          {!botTab && <DropdownMenu>
            <DropdownMenuTrigger render={<Button size="icon" variant="ghost" className="max-md:size-11" aria-label="更多操作" title="更多操作" />}>
              <Ellipsis />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" sideOffset={6} aria-label="会话操作" className="w-48 rounded-[6px] p-1 **:data-[slot=dropdown-menu-item]:min-h-11 md:**:data-[slot=dropdown-menu-item]:min-h-9">
              {/* 手机上 文件 / 电脑 / 终端 收进这里；桌面端在顶栏 */}
              {workbenchTabs.map((t) => {
                const Icon = t === "files" ? FolderOpen : t === "computer" ? Monitor : SquareTerminal;
                const current = workbenchOpen && workbenchTab === t;
                return <DropdownMenuItem key={t} className="md:hidden" aria-current={current ? "true" : undefined} onClick={() => toggleWorkbench(t)}>
                  <Icon />{WORKBENCH_LABELS[t]}{current && <Check className="ml-auto size-3.5 text-muted-foreground" />}
                </DropdownMenuItem>;
              })}
              {workbenchTabs.length > 0 ? <DropdownMenuSeparator className="md:hidden" /> : null}
              {([
                ["projects", "项目", FolderKanban],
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
              <DropdownMenuItem disabled={!settingsKey} onClick={() => setSettingsTarget(settingsKey)}><Settings2 />设置</DropdownMenuItem>
              {agentId && sessionId && draftRuntimeId !== ZAKURA_RUNTIME_ID && (
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger className="min-h-11 md:min-h-9"><Bot />Agent 进程</DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className="min-w-40 **:data-[slot=dropdown-menu-item]:min-h-11 md:**:data-[slot=dropdown-menu-item]:min-h-9">
                    {acpRouteWarning && <DropdownMenuLabel className="max-w-72 whitespace-normal break-words text-xs font-normal text-foreground">{acpRouteWarning}</DropdownMenuLabel>}
                    {!!acpRuntime?.options?.length && <DropdownMenuItem disabled={!acpReady} onClick={() => setAcpSessionPanel("options")}>会话选项</DropdownMenuItem>}
                    {canManageAcpLogin && acpRuntime?.sessionCapabilities?.list && <DropdownMenuItem disabled={!acpReady || runActive} onClick={() => setAcpSessionPanel("remote")}>远端会话</DropdownMenuItem>}
                    {acpRuntime?.sessionCapabilities?.additionalDirectories && projects.length > 1 && <DropdownMenuItem disabled={runActive || sending} onClick={() => setAcpSessionPanel("projects")}>新建多项目对话</DropdownMenuItem>}
                    <DropdownMenuItem disabled={acpAuthPending || Boolean(activeRunId) || sending} onClick={() => void handleAcpAccountCheck(agentId, sessionId)}>同步账号状态</DropdownMenuItem>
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
          </DropdownMenu>}
        </header>

        <div
          className={cn(
            "relative flex min-h-0 flex-1 flex-col",
            mainPane === "chat" ? null : "hidden",
          )}
        >
        {connectionStatus}
        {botTab ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-sm text-muted-foreground">
            {/* 打开中由外层保留画面或骨架表达，这里不再闪一行「正在加载」 */}
            {pendingSessionId || botInboxPending ? null : (
              <Button variant="secondary" onClick={() => setSidebarOpen(true)}>
                选择 Bot
              </Button>
            )}
          </div>
        ) : <>
        <div data-switch-slide className="relative flex min-h-0 flex-1 flex-col">
        <div
          ref={scrollRef}
          data-swap-scroll
          className="relative min-h-0 flex-1 overflow-y-auto overscroll-contain"
        >
          <div
            ref={contentRef}
            inert={transcriptHeld || undefined}
            aria-busy={transcriptHeld || undefined}
            className="flex min-h-full flex-col"
          >
            {/* 切换对话时保留上一段对话直到新内容就绪，再一帧换上；等待超过 300ms 才盖上骨架 */}
            <HeldContent hold={switchingSession}>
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
              className="flex flex-1 flex-col"
            >
            <OpenConversationContext.Provider value={openConversationFromLink}>
            <ChatMessages
              liveNoticeIds={liveNoticeIds}
              trailingItems={trailingItems}
              acpTasks={acpTasks}
              turns={turns}
              runActive={runActive}
              activeRunId={activeRunId}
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
              onUIContinue={(message, state, source) => {
                const targetAgent = agentId;
                const targetSession = sessionId;
                if (!targetAgent || !targetSession || runActive || sending || isGatewaySession) return Promise.reject(new Error("当前会话暂时无法提交"));
                const parentRunId = source.runId ?? parentForSend();
                const task = sendChainRef.current.catch(() => {}).then(async () => {
                  const content = `${message}\n\n表单内容：\n${JSON.stringify(state, null, 2)}`;
                  const before = seqRef.current;
                  await sendCloudMessage(targetAgent, targetSession, content, parentRunId, undefined, runOptions, undefined, source.submissionId);
                  if (sessionIdRef.current === targetSession) { feedRef.current?.confirm(before); scheduleList(); scrollToBottom("smooth"); }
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
            </OpenConversationContext.Provider>
            </div>
            </HeldContent>
          </div>
        </div>
        <FadeCover show={transcriptCover} className="z-[5]"><TranscriptSkeleton /></FadeCover>
        <SwapCrossfade
          swapKey={transcriptViewKey}
          motion={{ y: 6, reduced: prefersReducedMotion }}
          resolve={() => {
            const content = scrollEl?.firstElementChild;
            const host = scrollEl?.parentElement;
            return scrollEl && content instanceof HTMLElement && host
              ? { viewport: scrollEl, content, host }
              : null;
          }}
        />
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
          {/* 切换期间保留当前会话的审批托盘（不可操作），新会话就绪时一帧换上 */}
          {agentId && sessionId && !isGatewaySession ? <ToolApprovalTray
            key={`${agentId}:${sessionId}`}
            inert={transcriptHeld}
            items={pendingApprovals}
            onResolve={async input => {
              try { await resolveToolApproval(agentId, approvalSession(visibleEvents, sessionId, input.requestId), input); }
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
            {!atBottom && !emptyConversation ? (
              <div className="pointer-events-auto">
                <Button
                  type="button"
                  variant="tertiary"
                  size="compact"
                  leadingIcon={ArrowDown}
                  onClick={() => scrollToBottom("smooth")}
                  className="rounded-full bg-popover text-muted-foreground shadow-surface-3 hover:text-foreground"
                >
                  回到底部
                </Button>
              </div>
            ) : null}
          </div>
          {/* 这段对话的电脑 / 模型问题：按 Agent + 会话挂载，切换期间随对话一起保留 */}
          {agentId && sessionId && !isNewSession && !isGatewaySession && !botTab ? (
            <div className="mx-auto max-w-3xl" inert={transcriptHeld || undefined}>
              <SessionResourceBar
                key={`${agentId}/${sessionId}`}
                agentId={agentId}
                sessionId={sessionId}
                refreshKey={resourceTick}
                onModelReset={() => {
                  const d = agentDefaultsRef.current;
                  setModel(d.model);
                  setModelRouteId(d.modelRouteId);
                  liveRef.current.model = d.model;
                  liveRef.current.modelRouteId = d.modelRouteId;
                }}
                onChooseComputer={() => setComputerMenuOpen(true)}
                onChooseModel={() => setModelPickerOpen(true)}
                onConfigureModels={() => router.push("/dashboard/models")}
              />
            </div>
          ) : null}
          {agentId && sessionId && !isNewSession && !isGatewaySession && agent?.spaceId && (
            <div className="mx-auto mb-2 max-w-3xl">
              <ComputerSessionApproval agentId={agentId} sessionId={sessionId} spaceId={agent.spaceId} />
            </div>
          )}
          {agentId && sessionId && draftRuntimeId !== ZAKURA_RUNTIME_ID && acpRouteWarning && !acpNeedsLogin && (
            <p role="status" className="mx-auto mb-2 max-w-3xl break-words text-xs text-foreground">{acpRouteWarning}</p>
          )}
          {/* Confinement, missing MCP tools and the signed-in account: quiet static lines. */}
          {agentId && sessionId && draftRuntimeId !== ZAKURA_RUNTIME_ID ? (
            <AcpStatusLines runtime={acpRuntime} project={sessionProject ?? null} deviceHref={acpDeviceLink} />
          ) : null}
          {agentId && isAcpConversation && acpIssue && !openingKey && (
            <AcpAccessPrompt key={JSON.stringify([agentId, sessionId, draftRuntimeId, sessionProject, acpIssue.action, acpIssue.message])}
              suspended={!!acpAuthTerminal || !!acpSessionPanel || mainPane !== "chat" || acpDeviceLogin}
              prepareLogin={!sessionId}
              issue={acpIssue} profileId={draftRuntimeId} label={acpLabel} warning={acpRouteWarning}
              settingsHref={agent?.spaceId ? acpAgentSettingsHref(agent.spaceId, draftRuntimeId) : null}
              deviceHref={acpDeviceLink} busy={acpAuthPending || preparingDraft} disabled={runActive || sending}
              choices={acpChoices} login={acpLogin} authDetail={acpAuthDetail} retry={acpRetry}
              challengeError={challengeError && challengeError.attemptId === acpLogin?.attempt.attemptId && challengeError.challengeId === acpLogin.attempt.challengeId ? challengeError.message : undefined}
              onRetry={retryAcpAccess}
              onChoose={choice => {
                if (choice.kind === "device") setDeviceLoginTarget(accessTarget);
                else if (choice.kind === "terminal") void openAcpTerminal(choice.method);
                else if (choice.method) void handleAcpAuthentication(choice.method);
              }}
              onLoginAction={action => { if (acpLogin) void handleAcpAuthentication(acpLogin.method, action); }}
              onChallenge={answerAcpChallenge}
            />
          )}
          {acpDeviceLogin && agentId && <CodexDevicePanel key={`${agentId}:${sessionId}:${draftRuntimeId}`}
            nodeOnly={acpProfile?.codexLogin === "node"}
            profileId={draftRuntimeId} label={acpLabel} deviceHref={acpDeviceLink} agentId={agentId}
            dialog={{ open: true, title: `登录 ${acpLabel}`, onOpenChange: open => setDeviceLoginTarget(open ? accessTarget : null) }}
            disabled={acpAuthPending || runActive || sending || !canManageAcpLogin}
            onLoginSaved={() => {
              if (sessionId) void handleAcpLoginSaved(agentId, sessionId, true);
              else { setDeviceLoginTarget(null); void ensureAcpDraft(); }
            }} />}
          {acpAuthTerminal && (
            <WorkspaceTerminalDialog
              open
              loginMode
              describeError={describeAcpAuthError}
              agentId={acpAuthTerminal.agentId}
              ticketPath={acpAuthTerminal.methodId ? `/api/agents/${encodeURIComponent(acpAuthTerminal.agentId)}/sessions/${encodeURIComponent(acpAuthTerminal.sessionId)}/acp/terminal-ticket` : undefined}
              ticketBody={acpAuthTerminal.methodId ? { methodId: acpAuthTerminal.methodId } : undefined}
              request={{ profileName: acpAuthTerminal.methodName, profileId: acpAuthTerminal.profileId }}
              onExit={handleAcpAuthTerminalExit}
              onOpenChange={(open) => {
                if (open) return;
                setAcpAuthTerminal(null);
                if (!acpAuthTerminal.methodId && !acpAuthTerminal.profileId) void handleAcpReconnect(true);
              }}
            />
          )}
          {isGatewaySession ? (
            <p className="mx-auto max-w-3xl wrap-anywhere py-3 text-sm text-muted-foreground" role="status">
              {activeSession?.origin?.harness || "外部客户端"} · {runActive ? "正在同步" : "只读"}
            </p>
          ) : <Composer
            value={openingKey ? openingDrafts[openingKey] ?? "" : input}
            onValueChange={openingKey ? value => setOpeningDrafts(prev => ({ ...prev, [openingKey]: value })) : bindValueChange}
            remoteFlash={remoteFlash}
            onSend={() => void handleSend()}
            onStop={() => void handleCancel()}
            showContinue={canContinue}
            onContinue={() => void handleContinue()}
            textareaRef={composerRef}
            keyboardOpen={keyboardOpen}
            viewportHeight={viewportHeight}
            switching={Boolean(openingKey) && (!switchingSession || switchingRevealed)}
            preparing={preparingDraft}
            routeReady={hasChatRoute || draftRuntimeId !== ZAKURA_RUNTIME_ID}
            runtimes={acpRuntimes}
            runtimeId={draftRuntimeId}
            sendBlocked={Boolean(activePrepareFailure) || acpNeedsLogin}
            projectDisabledHint={acpProjectLocked ? "Agent 运行中，结束后再换项目" : null}
            runtimeNotice={defaultFallback && !sessionId && draftRuntimeId === ZAKURA_RUNTIME_ID ? (
              <span className="text-caption text-muted-foreground">默认执行方已不可用，已改用 Zakura</span>
            ) : null}
            runtimeDisabled={
              Boolean(openingKey) || preparingDraft || Boolean(sessionId && !isNewSession) || Boolean(acpPreparingProfileId)
            }
            runtimeLoading={
              loadingDefaultAcp || Boolean(acpPreparingProfileId) || acpStarting || acpReconnecting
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
                // A late background draft must not replace the user's explicit choice.
                if (!sessionIdRef.current && acpDraftPromiseRef.current) pendingSessionRequestRef.current++;
                const selection = pendingSessionRequestRef.current;
                userPickedRuntimeRef.current = true;
                setAcpPrepareFailure(null);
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
                    setPreparingDraft(true);
                    await discardUnusedAcpDraft(agentId, previousSessionId);
                    if (selection !== pendingSessionRequestRef.current) return;
                    setPreparingDraft(false);
                    draftKeyRef.current = newDraftKey(draftProject);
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
                  await prepareAcpRuntimeDraft(agentId, id, selection, { discard: previousUnused ? previousSessionId : null });
                }
              })();
            }}
            // ACP model selection must come from the selected Agent's
            // session/new response. Never fall back to Zakura's own catalog.
            hideZakuraModel={draftRuntimeId !== ZAKURA_RUNTIME_ID}
            acpModes={acpDisplay.modes}
            acpCommands={acpRuntime?.availableCommands}
            acpModels={acpDisplay.models}
            acpReasoning={acpDisplay.reasoning}
            acpSpeed={acpDisplay.speed}
            acpPicksDeferred={acpPicksDeferred}
            onAcpSpeedChange={(value) => {
              if (acpPicksDeferred) { rememberAcpPick({ speed: value }); return; }
              const speed = acpRuntime?.speed;
              if (!agentId || !sessionId || acpControlPending || !speed) return;
              const targetSid = sessionId;
              const selection = pendingSessionRequestRef.current;
              const prevSnapshot = acpRuntime;
              setAcpControlPending("speed");
              setAcpRuntime((prev) => prev?.speed
                ? { ...prev, speed: prev.speed.type === "boolean" ? { ...prev.speed, current: value === true } : { ...prev.speed, currentId: String(value) } }
                : prev);
              void setAcpConfigOption(agentId, targetSid, speed.configId, value)
                .then((status) => {
                  if (selection !== pendingSessionRequestRef.current || sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                })
                .catch((err) => {
                  if (selection !== pendingSessionRequestRef.current) return;
                  if (sessionIdRef.current === targetSid) setAcpRuntime(prevSnapshot);
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => { if (selection === pendingSessionRequestRef.current) setAcpControlPending(null); });
            }}
            acpControlPending={acpControlPending}
            onAcpModeChange={(modeId) => {
              if (acpPicksDeferred) { rememberAcpPick({ mode: modeId }); return; }
              if (!agentId || !sessionId || acpControlPending) return;
              const targetSid = sessionId;
              const selection = pendingSessionRequestRef.current;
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
                  if (selection !== pendingSessionRequestRef.current || sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                })
                .catch((err) => {
                  if (selection !== pendingSessionRequestRef.current) return;
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpMode = prevSnapshot?.modes?.currentId;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => { if (selection === pendingSessionRequestRef.current) setAcpControlPending(null); });
            }}
            onAcpModelChange={(modelId) => {
              if (acpPicksDeferred) { rememberAcpPick({ model: modelId }); return; }
              if (!agentId || !sessionId || acpControlPending) return;
              const targetSid = sessionId;
              const selection = pendingSessionRequestRef.current;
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
                  if (selection !== pendingSessionRequestRef.current || sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                  if (status.modelChange === "restart") {
                    toast.success("模型已切换，Agent 已自动重启并创建新会话");
                  }
                })
                .catch((err) => {
                  if (selection !== pendingSessionRequestRef.current) return;
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpModel = prevSnapshot?.models?.currentId;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => { if (selection === pendingSessionRequestRef.current) setAcpControlPending(null); });
            }}
            onAcpReasoningChange={(value) => {
              if (acpPicksDeferred) { rememberAcpPick({ reasoning: value }); return; }
              if (!agentId || !sessionId || acpControlPending) return;
              const configId = acpRuntime?.reasoning?.configId;
              if (!configId) return;
              const targetSid = sessionId;
              const selection = pendingSessionRequestRef.current;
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
                  if (selection !== pendingSessionRequestRef.current || sessionIdRef.current !== targetSid) return;
                  setAcpRuntime((prev) => mergeAcpRuntime(prev, status, { authoritative: true }));
                })
                .catch((err) => {
                  if (selection !== pendingSessionRequestRef.current) return;
                  if (sessionIdRef.current === targetSid) {
                    setAcpRuntime(prevSnapshot);
                    liveRef.current.acpReasoning = prevSnapshot?.reasoning?.current;
                  }
                  toast.error(err instanceof Error ? err.message : String(err));
                })
                .finally(() => { if (selection === pendingSessionRequestRef.current) setAcpControlPending(null); });
            }}
            sending={sending}
            runActive={runActive}
            runSendHint={followUpMode === "steer" ? "本轮补充" : "加入队列"}
            computerSlot={
              // ACP conversations always run on the Space's main computer: a fixed,
              // quiet label of the selector's size, so the row doesn't move.
              isAcpConversation ? (
                <span
                  title="ACP 对话固定在空间的主电脑上运行"
                  className="inline-flex h-7 min-w-0 items-center gap-1.5 px-1.5 text-caption text-muted-foreground"
                >
                  <Monitor aria-hidden className="size-3.5 shrink-0" />
                  主电脑
                </span>
              ) : computerSelector(false)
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
            models={composerModelControls.models}
            model={composerModelControls.model}
            modelRouteId={composerModelControls.routeId}
            onModelSelection={(v, routeId) => void handleModelSelection(v, routeId)}
            reasoning={composerModelControls.reasoning}
            reasoningItems={composerModelControls.reasoningItems}
            modelControlsHeld={modelControlsHeld}
            modelPickerOpen={modelPickerOpen}
            onModelPickerOpenChange={setModelPickerOpen}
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
            // 只有在当前空对话里发出第一条消息时才滑下去；切换对话时直接到位
            "shrink-0",
            sending && !switchingSession && "transition-[flex-grow] duration-[520ms] ease-fluid",
            emptyConversation && !keyboardOpen ? "grow-[0.82]" : "grow-0",
          )}
        />
        </>}
      </div>

      {mainPane === "tasks" ? (
        <div
          key="pane-tasks"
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
        </div>
      ) : null}

      {mainPane === "projects" ? (
        <div
          key="pane-projects"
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
        </div>
      ) : null}

      {mainPane === "project-settings" && agentId && settingsProjectRec ? (
        <div
          key={`pane-project-settings:${settingsProjectRec.slug}`}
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
        </div>
      ) : null}
      </div>

      </>} />
      {/* 主区换内容：Bot ↔ Agent 横向带一点位移，换 Bot 纵向；输入区只淡入淡出不位移 */}
      <SwapCrossfade
        swapKey={shownMainKey}
        motion={mainSwapMotion}
        resolve={() => {
          const panel = shellEl?.querySelector(":scope > .chat-main, :scope > .bot-thread");
          return shellEl && panel instanceof HTMLElement ? { viewport: panel, content: panel, host: shellEl } : null;
        }}
      />
      {/* 对话旁的侧边面板：文件 / 电脑 / 终端 */}
      {workbenchTabs.length > 0 ? (
        <WorkbenchPanel
          open={workbenchOpen}
          isMobile={isMobile}
          tabs={workbenchTabs}
          tab={workbenchTab}
          computerSelector={computerSelector(true)}
          targetKey={workbenchKey}
          onTabChange={(tab) => setWorkbench({ open: true, tab })}
          onClose={() => setWorkbench((prev) => ({ ...prev, open: false }))}
          renderTab={(tab) =>
            tab === "files" ? (
              workbenchTarget ? (
                <FilePanel
                  key={workbenchKey}
                  agentId={workbenchTarget}
                  fsEnabled
                  fileContentOnly={conversationComputer.kind === "remote" && ["ssh", "railway", "e2b"].includes(conversationComputer.provider)}
                  openRequest={fileRequest}
                  projectPath={conversationComputer.kind === "server" ? activeSession?.project ?? null : null}
                  layout="panel"
                  onOpenPath={(path, dir) => {
                    setCollabFile(path ? { path, dir } : null);
                  }}
                />
              ) : conversationComputer.kind === "none" ? (
                <div className="m-auto text-sm text-muted-foreground">这台电脑暂时不可用。</div>
              ) : null
            ) : tab === "computer" ? (
              <ComputerDesktopPane
                computer={conversationComputer}
                sessionId={computerSessionId}
                spaceId={agent?.spaceId ?? null}
                refresh={refreshConversationComputer}
                onOpenTerminal={() => setWorkbench({ open: true, tab: "terminal" })}
              />
            ) : (
              <ComputerTerminalPane
                computer={conversationComputer}
                spaceId={agent?.spaceId ?? null}
                sessionId={computerSessionId}
                refresh={refreshConversationComputer}
              />
            )
          }
        />
      ) : null}
      {acpSessionPanel && agentId && sessionId && <AcpSessionDialog key={sessionId} mode={acpSessionPanel} agentId={agentId} sessionId={sessionId} profile={draftRuntimeId} projects={projects} primary={sessionProject ?? null} deviceHref={acpDeviceLink}
        options={acpRuntime?.options} readOnly={!acpReady || runActive || sending || !!acpControlPending || acpAuthPending}
        onOptionChange={async (id, value) => {
          const selection = pendingSessionRequestRef.current;
          const status = await setAcpConfigOption(agentId, sessionId, id, value);
          if (selection !== pendingSessionRequestRef.current || sessionIdRef.current !== sessionId) return;
          setAcpRuntime(prev => mergeAcpRuntime(prev, status, { authoritative: true }));
        }} onClose={() => setAcpSessionPanel(null)} onCreated={async (created) => {
        setSessions(prev => [created, ...prev.filter(s => s.id !== created.id)]);
        await openConversation(agentId, created.id, created.project);
      }} />}
      <Dialog open={newProjectOpen} onOpenChange={setNewProjectOpen}>
        <DialogContent size="sm" className={cn(chatDialogViewportClass, "overflow-y-auto")}>
          <DialogHeader>
            <DialogTitle>新建项目</DialogTitle>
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
            <Button variant="secondary" onClick={() => setNewProjectOpen(false)}>
              取消
            </Button>
            <Button variant="primary" onClick={() => void submitNewProject()} loading={newProjectBusy}>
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

      {settingsKey && settingsTarget === settingsKey && agent && <ChatSettingsSheet
        key={settingsKey}
        open
        onOpenChange={(open) => {
          if (!open) setSettingsTarget((current) => current === settingsKey ? null : current);
        }}
        agentId={agent.id}
        spaceId={agent.spaceId}
        onFollowUpModeChange={setFollowUpMode}
        onAgentUpdated={(patch) => {
          setAgents((prev) => prev.map((item) =>
            item.id === agent.id && item.spaceId === agent.spaceId ? { ...item, ...patch } : item,
          ));
          if (botTab) setBotInboxRefreshNonce((n) => n + 1);
        }}
        onAgentDeleted={botTab ? undefined : (deletedId) => {
          setAgents((prev) => prev.filter((a) => a.id !== deletedId));
          setAgentId((current) => current === deletedId
            ? agents.find((a) => a.id !== deletedId && a.spaceId === agent.spaceId)?.id ?? null
            : current);
        }}
      />}
    </div>
  );
}
