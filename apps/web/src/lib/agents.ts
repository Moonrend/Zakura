import { api } from "@/lib/api";

export type WorkspaceInfo = {
  status: string;
  dockerId: string | null;
  image?: string | null;
  running?: boolean;
  /** "lite" (shell-only) or "full" (display/browser) */
  profile?: "lite" | "full";
};

export type AgentListItem = {
  avatarUrl?: string | null;
  avatarColor?: string | null;
  avatarShape?: string | null;
  id: string;
  name: string;
  slug: string;
  description?: string;
  /** 所属空间（0062 起 Agent 归入 Space） */
  spaceId?: string;
  spaceName?: string;
  enableComputer: boolean;
  enableMemory: boolean;
  memoryProviderId?: string | null;
  runtimeNodeId?: string | null;
  workspaceKind?: "host" | "container";
  workspaceStatus?: string;
  needsContainer?: boolean;
  /** "shell" (lite image) | "display" (full image) */
  stackMode?: "none" | "shell" | "display";
  config?: Record<string, unknown>;
  workspace?: WorkspaceInfo;
};

export type ProgressEvent = {
  ts: number;
  level: string;
  step: string;
  message: string;
  percent?: number;
};

export type ProgressSnapshot = {
  phase: string;
  percent: number;
  running: boolean;
  done: boolean;
  error: string | null;
  events: ProgressEvent[];
};

export type AgentDetail = AgentListItem & {
  tools: Array<{
    name: string;
    description?: string;
    spaceScoped: boolean;
    providerId?: string;
    inputSchema?: Record<string, unknown>;
    outputSchema?: Record<string, unknown>;
  }>;
  resources?: Array<{
    uri: string;
    name: string;
    description?: string;
    mimeType?: string;
    title?: string;
    providerId?: string;
  }>;
  prompts?: Array<{
    name: string;
    description?: string;
    title?: string;
    arguments?: Array<{ name: string; description?: string; required?: boolean }>;
    providerId?: string;
  }>;
  resourceTemplates?: Array<{
    uriTemplate: string;
    name: string;
    description?: string;
    mimeType?: string;
    title?: string;
    providerId?: string;
  }>;
  desktop?: {
    enabled: boolean;
    novncUrl: string | null;
  };
};

export function statusVariant(s: string) {
  if (s === "running" || s === "ready" || s === "healthy") return "success" as const;
  if (s === "error" || s === "unhealthy") return "danger" as const;
  if (s === "starting" || s === "stopping") return "warn" as const;
  if (s === "idle" || s === "none" || s === "stopped" || s === "removed" || s === "exited") {
    return "secondary" as const;
  }
  return "secondary" as const;
}

export function workspaceStatusLabel(s: string | undefined | null) {
  if (!s || s === "none") return "无容器";
  if (s === "idle") return "未启动";
  if (s === "running") return "运行中";
  if (s === "starting") return "启动中";
  if (s === "stopping") return "停止中";
  if (s === "stopped" || s === "exited" || s === "removed") return "已停止";
  if (s === "error") return "错误";
  return s;
}

export function levelColor(level: string) {
  if (level === "error") return "text-destructive";
  if (level === "ok") return "text-success";
  if (level === "warn") return "text-warning-foreground";
  return "text-muted-foreground";
}

export function needsContainer(a: { enableComputer?: boolean; needsContainer?: boolean }) {
  return a.needsContainer ?? Boolean(a.enableComputer);
}

export function getWorkspaceStatus(a: AgentListItem): string {
  return a.workspace?.status ?? (needsContainer(a) ? "idle" : "none");
}

export async function fetchAgents() {
  return api<AgentListItem[]>("/api/agents");
}

export async function fetchAgent(id: string) {
  return api<AgentDetail>(`/api/agents/${id}`);
}

/**
 * The agent without its MCP inventory. The full read asks every MCP server in
 * the Space for its tools, which can take seconds; profile and settings forms
 * don't need them.
 */
export async function fetchAgentProfile(id: string) {
  return api<AgentListItem>(`/api/agents/${id}?inventory=0`);
}
