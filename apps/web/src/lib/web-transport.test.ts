import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import http from "node:http";
import https from "node:https";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test, { type TestContext } from "node:test";
import { fileURLToPath } from "node:url";
import viteConfig from "../../vite.config.ts";

test("Vite serves loopback only and validates both split and proxied API targets", t => {
  for (const key of ["VITE_API_BASE_URL", "NEXT_PUBLIC_API_BASE_URL", "ZAKURA_API_URL", "ZAKURA_DEV_HTTP",
    "ZAKURA_WEB_TLS_CERT_FILE", "ZAKURA_WEB_TLS_KEY_FILE"]) {
    const original = process.env[key];
    t.after(() => { if (original === undefined) delete process.env[key]; else process.env[key] = original; });
    process.env[key] = "";
  }
  const dev = () => viteConfig({ command: "serve", mode: "development" });
  const server = dev().server;
  assert.equal(server.host, "127.0.0.1");
  assert.equal(server.proxy["/api/"].target, "http://127.0.0.1:8787");
  assert.equal(server.proxy["/api/"].secure, true);
  assert.equal(server.proxy["/api/"].ws, true);
  process.env.ZAKURA_API_URL = "http://server:8787";
  assert.throws(dev, /HTTPS/);
  process.env.VITE_API_BASE_URL = "https://api.example.test";
  assert.equal(dev().server.proxy, undefined);
  process.env.VITE_API_BASE_URL = "http://api.example.test";
  assert.throws(dev, /HTTPS/);
});

const script = fileURLToPath(new URL("../../scripts/serve-static.mjs", import.meta.url));
const local = { HOSTNAME: "127.0.0.1", PORT: "0" };

async function startWeb(t: TestContext, config: Record<string, string>) {
  const child = spawn(process.execPath, [script], { env: { ...local, ...config } });
  t.after(() => { child.kill(); });
  let errors = "";
  child.stderr.on("data", chunk => { errors += chunk; });
  const started = await Promise.race([
    once(child.stdout, "data").then(([data]) => String(data)),
    once(child, "exit").then(() => { throw new Error(errors || "Web server exited before listening"); }),
  ]);
  return new URL(started.trim().split(" ").at(-1)!);
}

test("static listener fails closed without TLS, or on invalid public/proxy URLs", () => {
  for (const values of [
    {},
    { ZAKURA_DEV_HTTP: "1", ZAKURA_WEB_TLS_KEY_FILE: "incomplete" },
    { ZAKURA_DEV_HTTP: "1", ZAKURA_PUBLIC_API_URL: "http://api.example.test" },
    { ZAKURA_DEV_HTTP: "1", ZAKURA_API_URL: "http://server:8787" },
    { ZAKURA_DEV_HTTP: "1", ZAKURA_API_URL: "https://user:secret@api.example.test" },
  ]) {
    const child = spawnSync(process.execPath, [script], { env: { ...local, ...values }, timeout: 3000 });
    assert.equal(child.status, 1);
    assert.doesNotMatch(String(child.stderr), /secret/);
  }
});

test("static HTTP development stays on loopback and exposes only the explicit dev flag", { timeout: 5000 }, async t => {
  const web = await startWeb(t, { HOSTNAME: "0.0.0.0", ZAKURA_DEV_HTTP: "1", ZAKURA_API_URL: "http://127.0.0.1:8787" });
  assert.equal(web.hostname, "127.0.0.1");
  assert.equal(web.protocol, "http:");
  const config = await (await fetch(new URL("/config.js", web))).text();
  assert.match(config, /"devHttp":true/);
  assert.doesNotMatch(config, /8787/);
  const req = http.get(web, { path: "//127.0.0.1:8787/api/me" });
  const [response] = await once(req, "response");
  assert.equal(response.statusCode, 400);
  response.resume();
});

