import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AskUserCard } from "../components/chat/ask-user-card.tsx";
import { InstalledPluginRow, MarketplacePluginRow } from "../components/plugins/plugin-row-card.tsx";
import { SpaceTargetPicker } from "../components/space-target-picker.tsx";
import type { SpaceItem } from "./spaces.ts";

const noop = () => {};

test("plugin details and enabled state have distinct controls even while saving", () => {
  const html = renderToStaticMarkup(createElement(InstalledPluginRow, {
    title: "Notes", category: "skills", description: "内置技能", checked: true,
    switchDisabled: true, onOpen: noop, onToggle: noop,
  }));
  assert.match(html, /<button[^>]*>.*Notes.*<\/button>.*role="switch"/);
  assert.match(html, />启用 Notes</);
  assert.match(html, /aria-disabled="true"|data-disabled/);
  assert.doesNotMatch(html, /role="checkbox"/);
});

test("installed marketplace badges are read-only and missing icons still have a fallback", () => {
  const html = renderToStaticMarkup(createElement(MarketplacePluginRow, {
    title: "Demo", category: "mcp", description: "Demo service", installed: true, onClick: noop,
  }));
  assert.match(html, /已安装/);
  assert.match(html, /lucide-cable/);
  assert.doesNotMatch(html, /<img|role="(?:checkbox|switch)"/);
});

test("partial space selection exposes a mixed aggregate and respects disabled state", () => {
  const html = renderToStaticMarkup(createElement(SpaceTargetPicker, {
    spaces: [{ id: "a", name: "A" }, { id: "b", name: "B" }] as SpaceItem[],
    value: { all: false, spaceIds: ["a"] }, disabled: true, onChange: noop,
  }));
  assert.deepEqual(Array.from(html.matchAll(/aria-checked="(\w+)"/g), (m) => m[1]), ["mixed", "true", "false"]);
  assert.equal(html.match(/aria-disabled="true"/g)?.length, 3);
});

test("question cards preserve single choice and expose multi-choice defaults", () => {
  const render = (allowMultiple: boolean) => renderToStaticMarkup(createElement(AskUserCard, {
    item: {
      id: "q", kind: "ask_user", requestId: "r", question: "格式", mode: "sync", seq: 1,
      options: [{ id: "a", label: "A" }, { id: "b", label: "B" }], defaultOptionIds: ["b"], allowMultiple,
    },
  }));
  const multi = render(true);
  assert.equal(multi.match(/role="checkbox"/g)?.length, 2);
  assert.deepEqual(Array.from(multi.matchAll(/aria-checked="(\w+)"/g), (m) => m[1]), ["false", "true"]);
  const single = render(false);
  assert.equal(single.match(/role="radio"/g)?.length, 2);
  assert.doesNotMatch(single, /role="checkbox"/);
});
