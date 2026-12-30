import assert from "node:assert/strict";
import test from "node:test";
import { coversHost, isMcpAppRef, mcpAppCsp, mcpAppDocument } from "./mcp-app.ts";

test("app CSP is deny-by-default and only allows declared, well-formed origins", () => {
  const none = mcpAppCsp(undefined);
  assert.match(none, /default-src 'none'/);
  assert.match(none, /connect-src 'none'/);
  assert.match(none, /frame-src 'none'/);
  assert.match(none, /object-src 'none'/);
  const declared = mcpAppCsp({
    connectDomains: ["https://api.example.com", "https://evil.example.com; script-src *", "http://plain.example.com"],
    resourceDomains: ["https://*.cdn.example.com"],
  });
  assert.match(declared, /connect-src https:\/\/api\.example\.com(;|$)/);
  assert.match(declared, /script-src 'unsafe-inline' https:\/\/\*\.cdn\.example\.com/);
  assert.doesNotMatch(declared, /evil|plain|script-src \*/);
});

test("the policy precedes the app's own markup", () => {
  const doc = mcpAppDocument({ uri: "ui://a", mimeType: "text/html;profile=mcp-app", html: "<!DOCTYPE html><html><head><script>x()</script></head></html>", digest: "" });
  assert.ok(doc.startsWith("<!DOCTYPE html><meta http-equiv=\"Content-Security-Policy\""));
  assert.ok(doc.indexOf("Content-Security-Policy") < doc.indexOf("<script>"));
  const bare = mcpAppDocument({ uri: "ui://a", mimeType: "text/html;profile=mcp-app", html: "<script>x()</script>", digest: "" });
  assert.ok(bare.startsWith("<meta http-equiv=\"Content-Security-Policy\""));
});

test("only ui:// references are app references", () => {
  assert.ok(isMcpAppRef({ instanceId: "i", tool: "t", resourceUri: "ui://x" }));
  assert.ok(!isMcpAppRef({ instanceId: "i", tool: "t", resourceUri: "https://x" }));
  assert.ok(!isMcpAppRef(null));
});

test("apps can never connect to or frame Zakura's own origins", () => {
  const csp = mcpAppCsp({
    connectDomains: ["https://app.zakura.example", "https://*.zakura.example", "https://api.example.com"],
    frameDomains: ["https://api.zakura.example:443", "https://player.example.com"],
  }, ["app.zakura.example", "api.zakura.example"]);
  assert.match(csp, /connect-src https:\/\/api\.example\.com(;|$)/);
  assert.match(csp, /frame-src https:\/\/player\.example\.com(;|$)/);
  assert.doesNotMatch(csp, /zakura/);
  assert.ok(coversHost("https://*.zakura.example", ["zakura.example"]));
  assert.ok(!coversHost("https://zakura.example.evil.com", ["zakura.example"]));
});
