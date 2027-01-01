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

test("workspaceSocketUrl allows HTTP only during explicit loopback development", (t) => {
  const g = globalThis as { window?: unknown };
  const original = g.window;
  t.after(() => { if (original === undefined) delete g.window; else g.window = original; });
  const path = "/api/agents/a1/terminal-proxy?token=t2";
  assert.throws(() => workspaceSocketUrl(path, "http://localhost:3001", ""), /HTTPS/);
  g.window = { __ZAKURA_CONFIG__: { devHttp: true } };
  assert.throws(() => workspaceSocketUrl(path, "http://dev.example.test", ""), /HTTPS/);
  assert.throws(() => workspaceSocketUrl(path, "http://localhost:3001", "http://server:8787"), /HTTPS/);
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

test("all supported ticket paths are rebuilt on the trusted origin, preserving prefixes and encoded tokens", () => {
  const page = "https://app.example.test/chat";
  const api = "https://api.example.test:9443/gateway";
  for (const route of [
    "agents/a/desktop-proxy", "agents/a/terminal-proxy", "agents/a/sessions/s/acp/terminal-proxy",
    "spaces/s/desktop-proxy", "spaces/s/workspace-terminal-proxy", "spaces/s/acp/agents/p/terminal-proxy",
    "spaces/s/computers/c/terminal-proxy", "spaces/s/computers/c/desktop-proxy",
  ]) {
    const path = `/api/${route}?token=t%2B%3D`;
    for (const prefix of ["", "https://app.example.test", "https://server:8787", "wss://api.example.test:9443", api]) {
      assert.equal(workspaceSocketUrl(prefix + path, page, api), `wss://api.example.test:9443/gateway${path}`);
    }
    assert.equal(workspaceSocketUrl(path, page, ""), `wss://app.example.test${path}`);
    assert.equal(workspaceSocketUrl(path.slice(1), page, "/"), `wss://app.example.test${path}`);
  }
});

test("tickets cannot redirect a WebSocket, downgrade TLS, add credentials or escape proxy routes", () => {
  const page = "https://app.example.test/chat";
  const api = "https://api.example.test";
  const path = "/api/agents/a/terminal-proxy?token=secret";
  for (const target of [
    ...["https://evil.example.test", "https://api.example.test:444", "http://api.example.test", "ws://app.example.test",
      "https://u:secret@api.example.test", "https://u@localhost", "//evil.example.test", "wss://evil.example.test",
      "file://api.example.test", "javascript:", "https://[malformed", "https:\\evil.example.test"].map(origin => origin + path),
    "/api/socket.io?token=secret", "/api/agents/a/terminal-proxy", "/api/agents/a%2Fb/desktop-proxy?token=secret",
    `${path}&token=other`, `${path}&access_token=other`, `${path}#fragment`,
  ]) {
    assert.throws(() => workspaceSocketUrl(target, page, api), (err: Error) => !err.message.includes("secret"));
  }
});
