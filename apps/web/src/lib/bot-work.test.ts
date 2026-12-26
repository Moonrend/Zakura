import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { register } from "node:module";
import { parseCloudAgentSessionKind, parseCloudAgentSessionOrigin } from "@zakura/shared";

test("Bot work preserves server-supplied parent and peer identities", () => {
  assert.equal(parseCloudAgentSessionKind("bot-work"), "bot-work");
  const origin = { botMode: true, projectId: "p1", parentSessionId: "m", parentAgentId: "a", senderAgentId: "a", recipientAgentId: "b" };
  assert.deepEqual(parseCloudAgentSessionOrigin(origin), origin);
  assert.deepEqual(parseCloudAgentSessionOrigin({ botMode: "true", projectId: 1 }), {});
});

// BotFile imports the lightbox stylesheet; Node doesn't have Vite's CSS loader.
register(`data:text/javascript,${encodeURIComponent(`
  export async function load(url, context, next) {
    if (url.endsWith(".css")) return { format: "module", source: "", shortCircuit: true };
    return next(url, context);
  }
`)}`);
const { BotThread } = await import("@/components/chat/bot-thread");
import {
  isActiveWork, listBotWork, readWorkDraft, startBotMain, submitBotWork, workDraftKey, writeWorkDraft,
  type BotWorkTask,
} from "./bot-work";

const task: BotWorkTask = {
  id: "worker", title: "整理需求", status: "running", queued: 0,
  updatedAt: "2026-10-12T00:00:00Z",
};

test("Bot selection re-enters the default main; project selection starts by slug, never by display name", async (t) => {
  const requests: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    requests.push([path, init.method, body]);
    return Response.json({ session: { sessionId: body.project ? "project-main" : "default-main" } });
  });
  assert.equal(await startBotMain("bot/1"), "default-main");
  assert.equal(await startBotMain("bot/1", "alpha"), "project-main");
  assert.equal(await startBotMain("bot/1", ""), "default-main");
  assert.deepEqual(requests, [
    ["/api/zakurabot/sessions/bot%2F1", "POST", { action: "start" }],
    ["/api/zakurabot/sessions/bot%2F1", "POST", { action: "start", project: "alpha" }],
    ["/api/zakurabot/sessions/bot%2F1", "POST", { action: "start" }],
  ]);
});

test("task polling is uncached and scoped to the selected main; commands address the worker separately", async (t) => {
  const controller = new AbortController();
  let polls = 0;
  const posts: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    if (init.method === "POST") {
      assert.equal(path, "/api/zakurabot/agents/bot%2F1/work");
      posts.push(JSON.parse(String(init.body)));
      return Response.json({ task });
    }
    assert.equal(path, "/api/zakurabot/agents/bot%2F1/work?sessionId=main%26alpha");
    assert.equal(init.signal, controller.signal);
    return Response.json({ tasks: [{ ...task, queued: ++polls }] });
  });
  const list = () => listBotWork("bot/1", "main&alpha", controller.signal);
  assert.equal((await list())[0].queued, 1);
  assert.equal((await list())[0].queued, 2);
  const commands = [
    { action: "start", content: "整理需求" },
    { action: "followup", taskId: "worker", content: "补充排期" },
    { action: "cancel", taskId: "worker" },
  ] as const;
  for (const command of commands) {
    assert.deepEqual(await submitBotWork("bot/1", "main&alpha", command, command.action), task);
  }
  assert.deepEqual(posts, commands.map((command) => ({ ...command, sessionId: "main&alpha", requestId: command.action })));
  for (const status of ["pending", "running", "completed", "failed", "cancelled"] as const) {
    assert.equal(isActiveWork({ ...task, status }), status === "pending" || status === "running");
  }
  assert.equal(isActiveWork({ ...task, status: "completed", queued: 1 }), true);
});

test("work drafts and retry IDs are isolated across viewers, Bots, mains and workers", (t) => {
  const storage = new Map<string, string>();
  const original = Object.getOwnPropertyDescriptor(globalThis, "sessionStorage");
  Object.defineProperty(globalThis, "sessionStorage", {
    configurable: true,
    value: { getItem: storage.get.bind(storage), setItem: storage.set.bind(storage), removeItem: storage.delete.bind(storage) },
  });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "sessionStorage", original);
    else Reflect.deleteProperty(globalThis, "sessionStorage");
  });
  const key = workDraftKey("me", "bot", "alpha", "worker");
  const draft = { text: "未发送的指令", requestId: "retry" };
  writeWorkDraft(key, draft);
  assert.deepEqual(readWorkDraft(key), draft);
  for (const other of [
    workDraftKey("me", "bot", "alpha", ""), workDraftKey("me", "bot", "default", "worker"),
    workDraftKey("me", "bot", "alpha", "worker-2"), workDraftKey("you", "bot", "alpha", "worker"),
    workDraftKey("me", "another", "alpha", "worker"),
  ]) assert.deepEqual(readWorkDraft(other), { text: "" });
  writeWorkDraft(key, { text: "" });
  assert.deepEqual(readWorkDraft(key), { text: "" });
});

function thread(group: boolean, project: string | null) {
  const noop = () => {};
  return renderToStaticMarkup(createElement(BotThread, {
    agentId: "bot", group, sessionKey: "bot:main", name: "助手", mood: "idle",
    main: group ? undefined : {
      sessionId: "main", allowAttachments: !project,
    },
    events: [{
      id: "message", type: "bot_message", seq: 1, sessionId: "main", runId: null,
      payload: { taskId: "worker", taskRunId: "run", content: "已整理" }, createdAt: task.updatedAt,
    }],
    value: "", change: noop, send: noop, attach: noop, attachments: [], removeAttachment: noop,
    active: null, pending: false, openInbox: noop,
  }));
}

test("BotThread keeps projects internal, shows traceable task results, and preserves attachment permissions", () => {
  const project = thread(false, "alpha");
  assert.doesNotMatch(project, /项目甲|切换主会话项目|默认主会话|<select/);
  assert.match(project, /已整理/);
  assert.match(project, /任务 ID：worker · 运行 ID：run/);
  assert.match(project, /查看任务/);
  assert.doesNotMatch(project, /选择图片或文件/);
  const direct = thread(false, null);
  assert.match(direct, /选择图片或文件/);
  assert.doesNotMatch(direct, /项目甲|切换主会话项目|默认主会话|<select/);
  assert.match(direct, /后台任务/);
  const group = thread(true, null);
  assert.match(group, /选择图片或文件/);
  assert.doesNotMatch(group, /切换主会话项目|后台任务|查看任务/);
});
