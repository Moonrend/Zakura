import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, appendFileSync, watch } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import crypto from "node:crypto";

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const exe = process.platform === "win32" ? "zakura-server.exe" : "zakura-server";
const binPath = path.join(root, "bin", exe);
const envFile = path.join(root, "data", "dev.env");

function loadEnvFile(file) {
  if (!existsSync(file)) return;
  for (const line of readFileSync(file, "utf8").split(/\r?\n/)) {
    const m = line.match(/^\s*([A-Z_]+)\s*=\s*(.*)\s*$/);
    if (m && process.env[m[1]] === undefined) process.env[m[1]] = m[2];
  }
}

loadEnvFile(envFile);

function ensureSecret() {
  const secret = process.env.ZAKURA_SECRET;
  if (secret && secret.length >= 32) return;
  const generated = crypto.randomBytes(48).toString("hex").toUpperCase();
  process.env.ZAKURA_SECRET = generated;
  mkdirSync(path.dirname(envFile), { recursive: true });
  appendFileSync(envFile, `ZAKURA_SECRET=${generated}\n`, "utf8");
  console.log(`[dev] generated ZAKURA_SECRET and appended to ${envFile}`);
}

ensureSecret();

const defaults = {
  ZAKURA_DEV_HTTP: "1",
  LISTEN_ADDR: "127.0.0.1:8787",
  DATABASE_URL: "file:./data/zakura.db",
  PUBLIC_BASE_URL: "http://localhost:8787",
  WEB_PUBLIC_URL: "http://localhost:3001",
  CORS_ALLOWED_ORIGINS: "http://127.0.0.1:3001",
  ALLOW_PRIVATE_UPSTREAMS: "true",
  CGO_ENABLED: "1",
};
for (const [key, value] of Object.entries(defaults)) {
  if (!process.env[key]) process.env[key] = value;
}

const agentRoot = path.join(root, "..", "agent");
const agentVersionFile = path.join(agentRoot, "dist", "VERSION");
if (!existsSync(agentVersionFile) && existsSync(path.join(agentRoot, "scripts", "pack.sh"))) {
  console.log("[dev] packing zakura-agent binaries ...");
  const pack = spawnSync("bash", ["scripts/pack.sh"], {
    cwd: agentRoot,
    env: process.env,
    stdio: "inherit",
    windowsHide: true,
  });
  if (pack.status !== 0) {
    process.exit(pack.status ?? 1);
  }
}

mkdirSync(path.join(root, "data"), { recursive: true });
mkdirSync(path.dirname(binPath), { recursive: true });

function buildServer() {
  console.log("[dev] building zakura-server ...");
  const build = spawnSync("go", ["build", "-o", binPath, "./cmd/zakura-server"], {
    cwd: root,
    env: process.env,
    stdio: "inherit",
    windowsHide: true,
  });
  return build.status === 0;
}

if (!buildServer()) {
  process.exit(1);
}

let server = null;
let exiting = false;
let reloading = false;

function startServer() {
  console.log("[dev] starting zakura-server on", process.env.PUBLIC_BASE_URL);
  const child = spawn(binPath, [], {
    cwd: root,
    env: process.env,
    stdio: "inherit",
    windowsHide: true,
  });
  server = child;
  child.on("exit", (code) => {
    if (reloading) return;
    if (!exiting) {
      process.exit(code ?? 0);
    }
  });
}

startServer();

let debounceTimer = null;
function scheduleReload(changedFile) {
  if (exiting) return;
  if (debounceTimer) clearTimeout(debounceTimer);
  debounceTimer = setTimeout(() => {
    debounceTimer = null;
    if (exiting || reloading) return;
    console.log(`[dev] source changed (${changedFile}), rebuilding zakura-server ...`);
    if (!buildServer()) {
      console.error("[dev] build failed; keeping current zakura-server running");
      return;
    }
    if (!server) {
      startServer();
      return;
    }
    reloading = true;
    const prev = server;
    prev.once("exit", () => {
      reloading = false;
      if (!exiting) startServer();
    });
    prev.kill("SIGTERM");
  }, 500);
}

if (process.env.ZAKURA_DEV_NO_WATCH !== "1") {
  for (const dir of ["cmd", "internal"]) {
    const target = path.join(root, dir);
    if (!existsSync(target)) continue;
    try {
      watch(target, { recursive: true }, (_event, filename) => {
        if (!filename) return;
        const f = String(filename);
        if (f.endsWith("_test.go")) return;
        if (f.endsWith(".go") || f.endsWith(".sql") || f.endsWith(".json")) {
          scheduleReload(path.join(dir, f));
        }
      });
    } catch {
      // recursive fs.watch unsupported on some platforms; manual restart still works
    }
  }
}

function shutdown(signal) {
  if (exiting) return;
  exiting = true;
  if (debounceTimer) clearTimeout(debounceTimer);
  if (server) {
    server.once("exit", () => process.exit(0));
    server.kill(signal);
  } else {
    process.exit(0);
  }
}
process.on("SIGINT", () => shutdown("SIGINT"));
process.on("SIGTERM", () => shutdown("SIGTERM"));
