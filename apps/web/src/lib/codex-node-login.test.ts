import assert from "node:assert/strict";
import test from "node:test";
import { classifyAcpAuthError } from "./acp-auth-errors";
import { codexNodeTicketPath, watchCodexNodeLogin } from "./codex-node-login";

function bridge() {
  const controller = new AbortController();
  const codes: string[] = [];
  let closed = false;
  const socket = { close() { closed = true; } } as WebSocket;
  const result = watchCodexNodeLogin(socket, controller.signal, code => codes.push(code));
  const send = (value: unknown) => socket.onmessage?.({ data: JSON.stringify(value) } as MessageEvent);
  return { controller, codes, result, send, closed: () => closed };
}

test("only the explicit issuer region denial selects automatic node login", () => {
  assert.equal(classifyAcpAuthError({ body: { code: "codex_server_region_unsupported" }, status: 409 }).kind, "server_region");
  assert.notEqual(classifyAcpAuthError({ message: "unsupported_country_region_territory", status: 403 }).kind, "server_region");
  const profile = "codex.p-0123456789abcdef";
  assert.equal(codexNodeTicketPath({ spaceId: "space" }, profile), `/api/spaces/space/acp/agents/${profile}/terminal-ticket`);
  assert.equal(codexNodeTicketPath("agent", profile), `/api/agents/agent/terminal-ticket?adapterId=${profile}`);
  assert.throws(() => codexNodeTicketPath("agent", "codex/other"));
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
