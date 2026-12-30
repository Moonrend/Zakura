import type {
  AcpAgentConfig,
  AcpPublicProfile,
  AcpRuntimeStatus,
} from "@zakura/shared";
import { api } from "@/lib/api";
import { ACP_AUTH_REQUEST_TIMEOUT_MS, ACP_ACCOUNT_TIMEOUT_MS } from "@/lib/acp-auth-errors";

export type AcpConfigResponse = {
  config: AcpAgentConfig;
  profiles: AcpPublicProfile[];
  /** configJson 解析失败时服务端透出的原因;保存一次即可修复为合法 JSON */
  configError?: string;
};

export type AcpSettingsTarget = string | { spaceId: string };

function acpSettingsPath(target: AcpSettingsTarget): string {
  return typeof target === "string"
    ? `/api/agents/${target}/acp`
    : `/api/spaces/${target.spaceId}/acp`;
}

export async function fetchAcpConfig(agentId: AcpSettingsTarget) {
  return api<AcpConfigResponse>(`${acpSettingsPath(agentId)}/config`, { cacheTtlMs: false, timeoutMs: 12000 });
}

export async function saveAcpConfig(agentId: AcpSettingsTarget, config: AcpAgentConfig) {
  return api<AcpConfigResponse>(`${acpSettingsPath(agentId)}/config`, {
    method: "PUT",
    json: config,
  });
}

export type AcpAgentChangeRecord = {
  kind: "agent";
  agentId: string;
  sessionId: string;
  userId: string;
  at: string;
};

/** What Zakura records about ACP agents an Agent created or changed (acp_agents tool). */
export type AcpAgentMeta = {
  createdBy?: AcpAgentChangeRecord;
  updatedBy?: AcpAgentChangeRecord;
  description?: string;
};

/**
 * Subscription logins (ChatGPT for Codex, a Claude account, …) belong to the
 * Space: one login per Space and agent, shared by every member.
 */
export type AcpAccountStatus = {
  state: "authenticated" | "unauthenticated" | "unknown";
  accountLabel?: string;
  /** Whether the caller may log in, log out or adopt a login. */
  canManage: boolean;
  /** The caller has a personal login that can be moved to the Space. */
  personalLoginAvailable: boolean;
};

function acpAccountPath(spaceId: string, profileId: string) {
  return `${acpSettingsPath({ spaceId })}/agents/${encodeURIComponent(profileId)}/account`;
}

export async function fetchAcpAccountStatus(spaceId: string, profileId: string, signal?: AbortSignal): Promise<AcpAccountStatus> {
  const raw = await api<Partial<AcpAccountStatus>>(acpAccountPath(spaceId, profileId), { cacheTtlMs: false, timeoutMs: 15_000, signal });
  const state = raw.state === "authenticated" || raw.state === "unauthenticated" ? raw.state : "unknown";
  return {
    state,
    accountLabel: typeof raw.accountLabel === "string" && raw.accountLabel.trim() ? raw.accountLabel.trim() : undefined,
    canManage: raw.canManage === true,
    personalLoginAvailable: raw.personalLoginAvailable === true,
  };
}

/** Signs the Space out of this agent's subscription; everyone loses access until a manager signs in again. */
export async function logoutAcpAccount(spaceId: string, profileId: string) {
  return api<{ ok: boolean; state: "unauthenticated" }>(`${acpAccountPath(spaceId, profileId)}/logout`, { method: "POST", timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS });
}

/** Moves the caller's personal login to the Space. `replace` overwrites an existing Space login. */
export async function adoptMyAcpLogin(spaceId: string, profileId: string, replace = false) {
  return api<{ ok: boolean; state: "authenticated" }>(`${acpAccountPath(spaceId, profileId)}/adopt-mine`, {
    method: "POST",
    json: replace ? { replace: true } : {},
    timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS,
  });
}

export async function fetchAcpAgentMeta(spaceId: string): Promise<Record<string, AcpAgentMeta>> {
  const result = await api<{ agents: Record<string, AcpAgentMeta> | null }>(
    `${acpSettingsPath({ spaceId })}/agent-meta`,
    { cacheTtlMs: false },
  );
  return result.agents ?? {};
}

