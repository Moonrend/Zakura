"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { acpStandby } from "@/lib/acp";
import {
  normalizeAcpOptionList,
  parseAcpAuthStatus,
  parseAcpSpeed,
  type AcpAuthStatus,
  type AcpSpeed,
} from "./chat-helpers";

/**
 * The options an ACP executor would start with (GET …/acp/options, which never
 * starts an adapter), so model, reasoning, speed and mode show as soon as the
 * executor is picked. Only static options are cached across selections. A
 * standby or live session may disconnect or recover between two selections.
 */

type OptionList = { currentId?: string; available: Array<{ id: string; name: string }>; configId?: string };
export type AcpDraftOptions = {
  /** From the Space's standby (POST …/acp/standby): its state, sign-in and start error. */
  standby?: {
    state: "ready" | "starting" | "unavailable";
    reason?: string;
    authStatus?: AcpAuthStatus;
    canManage?: boolean;
  };
  models?: OptionList;
  reasoning?: { current?: string; available: Array<{ id: string; name: string }>; configId?: string };
  speed?: AcpSpeed;
  modes?: { currentId?: string; available: Array<{ id: string; name: string }> };
};

const cache = new Map<string, Promise<AcpDraftOptions | null>>();

/**
 * The standby answers with the options and sign-in state at once; without a
 * standby endpoint (404) the read-only options endpoint is the fallback.
 */
async function loadDraftOptions(agentId: string, profileId: string, project: string | null, sessionId: string | null): Promise<AcpDraftOptions | null> {
  const standby = sessionId ? undefined : await acpStandby(agentId, project).catch(() => undefined);
  // state "none": no standby for this executor; the options endpoint answers.
  if (standby && standby.state !== "none" && standby.profileId === profileId) {
    const options = parseAcpDraftOptions(standby);
    const state = standby.state === "ready" || standby.state === "unavailable" ? standby.state : "starting";
    return {
      ...(options ?? {}),
      standby: {
        state,
        ...(standby.reason ? { reason: standby.reason } : {}),
        ...(standby.authStatus !== undefined ? { authStatus: parseAcpAuthStatus(standby.authStatus) } : {}),
        ...(typeof standby.canManage === "boolean" ? { canManage: standby.canManage } : {}),
      },
    };
  }
  const params = new URLSearchParams({ profileId, ...(sessionId ? { sessionId } : project ? { project } : {}) });
  return api(`/api/agents/${encodeURIComponent(agentId)}/acp/options?${params}`, { cacheTtlMs: false, timeoutMs: 8000 })
    .then(parseAcpDraftOptions);
}
const resolved = new Map<string, AcpDraftOptions | null>();

function list(raw: unknown): OptionList | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const v = raw as { currentId?: unknown; current?: unknown; available?: unknown; configId?: unknown };
  const available = normalizeAcpOptionList(v.available);
  if (!available.length) return undefined;
  return {
    available,
    ...(typeof v.currentId === "string" ? { currentId: v.currentId } : typeof v.current === "string" ? { currentId: v.current } : {}),
    ...(typeof v.configId === "string" ? { configId: v.configId } : {}),
  };
}

export function parseAcpDraftOptions(raw: unknown): AcpDraftOptions | null {
  if (!raw || typeof raw !== "object") return null;
  const v = raw as Record<string, unknown>;
  const models = list(v.models);
  const reasoningList = list(v.reasoning);
  const modes = list(v.modes);
  const speed = parseAcpSpeed(v.speed);
  const out: AcpDraftOptions = {
    ...(models ? { models } : {}),
    ...(reasoningList ? { reasoning: { current: reasoningList.currentId, available: reasoningList.available, configId: reasoningList.configId } } : {}),
    ...(speed ? { speed } : {}),
    ...(modes ? { modes: { currentId: modes.currentId, available: modes.available } } : {}),
  };
  return Object.keys(out).length ? out : null;
}

export function useAcpDraftOptions({
  agentId,
  profileId,
  project,
  sessionId = null,
  enabled,
}: {
  agentId: string | null;
  profileId: string | null;
  project: string | null;
  sessionId?: string | null;
  enabled: boolean;
}): AcpDraftOptions | null | undefined {
  const key = enabled && agentId && profileId ? JSON.stringify([agentId, profileId, project, sessionId]) : "";
  const [value, setValue] = useState<{ key: string; options: AcpDraftOptions | null } | null>(null);
  useEffect(() => {
    if (!key || !agentId || !profileId || resolved.has(key)) {
      setValue(null);
      return;
    }
    setValue(null);
    let promise = cache.get(key);
    if (!promise) {
      promise = loadDraftOptions(agentId, profileId, project, sessionId)
        .catch(() => {
          cache.delete(key); // a failed read may be retried on a later pick
          return null;
        });
      cache.set(key, promise);
    }
    let alive = true;
    void promise.then((options) => {
      if (cache.get(key) === promise) {
        if (sessionId || options?.standby) cache.delete(key);
        else resolved.set(key, options);
      }
      if (alive) setValue({ key, options });
    });
    return () => {
      alive = false;
    };
  }, [key, agentId, profileId, project, sessionId]);
  // undefined means the standby check is pending. A completed check with no options is null.
  return !key ? null : value?.key === key ? value.options : resolved.get(key);
}
