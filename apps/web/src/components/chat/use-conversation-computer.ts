"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { COMPUTER_SELECTION_EVENT, type ComputerAccess, type ComputerSelectionDetail } from "@/lib/session-resources";

/**
 * The computer the open conversation runs on, for the side panel's 电脑 and
 * 终端 tabs: the conversation's selected computer, else the Space's server
 * (workspace) computer. One member-readable request answers which computer
 * that is and what this user may do with it (GET …/cloud/computer-access).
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

const cache = new Map<string, ConversationComputer>();

export function useConversationComputer({
  agentId,
  sessionId,
  spaceId,
  enabled,
}: {
  agentId: string | null;
  sessionId: string | null;
  spaceId: string | null;
  /** False where no computer applies (Bot mode, gateway sessions). */
  enabled: boolean;
}) {
  const key = enabled && agentId && spaceId ? `${spaceId}/${agentId}/${sessionId ?? "draft"}` : "";
  const [value, setValue] = useState<{ key: string; computer: ConversationComputer }>(() => ({
    key,
    computer: (key && cache.get(key)) || { kind: key ? "loading" : "none" },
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
    const query = sessionId ? `?session=${encodeURIComponent(sessionId)}` : "";
    void api<ComputerAccess>(`/api/agents/${encodeURIComponent(agentId)}/cloud/computer-access${query}`, { cacheTtlMs: false })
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
        cache.set(key, computer);
        setValue({ key, computer });
      });
    return () => {
      generation.current++;
    };
  }, [key, agentId, sessionId, spaceId, tick]);

  // The selector or the resource notice changed this conversation's computer.
  useEffect(() => {
    if (!key) return;
    const onSelection = (event: Event) => {
      const detail = (event as CustomEvent<ComputerSelectionDetail>).detail;
      if (detail && detail.agentId === agentId && detail.sessionId === sessionId) refresh();
    };
    window.addEventListener(COMPUTER_SELECTION_EVENT, onSelection);
    return () => window.removeEventListener(COMPUTER_SELECTION_EVENT, onSelection);
  }, [key, agentId, sessionId, refresh]);

  // A conversation's computer never shows another conversation's answer, even for one frame.
  const computer: ConversationComputer = value.key === key
    ? value.computer
    : (key && cache.get(key)) || { kind: key ? "loading" : "none" };
  return { computer, refresh };
}
