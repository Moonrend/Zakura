"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import {
  normalizeAcpOptionList,
  parseAcpSpeed,
  type AcpSpeed,
} from "./chat-helpers";

/**
 * The options an ACP executor would start with (GET …/acp/options, which never
 * starts an adapter), so model, reasoning, speed and mode show as soon as the
 * executor is picked. Cached per Agent, profile and project for the page
 * session: switching back and forth never refetches.
 */

type OptionList = { currentId?: string; available: Array<{ id: string; name: string }>; configId?: string };
export type AcpDraftOptions = {
  models?: OptionList;
  reasoning?: { current?: string; available: Array<{ id: string; name: string }>; configId?: string };
  speed?: AcpSpeed;
  modes?: { currentId?: string; available: Array<{ id: string; name: string }> };
};

const cache = new Map<string, Promise<AcpDraftOptions | null>>();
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
  enabled,
}: {
  agentId: string | null;
  profileId: string | null;
  project: string | null;
  enabled: boolean;
}): AcpDraftOptions | null {
  const key = enabled && agentId && profileId ? `${agentId}\u0000${profileId}\u0000${project ?? ""}` : "";
  const [value, setValue] = useState<{ key: string; options: AcpDraftOptions | null }>(() => ({ key, options: (key && resolved.get(key)) || null }));
  useEffect(() => {
    if (!key || !agentId || !profileId) return;
    if (resolved.has(key)) {
      setValue({ key, options: resolved.get(key) ?? null });
      return;
    }
    let promise = cache.get(key);
    if (!promise) {
      const params = new URLSearchParams({ profileId, ...(project ? { project } : {}) });
      promise = api(`/api/agents/${encodeURIComponent(agentId)}/acp/options?${params}`, { cacheTtlMs: false, timeoutMs: 8000 })
        .then(parseAcpDraftOptions)
        .catch(() => {
          cache.delete(key); // a failed read may be retried on a later pick
          return null;
        });
      cache.set(key, promise);
    }
    let alive = true;
    void promise.then((options) => {
      if (cache.get(key) === promise) resolved.set(key, options);
      if (alive) setValue({ key, options });
    });
    return () => {
      alive = false;
    };
  }, [key, agentId, profileId, project]);
  return value.key === key ? value.options : (key && resolved.get(key)) || null;
}
