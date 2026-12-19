import assert from "node:assert/strict";
import test from "node:test";
import {
  DEFAULT_CHAT_MODE_KEY,
  defaultChatHref,
  readDefaultChatMode,
  resolveStoredDefaultChatMode,
  writeDefaultChatMode,
} from "@/lib/default-chat-mode";

function withMockWindow(fn: (store: Map<string, string>) => void) {
  const prevWindow = (globalThis as { window?: unknown }).window;
  const store = new Map<string, string>();
  const localStorage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, String(value));
    },
    removeItem: (key: string) => {
      store.delete(key);
    },
  };
  (globalThis as { window?: unknown }).window = { localStorage };
  try {
    fn(store);
  } finally {
    if (prevWindow === undefined) {
      delete (globalThis as { window?: unknown }).window;
    } else {
      (globalThis as { window?: unknown }).window = prevWindow;
    }
  }
}

test("defaultChatMode hydrates from server onboardingSteps and persists locally", () => {
  withMockWindow((store) => {
    assert.equal(resolveStoredDefaultChatMode(null), null);
    assert.equal(readDefaultChatMode(null), "agent");

    // Hydrates from object onboardingSteps (e.g. /api/me)
    assert.equal(
      resolveStoredDefaultChatMode({ defaultChatMode: "bot" }),
      "bot",
    );
    assert.equal(store.get(DEFAULT_CHAT_MODE_KEY), "bot");

    // Also supports JSON string onboardingSteps (e.g. /api/tenant/current)
    store.clear();
    assert.equal(
      readDefaultChatMode(JSON.stringify({ defaultChatMode: "bot" })),
      "bot",
    );
    assert.equal(store.get(DEFAULT_CHAT_MODE_KEY), "bot");

    // Explicit local preference wins and updates bot context keys
    writeDefaultChatMode("bot", { spaceId: "sp_1", agentId: "ag_1" });
    assert.equal(store.get(DEFAULT_CHAT_MODE_KEY), "bot");
    assert.equal(store.get("zakura_chat_mode"), "bot");
    assert.equal(store.get("zakura_chat_bot_space"), "sp_1");
    assert.equal(store.get("zakura_chat_bot_agent"), "ag_1");

    writeDefaultChatMode("agent");
    assert.equal(readDefaultChatMode({ defaultChatMode: "bot" }), "agent");
  });
});

test("defaultChatHref builds Agent and Bot destinations accurately", () => {
  withMockWindow((store) => {
    // General open with Bot preference
    writeDefaultChatMode("bot");
    assert.equal(defaultChatHref(), "/chat?mode=bot");
    assert.equal(
      defaultChatHref(null, {
        spaceId: "sp_1",
        agentId: "ag_1",
        prompt: "ignored in bot mode",
      }),
      "/chat?mode=bot&space=sp_1&agent=ag_1",
    );

    // General open and onboarding completion with Agent preference
    store.clear();
    writeDefaultChatMode("agent");
    assert.equal(defaultChatHref(), "/chat");
    assert.equal(
      defaultChatHref(null, {
        agentId: "ag_1",
        prompt: "你好",
      }),
      "/chat?agent=ag_1&prompt=%E4%BD%A0%E5%A5%BD",
    );
  });
});
