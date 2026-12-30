import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { activeSettingsLink, infrastructureNav, settingsNav } from "@/lib/settings-nav";
import { SpaceSettingsSection } from "@/components/space-settings-section";
import { SettingsHeader, SettingsRow, SettingsSection } from "@/components/settings-shell";

const member = { multiTenant: true, isPlatformAdmin: false, role: "member" };

test("dashboard navigation keeps detail routes with their parent, without leaking admin navigation", () => {
  for (const [route, tab] of [
    ["people/person", "team"], ["settings/teams", "teams"], ["settings/usage/person", "usage"],
    ["keys", "keys"], ["settings/oauth-clients", "oauth"], ["settings/identity", "identity"],
    ["settings/account", "account"], ["settings/security", "security"], ["settings/audit", "audit"],
    ["settings/team", "team"], ["settings/permissions", "permissions"],
  ]) {
    assert.equal(activeSettingsLink(`/dashboard/${route}`, { ...member, role: "admin" })?.id, tab);
  }
  assert.equal(activeSettingsLink("/dashboard/admin/users", member), undefined);
  const services = "/dashboard/platform-services";
  const showsServices = (options: typeof member) =>
    infrastructureNav(options).some((item) => item.href === services);
  assert.equal(showsServices(member), false);
  assert.equal(showsServices({ ...member, isPlatformAdmin: true }), true);
  assert.equal(showsServices({ ...member, multiTenant: false }), true);
});

test("settings distinguish team management, platform audit access and personal usage", () => {
  const tabs = (options: typeof member) => settingsNav(options).flatMap((group) => group.items);
  assert.ok(!tabs(member).some((tab) => tab.id === "identity" || tab.id === "audit"));
  assert.equal(tabs(member).find((tab) => tab.id === "usage")?.label, "我的用量");
  const platform = tabs({ ...member, isPlatformAdmin: true });
  assert.ok(platform.some((tab) => tab.id === "audit"));
  assert.ok(!platform.some((tab) => tab.id === "identity"));
  assert.ok(!tabs({ ...member, multiTenant: false }).some((tab) => tab.id === "usage"));
});

test("member permissions, not the role, decide audit and usage; identity stays admin-only", () => {
  const tabs = (options: Parameters<typeof settingsNav>[0]) => settingsNav(options).flatMap((group) => group.items);
  const granted = { ...member, can: (key: string) => key === "audit.view" || key === "usage.view" };
  assert.ok(tabs(granted).some((tab) => tab.id === "audit"));
  assert.equal(tabs(granted).find((tab) => tab.id === "usage")?.label, "成员用量");
  assert.ok(!tabs(granted).some((tab) => tab.id === "identity"));
  assert.ok(tabs(member).some((tab) => tab.id === "permissions"));
  const deniedAdmin = { ...member, role: "admin", can: () => false };
  assert.ok(tabs(deniedAdmin).some((tab) => tab.id === "identity"));
  assert.equal(activeSettingsLink("/dashboard/settings/permissions", member)?.id, "permissions");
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

test("Space and dashboard group related rows once and omit an empty heading", () => {
  for (const Group of [SettingsSection, SpaceSettingsSection]) {
    const html = renderToStaticMarkup(createElement(Group, {
      "aria-label": "访问控制",
      children: ["read", "write"].map((id) => createElement(SettingsRow, {
        key: id, label: id, htmlFor: id,
        children: createElement("input", { type: "checkbox", id }),
      })),
    }));
    assert.match(html, /<section[^>]+aria-label="访问控制"/);
    assert.equal(html.match(/data-settings-row/g)?.length, 2);
    assert.equal(html.match(/data-slot="label"/g)?.length, 2);
    assert.doesNotMatch(html, /data-slot="card"|<h2/);
  }
});

test("a table with its own surface keeps its heading and action without another card", () => {
  const html = renderToStaticMarkup(createElement(SettingsSection, {
    plain: true, title: "成员", id: "members",
    action: createElement("button", { type: "button" }, "添加成员"),
    children: createElement("table"),
  }));
  assert.match(html, /id="members"/);
  assert.match(html, /<h2[^>]*>成员<\/h2>.*添加成员.*<table/);
  assert.doesNotMatch(html, /data-slot="card"/);
});
