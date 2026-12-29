import assert from "node:assert/strict";
import test from "node:test";
import {
  acpComposerBar,
  ALL_SESSION_KINDS,
  DEFAULT_VISIBLE_KINDS,
  isAllVisibleKinds,
  isDefaultVisibleKinds,
  isLikelyAcpImageUpgradeError,
  kindsForSidebar,
  matchesVisibleKinds,
  mergeAcpRuntime,
  normalizeVisibleKinds,
  resolveInitialBotMode,
  resolveSessionKindBadge,
  shouldReportAcpStartupError,
  syncChatUrl,
  toggleVisibleKind,
} from "@/components/chat/chat-helpers";

test("resolveInitialBotMode preserves bot mode on refresh and bare /chat reopen", () => {
  // Refreshing a Bot mode URL with mode=bot keeps Bot mode even if savedMode differs
  assert.equal(
    resolveInitialBotMode({
      urlMode: "bot",
      urlAgent: "agent-1",
      urlSession: "sess-1",
      hasPendingPrompt: false,
      savedMode: "agent",
    }),
    true,
  );

  // Refreshing a Bot mode URL without an active session (e.g. empty space) keeps Bot mode
  assert.equal(
    resolveInitialBotMode({
      urlMode: "bot",
      urlAgent: null,
      urlSession: null,
      hasPendingPrompt: false,
      savedMode: null,
    }),
    true,
  );

  // Reopening bare /chat restores saved Bot mode
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: null,
      urlSession: null,
      hasPendingPrompt: false,
      savedMode: "bot",
    }),
    true,
  );

  // Bot group agents always open in Bot mode unless explicitly overridden by prompt/mode=agent
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: "group-1",
      urlSession: null,
      hasPendingPrompt: false,
      savedMode: "agent",
      isBotGroup: true,
    }),
    true,
  );
});

test("resolveInitialBotMode stays in agent mode for agent deep links, prompts, and saved agent mode", () => {
  // Explicit agent deep link without mode=bot opens in Agent mode even if last saved mode was bot
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: "agent-1",
      urlSession: "sess-normal",
      hasPendingPrompt: false,
      savedMode: "bot",
    }),
    false,
  );

  // Pending guided prompt always opens in Agent mode
  assert.equal(
    resolveInitialBotMode({
      urlMode: "bot",
      urlAgent: "agent-1",
      urlSession: null,
      hasPendingPrompt: true,
      savedMode: "bot",
    }),
    false,
  );

  // Explicit mode=agent overrides savedMode and bot group
  assert.equal(
    resolveInitialBotMode({
      urlMode: "agent",
      urlAgent: "agent-1",
      urlSession: null,
      hasPendingPrompt: false,
      savedMode: "bot",
      isBotGroup: true,
    }),
    false,
  );

  // Bare /chat with saved agent mode stays in Agent mode
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: null,
      urlSession: null,
      hasPendingPrompt: false,
      savedMode: "agent",
    }),
    false,
  );

  // Explicit remembered defaultMode takes precedence over transient savedMode on bare /chat
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: null,
      urlSession: null,
      hasPendingPrompt: false,
      defaultMode: "bot",
      savedMode: "agent",
    }),
    true,
  );
  assert.equal(
    resolveInitialBotMode({
      urlMode: null,
      urlAgent: null,
      urlSession: null,
      hasPendingPrompt: false,
      defaultMode: "agent",
      savedMode: "bot",
    }),
    false,
  );
});

test("default visible conversation kinds include both chat and acp", () => {
  assert.deepEqual([...DEFAULT_VISIBLE_KINDS], ["chat", "acp"]);
  assert.equal(isDefaultVisibleKinds(["chat", "acp"]), true);
  assert.equal(isDefaultVisibleKinds(["chat"]), false);
  assert.equal(isAllVisibleKinds(ALL_SESSION_KINDS), true);
  assert.equal(isAllVisibleKinds(DEFAULT_VISIBLE_KINDS), false);

  assert.equal(matchesVisibleKinds({ kind: "chat" }, DEFAULT_VISIBLE_KINDS), true);
  assert.equal(matchesVisibleKinds({ kind: "acp" }, DEFAULT_VISIBLE_KINDS), true);
  assert.equal(matchesVisibleKinds({ kind: "delegate" }, DEFAULT_VISIBLE_KINDS), false);
  assert.equal(matchesVisibleKinds({ kind: "subagent" }, DEFAULT_VISIBLE_KINDS), false);
  assert.equal(matchesVisibleKinds({ kind: "system" }, DEFAULT_VISIBLE_KINDS), false);
});

