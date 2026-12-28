import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { WorkspaceStatus } from "@/app/dashboard/spaces/workspace-status";
import { AgentCard } from "@/components/agent-card";
import type { AgentListItem } from "@/lib/agents";
import { NavigationProvider } from "@/spa/navigation";

const agent = {
  id: "bot/1", name: "白露", slug: "bailu", spaceName: "设计小组",
  enableComputer: false, enableMemory: false,
};

function render(item: AgentListItem) {
  const children = createElement(AgentCard, { agent: item, onSelect: () => {} });
  return renderToStaticMarkup(createElement(NavigationProvider, { children }));
}

test("Space status distinguishes ready, running and unknown workspaces", () => {
  const statusText = (status: string) => renderToStaticMarkup(createElement(WorkspaceStatus, { status }));
  assert.match(statusText("ready"), /未启动/);
  assert.match(statusText("running"), /运行中/);
  assert.match(statusText("failed"), /异常/);
  assert.match(statusText(""), /未知/);
});

test("Space cards omit fallback copy without modifying the original description", () => {
  for (const description of [
    undefined, "  ", agent.name, agent.slug, agent.spaceName,
    " 引导自动创建的默认 Agent ", "日常智能助手，协助对话、检索与调用工具",
  ]) {
    const html = render(Object.freeze({ ...agent, description }));
    assert.doesNotMatch(html, /设计小组|bailu|引导自动创建|日常智能助手/);
    assert.equal(html.match(/>白露</g)?.length, 1);
  }
});

test("Space cards keep one chat link, one edit control and custom copy", () => {
  const html = render({ ...agent, description: "日常智能助手，协助对话、检索与调用工具，整理反馈" });
  assert.match(html, /调用工具，整理反馈/);
  assert.match(html, /href="\/chat\?agent=bot%2F1"/);
  assert.match(html, /aria-label="编辑 白露"/);
  assert.equal(html.match(/<a /g)?.length, 1);
  assert.equal(html.match(/<button /g)?.length, 1);
});

test("Space cards distinguish an unavailable workspace from a past error", () => {
  const recovered = { ...agent, workspaceStatus: "running", lastError: "old failure" };
  assert.doesNotMatch(render(recovered), /old failure|工作区不可用/);
  assert.match(render({ ...agent, workspaceStatus: "error" }), /工作区不可用/);
  assert.match(render({ ...agent, workspace: { status: "error", dockerId: null } }), /工作区不可用/);
});
