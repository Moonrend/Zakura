import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { BuiltinToolDetail } from "../components/chat/builtin-tool-detail";
import { builtinToolLabel } from "./builtin-tool-label";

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
