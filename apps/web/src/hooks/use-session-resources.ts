"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { updateCloudSession } from "@/lib/cloud-agent";
import {
  announceComputerSelection,
  COMPUTER_SELECTION_EVENT,
  computerErrorMessage,
  sessionNotice,
  type ComputerSelectionDetail,
  type SessionModelRef,
  type SessionNotice,
  type SessionNoticeAction,
  type SessionResources,
} from "@/lib/session-resources";

// The last answer per conversation, so switching back shows the bar at once
// instead of making it appear late (DESIGN.md: start from last known data).
const resourceCache = new Map<string, SessionResources>();
const dismissedNotices = new Set<string>();

export type UseSessionResourcesOptions = {
  agentId: string | null | undefined;
  sessionId: string | null | undefined;
  /** False for conversations without server resources (bot tabs, drafts). */
  enabled?: boolean;
  /** Bump to re-check, e.g. after a run ends or a computer.* session event. */
  refreshKey?: unknown;
  /** Called after the conversation's own model choice was cleared on the server. */
  onModelReset?: (fallback: SessionModelRef) => void;
  /** Opens the existing computer selector. */
  onChooseComputer?: () => void;
  /** Opens the existing model picker. */
  onChooseModel?: () => void;
  /** Opens model configuration. */
  onConfigureModels?: () => void;
};

export type UseSessionResources = {
  notice: SessionNotice | null;
  busy: boolean;
  /** Chinese sentence for a failed primary action, shown under the bar. */
  error: string;
  run: (action: SessionNoticeAction) => Promise<void>;
  dismiss: () => void;
  refresh: () => void;
};

export function useSessionResources({
  agentId,
  sessionId,
  enabled = true,
  refreshKey,
  onModelReset,
  onChooseComputer,
  onChooseModel,
  onConfigureModels,
}: UseSessionResourcesOptions): UseSessionResources {
  const key = agentId && sessionId && enabled ? `${agentId}/${sessionId}` : "";
  const [resources, setResources] = useState<SessionResources | null>(() => (key ? resourceCache.get(key) ?? null : null));
  const [dismissed, setDismissed] = useState(() => new Set(dismissedNotices));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);
  const generation = useRef(0);
  const callbacks = useRef({ onModelReset, onChooseComputer, onChooseModel, onConfigureModels });
  callbacks.current = { onModelReset, onChooseComputer, onChooseModel, onConfigureModels };

  const base = agentId && sessionId ? `/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(sessionId)}` : "";
  const refresh = useCallback(() => setTick(n => n + 1), []);

  useEffect(() => {
    setResources(key ? resourceCache.get(key) ?? null : null);
    setError("");
  }, [key]);

  useEffect(() => {
    if (!key || !base) return;
    const current = ++generation.current;
    api<SessionResources>(`${base}/resources`, { cacheTtlMs: false })
      .then(next => {
        if (current !== generation.current) return;
        resourceCache.set(key, next);
        setResources(next);
      })
      // A failed check keeps the last answer: the bar is advice, and the send
      // path still reports a real failure.
      .catch(() => undefined);
    return () => { generation.current++; };
  }, [key, base, refreshKey, tick]);

  // Re-check when the tab returns and whenever the selector changes this
  // conversation's computer.
  useEffect(() => {
    if (!key || typeof window === "undefined") return;
    const onFocus = () => refresh();
    const onSelection = (event: Event) => {
      const detail = (event as CustomEvent<ComputerSelectionDetail>).detail;
      if (detail && detail.agentId === agentId && detail.sessionId === sessionId) refresh();
    };
    window.addEventListener("focus", onFocus);
    window.addEventListener(COMPUTER_SELECTION_EVENT, onSelection);
    return () => {
      window.removeEventListener("focus", onFocus);
      window.removeEventListener(COMPUTER_SELECTION_EVENT, onSelection);
    };
  }, [key, agentId, sessionId, refresh]);

  const notice = sessionId ? sessionNotice(sessionId, resources, dismissed) : null;

  const hide = useCallback((noticeKey: string) => {
    dismissedNotices.add(noticeKey);
    setDismissed(new Set(dismissedNotices));
  }, []);

  const run = useCallback(async (action: SessionNoticeAction) => {
    if (!agentId || !sessionId || !base) return;
    switch (action.kind) {
      case "choose-computer":
        callbacks.current.onChooseComputer?.();
        return;
      case "choose-model":
        callbacks.current.onChooseModel?.();
        return;
      case "configure-models":
        callbacks.current.onConfigureModels?.();
        return;
    }
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      if (action.kind === "use-workspace") {
        await api(`${base}/computer`, { method: "PUT", json: { computerId: null } });
        announceComputerSelection({ agentId, sessionId, computerId: null });
      } else if (action.kind === "acknowledge-computer") {
        await api(`${base}/resources/acknowledge`, { method: "POST", json: { kind: "computer" } });
      } else if (action.kind === "reset-model") {
        await updateCloudSession(agentId, sessionId, { model: null, modelRouteId: null });
        callbacks.current.onModelReset?.(action.fallback);
      }
      if (notice) hide(notice.key);
      refresh();
    } catch (e) {
      setError(action.kind === "reset-model" ? "切换模型失败，请重试" : computerErrorMessage(e, "切换失败，请重试"));
    } finally {
      setBusy(false);
    }
  }, [agentId, sessionId, base, busy, notice, hide, refresh]);

  const dismiss = useCallback(() => {
    if (!notice) return;
    hide(notice.key);
    // A deletion the server already handled is answered for every client.
    if (notice.primary.action.kind === "acknowledge-computer" && base) {
      void api(`${base}/resources/acknowledge`, { method: "POST", json: { kind: "computer" } }).catch(() => undefined);
    }
  }, [notice, hide, base]);

  return { notice, busy, error, run, dismiss, refresh };
}
