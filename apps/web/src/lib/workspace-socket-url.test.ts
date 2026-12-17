import assert from "node:assert/strict";
import test from "node:test";
import { workspaceSocketUrl } from "./workspace-socket-url.ts";

test("workspaceSocketUrl converts split-domain https ticket URLs to wss on api subdomain", () => {
  const ws = workspaceSocketUrl(
    "https://api.moonrend.com/api/spaces/sp1/desktop-proxy?token=t1",
    "https://app.moonrend.com/dashboard/spaces/sp1",
    "https://api.moonrend.com",
  );
  assert.equal(ws, "wss://api.moonrend.com/api/spaces/sp1/desktop-proxy?token=t1");
});

test("workspaceSocketUrl resolves loopback tickets against explicit split-origin local API base", () => {
  const ws = workspaceSocketUrl(
    "http://127.0.0.1:8787/api/agents/a1/terminal-proxy?token=t2",
    "http://localhost:3001/chat",
    "http://127.0.0.1:8787",
  );
  assert.equal(ws, "ws://127.0.0.1:8787/api/agents/a1/terminal-proxy?token=t2");
});

test("workspaceSocketUrl preserves current reverse-proxy host when apiBaseUrl is empty", () => {
  const ws = workspaceSocketUrl(
    "http://localhost:8787/api/agents/a1/desktop-proxy?token=t3",
    "https://preview.moonrend.com/chat",
    "",
  );
  assert.equal(ws, "wss://preview.moonrend.com/api/agents/a1/desktop-proxy?token=t3");
});
