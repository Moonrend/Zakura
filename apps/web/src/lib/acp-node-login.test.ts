import assert from "node:assert/strict";
import test from "node:test";
import { classifyAcpAuthError } from "./acp-auth-errors";
import { acpDeviceLoginMode, nodeLoginTicketPath, codexVerificationUrl, requestCodexDeviceCode, watchNodeLogin } from "./acp-node-login";

function bridge(adapter: "codex" | "grok" = "codex") {
  const controller = new AbortController();
  const codes: string[] = [];
  const links: string[] = [];
  let closed = false;
  const socket = { close() { closed = true; } } as WebSocket;
  const result = watchNodeLogin(socket, controller.signal, adapter, ({ code, uri }) => { codes.push(code); links.push(uri); });
  const send = (value: unknown) => socket.onmessage?.({ data: JSON.stringify(value) } as MessageEvent);
  return { controller, codes, links, result, send, closed: () => closed };
}

test("Codex requests a fresh code for a rejected login and uses the CLI directly for self setup", async (t) => {
  const profile = { id: "codex.p-0123456789abcdef", setupMode: "oauth" } as const;
  assert.equal(acpDeviceLoginMode(profile), "device");
  assert.equal(acpDeviceLoginMode({ ...profile, setupMode: "self" }), "node");
  assert.equal(acpDeviceLoginMode({ ...profile, command: "custom" }), undefined);
  assert.equal(acpDeviceLoginMode({ ...profile, setupMode: "api_key" }), undefined);
  assert.equal(acpDeviceLoginMode({ ...profile, modelProvider: "zakura" }), undefined);
  assert.equal(acpDeviceLoginMode({ ...profile, id: "cursor" }), undefined);
  const signal = new AbortController().signal;
  const calls: string[] = [];
  t.mock.method(globalThis, "fetch", async (url: unknown) => {
    calls.push(String(url));
    return Response.json({ device: { status: "pending", userCode: "ABCD-12345" } });
  });
  assert.equal(await requestCodexDeviceCode("agent", profile.id, signal, true), null);
  assert.equal((await requestCodexDeviceCode("agent", profile.id, signal, false))?.userCode, "ABCD-12345");
  assert.deepEqual(calls, [`/api/agents/agent/acp/agents/${profile.id}/oauth/device/start?reauthorize=1`]);
});

test("only the explicit issuer region denial selects automatic node login", () => {
  assert.equal(classifyAcpAuthError({ body: { code: "codex_server_region_unsupported" }, status: 409 }).kind, "server_region");
  assert.notEqual(classifyAcpAuthError({ message: "unsupported_country_region_territory", status: 403 }).kind, "server_region");
  const profile = "codex.p-0123456789abcdef";
  assert.equal(nodeLoginTicketPath({ spaceId: "space" }, profile), `/api/spaces/space/acp/agents/${profile}/terminal-ticket`);
  assert.equal(nodeLoginTicketPath("agent", profile), `/api/agents/agent/terminal-ticket?adapterId=${profile}`);
  assert.throws(() => nodeLoginTicketPath("agent", "codex/other"));
});

test("Grok native accounts use node device login in settings and before the first turn", () => {
  for (const id of ["grok", "grok.p-0123456789abcdef"]) {
    const setup = { id, setupMode: "oauth" } as const;
    assert.equal(acpDeviceLoginMode(setup), "node");
    assert.equal(acpDeviceLoginMode({ ...setup, setupMode: "self" }), "node");
    assert.equal(acpDeviceLoginMode({ ...setup, setupMode: "api_key" }), undefined);
    assert.equal(acpDeviceLoginMode({ ...setup, command: "custom" }), undefined);
    assert.equal(acpDeviceLoginMode({ ...setup, modelProvider: "zakura" }), undefined);
    assert.equal(acpDeviceLoginMode({ ...setup, env: { XAI_API_KEY: "set" } }), undefined);
    assert.equal(nodeLoginTicketPath("a", id), `/api/agents/a/terminal-ticket?adapterId=${id}`);
    assert.equal(nodeLoginTicketPath({ spaceId: "s" }, id), `/api/spaces/s/acp/agents/${id}/terminal-ticket`);
  }
});

