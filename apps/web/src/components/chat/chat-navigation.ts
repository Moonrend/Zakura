"use client";

import { createContext, useContext } from "react";

/**
 * Opens another conversation inside the chat (in-app, with a history entry so
 * the back button returns). Links that use it are still real anchors: modified
 * and middle clicks go to the browser.
 */
export const OpenConversationContext = createContext<((agentId: string, sessionId: string) => void) | null>(null);

export function useOpenConversation() {
  return useContext(OpenConversationContext);
}