export async function addAcpInstance(spaceId: string, adapter: string, mode: "api_key" | "oauth" | "self", routed: boolean, pinnedVersion?: string, displayName?: string) {
  const id = `${adapter}.p-${crypto.randomUUID().replaceAll("-", "").slice(0, 16)}`;
  // Only write the new entry. In particular, never copy the credentials or
  // login directory of a previously installed instance of this adapter.
  await api(`${acpSettingsPath({ spaceId })}/agents/${encodeURIComponent(id)}`, {
    method: "PUT",
    json: {
      enabled: true, setupMode: mode, modelProvider: routed ? "zakura" : "native", managed: {}, pinnedVersion,
      ...(displayName?.trim() ? { displayName: displayName.trim() } : {}),
    },
  });
  return id;
}

export async function setAcpMode(agentId: string, sessionId: string, modeId: string) {
  return api<AcpRuntimeStatus>(`/api/agents/${agentId}/sessions/${sessionId}/acp-runtime/mode`, {
    timeoutMs: 40000, // allow the 35s server deadline to return its outcome
    method: "PATCH",
    json: { modeId },
  });
}

export async function setAcpModel(agentId: string, sessionId: string, modelId: string) {
  return api<AcpRuntimeStatus>(`/api/agents/${agentId}/sessions/${sessionId}/acp-runtime/model`, {
    timeoutMs: 40000,
    method: "PATCH",
    json: { modelId },
  });
}

export async function setAcpConfigOption(
  agentId: string,
  sessionId: string,
  configId: string,
  value: string | boolean,
) {
  return api<AcpRuntimeStatus>(`/api/agents/${agentId}/sessions/${sessionId}/acp-runtime/config`, {
    timeoutMs: 40000,
    method: "PATCH",
    json: { configId, value },
  });
}

export async function fetchAcpRuntime(agentId: string, sessionId: string, signal?: AbortSignal) {
  return api<AcpRuntimeStatus>(`/api/agents/${agentId}/sessions/${sessionId}/acp-runtime`, {
    cacheTtlMs: false, timeoutMs: 8000, signal,
  });
}

export async function reconnectAcpRuntime(agentId: string, sessionId: string) {
  return api<AcpRuntimeStatus>(`/api/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/acp-runtime/reconnect`, {
    timeoutMs: 55_000, // server bounds the reconnect request at 45 s
    method: "POST",
  });
}

export async function closeAcpRuntime(agentId: string, sessionId: string) {
  return api<AcpRuntimeStatus>(`/api/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/acp-runtime/close`, {
    timeoutMs: 30000,
    method: "POST",
  });
}

/**
 * Creates the conversation for an ACP runtime. A `requestId` makes it safe to
 * resend: the same id (same user, agent and profile, within 10 minutes)
 * returns the same session instead of a second one.
 */
export async function prepareAcpDraft(agentId: string, profileId: string, project?: string | null, requestId?: string) {
  return api<{
    session: import("./cloud-agent").CloudSession;
    runtime: AcpRuntimeStatus;
    /** The Space's standby was adopted: runtime is its ready snapshot. */
    adopted?: boolean;
  }>(`/api/agents/${agentId}/acp/draft`, {
    timeoutMs: 30000,
    method: "POST",
    json: { profileId, ...(project !== undefined ? { project } : {}), ...(requestId ? { requestId } : {}) },
  });
}

export async function resolveAcpPermission(
  agentId: string,
  sessionId: string,
  body: { requestId: string; optionId?: string; cancelled?: boolean },
) {
  return api(`/api/agents/${agentId}/sessions/${sessionId}/acp/permission`, {
    method: "POST",
    json: body,
  });
}

export async function resolveAcpElicitation(
  agentId: string,
  sessionId: string,
  body: { requestId: string; cancelled?: boolean; content?: unknown },
) {
  return api(`/api/agents/${agentId}/sessions/${sessionId}/acp/elicitation`, {
    method: "POST",
    json: body,
  });
}

/** Releases an issued-but-unattached terminal auth ticket so its lock does not wait out the TTL. */
export async function cancelAcpTerminalTicket(ticketPath: string, ticket: string) {
  return api<{ released: boolean }>(`${ticketPath}/cancel`, {
    method: "POST",
    json: { ticket },
    timeoutMs: 10_000,
  });
}

export type AcpDeviceAttempt = {
  attemptId: string;
  status: "pending" | "success" | "error" | "unknown";
  code?: string;
  userCode?: string;
  verificationUri?: string;
  expiresAt: string;
  nextPollAt?: string;
  interval: number;
  error?: string;
};