test("Grok Build CLI challenge survives split frames and completes only after the saved login", async () => {
  const b = bridge("grok");
  const uri = "https://accounts.x.ai/device?user_code=TEST-1234";
  const text = `\r\nTo sign in, open this URL in your browser:\r\n\r\n  ${uri}\r\n\r\n  (Could not open browser automatically — open the URL above manually.)\r\n\r\nConfirm this code in your browser:\r\n\r\n  \x1b[94mTEST-1234\x1b[0m\r`;
  b.send({ type: "ready" });
  for (const data of text) b.send({ type: "output", data });
  assert.deepEqual(b.codes, []);
  b.send({ type: "output", data: "\nWaiting for authorization...\n" });
  b.send({ type: "output", data: text + "\n" });
  assert.deepEqual(b.codes, ["TEST-1234"]);
  assert.deepEqual(b.links, [uri]);
  assert.equal(b.closed(), false);
  b.send({ type: "exit", code: 0 });
  await b.result;
  assert.ok(b.closed());
});

test("Grok rejects loopback, third-party, mismatched and cross-adapter challenges", async () => {
  const b = bridge("grok");
  for (const uri of ["https://auth.x.ai/oauth2/authorize?redirect_uri=http://127.0.0.1", "https://accounts.x.ai.evil.test/device", "https://accounts.x.ai/device?user_code=WRONG", codexVerificationUrl]) {
    b.send({ type: "output", data: `${uri}\nConfirm this code in your browser:\n\n TEST-1234\n` });
  }
  assert.deepEqual(b.codes, []);
  b.send({ type: "exit", code: 1 });
  await assert.rejects(b.result, /Grok/);
});

test("native Codex login reads a split ANSI challenge once and waits for verified exit", async () => {
  const b = bridge();
  const text = "\r\n   \x1b[94mhttps://auth.openai.com/codex/device\x1b[0m\r\n\r\n2. Enter this one-time code \x1b[90m(expires in 15 minutes)\x1b[0m\r\n   \x1b[94mABCD-12345\x1b[0m\r\n\r\n";
  for (const data of text) b.send({ type: "output", data });
  b.send({ type: "output", data: text });
  assert.deepEqual(b.codes, ["ABCD-12345"]);
  assert.equal(b.closed(), false);
  b.send({ type: "exit", code: 0 });
  await b.result;
  assert.equal(b.closed(), true);
});

test("node login reads complete device codes across OSC links and terminal redraws", async () => {
  for (const code of ["ABC-123-XYZ", "ABCD-1234", "ABCDE-12345", "12345678"]) {
    const b = bridge();
    b.send({ type: "ready" });
    const text = `\x1b]0;${codexVerificationUrl}\x07\x1b[2K  \x1b]8;;${codexVerificationUrl}\x1b\\${codexVerificationUrl}\x1b]8;;\x1b\\\r\n2. Enter this one-time code\r\n  \x1b[1;94m${code}\x1b[0m\x1b[K\r`;
    for (const data of text) b.send({ type: "output", data });
    assert.deepEqual(b.codes, []);
    b.send({ type: "output", data: "\n" });
    assert.deepEqual(b.codes, [code]);
    b.send({ type: "exit", code: 0 });
    await b.result;
  }
});

test("an unrecognized node prompt stops waiting and closes the login socket", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const b = bridge();
  b.send({ type: "ready" });
  b.send({ type: "output", data: `\x1b]0;${codexVerificationUrl}\x07\nABCD-1234\n` });
  t.mock.timers.tick(60_000);
  await assert.rejects(b.result, /设备码/);
  assert.deepEqual(b.codes, []);
  assert.equal(b.closed(), true);
});

test("unknown URLs, incomplete codes and malformed exit statuses cannot confirm login", async () => {
  const b = bridge();
  b.send({ type: "output", data: "https://auth.openai.com/codex/device?unsafe\nABCD-1234\nhttps://auth.openai.com/codex/device\nABCD-1234" });
  assert.deepEqual(b.codes, []);
  b.send({ type: "exit", code: "0" });
  await assert.rejects(b.result, /未能完成/);
});

test("closing the device panel disconnects the native login and ignores late frames", async () => {
  const b = bridge();
  b.controller.abort();
  b.send({ type: "exit", code: 0 });
  await assert.rejects(b.result, { name: "AbortError" });
  assert.equal(b.closed(), true);
});
