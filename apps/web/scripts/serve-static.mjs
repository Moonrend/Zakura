import { createReadStream, existsSync, statSync } from "node:fs";
import http from "node:http";
import https from "node:https";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const distDir = path.resolve(__dirname, "../dist");
const port = Number(process.env.PORT || 3001);
const host = process.env.HOSTNAME || "0.0.0.0";

const publicApiBase = (
  process.env.ZAKURA_PUBLIC_API_URL ||
  process.env.VITE_API_BASE_URL ||
  process.env.NEXT_PUBLIC_API_BASE_URL ||
  ""
)
  .trim()
  .replace(/\/+$/, "");

const proxyApiTarget = publicApiBase
  ? ""
  : (process.env.ZAKURA_API_URL || "").trim().replace(/\/+$/, "");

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
  ".xml": "application/xml; charset=utf-8",
  ".txt": "text/plain; charset=utf-8",
};

function proxyHttp(req, res) {
  const target = new URL(req.url || "/", proxyApiTarget);
  const client = target.protocol === "https:" ? https : http;
  const upstream = client.request(
    target,
    {
      method: req.method,
      headers: { ...req.headers, host: target.host },
    },
    (upRes) => {
      res.writeHead(upRes.statusCode || 502, upRes.headers);
      upRes.pipe(res);
    },
  );
  upstream.on("error", (err) => {
    if (!res.headersSent) {
      res.writeHead(502, { "Content-Type": "application/json; charset=utf-8" });
    }
    res.end(JSON.stringify({ error: err.message }));
  });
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

const server = http.createServer((req, res) => {
  const parsed = new URL(req.url || "/", `http://${req.headers.host || "localhost"}`);
  const reqPath = decodeURIComponent(parsed.pathname);

  if (reqPath === "/config.js") {
    const payload = publicApiBase ? { apiBaseUrl: publicApiBase } : {};
    res.writeHead(200, {
      "Content-Type": "application/javascript; charset=utf-8",
      "Cache-Control": "no-store",
    });
    res.end(`window.__ZAKURA_CONFIG__ = ${JSON.stringify(payload)};\n`);
    return;
  }

  if (proxyApiTarget && reqPath.startsWith("/api/")) {
    proxyHttp(req, res);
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
    if (!(req.url || "").startsWith("/api/")) {
      socket.destroy();
      return;
    }
    const target = new URL(req.url || "/", proxyApiTarget);
    const client = target.protocol === "https:" ? https : http;
    const proxyReq = client.request(target, {
      method: req.method,
      headers: { ...req.headers, host: target.host },
    });
    proxyReq.on("upgrade", (proxyRes, proxySocket, proxyHead) => {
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
  console.log(`zakura-web static server listening on http://${host}:${port}`);
});
