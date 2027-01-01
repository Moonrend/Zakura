import assert from "node:assert/strict";
import test from "node:test";
import {
  acpComposerBar,
  ALL_SESSION_KINDS,
  DEFAULT_VISIBLE_KINDS,
  displaySessionTitle,
  isAllVisibleKinds,
  isDefaultVisibleKinds,
  isLikelyAcpImageUpgradeError,
  kindsForSidebar,
  matchesVisibleKinds,
  mergeAcpRuntime,
  newDraftKey,
  normalizeVisibleKinds,
  resolveInitialBotMode,
  resolveSessionKindBadge,
  sessionsForSidebar,
  shouldReportAcpStartupError,
  syncChatUrl,
  toggleVisibleKind,
} from "@/components/chat/chat-helpers";

test("new conversation text stays in its project until a session is created", () => {
  assert.equal(newDraftKey(null), "__new__");
  assert.notEqual(newDraftKey("a"), newDraftKey(null));
  assert.notEqual(newDraftKey("a"), newDraftKey("b"));
});

test("sidebar keeps current and Gateway conversations within the selected project", () => {
  const sessions = [
    { id: "root", project: null, kind: "chat" },
    { id: "legacy", project: "", kind: "acp" },
    { id: "alpha", project: "a", kind: "acp" },
    { id: "child", project: "a", kind: "subagent" },
    { id: "beta", project: "b", kind: "chat" },
  ] as const;
  const ids = (project: string | null, viewing: string | null, gateway = false) =>
    sessionsForSidebar(sessions, project, viewing, DEFAULT_VISIBLE_KINDS, gateway).map(s => s.id);
  assert.deepEqual(ids(null, "alpha"), ["root", "legacy"]);
  assert.deepEqual(ids(null, "child", true), ["root", "legacy"]);
  assert.deepEqual(ids("a", "root"), ["alpha"]);
  assert.deepEqual(ids("a", "beta"), ["alpha"]);
  assert.deepEqual(ids("a", "child"), ["alpha", "child"]);
  assert.deepEqual(ids("a", null, true), ["alpha", "child"]);
});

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
    { variant: "acp", label: "Codex", tooltip: "Codex（ACP）" },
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
  // Raw server text never becomes the sentence; it stays in the tooltip detail.
  assert.deepEqual(acpComposerBar({ state: "error", error: "spawn failed" }, opts), { text: "Agent 启动失败", needsLogin: false, failed: true, detail: "spawn failed" });
  assert.deepEqual(
    acpComposerBar({ state: "error", error: "image missing", errorCode: "acp_image_not_ready" }, opts),
    { text: "Agent 的运行镜像还没准备好", needsLogin: false, failed: true, detail: "image missing", action: "prepare_image" },
  );
  assert.deepEqual(acpComposerBar({ state: "error" }, opts), { text: "Agent 启动失败", needsLogin: false, failed: true });
  assert.deepEqual(acpComposerBar({ state: "idle" }, { ...opts, reconnectError: "运行节点离线" }), { text: "Agent 启动失败：运行节点离线", needsLogin: false, failed: true });
  assert.equal(acpComposerBar({ state: "idle" }, { ...opts, detail: "排队中的消息已失效，请删除后重新发送。" })?.text, "排队中的消息已失效，请删除后重新发送。");
});

test("disconnects take precedence over stale login state and clear on recovery", () => {
  const opts = { label: "Agent" };
  const stale = mergeAcpRuntime(null, { state: "auth_required", authRequired: true });
  for (const error of [
    { code: "node_offline", error: "运行设备离线" },
    { code: "acp_start_failed", error: "启动失败", errorDetail: "runtime node agent is offline" },
    { error: "ACP runner disconnected" },
  ]) {
    const offline = mergeAcpRuntime(stale, { state: "error", ...error }, { authoritative: true });
    const bar = acpComposerBar(offline, opts);
    assert.equal(bar?.text, "运行设备离线");
    assert.equal(bar?.action, "devices");
    assert.equal(bar?.needsLogin, false);
    assert.equal(acpComposerBar(mergeAcpRuntime(offline, { state: "idle", authRequired: false }), opts), null);
  }
});

