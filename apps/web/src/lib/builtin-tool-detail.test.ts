import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { BuiltinToolDetail } from "../components/chat/builtin-tool-detail";
import { builtinToolLabel } from "./builtin-tool-label";

test("Bot exchanges distinguish the recipient, reply, timeout and delivery errors", () => {
  const render = (result: string, failed = false) => renderToStaticMarkup(createElement(BuiltinToolDetail, {
    name: "bot_talk", args: { target: "agent-1", message: "请核对项目进度" }, result, failed,
  }));
  const replied = render(JSON.stringify({ sent: true, peerName: "小禾", reply: "已完成" }));
  assert.match(replied, /发给 小禾.*请核对项目进度.*小禾 回复.*已完成/);
  assert.match(replied, /完整结果/);
  const timeout = render(JSON.stringify({ sent: true, timedOut: true, note: "稍后查看" }));
  assert.match(timeout, /发给 agent-1.*等待回复超时.*稍后查看/);
  assert.doesNotMatch(timeout, /agent-1 回复/);
  const error = render("无法连接", true);
  assert.match(error, /无法连接/);
  assert.doesNotMatch(error, /已发送/);
});

test("history shows transcript roles and sequence numbers; reply cards omit attachment bodies", () => {
  assert.equal(builtinToolLabel("re_get_messages"), "读取会话消息");
  assert.equal(builtinToolLabel("mcp__external__get_messages"), undefined);
  const history = renderToStaticMarkup(createElement(BuiltinToolDetail, {name:"get_messages",args:{},result:'{"messages":[{"seq":18,"role":"user","content":"历史消息"}]}',failed:false}));
  assert.match(history,/用户/); assert.match(history,/历史消息/); assert.match(history,/#18/);
  const reply = renderToStaticMarkup(createElement(BuiltinToolDetail, {name:"chat_reply",args:{text:"已整理",attachments:[{name:"报告.pdf",base64:"PRIVATE_BYTES"}]},result:'{"sent":true}',failed:false}));
  assert.match(reply,/已整理/); assert.match(reply,/报告.pdf/); assert.doesNotMatch(reply,/PRIVATE_BYTES/);
  const fsList = renderToStaticMarkup(createElement(BuiltinToolDetail, {name:"fs_list",args:{path:"/src"},result:'{"path":"/src","entries":[{"name":"index.ts","path":"/src/index.ts","size":42,"mode":"0644","isDir":false}]}',failed:false}));
  assert.match(fsList,/目录条目/); assert.match(fsList,/index\.ts/);
  const shell = renderToStaticMarkup(createElement(BuiltinToolDetail, {name:"shell_exec",args:{command:"echo ok",execution_mode:"host"},result:'{"stdout":"ok","stderr":"","exitCode":0,"truncated":false}',failed:false}));
  assert.match(shell,/命令/); assert.match(shell,/退出码/);
});