function acpSessionPath(agentId: string, sessionId: string) {
  return `/api/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/acp`;
}

export function startAcpLogin(agentId: string, sessionId: string, methodId: string, signal: AbortSignal) {
  return api<AcpDeviceAttempt>(`${acpSessionPath(agentId, sessionId)}/login/start`, {
    method: "POST", json: { methodId }, signal, timeoutMs: 10_000,
  });
}

export function readAcpLogin(agentId: string, sessionId: string, attemptId: string, action: "poll" | "cancel", signal: AbortSignal) {
  return api<AcpDeviceAttempt>(`${acpSessionPath(agentId, sessionId)}/login/${action}`, {
    method: "POST", json: { attemptId }, signal, timeoutMs: 10_000,
  });
}

export function checkAcpAccount(agentId: string, sessionId: string, refresh: boolean, signal: AbortSignal) {
  return api<{ signedIn: boolean | null; runtime: AcpRuntimeStatus }>(
    `${acpSessionPath(agentId, sessionId)}/account${refresh ? "?refresh=1" : ""}`,
    { method: "POST", signal, timeoutMs: ACP_ACCOUNT_TIMEOUT_MS },
  );
}

export async function fetchAcpDeviceLogin(
  agentId: AcpSettingsTarget,
  profileId: string,
  signal?: AbortSignal,
): Promise<AcpDeviceAttempt | null> {
  const result = await api<{ device: AcpDeviceAttempt | null }>(
    `${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/oauth/device`,
    { cacheTtlMs: false, signal, timeoutMs: 90_000 },
  );
  return result.device ?? null;
}

export async function startAcpDeviceLogin(
  agentId: AcpSettingsTarget,
  profileId: string,
  signal?: AbortSignal,
  reauthorize = false,
): Promise<AcpDeviceAttempt> {
  const result = await api<{ device: AcpDeviceAttempt }>(
    `${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/oauth/device/start${reauthorize ? "?reauthorize=1" : ""}`,
    { method: "POST", signal, timeoutMs: ACP_ACCOUNT_TIMEOUT_MS },
  );
  return result.device;
}

export async function pollAcpDeviceLogin(
  agentId: AcpSettingsTarget,
  profileId: string,
  attemptId: string,
  signal?: AbortSignal,
): Promise<AcpDeviceAttempt> {
  const result = await api<{ device: AcpDeviceAttempt }>(
    `${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/oauth/device/poll`,
    // The server bounds one poll at 75 s and keeps going if this request is dropped.
    { method: "POST", json: { attemptId }, signal, timeoutMs: 90_000 },
  );
  return result.device;
}

export async function cancelAcpDeviceLogin(
  agentId: AcpSettingsTarget,
  profileId: string,
  attemptId: string,
  signal?: AbortSignal,
): Promise<{ cancelled: boolean; device: AcpDeviceAttempt }> {
  return api(`${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/oauth/device/cancel`, {
    method: "POST",
    json: { attemptId },
    signal,
    timeoutMs: ACP_AUTH_REQUEST_TIMEOUT_MS,
  });
}

export type AcpAuthRecovery = {
  authentication: {
    kind: string;
    /** Authentication lease expiry, in Unix milliseconds. */
    expiresAt: number;
    nodeId: string;
    computerId: string;
  } | null;
  recoveryToken?: string;
};

export async function fetchAcpAuthRecovery(
  spaceId: string,
  profileId: string,
  signal?: AbortSignal,
): Promise<AcpAuthRecovery> {
  return api(`/api/spaces/${encodeURIComponent(spaceId)}/acp/agents/${encodeURIComponent(profileId)}/auth-recovery`, {
    cacheTtlMs: false,
    signal,
  });
}

export async function acknowledgeAcpAuthRecovery(
  spaceId: string,
  profileId: string,
  recoveryToken: string,
  signal?: AbortSignal,
): Promise<{ reconciled: boolean }> {
  return api(`/api/spaces/${encodeURIComponent(spaceId)}/acp/agents/${encodeURIComponent(profileId)}/auth-recovery/acknowledge`, {
    method: "POST",
    json: { recoveryToken, operationQuiesced: true },
    signal,
  });
}

export async function probeAcpAdapter(
  agentId: AcpSettingsTarget,
  profileId: string,
): Promise<{ installed: boolean; command: string; output: string }> {
  return api(`${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/probe`, {
    method: "POST",
  });
}