test("a degraded ACP start keeps its MCP warning until MCP is attached", () => {
  const degraded = mergeAcpRuntime(null, { state: "idle", mcpWarning: "MCP 工具暂不可用", mcpAttached: false }, { authoritative: true });
  assert.equal(degraded.mcpWarning, "MCP 工具暂不可用");
  assert.equal(mergeAcpRuntime(degraded, { state: "active" }).mcpWarning, "MCP 工具暂不可用");
  assert.equal(mergeAcpRuntime(degraded, { state: "idle", mcpAttached: true }, { authoritative: true }).mcpWarning, undefined);
  const failed = mergeAcpRuntime(null, { state: "error", error: "需要登录", code: "acp_login_required", errorDetail: "401" }, { authoritative: true });
  assert.equal(failed.errorCode, "acp_login_required");
  assert.equal(failed.errorDetail, "401");
  assert.equal(mergeAcpRuntime(degraded, { confined: false }).confined, false);
  assert.equal(mergeAcpRuntime({ confined: false }, { state: "active" }).confined, false);
});

test("ACP snapshots merge authStatus, speed and confinement", () => {
  const view = mergeAcpRuntime(null, {
    state: "idle",
    authStatus: { state: "unauthenticated", accounts: [{ label: "a@x.com", active: true }, { label: "" }] },
    speed: { type: "boolean", current: true, configId: "fast" },
    confined: false,
    confinedReason: "runner_update_required",
  }, { authoritative: true });
  assert.deepEqual(view.authStatus, { state: "unauthenticated", accounts: [{ label: "a@x.com", active: true }] });
  assert.deepEqual(view.speed, { type: "boolean", current: true, configId: "fast" });
  assert.equal(view.confinedReason, "runner_update_required");
  // Partial updates keep what they don't mention; a confined snapshot drops the reason.
  const later = mergeAcpRuntime(view, { models: { currentId: "m", available: [{ id: "m", name: "M" }] } });
  assert.equal(later.speed?.configId, "fast");
  assert.equal(later.authStatus?.state, "unauthenticated");
  assert.equal(acpComposerBar(later, { label: "Agent" })?.needsLogin, true);
  const ready = mergeAcpRuntime(later, { authStatus: { state: "not_required" } });
  assert.equal(ready.authStatus?.state, "not_required");
  assert.equal(acpComposerBar(ready, { label: "Agent" }), null);
  assert.equal(mergeAcpRuntime(later, { state: "idle" }, { authoritative: true }).authStatus, undefined);
  assert.equal(mergeAcpRuntime(view, { confined: true }).confinedReason, undefined);
  assert.equal(mergeAcpRuntime(view, { authStatus: { state: "weird" } }).authStatus?.state, "unknown");
  const select = mergeAcpRuntime(null, { speed: { type: "select", currentId: "fast", available: [{ id: "normal", name: "标准" }, { id: "fast", name: "快速" }], configId: "speed" } });
  assert.equal(select.speed?.type, "select");
  // A planned close for a project switch is no error.
  const failed = mergeAcpRuntime(null, { state: "error", error: "x" }, { authoritative: true });
  assert.equal(mergeAcpRuntime(failed, { state: "closed", projectSwitch: { from: "a", to: "b" } }, { authoritative: true }).error, undefined);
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

test("displaySessionTitle shows default and legacy ACP titles as 新对话", () => {
  for (const title of [undefined, null, "", "  ", "New conversation", "新对话", "ACP · Codex", "ACP · OpenCode"]) {
    assert.equal(displaySessionTitle(title), "新对话");
  }
  assert.equal(displaySessionTitle(" Fix login bug "), "Fix login bug");
  assert.equal(displaySessionTitle("ACP setup notes"), "ACP setup notes");
});

test("a new conversation starts with the Space default, or Zakura when it's gone", async () => {
  const { newConversationRuntime } = await import("../components/chat/chat-helpers");
  assert.deepEqual(newConversationRuntime("codex", ["codex", "claude"], "zakura"), { runtimeId: "codex", fallback: false });
  assert.deepEqual(newConversationRuntime(undefined, ["codex"], "zakura"), { runtimeId: "zakura", fallback: false });
  assert.deepEqual(newConversationRuntime("zakura", [], "zakura"), { runtimeId: "zakura", fallback: false });
  // Disabled or deleted default: Zakura, said once.
  assert.deepEqual(newConversationRuntime("old-agent", ["codex"], "zakura"), { runtimeId: "zakura", fallback: true });
});