test("normalizeVisibleKinds, toggleVisibleKind, and kindsForSidebar behave safely", () => {
  assert.deepEqual(normalizeVisibleKinds(null), ["chat", "acp"]);
  assert.deepEqual(normalizeVisibleKinds([]), ["chat", "acp"]);
  assert.deepEqual(normalizeVisibleKinds(["invalid", "acp", "chat", "acp"]), [
    "chat",
    "acp",
  ]);

  // Toggling adds/removes kinds in canonical order and refuses to uncheck the last kind
  const withDelegate = toggleVisibleKind(["chat", "acp"], "delegate");
  assert.deepEqual(withDelegate, ["chat", "acp", "delegate"]);
  const onlyAcp = toggleVisibleKind(["chat", "acp"], "chat");
  assert.deepEqual(onlyAcp, ["acp"]);
  assert.deepEqual(toggleVisibleKind(onlyAcp, "acp"), ["acp"]);

  assert.deepEqual(kindsForSidebar(["chat", "acp"]), ["chat", "acp"]);
  assert.equal(kindsForSidebar(ALL_SESSION_KINDS), "all");
});

test("resolveSessionKindBadge resolves distinct labels for ACP, delegate, subagent, bot, automation, gateway, and chat", () => {
  assert.equal(
    resolveSessionKindBadge({ kind: "chat", origin: {}, title: "Hello" }),
    null,
  );
  assert.deepEqual(
    resolveSessionKindBadge(
      { kind: "acp", origin: { acpProfileId: "codex" }, title: "Fix bug" },
      [{ id: "codex", label: "Codex" }],
    ),
    { variant: "acp", label: "Codex", tooltip: "ACP · Codex" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({ kind: "acp", origin: {}, title: "ACP chat" }),
    { variant: "acp", label: "ACP", tooltip: "ACP 对话" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({ kind: "delegate", origin: {}, title: "Delegated: task" }),
    { variant: "delegate", label: "委派", tooltip: "跨 Agent 委派对话" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({ kind: "subagent", origin: {}, title: "Subtask" }),
    { variant: "subagent", label: "子代理", tooltip: "对话派生的子代理记录" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({
      kind: "system",
      origin: { platform: "zakurabot" },
      title: "Zakura Bot",
    }),
    { variant: "bot", label: "Bot", tooltip: "Zakura Bot 对话记录" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({
      kind: "system",
      origin: {},
      title: "Automation: cron",
    }),
    { variant: "automation", label: "定时", tooltip: "自动化定时任务记录" },
  );
  assert.deepEqual(
    resolveSessionKindBadge({
      kind: "chat",
      origin: { channel: "openai-gateway" },
      title: "External",
    }),
    { variant: "gateway", label: "Gateway", tooltip: "AI Gateway 外部客户端对话" },
  );
});

test("syncChatUrl writes and clears mode=bot and space alongside agent and session params", () => {
  const originalWindow = globalThis.window;
  let currentPath = "/chat";
  const replaced: string[] = [];

  (globalThis as unknown as { window: unknown }).window = {
    location: {
      get href() {
        return `https://example.test${currentPath}`;
      },
      get pathname() {
        return new URL(`https://example.test${currentPath}`).pathname;
      },
      get search() {
        return new URL(`https://example.test${currentPath}`).search;
      },
    },
    history: {
      replaceState(_state: unknown, _title: string, next: string) {
        currentPath = next;
        replaced.push(next);
      },
    },
  };

  try {
    syncChatUrl("bot-1", "sess-1", { botMode: true, spaceId: "space-1" });
    assert.equal(
      currentPath,
      "/chat?agent=bot-1&session=sess-1&mode=bot&space=space-1",
    );

    // Group chat in Bot mode writes ?group=grp_... and never disguises the group as ?agent=
    syncChatUrl(null, "grp_123", {
      botMode: true,
      spaceId: "space-1",
      groupId: "grp_123",
    });
    assert.equal(currentPath, "/chat?mode=bot&space=space-1&group=grp_123");
    assert.equal(
      resolveInitialBotMode({
        urlMode: null,
        urlAgent: null,
        urlGroup: "grp_123",
        urlSession: null,
        hasPendingPrompt: false,
        savedMode: "agent",
      }),
      true,
    );

    // Empty-space Bot mode keeps space & mode without needing a fake agent id
    syncChatUrl(null, null, { botMode: true, spaceId: "space-2" });
    assert.equal(currentPath, "/chat?mode=bot&space=space-2");

    // Calling again with identical state does not push duplicate history updates
    const countAfterBot = replaced.length;
    syncChatUrl(null, null, { botMode: true, spaceId: "space-2" });
    assert.equal(replaced.length, countAfterBot);

    // Switching back to Agent mode removes mode=bot and space
    syncChatUrl("agent-2", null, { botMode: false });
    assert.equal(currentPath, "/chat?agent=agent-2");
  } finally {
    if (originalWindow === undefined) {
      delete (globalThis as unknown as { window?: unknown }).window;
    } else {
      (globalThis as unknown as { window: unknown }).window = originalWindow;
    }
  }
});

test("a route warning survives deltas even when idle, and clears on a fresh snapshot", () => {
  const view = mergeAcpRuntime(null, { state: "idle", routeWarning: "model unavailable" }, { authoritative: true });
  assert.equal(view.routeWarning, "model unavailable");
  assert.equal(view.authRequired, undefined);
  assert.equal(mergeAcpRuntime(view, { state: "active" }).routeWarning, "model unavailable");
  assert.equal(mergeAcpRuntime(view, { routeWarning: "" }).routeWarning, undefined);
  assert.equal(mergeAcpRuntime(view, { state: "idle" }, { authoritative: true }).routeWarning, undefined);
});

test("the ACP composer bar stays hidden unless the user must sign in or retry", () => {
  const opts = { label: "Codex" };
  for (const runtime of [null, { state: "starting" as const }, { state: "closed" as const }, { state: "idle" as const, mcpReconnectRequired: true, mcpGrantExpired: true }, { state: "idle" as const, mcpReconnectRequired: true }]) {
    assert.equal(acpComposerBar(runtime, opts), null);
  }
  assert.deepEqual(acpComposerBar({ state: "auth_required" }, opts), { text: "Codex 需要登录", needsLogin: true, failed: false });
  assert.deepEqual(acpComposerBar({ state: "idle" }, { ...opts, signingIn: true }), { text: "Codex 需要登录", needsLogin: false, failed: false });
  assert.deepEqual(acpComposerBar({ state: "error", error: "spawn failed" }, opts), { text: "Agent 启动失败：spawn failed", needsLogin: false, failed: true });
  assert.deepEqual(acpComposerBar({ state: "error" }, opts), { text: "Agent 启动失败", needsLogin: false, failed: true });
  assert.deepEqual(acpComposerBar({ state: "idle" }, { ...opts, reconnectError: "运行节点离线" }), { text: "Agent 启动失败：运行节点离线", needsLogin: false, failed: true });
  assert.equal(acpComposerBar({ state: "idle" }, { ...opts, detail: "排队中的消息已失效，请删除后重新发送。" })?.text, "排队中的消息已失效，请删除后重新发送。");
});

test("MCP reconnect flags follow explicit server answers and survive snapshots without them", () => {
  const expired = mergeAcpRuntime(
    { state: "idle" },
    { state: "idle", mcpReconnectRequired: true, mcpGrantExpired: true },
    { authoritative: true },
  );
  assert.equal(expired.mcpReconnectRequired, true);
  assert.equal(expired.mcpGrantExpired, true);
  assert.equal(mergeAcpRuntime(expired, { state: "active" }, { authoritative: true }).mcpGrantExpired, true);
  const foreign = mergeAcpRuntime(expired, { mcpReconnectRequired: true });
  assert.equal(foreign.mcpReconnectRequired, true);
  assert.equal(foreign.mcpGrantExpired, false);
  const cleared = mergeAcpRuntime(expired, { state: "idle", mcpReconnectRequired: false }, { authoritative: true });
  assert.equal(cleared.mcpReconnectRequired, false);
  assert.equal(cleared.mcpGrantExpired, false);
});

test("mergeAcpRuntime clears stale turn errors on idle/active snapshots and re-entry error helpers filter model errors", () => {
  const poisonedIdle = mergeAcpRuntime(
    {
      state: "error",
      error:
        "ACP error -32603: Internal error: No available channel for model codex/gpt-5.6-luna under group default (distributor)",
    },
    {
      state: "idle",
      error:
        "ACP error -32603: Internal error: No available channel for model codex/gpt-5.6-luna under group default (distributor)",
      models: {
        currentId: "zakura/deepseek-flash",
        available: [{ id: "zakura/deepseek-flash", name: "DeepSeek Flash" }],
      },
    },
    { authoritative: true },
  );
  assert.equal(poisonedIdle.state, "idle");
  assert.equal(poisonedIdle.error, undefined);
  assert.equal(poisonedIdle.models?.currentId, "zakura/deepseek-flash");

  assert.equal(
    shouldReportAcpStartupError({
      state: "idle",
      error:
        "ACP error -32603: Internal error: No available channel for model codex/gpt-5.6-luna",
    }),
    false,
  );
  assert.equal(
    shouldReportAcpStartupError({
      state: "closed",
      error: "ACP adapter closed",
    }),
    false,
  );
  assert.equal(
    shouldReportAcpStartupError({
      state: "error",
      error: "exec: \"codex-acp\": executable file not found in $PATH",
    }),
    true,
  );

  assert.equal(
    isLikelyAcpImageUpgradeError(
      "ACP error -32603: Internal error: No available channel for model codex/gpt-5.6-luna under group default (distributor)",
    ),
    false,
  );
  assert.equal(
    isLikelyAcpImageUpgradeError("ACP process cleanup is unconfirmed"),
    false,
  );
  assert.equal(
    isLikelyAcpImageUpgradeError(
      "exec: \"opencode\": executable file not found in $PATH",
    ),
    true,
  );
  assert.equal(
    isLikelyAcpImageUpgradeError(
      "pull ACP adapter: manifest unknown",
    ),
    true,
  );
});
