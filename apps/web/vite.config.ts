import { readFileSync, realpathSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig, loadEnv, type ProxyOptions } from "vite";
import { apiBase, stripForwardingHeaders } from "./src/lib/transport.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const emptyModule = path.resolve(__dirname, "src/lib/empty-module.js");
// stream-diffs 自己依赖的那份 @pierre/diffs（pnpm 里与 stream-diffs 同级）
const pierreDiffsDist = path.join(realpathSync(path.resolve(__dirname, "node_modules/stream-diffs")), "../@pierre/diffs/dist");

export default defineConfig(({ command, mode, isPreview }) => {
  const env = loadEnv(mode, __dirname, ["VITE_", "NEXT_PUBLIC_", "ZAKURA_"]);
  const serve = command === "serve";
  const cert = serve && env.ZAKURA_WEB_TLS_CERT_FILE;
  const key = serve && env.ZAKURA_WEB_TLS_KEY_FILE;
  const devHttp = serve && !cert && !key && (!isPreview || env.ZAKURA_DEV_HTTP === "1");
  if (serve && !devHttp && (!cert || !key)) {
    throw new Error("Set ZAKURA_WEB_TLS_CERT_FILE and ZAKURA_WEB_TLS_KEY_FILE, or ZAKURA_DEV_HTTP=1 for loopback preview");
  }
  const https = cert && key ? { cert: readFileSync(cert), key: readFileSync(key) } : undefined;
  const publicApi = apiBase(env.VITE_API_BASE_URL || env.NEXT_PUBLIC_API_BASE_URL, devHttp);
  const target = serve && !publicApi
    ? apiBase(env.ZAKURA_API_URL || `${devHttp ? "http" : "https"}://127.0.0.1:8787`, devHttp)
    : "";
  const proxy: Record<string, ProxyOptions> | undefined = target ? {
    "/api/": {
      target,
      changeOrigin: true,
      secure: true,
      ws: true,
      bypass(req) { stripForwardingHeaders(req.headers); },
      configure(proxy) {
        // Vite's default HTTP proxy error handler logs req.url, including its query.
        proxy.on("error", (_err, req) => { req.url = req.url?.split("?")[0]; });
      },
    },
  } : undefined;
  const listener = { port: Number(process.env.PORT || 3001), host: "127.0.0.1", https, proxy };

  return {
    plugins: [react(), {
      name: "zakura-local-web",
      configResolved(config) {
        const host = (isPreview ? config.preview : config.server).host;
        if (devHttp && host !== "127.0.0.1" && host !== "::1" && host !== "localhost") {
          throw new Error("HTTP development must bind to loopback");
        }
      },
      configurePreviewServer(server) {
        if (!devHttp) return;
        // A production bundle has no import.meta.env.DEV. Opt in at runtime only.
        server.middlewares.use("/config.js", (_req, res) => {
          res.writeHead(200, { "Content-Type": "application/javascript", "Cache-Control": "no-store" });
          res.end("window.__ZAKURA_CONFIG__ = { devHttp: true };\n");
        });
      },
    }],
    envPrefix: ["VITE_", "NEXT_PUBLIC_"],
    resolve: {
      alias: [
        ...Object.entries({
          "@": path.resolve(__dirname, "src"),
          "next/navigation": path.resolve(__dirname, "src/spa/navigation.tsx"),
          "next/link": path.resolve(__dirname, "src/spa/link.tsx"),
          "next/dynamic": path.resolve(__dirname, "src/spa/dynamic.tsx"),
          "@d2lang/d2": emptyModule,
          "@antv/infographic": emptyModule,
          mermaid: emptyModule,
        }).map(([find, replacement]) => ({ find, replacement })),
        // 聊天代码块只需要 @pierre/diffs 的单文件高亮：精简入口见 src/components/markdown/pierre-diffs.js
        { find: /^@pierre\/diffs$/, replacement: path.resolve(__dirname, "src/components/markdown/pierre-diffs.js") },
        { find: /^pierre-diffs-dist\//, replacement: `${pierreDiffsDist}/` },
      ],
    },
    server: listener,
    preview: listener,
    optimizeDeps: {
      esbuildOptions: {
        target: "es2022",
      },
    },
    build: {
      outDir: "dist",
      emptyOutDir: true,
      target: "es2022",
      sourcemap: false,
    },
  };
});
