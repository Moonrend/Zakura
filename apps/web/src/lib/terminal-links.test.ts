import assert from "node:assert/strict";
import test from "node:test";
import { createTerminalOutput, terminalHref } from "./terminal-links.ts";

function session() {
  let text = "";
  const opened: string[] = [];
  const output = createTerminalOutput(chunk => { text += chunk; }, href => opened.push(href));
  return { ...output, opened, text: () => text };
}

const device = "https://github.com/login/device";
const login = "https://auth.openai.com/oauth/authorize?client_id=test&state=xyz%2B123";
const linked = (href: string) => `\x1b]8;;${href}\x1b\\${href}\x1b]8;;\x1b\\`;

test("plain URLs survive every frame boundary, colors and trailing punctuation", () => {
  const line = `登录 (\x1b[34m${login}\x1b[0m) 或 ${device}。\r\n`;
  for (let n = 1; n < line.length; n++) {
    const s = session();
    s.push(line.slice(0, n));
    s.push(line.slice(n));
    s.flush();
    assert.equal(s.text(), `登录 (\x1b[34m${linked(login)}\x1b[0m) 或 ${linked(device)}。\r\n`, `split at ${n}`);
    assert.deepEqual(s.opened, [login]);
  }
});

test("preserves existing OSC 8 links and ignores titles, control strings and link labels", () => {
  const s = session();
  const raw = `\x1b]0;${login}\x07\x1bP${login}\x1b\\\x1b]8;id=test;${device}\x1b\\${login}\x1b]8;;\x07`;
  for (const ch of raw) s.push(ch);
  s.flush();
  assert.equal(s.text(), raw);
  assert.deepEqual(s.opened, [device]);
});

test("manual navigation and automatic provider login use different trust boundaries", () => {
  for (const raw of ["javascript:alert(1)", "file:///home", "http://example.org/", "https://x@y.org", "https://x\n.org", "https://x\\y", "//example.org"]) {
    assert.equal(terminalHref(raw), undefined);
  }
  const s = session();
  for (const raw of ["http://127.0.0.1:3000/login", "https://github.com/help", "https://auth.openai.com.fake.org/device", "https://accounts.google.com:8443/oauth2/authorize"]) {
    assert.equal(terminalHref(raw), raw);
    s.push(`(${raw}).\r\n`);
    assert.ok(s.text().includes(linked(raw)));
  }
  assert.deepEqual(s.opened, []);
});

test("reset drops stale partial output and replay never reopens login", () => {
  const s = session();
  s.push(login);
  s.reset();
  s.push(device);
  s.flush();
  s.reset();
  s.push(device + "\r\n");
  assert.deepEqual(s.opened, [device]);
  assert.equal(s.text(), `\x1bc${linked(device)}\x1bc${linked(device)}\r\n`);
});

test("long bare and OSC 8 links keep the full URL outside the core's OSC buffer", () => {
  const href = login + "a".repeat(1500);
  for (const raw of [href + "\r\n", `\x1b]8;id=test;${href}\x07Login\x1b]8;;\x07`]) {
    const s = session();
    s.push(raw.slice(0, 700));
    s.push(raw.slice(700));
    s.flush();
    const target = s.text().match(/\x1b\]8;;([^\x1b\x07]+)/)?.[1];
    assert.ok(target && target.length < 500);
    assert.equal(s.resolve(target), href);
    assert.deepEqual(s.opened, [href]);
  }
});

test("oversized terminal control strings are passed through unchanged", () => {
  const raw = `\x1b]0;${"x".repeat(12000)}${login}\x07`;
  const s = session();
  for (let i = 0; i < raw.length; i += 900) s.push(raw.slice(i, i + 900));
  s.flush();
  assert.equal(s.text(), raw);
  assert.deepEqual(s.opened, []);
});
