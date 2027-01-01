import assert from "node:assert/strict";
import test from "node:test";
import { createTerminalOutput, piLoginInput, terminalHref } from "./terminal-links.ts";
import { mergeLoginPoll } from "./subscription-login.ts";

test("interactive login uses exact official paths from the pinned CLI images", () => {
  for (const href of ["https://www.kimi.com/code/authorize_device", "https://vercel.com/oauth/device?user_code=test", "https://claude.com/cai/oauth/authorize?code=true", "https://accounts.x.ai/device", "https://accounts.google.com/o/oauth2/v2/auth"]) {
    const s = session();
    s.push(`https://${new URL(href).host}/docs\r\n${href}\r\n`);
    assert.deepEqual(s.opened, [href]);
  }
});

test("Cursor offers the CLI login URL once, across terminal frames", () => {
  const s = session();
  const href = "https://cursor.com/loginDeepControl?challenge=fixture&uuid=test&mode=login&redirectTarget=cli";
  s.push("https://cursor.com/loginDeepControl?mode=other\r\n");
  s.push("Open a browser and navigate to this link: " + href.slice(0, 42));
  s.push(href.slice(42) + "\r\n" + href + "\r\n");
  assert.deepEqual(s.opened, [href]);
});

test("Pi waits for the editor and submits only one login even on redraw", () => {
  const sent: string[] = [];
  const push = piLoginInput(data => sent.push(data));
  push("Loading… /login\r\n0.");
  assert.deepEqual(sent, []);
  push("0%/0 (auto) unknown");
  assert.deepEqual(sent, []);
  push("Warning: No models available. Use /lo");
  push("gin to log into a provider via OAuth or API key.");
  push("\x1b[2K/log");
  assert.deepEqual(sent, ["/login"]);
  push("in\r\n");
  push("0.0%/0 /login");
  assert.deepEqual(sent, ["/login", "\r"]);
});

test("polling preserves the active device code and discards it on completion", () => {
  const old = { loginId: "1", status: "pending", verificationUrl: "https://accounts.x.ai/device", userCode: "1234", interval: 3 };
  const next = { loginId: "1", status: "pending", interval: 8 };
  assert.deepEqual(mergeLoginPoll(old, next), { ...old, interval: 8 });
  assert.equal(mergeLoginPoll(old, { ...next, loginId: "2" }), old);
  const done = { loginId: "1", status: "complete" };
  assert.equal(mergeLoginPoll(old, done), done);
});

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

test("only recognized sign-in routes are highlighted as login links", () => {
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
