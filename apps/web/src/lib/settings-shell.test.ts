import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { resolveDashboardHub } from "@/components/dashboard-hub-subnav";
import { SettingsHeader, SettingsRow, SettingsSection } from "@/components/settings-shell";

const member = { multiTenant: true, isPlatformAdmin: false, role: "member" };

test("dashboard navigation keeps detail routes with their parent, without leaking admin navigation", () => {
  for (const [route, tab] of [
    ["people/person", "team"], ["settings/teams", "team"], ["settings/usage/person", "usage"],
    ["keys", "keys"], ["settings/oauth-clients", "oauth"], ["settings/identity", "identity"],
    ["settings/account", "account"], ["settings/audit", "audit"],
  ]) {
    const hub = resolveDashboardHub(`/dashboard/${route}`, { ...member, role: "admin" });
    assert.ok(hub);
    assert.equal(hub.tabs[hub.activeIndex].id, tab);
  }
  assert.equal(resolveDashboardHub("/dashboard/admin/users", member), null);
  const services = "/dashboard/platform-services";
  const showsServices = (options: typeof member) =>
    resolveDashboardHub("/dashboard/runners", options)?.tabs.some((tab) => tab.href === services);
  assert.equal(showsServices(member), false);
  assert.equal(showsServices({ ...member, isPlatformAdmin: true }), true);
  assert.equal(showsServices({ ...member, multiTenant: false }), true);
});

test("settings distinguish team management, platform audit access and personal usage", () => {
  const tabs = (options: typeof member) => resolveDashboardHub("/dashboard/settings/account", options)!.tabs;
  assert.ok(!tabs(member).some((tab) => tab.id === "identity" || tab.id === "audit"));
  assert.equal(tabs(member).find((tab) => tab.id === "usage")?.label, "我的用量");
  const platform = tabs({ ...member, isPlatformAdmin: true });
  assert.ok(platform.some((tab) => tab.id === "audit"));
  assert.ok(!platform.some((tab) => tab.id === "identity"));
  assert.ok(!tabs({ ...member, multiTenant: false }).some((tab) => tab.id === "usage"));
});

test("settings preserve the heading, action, form association and editable text without empty descriptions", () => {
  const header = createElement(SettingsHeader, {
    title: "北岸 & 海岛",
    actions: createElement("button", { type: "submit", form: "profile" }, "保存"),
  });
  const section = createElement(SettingsSection, {
    title: "资料",
    children: createElement(SettingsRow, {
      label: "姓名", htmlFor: "person", stacked: true,
      children: createElement("input", { id: "person", defaultValue: "江宁" }),
    }),
  });
  const html = renderToStaticMarkup(createElement("form", { id: "profile" }, header, section));
  assert.match(html, /<h1[^>]*>北岸 &amp; 海岛<\/h1>/);
  assert.match(html, /<h2[^>]*>资料<\/h2>/);
  assert.match(html, /<button[^>]*form="profile"[^>]*>保存/);
  assert.match(html, /<label[^>]*for="person"[^>]*>姓名/);
  assert.match(html, /<input[^>]*id="person"[^>]*value="江宁"/);
  assert.doesNotMatch(html, /<p[ >]/);
});
