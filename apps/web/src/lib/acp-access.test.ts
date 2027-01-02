import assert from "node:assert/strict";
import test from "node:test";
import { acpComposerBar, mergeAcpRuntime } from "../components/chat/chat-helpers.ts";
import { acpAccessIssue, acpLoginChoices, legacyAcpState } from "./acp-access.ts";
import { describeAcpStartCode } from "./acp-start-errors.ts";

const defaults = { bar: null, needsLogin: false, retryLogin: false, imageMissing: false, canManage: true };
const failure = (code: string) => ({ kind: "known" as const, ...describeAcpStartCode(code) });

test("one recovery action for standby, prepared drafts and live runtime failures", () => {
  const standby = failure("acp_image_not_ready");
  const draft = failure("acp_profile_invalid");
  const bar = acpComposerBar({ state: "error", errorCode: "node_offline", authRequired: true }, { label: "Agent" });
  assert.equal(acpAccessIssue(defaults), null);
  assert.equal(acpAccessIssue({ ...defaults, standby })?.action, "prepare_image");
  assert.equal(acpAccessIssue({ ...defaults, standby, draft })?.action, "settings");
  assert.equal(acpAccessIssue({ ...defaults, standby, draft, bar, retryLogin: true })?.action, "devices");
  const uncoded = { failed: true, needsLogin: false, text: "启动失败" };
  assert.equal(acpAccessIssue({ ...defaults, bar: uncoded, imageMissing: true })?.action, "prepare_image");
  assert.equal(acpAccessIssue({ ...defaults, bar: { ...uncoded, action: null } })?.action, null);
});

test("every login signal respects the space management permission", () => {
  for (const signal of [
    { bar: acpComposerBar({ state: "auth_required" }, { label: "Agent" }) },
    { bar: acpComposerBar({ authRequired: true }, { label: "Agent" }) },
    { bar: acpComposerBar({ authStatus: { state: "unauthenticated", accounts: [] } }, { label: "Agent" }) },
    { needsLogin: true }, { retryLogin: true },
    { draft: failure("acp_login_required") }, { standby: failure("acp_cleanup_pending") },
  ]) {
    const denied = acpAccessIssue({ ...defaults, ...signal, canManage: false });
    assert.equal(denied?.action, null);
    assert.match(denied!.message, /管理 Agent/);
    assert.ok(acpAccessIssue({ ...defaults, ...signal })?.action);
  }
});

test("preserve declared method IDs and order without duplicate terminal fallbacks", () => {
  const browser = { id: "device", name: "SSO", type: "agent" };
  const legacy = { id: "legacy", name: "" };
  const terminal = { id: "tty", name: "CLI", type: "terminal" };
  const choices = acpLoginChoices([browser, legacy, terminal, browser, { ...browser, id: "other", type: "unsupported" }], true, true);
  assert.deepEqual(choices.map(item => item.key), ["device", "method:device", "method:legacy", "method:tty"]);
  assert.equal(choices[1].method, browser);
  assert.equal(choices[2].label, legacy.id);
  assert.equal(choices[3].method, terminal);
  assert.deepEqual(acpLoginChoices([], false, false), []);
  assert.deepEqual(acpLoginChoices([legacy], false, true).map(item => item.kind), ["agent", "terminal"]);
});

test("only an authoritative snapshot clears stale login requirements and methods", () => {
  const view = mergeAcpRuntime(null, { state: "auth_required", authRequired: true, authMethods: [{ id: "web", name: "Web" }] });
  const delta = mergeAcpRuntime(view, { availableCommands: [] });
  assert.equal(delta.authRequired, true);
  assert.deepEqual(delta.authMethods, view.authMethods);
  const ready = mergeAcpRuntime(delta, { state: "idle" }, { authoritative: true });
  assert.equal(ready.authMethods, undefined);
  assert.equal(acpComposerBar(ready, { label: "Agent" }), null);
});

test("Grok device login replaces the container loopback RPC and leaves custom agents alone", () => {
  const methods = [{ id: "grok.com", name: "Grok" }];
  assert.deepEqual(acpLoginChoices([], true, false, "grok").map(item => item.kind), ["device"]);
  assert.deepEqual(acpLoginChoices(methods, true, true, "grok").map(item => item.kind), ["device", "terminal"]);
  assert.deepEqual(acpLoginChoices(methods, false, false).map(item => item.kind), ["agent"]);
});

test("Cursor workspace trust after login replaces the old sign-in prompt", () => {
  const signedOut = mergeAcpRuntime(null, { state: "auth_required", authRequired: true, authMethods: [{ id: "cursor_login", name: "Cursor Login" }] });
  const blocked = mergeAcpRuntime(signedOut, {
    state: "error", code: "acp_workspace_trust_required", error: "Workspace Trust Required: /workspace",
  }, { authoritative: true });
  const bar = acpComposerBar(blocked, { label: "Cursor" });
  assert.equal(bar?.needsLogin, false);
  assert.equal(acpAccessIssue({ ...defaults, bar })?.action, "settings");
  assert.deepEqual(acpLoginChoices(signedOut.authMethods!, false, true, "cursor").map(item => item.kind), ["terminal"]);
  assert.deepEqual(acpLoginChoices(signedOut.authMethods!, false, true).map(item => item.kind), ["agent", "terminal"]);
});

test("replayed legacy failures keep a structured offline cause until recovery", () => {
  const offline = mergeAcpRuntime(null, { state: "error", error: "disconnected", code: "node_offline" });
  const replay = mergeAcpRuntime(offline, legacyAcpState(offline, "closed", "transport closed"));
  assert.equal(acpComposerBar(replay, { label: "Agent" })?.action, "devices");
  const recovered = mergeAcpRuntime(replay, legacyAcpState(replay, "idle"));
  assert.equal(acpComposerBar(recovered, { label: "Agent" }), null);
  assert.deepEqual(legacyAcpState(null, "closed", "startup failed"), { state: "error", error: "startup failed" });
});
