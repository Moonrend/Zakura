import { createReadStream, existsSync, readFileSync, statSync } from "node:fs";
import http from "node:http";
import https from "node:https";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { apiBase, isLoopback, stripForwardingHeaders } from "../src/lib/transport.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const distDir = path.resolve(__dirname, "../dist");
const port = Number(process.env.PORT || 3001);
const certFile = process.env.ZAKURA_WEB_TLS_CERT_FILE;
const keyFile = process.env.ZAKURA_WEB_TLS_KEY_FILE;
const devHttp = !certFile && !keyFile && process.env.ZAKURA_DEV_HTTP === "1";
const host = devHttp ? "127.0.0.1" : process.env.HOSTNAME || "127.0.0.1";
const publicApiBase = apiBase(
  process.env.ZAKURA_PUBLIC_API_URL || process.env.VITE_API_BASE_URL || process.env.NEXT_PUBLIC_API_BASE_URL,
  devHttp,
);
const proxyApiTarget = publicApiBase ? "" : apiBase(process.env.ZAKURA_API_URL, devHttp);
if (!devHttp && (!certFile || !keyFile)) {
  throw new Error("Set ZAKURA_WEB_TLS_CERT_FILE and ZAKURA_WEB_TLS_KEY_FILE, or ZAKURA_DEV_HTTP=1 for loopback development");
}
const server = devHttp ? http.createServer() : https.createServer({
  cert: readFileSync(certFile),
  key: readFileSync(keyFile),
  minVersion: "TLSv1.2",
});

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".mjs": "application/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".webmanifest": "application/manifest+json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".gif": "image/gif",
  ".webp": "image/webp",
  ".ico": "image/x-icon",
  ".wasm": "application/wasm",
  ".woff": "font/woff",
  ".woff2": "font/woff2",
  ".ttf": "font/ttf",
};

// Accept origin-form requests only. Never use a client-supplied authority to
// resolve the upstream URL, for either HTTP or WebSocket upgrades.
function requestUrl(req) {
  const raw = req.url || "/";
  if (!raw.startsWith("/") || raw.startsWith("//") || /[\\#]/.test(raw)) return null;
  try {
    if (devHttp && !isLoopback(new URL(`http://${req.headers.host}`).hostname)) return null;
    return new URL(raw, "https://localhost");
  } catch {
    return null;
  }
}

function proxyRequest(req, url, onResponse) {
  const target = new URL(`${proxyApiTarget}${url.pathname}${url.search}`);
  const client = target.protocol === "https:" ? https : http;
  const headers = { ...req.headers, host: target.host };
  stripForwardingHeaders(headers);
  // Node's normal trust store (including NODE_EXTRA_CA_CERTS) and hostname checks.
  return client.request(target, {
    method: req.method,
    headers,
    rejectUnauthorized: true,
    minVersion: "TLSv1.2",
  }, onResponse);
}

function proxyHttp(req, res, url) {
  const upstream = proxyRequest(req, url, (upRes) => {
    res.writeHead(upRes.statusCode || 502, upRes.headers);
    upRes.pipe(res);
  });
  upstream.on("error", () => {
    if (res.headersSent) return res.destroy();
    res.writeHead(502, { "Content-Type": "application/json; charset=utf-8" });
    res.end(JSON.stringify({ error: "API connection failed" }));
  });
  res.on("close", () => { if (!res.writableEnded) upstream.destroy(); });
  req.pipe(upstream);
}

function sendFile(res, filePath) {
  const ext = path.extname(filePath).toLowerCase();
  const contentType = MIME[ext] || "application/octet-stream";
  const immutable = filePath.includes(`${path.sep}assets${path.sep}`);
  res.writeHead(200, {
    "Content-Type": contentType,
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "strict-origin-when-cross-origin",
    "X-Frame-Options": "DENY",
    "Cache-Control": immutable
      ? "public, max-age=31536000, immutable"
      : "no-cache",
  });
  createReadStream(filePath).pipe(res);
}

server.on("request", (req, res) => {
  const parsed = requestUrl(req);
  if (!parsed) return res.writeHead(400).end();
  if (proxyApiTarget && parsed.pathname.startsWith("/api/")) {
    proxyHttp(req, res, parsed);
    return;
  }
  let reqPath;
  try {
    reqPath = decodeURIComponent(parsed.pathname);
  } catch {
    return res.writeHead(400).end();
  }
  if (reqPath === "/config.js") {
    const payload = {
      ...(publicApiBase || proxyApiTarget ? { apiBaseUrl: publicApiBase } : {}),
      ...(devHttp ? { devHttp: true } : {}),
    };
    res.writeHead(200, {
      "Content-Type": "application/javascript; charset=utf-8",
      "Cache-Control": "no-store",
    });
    res.end(`window.__ZAKURA_CONFIG__ = ${JSON.stringify(payload)};\n`);
    return;
  }

  const normalized = path.normalize(reqPath).replace(/^(\.\.(\/|\\|$))+/, "");
  const candidate = path.join(distDir, normalized);
  if (candidate.startsWith(distDir) && existsSync(candidate)) {
    const st = statSync(candidate);
    if (st.isFile()) {
      sendFile(res, candidate);
      return;
    }
  }

  // Missing static asset requests (e.g. /assets/foo.js) return 404 rather than HTML
  if (reqPath.startsWith("/assets/") || /\.[a-zA-Z0-9]{2,8}$/.test(reqPath)) {
    res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("Not Found");
    return;
  }

  const indexHtml = path.join(distDir, "index.html");
  if (!existsSync(indexHtml)) {
    res.writeHead(500, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("Static bundle not built. Run `pnpm --filter @zakura/web build` first.");
    return;
  }
  sendFile(res, indexHtml);
});

if (proxyApiTarget) {
  server.on("upgrade", (req, socket, head) => {
    const parsed = requestUrl(req);
    if (!parsed?.pathname.startsWith("/api/") || req.headers.upgrade?.toLowerCase() !== "websocket") {
      socket.destroy();
      return;
    }
    const proxyReq = proxyRequest(req, parsed, (res) => {
      res.resume();
      socket.destroy(); // do not follow a redirect or hang when an upgrade is rejected
    });
    socket.on("error", () => proxyReq.destroy());
    socket.once("close", () => proxyReq.destroy());
    proxyReq.on("upgrade", (proxyRes, proxySocket, proxyHead) => {
      proxySocket.on("error", () => socket.destroy());
      socket.once("close", () => proxySocket.destroy());
      let rawHeaders = `HTTP/1.1 ${proxyRes.statusCode || 101} ${proxyRes.statusMessage || "Switching Protocols"}\r\n`;
      for (let i = 0; i < proxyRes.rawHeaders.length; i += 2) {
        rawHeaders += `${proxyRes.rawHeaders[i]}: ${proxyRes.rawHeaders[i + 1]}\r\n`;
      }
      rawHeaders += "\r\n";
      socket.write(rawHeaders);
      if (proxyHead?.length) socket.write(proxyHead);
      if (head?.length) proxySocket.write(head);
      proxySocket.pipe(socket).pipe(proxySocket);
    });
    proxyReq.on("error", () => socket.destroy());
    proxyReq.end();
  });
}

server.listen(port, host, () => {
  console.log(`zakura-web static server listening on ${devHttp ? "http" : "https"}://${host}:${server.address().port}`);
});
