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
