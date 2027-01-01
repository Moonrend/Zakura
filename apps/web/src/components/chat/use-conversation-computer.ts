"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { COMPUTER_SELECTION_EVENT, type ComputerAccess, type ComputerSelectionDetail } from "@/lib/session-resources";

/**
 * Files, desktop and terminal share the conversation or draft selection.
 * The server resolves the default computer and checks the member's access.
 */

export type ConversationComputer =
  | { kind: "loading" }
  | { kind: "none" }
  | {
      kind: "server";
      computerId: string;
      name: string;
      /** running | starting | stopped | error | ready/idle (never started) | "" unknown */
      status: string;
      lastError: string | null;
      access: ComputerAccess;
    }
  | { kind: "remote"; computerId: string; name: string; provider: string; access: ComputerAccess };

export function useConversationComputer({
  agentId,
  sessionId,
  spaceId,
  draftComputerId,
  enabled,
}: {
  agentId: string | null;
  sessionId: string | null;
  spaceId: string | null;
  draftComputerId: string;
  /** False where no computer applies (Bot mode, gateway sessions). */
  enabled: boolean;
}) {
  const key = enabled && agentId && spaceId ? JSON.stringify([spaceId, agentId, sessionId, draftComputerId]) : "";
  const [value, setValue] = useState<{ key: string; computer: ConversationComputer }>(() => ({
    key,
    computer: { kind: key ? "loading" : "none" },
  }));
  const [tick, setTick] = useState(0);
  const refresh = useCallback(() => setTick((n) => n + 1), []);
  const generation = useRef(0);

  useEffect(() => {
    if (!key || !agentId || !spaceId) {
      setValue({ key, computer: { kind: "none" } });
      return;
    }
    const current = ++generation.current;
    const controller = new AbortController();
    const query = sessionId ? `?session=${encodeURIComponent(sessionId)}`
      : draftComputerId ? `?computerId=${encodeURIComponent(draftComputerId)}` : "";
    void api<ComputerAccess>(`/api/agents/${encodeURIComponent(agentId)}/cloud/computer-access${query}`, {
      method: !sessionId && draftComputerId ? "POST" : "GET", cacheTtlMs: false, signal: controller.signal,
    })
      .then((access) => {
        let computer: ConversationComputer;
        // What can be opened is the server's answer (access.can*); a workspace
        // without a desktop still has its terminal, so it stays a computer here.
        if (!access.server) {
          computer = { kind: "remote", computerId: access.computerId, name: access.computerName || "所选电脑", provider: access.provider, access };
        } else {
          computer = {
            kind: "server",
            computerId: access.computerId,
            name: access.computerName || "工作区",
            status: access.workspace?.status ?? "",
            lastError: access.workspace?.lastError ?? null,
            access,
          };
        }
        return computer;
      })
      .catch((): ConversationComputer => ({ kind: "none" }))
      .then((computer) => {
        if (current !== generation.current) return;
        setValue({ key, computer });
      });
    return () => {
      generation.current++;
      controller.abort();
    };
  }, [key, agentId, sessionId, spaceId, draftComputerId, tick]);

  // The selector or the resource notice changed this conversation's computer.
  useEffect(() => {
    if (!key) return;
    const onSelection = (event: Event) => {
      const detail = (event as CustomEvent<ComputerSelectionDetail>).detail;
      if (!detail || detail.agentId !== agentId || detail.sessionId !== sessionId) return;
      generation.current++;
      setValue((prev) => {
        const current = prev.computer;
        if (prev.key === key && (current.kind === "server" || current.kind === "remote") &&
          current.computerId === (detail.computerId ?? current.access.serverComputerId)) return prev;
        return { key, computer: { kind: "loading" } };
      });
      refresh();
    };
    window.addEventListener(COMPUTER_SELECTION_EVENT, onSelection);
    return () => window.removeEventListener(COMPUTER_SELECTION_EVENT, onSelection);
  }, [key, agentId, sessionId, refresh]);

  // A conversation's computer never shows another conversation's answer, even for one frame.
  const computer: ConversationComputer = value.key === key
    ? value.computer
    : { kind: key ? "loading" : "none" };
  return { computer, refresh };
}
