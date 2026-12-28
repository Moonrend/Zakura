import assert from "node:assert/strict";
import { register } from "node:module";
import test from "node:test";
import { createElement, type ComponentProps } from "react";
import { renderToStaticMarkup } from "react-dom/server";

// The attachment preview imports CSS. Only Vite needs the stylesheet during rendering.
register("data:text/javascript," + encodeURIComponent(`
  export function load(url, context, nextLoad) {
    return url.endsWith('.css')
      ? { shortCircuit: true, format: 'module', source: '' }
      : nextLoad(url, context);
  }
`));
const { BotThread } = await import("@/components/chat/bot-thread");

const noop = () => {};
const conversation = {
  agentId: "assistant", sessionKey: "direct", name: "小禾", mood: "idle",
  group: false, events: [], value: "", active: null, pending: false, attachments: [],
  change: noop, send: noop, attach: noop, removeAttachment: noop, openInbox: noop,
} satisfies ComponentProps<typeof BotThread>;

test("Bot chat prompts for a message without exposing internal project context", () => {
  const props = {
    ...conversation,
    main: {
      sessionId: "direct", project: "internal-only", switchProject: async () => {},
      projects: [{
        slug: "internal-only", name: "内部工作区甲", description: "", instructions: "",
        hasWorkspace: false, path: null,
      }],
    },
  };
  const html = renderToStaticMarkup(createElement(BotThread, props));
  assert.match(html, /向 小禾 发送消息，开始对话。/);
  assert.doesNotMatch(html, /内部工作区甲|internal-only|项目|默认主会话|<select\b/);
});

test("Bot reply failure follows the latest attempt on its own message across re-entry", () => {
  type Event = ComponentProps<typeof BotThread>["events"][number];
  const event = (seq: number, type: Event["type"], runId: string, payload: Event["payload"]): Event => ({
    id: `e${seq}`, seq, type, runId, payload, sessionId: "direct", createdAt: "2026-12-01T09:00:00Z",
  });
  const render = (events: Event[], group = false) => renderToStaticMarkup(createElement(BotThread, {
    ...conversation, group, events,
  }));
  const first = event(1, "user_message", "r1", { messageId: "m1", content: "第一条" });
  const failure = event(3, "run_error", "r1", { runId: "r1", message: "private diagnostic" });
  const end = event(4, "run_end", "r1", { runId: "r1", status: "failed" });
  const events = [
    first, event(2, "run_start", "r1", { runId: "r1", replyToMessageId: "m1" }), failure, end,
    event(5, "user_message", "r2", { messageId: "m2", content: "第二条" }),
    event(6, "run_end", "r2", { runId: "r2", status: "cancelled" }),
  ];
  for (const snapshot of [[first, failure], [first, end], events, events.toReversed()]) {
    const html = render(snapshot);
    assert.equal(html.match(/本次回复失败/g)?.length, 1);
    assert.doesNotMatch(html, /private diagnostic/);
  }
  assert.match(render(events), /第一条.*本次回复失败.*第二条/s);
  assert.doesNotMatch(render(events, true), /本次回复失败/);
  assert.doesNotMatch(render(events.slice(4)), /本次回复失败/);
  const retry = event(7, "run_start", "r3", { runId: "r3", replyToMessageId: "m1" });
  assert.doesNotMatch(render([...events, retry]), /本次回复失败/);
  assert.doesNotMatch(render([...events, retry, event(8, "run_end", "r3", { runId: "r3", status: "completed" })]), /本次回复失败/);
  assert.match(render([...events, retry, event(8, "run_end", "r3", { runId: "r3", status: "failed" })]), /第一条.*本次回复失败.*第二条/s);
});

test("a terminal event returns the character to idle without affecting another run", async () => {
  const { characterMood } = await import("@/components/chat/agent-character/state");
  const failure = { id: "e", seq: 1, sessionId: "s", runId: "r", type: "run_error" as const,
    payload: { runId: "r", message: "private" }, createdAt: "2026-12-01T09:00:00Z" };
  assert.equal(characterMood([failure], "r"), "idle");
  assert.equal(characterMood([failure], null), "idle");
  assert.equal(characterMood([failure], "other"), "thinking");
});

test("Group chat shows the private chat action beside the first message of each sender", () => {
  const events = ["小禾", "小禾", "小雨"].map((botName, index) => ({
    id: `msg-${index}`, type: "bot_message" as const, seq: index + 1,
    sessionId: "group", runId: null, createdAt: `2026-12-01T09:0${index}:00Z`,
    payload: { botName, senderAgentId: botName, toolCallId: `call-${index}`, content: `消息${index}` },
  }));
  const html = renderToStaticMarkup(createElement(BotThread, {
    ...conversation, sessionKey: "group", name: "工作群", group: true, events, onOpenBotDM: noop,
  }));
  assert.equal(html.match(/aria-label="与 小禾 私聊"/g)?.length, 1);
  assert.match(html, /aria-label="与 小禾 私聊".*消息0.*消息1.*aria-label="与 小雨 私聊".*消息2/s);
  assert.doesNotMatch(html, /发送第一条消息/);
});