test("static HTTPS and WebSocket proxy verify their TLS peer, reject untrusted and wrong-host certificates", { timeout: 15000 }, async t => {
  if (spawnSync("openssl", ["version"]).error) return t.skip("OpenSSL needed to generate an ephemeral test certificate");
  const dir = mkdtempSync(join(tmpdir(), "web-transport-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const key = join(dir, "key.pem");
  const cert = join(dir, "cert.pem");
  const generated = spawnSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
    "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost", "-keyout", key, "-out", cert]);
  assert.equal(generated.status, 0, String(generated.stderr));
  const ca = readFileSync(cert);
  const api = https.createServer({ key: readFileSync(key), cert: ca }, (req, res) => {
    assert.equal(req.headers["x-forwarded-proto"], undefined);
    res.end(req.url);
  });
  api.on("upgrade", (req, socket) => {
    assert.equal(req.url, "/api/socket.io?EIO=4&transport=websocket");
    assert.equal(req.headers.origin, web.origin);
    // RFC 6455 example key/accept for this local upgrade fixture.
    socket.end("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n");
  });
  const handshakes: string[] = [];
  api.on("secureConnection", socket => handshakes.push(socket.getProtocol()!));
  api.listen(0, local.HOSTNAME);
  await once(api, "listening");
  t.after(() => { api.close(); api.closeAllConnections(); });
  const port = (api.address() as AddressInfo).port;
  const config = {
    ZAKURA_WEB_TLS_CERT_FILE: cert, ZAKURA_WEB_TLS_KEY_FILE: key,
    ZAKURA_API_URL: `https://localhost:${port}`, NODE_EXTRA_CA_CERTS: cert,
    NODE_OPTIONS: "--dns-result-order=ipv4first",
  };
  const web = await startWeb(t, config);
  web.hostname = "localhost";
  const opts = { ca, family: 4 };
  const get = async (base: URL) => {
    const req = https.get(`https://localhost:${base.port}/api/me?q=1`, { ...opts, headers: { "X-Forwarded-Proto": "http" } });
    const [res] = await once(req, "response");
    assert.equal(res.socket.getProtocol(), "TLSv1.3");
    let body = "";
    for await (const chunk of res) body += chunk;
    return [res.statusCode, body];
  };
  assert.deepEqual(await get(web), [200, "/api/me?q=1"]);
  assert.deepEqual(await get(web), [200, "/api/me?q=1"]);
  assert.deepEqual(handshakes, ["TLSv1.3"]); // HTTP keep-alive, no TLS handshake per request
  const upgrade = https.get(new URL("/api/socket.io?EIO=4&transport=websocket", web), {
    ...opts, headers: { Origin: web.origin, Upgrade: "websocket", Connection: "Upgrade",
      "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Version": "13" },
  });
  const [response, socket] = await once(upgrade, "upgrade");
  assert.equal(response.statusCode, 101);
  assert.equal(socket.getProtocol(), "TLSv1.3");
  socket.destroy();
  // The upgrade can reuse the idle HTTP connection too.
  assert.ok(handshakes.every(version => version === "TLSv1.3"));
  t.diagnostic(`Upstream: ${handshakes.length} TLSv1.3 handshake(s) for two GETs + one WebSocket upgrade`);
  for (const override of [{ NODE_EXTRA_CA_CERTS: "" }, { ZAKURA_API_URL: `https://127.0.0.1:${port}` }]) {
    const rejected = await startWeb(t, { ...config, ...override });
    assert.deepEqual(await get(rejected), [502, '{"error":"API connection failed"}']);
  }
  // Explicit validity dates are supported by OpenSSL 3.4+.
  if (String(spawnSync("openssl", ["req", "-help"]).stderr).includes("-not_after")) {
    const expired = join(dir, "expired.pem");
    const result = spawnSync("openssl", ["req", "-x509", "-key", key, "-subj", "/CN=localhost",
      "-addext", "subjectAltName=DNS:localhost", "-not_before", "20200101000000Z", "-not_after", "20210101000000Z", "-out", expired]);
    assert.equal(result.status, 0, String(result.stderr));
    api.setSecureContext({ key: readFileSync(key), cert: readFileSync(expired) });
    const rejected = await startWeb(t, { ...config, NODE_EXTRA_CA_CERTS: expired });
    assert.equal((await get(rejected))[0], 502);
    t.diagnostic("Expired upstream certificate rejected");
  }
});
