import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  BotCollapsibleText,
  BotRichText,
} from "../components/chat/bot-message-content";
import {
  computeScrollTopAfterCollapse,
  estimateIsLongBotMessage,
  parseBotInlineMarkdown,
  pickActiveExpandedBotMessageId,
  sanitizeBotLinkHref,
} from "./bot-message-format";

test("parseBotInlineMarkdown renders bold text including CJK punctuation adjacency", () => {
  const ast = parseBotInlineMarkdown("这是**重点（第一项）**，还有**second item**！");
  assert.deepEqual(ast, [
    { type: "text", value: "这是" },
    { type: "bold", children: [{ type: "text", value: "重点（第一项）" }] },
    { type: "text", value: "，还有" },
    { type: "bold", children: [{ type: "text", value: "second item" }] },
    { type: "text", value: "！" },
  ]);
});

test("parseBotInlineMarkdown renders markdown links, bare URLs, and nested bold+links", () => {
  const ast = parseBotInlineMarkdown(
    "请看 [**官方文档**](https://zakura.ai/docs) 以及 **详情见 [Wiki](https://en.wikipedia.org/wiki/React_(software)) 或 https://example.com/path?x=1**，谢谢。",
  );
  assert.deepEqual(ast, [
    { type: "text", value: "请看 " },
    {
      type: "link",
      href: "https://zakura.ai/docs",
      children: [
        { type: "bold", children: [{ type: "text", value: "官方文档" }] },
      ],
    },
    { type: "text", value: " 以及 " },
    {
      type: "bold",
      children: [
        { type: "text", value: "详情见 " },
        {
          type: "link",
          href: "https://en.wikipedia.org/wiki/React_(software)",
          children: [{ type: "text", value: "Wiki" }],
        },
        { type: "text", value: " 或 " },
        {
          type: "link",
          href: "https://example.com/path?x=1",
          children: [{ type: "text", value: "https://example.com/path?x=1" }],
        },
      ],
    },
    { type: "text", value: "，谢谢。" },
  ]);
});

test("parseBotInlineMarkdown does NOT render headings, italics, code, images, quotes, lists, or unsafe URLs", () => {
  const raw = [
    "# 一级标题",
    "- 列表 *斜体* _下划线_ ~~删除线~~ `inline_code`",
    "> 引用块",
    "![图片不渲染](https://example.com/pic.png)",
    "[危险链接](javascript:alert(1))",
    "```ts",
    "const x = 1;",
    "```",
  ].join("\n");

  const ast = parseBotInlineMarkdown(raw);
  assert.deepEqual(ast, [{ type: "text", value: raw }]);
});

test("parseBotInlineMarkdown handles empty asterisks, padded asterisks, and triple asterisks cleanly", () => {
  assert.deepEqual(parseBotInlineMarkdown("**** and ** not bold **"), [
    { type: "text", value: "**** and ** not bold **" },
  ]);
  assert.deepEqual(parseBotInlineMarkdown("***重点***"), [
    { type: "text", value: "*" },
    { type: "bold", children: [{ type: "text", value: "重点" }] },
    { type: "text", value: "*" },
  ]);
});

test("sanitizeBotLinkHref allows http/https/mailto/internal paths and rejects unsafe schemes", () => {
  assert.equal(sanitizeBotLinkHref("https://zakura.ai/a"), "https://zakura.ai/a");
  assert.equal(sanitizeBotLinkHref("http://192.168.1.10:8080/test"), "http://192.168.1.10:8080/test");
  assert.equal(sanitizeBotLinkHref("mailto:support@zakura.ai"), "mailto:support@zakura.ai");
  assert.equal(sanitizeBotLinkHref("/dashboard/spaces"), "/dashboard/spaces");
  assert.equal(sanitizeBotLinkHref("//evil.example.com"), null);
  assert.equal(sanitizeBotLinkHref("javascript:alert(1)"), null);
  assert.equal(sanitizeBotLinkHref("data:text/html,<h1>x</h1>"), null);
  assert.equal(sanitizeBotLinkHref("file:///etc/passwd"), null);
});

test("estimateIsLongBotMessage distinguishes short replies from multi-line or long paragraph messages", () => {
  assert.equal(estimateIsLongBotMessage("好的，我马上处理。"), false);
  assert.equal(estimateIsLongBotMessage("第一行\n第二行\n第三行"), false);
  assert.equal(
    estimateIsLongBotMessage("1\n2\n3\n4\n5\n6"),
    true,
  );
  assert.equal(
    estimateIsLongBotMessage("这是一段很长的机器人回复内容，".repeat(16)),
    true,
  );
});

