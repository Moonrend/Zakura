export type DefaultChatMode = "agent" | "bot";

export const DEFAULT_CHAT_MODE_KEY = "zakura_default_chat_mode";
const LEGACY_CHAT_MODE_KEY = "zakura_chat_mode";
const BOT_SPACE_KEY = "zakura_chat_bot_space";
const BOT_AGENT_KEY = "zakura_chat_bot_agent";

export function normalizeDefaultChatMode(raw: unknown): DefaultChatMode | null {
  if (raw === "bot") return "bot";
  if (raw === "agent") return "agent";
  return null;
}

function readServerDefaultMode(
  serverSteps?: Record<string, unknown> | string | null,
): DefaultChatMode | null {
  if (!serverSteps) return null;
  if (typeof serverSteps === "string") {
    try {
      const parsed = JSON.parse(serverSteps) as Record<string, unknown>;
      return normalizeDefaultChatMode(parsed?.defaultChatMode);
    } catch {
      return null;
    }
  }
  return normalizeDefaultChatMode(serverSteps.defaultChatMode);
}

/**
 * 读取显式保存过的默认对话模式（Agent / Bot）。
 * - 优先取当前浏览器的显式偏好 `zakura_default_chat_mode`；
 * - 若本机尚未设置但服务端 `onboardingSteps.defaultChatMode` 已记录，则自动回填到本机并返回；
 * - 若均未显式设置过，返回 `null`（让旧用户继续沿用最近一次打开的标签页行为）。
 */
export function resolveStoredDefaultChatMode(
  serverSteps?: Record<string, unknown> | string | null,
): DefaultChatMode | null {
  const fromServer = readServerDefaultMode(serverSteps);
  if (typeof window === "undefined") {
    return fromServer;
  }
  try {
    const local = normalizeDefaultChatMode(
      window.localStorage.getItem(DEFAULT_CHAT_MODE_KEY),
    );
    if (local) return local;
    if (fromServer) {
      window.localStorage.setItem(DEFAULT_CHAT_MODE_KEY, fromServer);
      return fromServer;
    }
  } catch {
    return fromServer;
  }
  return null;
}

/**
 * 读取生效的默认对话模式（兜底为 `"agent"`）。
 */
export function readDefaultChatMode(
  serverSteps?: Record<string, unknown> | string | null,
): DefaultChatMode {
  return resolveStoredDefaultChatMode(serverSteps) ?? "agent";
}

/**
 * 持久化默认对话模式，并同步最近会话模式键以便下次打开跟随。
 */
export function writeDefaultChatMode(
  mode: DefaultChatMode,
  options?: { spaceId?: string | null; agentId?: string | null },
): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(DEFAULT_CHAT_MODE_KEY, mode);
    window.localStorage.setItem(LEGACY_CHAT_MODE_KEY, mode);
    if (mode === "bot") {
      if (options?.spaceId) {
        window.localStorage.setItem(BOT_SPACE_KEY, options.spaceId);
      }
      if (options?.agentId) {
        window.localStorage.setItem(BOT_AGENT_KEY, options.agentId);
      }
    }
  } catch {
    /* ignore quota / privacy errors */
  }
}

/**
 * 根据用户默认模式生成打开应用或完成引导时的目标对话地址。
 */
export function defaultChatHref(
  serverSteps?: Record<string, unknown> | string | null,
  options?: {
    mode?: DefaultChatMode | null;
    spaceId?: string | null;
    agentId?: string | null;
    prompt?: string | null;
  },
): string {
  const mode =
    normalizeDefaultChatMode(options?.mode) ?? readDefaultChatMode(serverSteps);

  if (mode === "bot") {
    const params = new URLSearchParams({ mode: "bot" });
    if (options?.spaceId) params.set("space", options.spaceId);
    if (options?.agentId) params.set("agent", options.agentId);
    return `/chat?${params.toString()}`;
  }

  const params = new URLSearchParams();
  if (options?.agentId) params.set("agent", options.agentId);
  if (options?.prompt?.trim()) params.set("prompt", options.prompt.trim());
  const qs = params.toString();
  return qs ? `/chat?${qs}` : "/chat";
}