export async function installAcpAdapter(
  agentId: AcpSettingsTarget,
  profileId: string,
  opts?: { version?: string; update?: boolean; rebuild?: boolean },
): Promise<{ ok: boolean; accepted: boolean; install: AcpAdapterInstallProgress }> {
  const params = new URLSearchParams();
  if (opts?.version) params.set("version", opts.version);
  if (opts?.update) params.set("update", "true");
  if (opts?.rebuild) params.set("rebuild", "true");
  const query = params.toString();
  return api(`${acpSettingsPath(agentId)}/agents/${encodeURIComponent(profileId)}/install${query ? `?${query}` : ""}`, {
    method: "POST",
  });
}

export type AcpAdapterInstallProgress = {
  profileId: string;
  registryId?: string;
  image?: string;
  state: "queued" | "pulling" | "completed" | "failed";
  percent: number | null;
  downloadedBytes: number;
  totalBytes: number;
  message: string;
  startedAt: string;
  updatedAt: string;
  finishedAt?: string;
  output?: string;
  error?: string;
};

export async function fetchAcpAdapterInstalls(
  agentId: AcpSettingsTarget,
): Promise<AcpAdapterInstallProgress[]> {
  const result = await api<{ installs: AcpAdapterInstallProgress[] }>(
    `${acpSettingsPath(agentId)}/installs`,
    { cacheTtlMs: false },
  );
  return result.installs;
}

export type AcpAdapterStatus = {
  id: string;
  /** Profile id this adapter backs; differs from `id` for 12 of 42 agents. */
  profileId?: string;
  installed: string[];
  latest: string | null;
  updateAvailable: boolean;
  diskKb: Record<string, number>;
  /** Container adapters ship as prebuilt images and are never installed. */
  source: "workspace" | "container";
  image?: string;
  /**
   * Whether the image is actually present on the machine that runs it.
   * `undefined` means unknown (remote runner / probe failed) — never treat
   * unknown as ready.
   */
  imageReady?: boolean;
  /**
   * Registry version this agent explicitly adopted. Absent means the adapter
   * runs the version baked into this build's snapshot.
   */
  pinnedVersion?: string;
  /**
   * Set when update state could not be determined. Lets the UI say "check
   * failed" instead of falsely showing the adapter as up to date.
   */
  checkError?: string;
};

/**
 * Adopt a registry version for a container adapter, or roll back to the
 * snapshot version by passing null.
 */
export async function adoptAcpAdapterVersion(
  agentId: AcpSettingsTarget,
  registryId: string,
  version: string | null,
): Promise<{ id: string; pinnedVersion: string | null; image: string }> {
  return api(`${acpSettingsPath(agentId)}/adapters/${encodeURIComponent(registryId)}/adopt`, {
    method: "POST",
    json: { version: version ?? "" },
  });
}

export async function fetchAcpAdapterStatus(
  agentId: AcpSettingsTarget,
  opts?: { refresh?: boolean },
): Promise<AcpAdapterStatus[]> {
  const res = await api<{ adapters: AcpAdapterStatus[] }>(
    `${acpSettingsPath(agentId)}/adapters${opts?.refresh ? "?refresh=1" : ""}`,
  );
  return res.adapters;
}

/** The Space's preloaded ACP default (one per Space; any member's draft adopts it). */
export type AcpStandby = {
  /** Absent with state "none" (the default is Zakura, or there is none to keep warm). */
  profileId?: string;
  state: "none" | "ready" | "starting" | "unavailable";
  /** Start error code when unavailable (acp-start-errors). */
  reason?: string;
  authStatus?: unknown;
  /** Whether this user may sign the Space's account in or out, when the server says. */
  canManage?: boolean;
  models?: unknown;
  reasoning?: unknown;
  speed?: unknown;
  modes?: unknown;
};

/**
 * Asks the server to keep the Space's default ACP Agent warm for a new
 * conversation (POST …/acp/standby, cheap and idempotent). Returns null when
 * the server has no standby endpoint yet (404).
 */
export async function acpStandby(agentId: string, project?: string | null): Promise<AcpStandby | null> {
  try {
    return await api<AcpStandby>(`/api/agents/${encodeURIComponent(agentId)}/acp/standby`, {
      method: "POST",
      timeoutMs: 10000,
      json: project ? { project } : {},
    });
  } catch (err) {
    if ((err as { status?: unknown } | null)?.status === 404) return null;
    throw err;
  }
}