test("computeScrollTopAfterCollapse preserves screen Y when top is visible and anchors to reading top when scrolled deep", () => {
  // Case 1: Top of message was visible at Y=260; browser overflow-anchor shifted afterRowTop to -140
  assert.equal(
    computeScrollTopAfterCollapse({
      scrollTop: 1200,
      scrollHeight: 4000,
      clientHeight: 800,
      beforeRowTop: 260,
      afterRowTop: -140,
      visibleReadingTop: 68,
    }),
    800,
  );

  // Case 2: User scrolled deep into a 2000px message (beforeRowTop = -900); after collapse, anchors top at visibleReadingTop (68)
  assert.equal(
    computeScrollTopAfterCollapse({
      scrollTop: 2500,
      scrollHeight: 3200,
      clientHeight: 800,
      beforeRowTop: -900,
      afterRowTop: -900,
      visibleReadingTop: 68,
    }),
    1532,
  );

  // Case 3: Clamps cleanly to maxScrollTop when message is at the very bottom of the conversation
  assert.equal(
    computeScrollTopAfterCollapse({
      scrollTop: 2500,
      scrollHeight: 1100,
      clientHeight: 800,
      beforeRowTop: -900,
      afterRowTop: 500,
      visibleReadingTop: 68,
    }),
    300,
  );
});

test("pickActiveExpandedBotMessageId returns visible expanded message and null when scrolled out of view", () => {
  // Visible reading area: [60, 720]
  assert.equal(
    pickActiveExpandedBotMessageId(
      [{ messageId: "m1", top: -400, bottom: 500, expandedOrder: 1 }],
      60,
      720,
    ),
    "m1",
  );

  // Scrolled completely past above the reading area
  assert.equal(
    pickActiveExpandedBotMessageId(
      [{ messageId: "m1", top: -900, bottom: 70, expandedOrder: 1 }],
      60,
      720,
    ),
    null,
  );

  // Scrolled completely below the input box
  assert.equal(
    pickActiveExpandedBotMessageId(
      [{ messageId: "m1", top: 710, bottom: 1500, expandedOrder: 1 }],
      60,
      720,
    ),
    null,
  );

  // Multiple expanded messages visible: picks the one occupying more of the reading viewport
  assert.equal(
    pickActiveExpandedBotMessageId(
      [
        { messageId: "m1", top: -300, bottom: 140, expandedOrder: 1 },
        { messageId: "m2", top: 160, bottom: 820, expandedOrder: 2 },
      ],
      60,
      720,
    ),
    "m2",
  );
});

test("BotRichText renders ONLY strong and safe anchor elements while keeping other markdown and HTML literal", () => {
  const html = renderToStaticMarkup(
    createElement(BotRichText, {
      text: "# 标题\n**重点** [官网](https://zakura.ai) *斜体* `code` <script>alert(1)</script>",
    }),
  );
  assert.match(html, /<strong[^>]*>重点<\/strong>/);
  assert.match(
    html,
    /<a href="https:\/\/zakura\.ai" target="_blank" rel="noopener noreferrer"[^>]*>官网<\/a>/,
  );
  assert.doesNotMatch(html, /<h1|<em|<code|<script/);
  assert.match(html, /# 标题/);
  assert.match(html, /\*斜体\*/);
  assert.match(html, /`code`/);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
});

test("BotCollapsibleText auto-collapses long messages to 3 lines with blur/expand hint and expands cleanly", () => {
  const shortHtml = renderToStaticMarkup(
    createElement(BotCollapsibleText, {
      messageId: "short-1",
      text: "第一行\n第二行\n第三行",
      expanded: false,
      onExpand: () => {},
    }),
  );
  assert.doesNotMatch(shortHtml, /已折叠/);

  const longText = Array.from(
    { length: 12 },
    (_, i) => `第 ${i + 1} 行内容：**重点 ${i + 1}**`,
  ).join("\n");

  const collapsedHtml = renderToStaticMarkup(
    createElement(BotCollapsibleText, {
      messageId: "long-1",
      text: longText,
      expanded: false,
      onExpand: () => {},
    }),
  );
  assert.match(collapsedHtml, /已折叠 · 点击查看全部/);
  assert.match(collapsedHtml, /backdrop-blur/);
  assert.match(collapsedHtml, /max-height:/);

  const expandedHtml = renderToStaticMarkup(
    createElement(BotCollapsibleText, {
      messageId: "long-1",
      text: longText,
      expanded: true,
      onExpand: () => {},
    }),
  );
  assert.doesNotMatch(expandedHtml, /已折叠 · 点击查看全部/);
  assert.doesNotMatch(expandedHtml, /max-height:/);
  assert.match(expandedHtml, /重点 12/);
});

