import assert from "node:assert/strict";
import test from "node:test";
import {
  isSafeExternalHttpUrl,
  isSafeInternalPath,
  isSafeOAuthRedirectUrl,
} from "./safe-url";

test("isSafeInternalPath allows single-slash internal paths and blocks open redirects", () => {
  assert.equal(isSafeInternalPath("/chat"), true);
  assert.equal(isSafeInternalPath("/dashboard/spaces?tab=1"), true);
  assert.equal(isSafeInternalPath("//evil.example/phish"), false);
  assert.equal(isSafeInternalPath("/\\evil.example"), false);
  assert.equal(isSafeInternalPath("https://evil.example"), false);
  assert.equal(isSafeInternalPath("javascript:alert(1)"), false);
  assert.equal(isSafeInternalPath("/ok\nHeader: bad"), false);
  assert.equal(isSafeInternalPath(""), false);
});

test("isSafeExternalHttpUrl allows https and loopback http, rejects dangerous schemes", () => {
  assert.equal(isSafeExternalHttpUrl("https://accounts.google.com/o/oauth2/auth"), true);
  assert.equal(isSafeExternalHttpUrl("http://127.0.0.1:8787/callback"), true);
  assert.equal(isSafeExternalHttpUrl("http://localhost:3001/callback"), true);
  assert.equal(isSafeExternalHttpUrl("http://[::1]:8080/callback"), true);
  assert.equal(isSafeExternalHttpUrl("http://evil.example/steal"), false);
  assert.equal(isSafeExternalHttpUrl("javascript:alert(1)"), false);
  assert.equal(isSafeExternalHttpUrl("data:text/html,<script>alert(1)</script>"), false);
  assert.equal(isSafeExternalHttpUrl("file:///etc/passwd"), false);
  assert.equal(isSafeExternalHttpUrl("vscode://callback"), false);
});

test("isSafeOAuthRedirectUrl allows https, loopback http, and native MCP schemes", () => {
  assert.equal(isSafeOAuthRedirectUrl("https://client.example/cb"), true);
  assert.equal(isSafeOAuthRedirectUrl("http://127.0.0.1:4321/cb"), true);
  assert.equal(isSafeOAuthRedirectUrl("zakurabot://oauth/callback"), true);
  assert.equal(isSafeOAuthRedirectUrl("vscode://zakura.auth/callback"), true);
  assert.equal(isSafeOAuthRedirectUrl("cursor://zakura.auth/callback"), true);
  assert.equal(isSafeOAuthRedirectUrl("vscode-insiders://zakura.auth/callback"), true);
  assert.equal(isSafeOAuthRedirectUrl("javascript:alert(document.domain)"), false);
  assert.equal(isSafeOAuthRedirectUrl("data:text/html,hi"), false);
  assert.equal(isSafeOAuthRedirectUrl("vbscript:msgbox(1)"), false);
  assert.equal(isSafeOAuthRedirectUrl("blob:https://example.com/123"), false);
  assert.equal(isSafeOAuthRedirectUrl("file:///etc/passwd"), false);
  assert.equal(isSafeOAuthRedirectUrl("http://remote.example/cb"), false);
});
