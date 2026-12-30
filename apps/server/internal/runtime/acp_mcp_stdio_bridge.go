// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"strings"
)

// acpMCPStdioDescriptor builds an ACP v1 McpServerStdio entry (untagged:
// {name, command, args, env}) that bridges standard input/output inside the ACP
// adapter's runtime environment to Zakura's single aggregated Streamable HTTP
// MCP endpoint (/mcp).
//
// Why this exists:
//   - Zakura aggregates all Space/Agent MCP instances (upstream HTTP, runner
//     stdio bridges, and Space/Agent builtin tools + policies + audit) into one
//     unified "/mcp" server ("zakura") gated by an expiring acpm_ grant.
//   - In ACP v1, HTTP MCP transport (mcpCapabilities.http) is optional, whereas
//     Stdio MCP transport is mandatory baseline support across all ACP agents.
//   - Passing credentials exclusively via McpServerStdio.env avoids writing
//     any grant token to /workspace or exposing it in process argv.
func (rt *acpLiveRuntime) acpMCPStdioDescriptor(ctx context.Context, gatewayURL, rawGrant string) map[string]any {
	if !rt.isContainerized() && rt.isWindowsHostNode(ctx) {
		return map[string]any{
			"name":    "zakura",
			"command": "node",
			"args":    []any{"-e", acpMCPStdioBridgeJS},
			"env": []any{
				map[string]any{"name": "ZAKURA_MCP_URL", "value": gatewayURL},
				map[string]any{"name": "ZAKURA_MCP_TOKEN", "value": rawGrant},
			},
		}
	}
	return map[string]any{
		"name":    "zakura",
		"command": "/bin/sh",
		"args":    []any{"-c", acpMCPStdioLauncher},
		"env": []any{
			map[string]any{"name": "ZAKURA_MCP_URL", "value": gatewayURL},
			map[string]any{"name": "ZAKURA_MCP_TOKEN", "value": rawGrant},
			map[string]any{"name": "ZAKURA_MCP_BRIDGE_JS", "value": acpMCPStdioBridgeJS},
			map[string]any{"name": "ZAKURA_MCP_BRIDGE_PY", "value": acpMCPStdioBridgePY},
		},
	}
}

func (rt *acpLiveRuntime) isContainerized() bool {
	return rt.containerID != "" || rt.adapterImage != "" || rt.writeMethod == "docker.exec.write"
}

func (rt *acpLiveRuntime) isWindowsHostNode(ctx context.Context) bool {
	platform := rt.runnerPlatform(ctx)
	return platform == "windows" || platform == "win32"
}

// runnerPlatform is the runner's reported OS (GOOS), or "" when unknown.
func (rt *acpLiveRuntime) runnerPlatform(ctx context.Context) string {
	if rt.runner == nil || rt.runner.nodeID == "" || rt.manager == nil || rt.manager.h == nil {
		return ""
	}
	h := rt.manager.h
	var raw string
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT COALESCE(host_info_json,'') FROM runtime_nodes WHERE tenant_id=? AND id=?`), rt.tenantID, rt.runner.nodeID).Scan(&raw); err != nil || raw == "" {
		return ""
	}
	var info map[string]any
	if json.Unmarshal([]byte(raw), &info) != nil {
		return ""
	}
	platform, _ := info["platform"].(string)
	return strings.ToLower(strings.TrimSpace(platform))
}

// acpMCPStdioLauncher prefers Node.js (npx adapter containers & workspace),
// falls back to Python 3 (uvx adapter containers), and finally falls back to a
// POSIX sh + curl relay (minimal binary adapter containers).
const acpMCPStdioLauncher = `if command -v node >/dev/null 2>&1; then
  exec node -e "$ZAKURA_MCP_BRIDGE_JS"
elif command -v python3 >/dev/null 2>&1; then
  exec python3 -u -c "$ZAKURA_MCP_BRIDGE_PY"
fi
set -u
tmpdir="$(mktemp -d 2>/dev/null || mktemp -d -t zakura-mcp)"
sid=""
proto=""
# Reads one JSON-RPC message and prints the MCP-Protocol-Version, Mcp-Method
# and Mcp-Name headers (mode=method prints the method, mode=version the
# result.protocolVersion of a reply). Strings are records split on quotes, so
# large arguments are skipped without per-character work.
hdr_awk='
function hexv(t,   i, v) { v = 0; for (i = 1; i <= 4; i++) v = v * 16 + index("0123456789abcdef", tolower(substr(t, i, 1))) - 1; return v }
function utf8(c) {
  if (c < 128) return sprintf("%c", c)
  if (c < 2048) return sprintf("%c%c", 192 + int(c / 64), 128 + c % 64)
  if (c < 65536) return sprintf("%c%c%c", 224 + int(c / 4096), 128 + int(c / 64) % 64, 128 + c % 64)
  return sprintf("%c%c%c%c", 240 + int(c / 262144), 128 + int(c / 4096) % 64, 128 + int(c / 64) % 64, 128 + c % 64)
}
function unescape(t,   o, i, n, c, cp, lo) {
  o = ""; n = length(t)
  for (i = 1; i <= n; i++) {
    c = substr(t, i, 1)
    if (c != "\\") { o = o c; continue }
    c = substr(t, ++i, 1)
    if (c == "n") o = o "\n"; else if (c == "t") o = o "\t"; else if (c == "r") o = o "\r"
    else if (c == "b") o = o "\b"; else if (c == "f") o = o "\f"
    else if (c == "u") {
      cp = hexv(substr(t, i + 1, 4)); i += 4
      if (cp >= 55296 && cp < 56320 && substr(t, i + 1, 2) == "\\u") {
        lo = hexv(substr(t, i + 3, 4))
        if (lo >= 56320 && lo < 57344) { cp = 65536 + (cp - 55296) * 1024 + (lo - 56320); i += 6 }
      }
      o = o utf8(cp)
    } else o = o c
  }
  return o
}
function structure(t,   i, c) {
  gsub(/[^][{}:,]/, "", t)
  for (i = 1; i <= length(t); i++) {
    c = substr(t, i, 1)
    if (c == "{") { typ[++d] = "o"; key[d] = ""; expectkey = 1 }
    else if (c == "[") { typ[++d] = "a"; key[d] = "[]"; expectkey = 0 }
    else if (c == "}" || c == "]") { if (d > 0) d--; expectkey = 0 }
    else if (c == ":") expectkey = 0
    else if (c == ",") expectkey = typ[d] == "o"
  }
}
function begin_string(   i) {
  iskey = expectkey && typ[d] == "o"; path = ""
  for (i = 1; i <= d; i++) path = path R key[i]
  keep = iskey || (path in want); acc = ""
}
function safe(v,   i, c) {
  if (v == "") return 1
  c = substr(v, 1, 1); if (c == " " || c == "\t") return 0
  c = substr(v, length(v), 1); if (c == " " || c == "\t") return 0
  for (i = 1; i <= length(v); i++) { c = ord[substr(v, i, 1)]; if (c != 9 && (c < 32 || c > 126)) return 0 }
  return !(substr(v, 1, 9) == "=?base64?" && substr(v, length(v) - 1) == "?=")
}
function b64(v,   A, o, i, a, b, c, l) {
  A = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"; o = ""; l = length(v)
  for (i = 1; i <= l; i += 3) {
    a = ord[substr(v, i, 1)]; b = i + 1 <= l ? ord[substr(v, i + 1, 1)] : 0; c = i + 2 <= l ? ord[substr(v, i + 2, 1)] : 0
    o = o substr(A, int(a / 4) + 1, 1) substr(A, (a % 4) * 16 + int(b / 16) + 1, 1)
    o = o (i + 1 <= l ? substr(A, (b % 16) * 4 + int(c / 64) + 1, 1) : "=") (i + 2 <= l ? substr(A, c % 64 + 1, 1) : "=")
  }
  return o
}
function enc(v) { return safe(v) ? v : "=?base64?" b64(v) "?=" }
BEGIN {
  RS = "\""; R = SUBSEP; d = 0; instr = 0
  want[R "method"]; want[R "params" R "name"]; want[R "params" R "uri"]; want[R "result" R "protocolVersion"]
  want[R "params" R "_meta" R "io.modelcontextprotocol/protocolVersion"]
}
{
  if (!instr) { structure($0); begin_string(); instr = 1; next }
  if (keep) acc = acc $0
  n = 0
  for (i = length($0); i > 0 && substr($0, i, 1) == "\\"; i--) n++
  if (n % 2) { if (keep) acc = acc "\""; next }
  instr = 0
  if (iskey) key[d] = unescape(acc)
  else if (keep) got[path] = unescape(acc)
}
END {
  for (i = 1; i < 256; i++) ord[sprintf("%c", i)] = i
  method = got[R "method"]
  if (mode == "method") { print method; exit }
  if (mode == "version") { v = got[R "result" R "protocolVersion"]; if (v ~ /^[0-9A-Za-z.-]+$/) print v; exit }
  version = got[R "params" R "_meta" R "io.modelcontextprotocol/protocolVersion"]
  if (version !~ /^[0-9A-Za-z.-]+$/) version = ""
  print "MCP-Protocol-Version: " (version != "" ? version : fallback)
  if (version == "" || method == "" || !safe(method)) exit
  print "Mcp-Method: " method
  if (method == "tools/call" || method == "prompts/get") k = "name"; else if (method == "resources/read") k = "uri"; else exit
  if ((R "params" R k) in got) print "Mcp-Name: " enc(got[R "params" R k])
}
'
bridge_headers() {
  printf 'Authorization: Bearer %s\n' "$ZAKURA_MCP_TOKEN"
  if [ -n "$sid" ]; then printf 'Mcp-Session-Id: %s\n' "$sid"; fi
}
cleanup() {
  if [ -n "$sid" ] && command -v curl >/dev/null 2>&1; then
    bridge_headers | curl -q -sS -m 2 -X DELETE -H @- "$ZAKURA_MCP_URL" >/dev/null 2>&1 || true
  fi
  rm -rf "$tmpdir" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM
seq=0
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in
    ""|" "*|"	"*) [ -z "$(printf '%s' "$line" | tr -d ' \t\r')" ] && continue ;;
  esac
  seq=$((seq + 1))
  hdr="$tmpdir/h.$seq"
  body="$tmpdir/b.$seq"
  req="$tmpdir/r.$seq"
  printf '%s' "$line" >"$req"
  method="$(LC_ALL=C awk -v mode=method "$hdr_awk" <"$req" 2>/dev/null)"
  code="$({ bridge_headers; LC_ALL=C awk -v fallback="${proto:-2025-06-18}" "$hdr_awk" <"$req" 2>/dev/null; } | curl -q -sS -N -D "$hdr" -o "$body" -w '%{http_code}' \
    -X POST -H @- \
    -H "Content-Type: application/json" \
    -H "Accept: application/json, text/event-stream" \
    --data-binary "@$req" \
    "$ZAKURA_MCP_URL" 2>/dev/null || printf '000')"
  if [ "$method" = "initialize" ] && [ -s "$body" ]; then
    negotiated="$(LC_ALL=C awk -v mode=version "$hdr_awk" <"$body" 2>/dev/null)"
    [ -n "$negotiated" ] && proto="$negotiated"
  fi
  if [ -f "$hdr" ]; then
    nsid="$(awk 'tolower($1)=="mcp-session-id:" { sub(/^[^:]*:[ \t]*/, ""); sub(/\r$/, ""); print; exit }' "$hdr")"
    [ -n "$nsid" ] && sid="$nsid"
  fi
  if [ -s "$body" ]; then
    if grep -qi '^content-type:.*text/event-stream' "$hdr" 2>/dev/null; then
      awk '/^data:/ { sub(/^data:[ \t]*/, ""); sub(/\r$/, ""); if (length($0) > 0) print }' "$body"
    elif grep -q '"jsonrpc"' "$body" 2>/dev/null; then
      tr -d '\r\n' <"$body"
      printf '\n'
    else
      req_id="$(sed -n 's/.*"id"[[:space:]]*:[[:space:]]*\([^,}]*\).*/\1/p' "$req" | head -n 1)"
      if [ -n "$req_id" ] && [ "$req_id" != "null" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32001,"message":"MCP HTTP %s"}}\n' "$req_id" "$code"
      fi
    fi
  elif [ "$code" != "200" ] && [ "$code" != "202" ] && [ "$code" != "204" ]; then
    req_id="$(sed -n 's/.*"id"[[:space:]]*:[[:space:]]*\([^,}]*\).*/\1/p' "$req" | head -n 1)"
    if [ -n "$req_id" ] && [ "$req_id" != "null" ]; then
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32001,"message":"MCP HTTP %s"}}\n' "$req_id" "$code"
    fi
  fi
  rm -f "$hdr" "$body" "$req"
done
`

const acpMCPStdioBridgeJS = `"use strict";
const readline = require("node:readline");
const url = process.env.ZAKURA_MCP_URL;
const token = process.env.ZAKURA_MCP_TOKEN;
if (!url || !token) {
  process.stderr.write("[zakura-mcp-bridge] missing ZAKURA_MCP_URL or ZAKURA_MCP_TOKEN\n");
  process.exit(1);
}
let sessionId = "";
let initPromise = null;
let negotiatedVersion = "";
const inFlight = new Set();
const META_PROTOCOL_VERSION = "io.modelcontextprotocol/protocolVersion";

// Mirrors mcpHeaderSafe / mcpEncodeHeaderValue in mcp_protocol.go.
function headerSafe(value) {
  if (value === "") return true;
  if (/^[ \t]|[ \t]$/.test(value)) return false;
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    if (c !== 9 && (c < 0x20 || c > 0x7e)) return false;
  }
  return !(value.startsWith("=?base64?") && value.endsWith("?="));
}

function encodeHeader(value) {
  return headerSafe(value) ? value : "=?base64?" + Buffer.from(value, "utf8").toString("base64") + "?=";
}

// A message carrying _meta[protocolVersion] is a stateless (2026-07-28) request;
// anything else uses the version negotiated by initialize.
function protocolHeaders(msg) {
  const params = msg && typeof msg.params === "object" && msg.params !== null && !Array.isArray(msg.params) ? msg.params : null;
  const meta = params && typeof params._meta === "object" && params._meta !== null ? params._meta : null;
  const version = meta && typeof meta[META_PROTOCOL_VERSION] === "string" && /^[0-9A-Za-z.-]+$/.test(meta[META_PROTOCOL_VERSION]) ? meta[META_PROTOCOL_VERSION] : "";
  const headers = { "MCP-Protocol-Version": version || negotiatedVersion || "2025-06-18" };
  if (version && typeof msg.method === "string" && msg.method && headerSafe(msg.method)) {
    headers["Mcp-Method"] = msg.method;
    const key = msg.method === "tools/call" || msg.method === "prompts/get" ? "name" : msg.method === "resources/read" ? "uri" : "";
    if (key && typeof params[key] === "string") headers["Mcp-Name"] = encodeHeader(params[key]);
  }
  return headers;
}

function noteInitialize(parsed) {
  const version = parsed && parsed.result && parsed.result.protocolVersion;
  if (typeof version === "string" && /^[0-9A-Za-z.-]+$/.test(version)) negotiatedVersion = version;
}

function writeLine(obj) {
  process.stdout.write(JSON.stringify(obj) + "\n");
}

function writeError(id, code, message) {
  writeLine({ jsonrpc: "2.0", id, error: { code, message: String(message || "MCP bridge error") } });
}

function emitSSEPayload(raw, isInit) {
  const trimmed = raw.trim();
  if (!trimmed) return;
  try {
    const parsed = JSON.parse(trimmed);
    if (isInit) noteInitialize(parsed);
    writeLine(parsed);
  } catch {
    process.stdout.write(trimmed.replace(/[\r\n]+/g, " ") + "\n");
  }
}

async function forward(rawLine, msg, hasId, isInit) {
  if (!isInit && initPromise) {
    await initPromise.catch(() => {});
  }
  const headers = {
    Authorization: "Bearer " + token,
    "Content-Type": "application/json",
    Accept: "application/json, text/event-stream",
    ...protocolHeaders(msg),
  };
  if (sessionId && !isInit) {
    headers["Mcp-Session-Id"] = sessionId;
  }
  let res;
  try {
    res = await fetch(url, { redirect: "error", method: "POST", headers, body: rawLine });
  } catch (err) {
    if (hasId) writeError(msg.id, -32603, err && err.message ? err.message : String(err));
    return;
  }
  const nextSid = res.headers.get("mcp-session-id");
  if (nextSid) sessionId = nextSid.trim();
  const ct = (res.headers.get("content-type") || "").toLowerCase();
  if (ct.includes("text/event-stream") && res.body) {
    const reader = res.body.getReader();
    const decoder = new TextDecoder("utf-8");
    let buf = "";
    let dataLines = [];
    try {
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let idx;
        while ((idx = buf.indexOf("\n")) >= 0) {
          const line = buf.slice(0, idx).replace(/\r$/, "");
          buf = buf.slice(idx + 1);
          if (line === "") {
            if (dataLines.length > 0) {
              emitSSEPayload(dataLines.join("\n"), isInit);
              dataLines = [];
            }
          } else if (line.startsWith("data:")) {
            dataLines.push(line.slice(5).trimStart());
          }
        }
      }
      buf += decoder.decode();
      if (buf.trim().startsWith("data:")) {
        dataLines.push(buf.trim().slice(5).trimStart());
      }
      if (dataLines.length > 0) {
        emitSSEPayload(dataLines.join("\n"), isInit);
      }
    } catch (err) {
      if (hasId) writeError(msg.id, -32603, err && err.message ? err.message : String(err));
    }
    return;
  }
  let text = "";
  try {
    text = (await res.text()).trim();
  } catch (err) {
    if (hasId) writeError(msg.id, -32603, err && err.message ? err.message : String(err));
    return;
  }
  if (!text) {
    if (!res.ok && hasId) writeError(msg.id, -32001, "HTTP " + res.status);
    return;
  }
  try {
    const parsed = JSON.parse(text);
    if (parsed && parsed.jsonrpc === "2.0") {
      if (isInit) noteInitialize(parsed);
      writeLine(parsed);
      return;
    }
    if (hasId) {
      const detail =
        (parsed && parsed.error && (parsed.error.message || parsed.error)) ||
        (parsed && parsed.message) ||
        text;
      writeError(msg.id, -32001, detail);
    }
  } catch {
    if (hasId) writeError(msg.id, -32001, "HTTP " + res.status + ": " + text.slice(0, 256));
  }
}

let closed = false;
async function closeSession() {
  if (closed) return;
  closed = true;
  await Promise.allSettled([...inFlight]);
  if (sessionId) {
    try {
      await fetch(url, { redirect: "error",
        method: "DELETE",
        headers: { Authorization: "Bearer " + token, "Mcp-Session-Id": sessionId },
        signal: AbortSignal.timeout(2000),
      });
    } catch {}
  }
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (line) => {
  const trimmed = line.trim();
  if (!trimmed) return;
  let msg;
  try {
    msg = JSON.parse(trimmed);
  } catch {
    return;
  }
  const hasId =
    msg !== null &&
    typeof msg === "object" &&
    Object.prototype.hasOwnProperty.call(msg, "id") &&
    msg.id !== null &&
    msg.id !== undefined;
  const isInit = Boolean(msg && typeof msg === "object" && msg.method === "initialize");
  const task = forward(trimmed, msg, hasId, isInit);
  if (isInit) initPromise = task;
  inFlight.add(task);
  task.finally(() => inFlight.delete(task));
});
rl.on("close", () => {
  closeSession().finally(() => process.exit(0));
});
process.on("SIGTERM", () => {
  closeSession().finally(() => process.exit(0));
});
process.on("SIGINT", () => {
  closeSession().finally(() => process.exit(0));
});
`

const acpMCPStdioBridgePY = `import base64, json, os, ssl, sys, threading, urllib.error, urllib.request

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None

tls_context = ssl.create_default_context(cafile=os.environ.get("SSL_CERT_FILE") or None)
opener = urllib.request.build_opener(NoRedirect, urllib.request.HTTPSHandler(context=tls_context))
url = os.environ.get("ZAKURA_MCP_URL", "")
token = os.environ.get("ZAKURA_MCP_TOKEN", "")
if not url or not token:
    sys.stderr.write("[zakura-mcp-bridge] missing ZAKURA_MCP_URL or ZAKURA_MCP_TOKEN\n")
    sys.exit(1)

session_id = ""
negotiated_version = ""
META_PROTOCOL_VERSION = "io.modelcontextprotocol/protocolVersion"
VERSION_CHARS = set("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz.-")
session_lock = threading.Lock()
out_lock = threading.Lock()
init_event = threading.Event()
init_started = False

def write_obj(obj):
    line = json.dumps(obj, separators=(",", ":"), ensure_ascii=False)
    with out_lock:
        sys.stdout.write(line + "\n")
        sys.stdout.flush()

# Mirrors mcpHeaderSafe / mcpEncodeHeaderValue in mcp_protocol.go.
def header_safe(value):
    if value == "":
        return True
    if value[0] in " \t" or value[-1] in " \t":
        return False
    if any(ch != "\t" and not (0x20 <= ord(ch) <= 0x7e) for ch in value):
        return False
    return not (value.startswith("=?base64?") and value.endswith("?="))

def encode_header(value):
    if header_safe(value):
        return value
    return "=?base64?" + base64.b64encode(value.encode("utf-8")).decode("ascii") + "?="

def version_ok(value):
    return isinstance(value, str) and value != "" and all(ch in VERSION_CHARS for ch in value)

def protocol_headers(msg):
    params = msg.get("params") if isinstance(msg, dict) else None
    params = params if isinstance(params, dict) else {}
    meta = params.get("_meta") if isinstance(params.get("_meta"), dict) else {}
    version = meta.get(META_PROTOCOL_VERSION)
    version = version if version_ok(version) else ""
    with session_lock:
        fallback = negotiated_version or "2025-06-18"
    headers = {"MCP-Protocol-Version": version or fallback}
    method = msg.get("method") if isinstance(msg, dict) else None
    if version and isinstance(method, str) and method and header_safe(method):
        headers["Mcp-Method"] = method
        key = "name" if method in ("tools/call", "prompts/get") else "uri" if method == "resources/read" else ""
        if key and isinstance(params.get(key), str):
            headers["Mcp-Name"] = encode_header(params[key])
    return headers

def note_initialize(parsed):
    global negotiated_version
    result = parsed.get("result") if isinstance(parsed, dict) else None
    version = result.get("protocolVersion") if isinstance(result, dict) else None
    if version_ok(version):
        with session_lock:
            negotiated_version = version

def write_err(req_id, code, message):
    write_obj({"jsonrpc": "2.0", "id": req_id, "error": {"code": code, "message": str(message or "MCP bridge error")}})

def emit_sse(raw, is_init=False):
    trimmed = raw.strip()
    if not trimmed:
        return
    try:
        parsed = json.loads(trimmed)
        if is_init:
            note_initialize(parsed)
        write_obj(parsed)
    except Exception:
        with out_lock:
            sys.stdout.write(" ".join(trimmed.splitlines()) + "\n")
            sys.stdout.flush()

def handle_body(status, ct, body_bytes, msg_id, has_id, is_init=False):
    text = body_bytes.decode("utf-8", errors="replace").strip()
    if not text:
        if (status < 200 or status >= 300) and has_id:
            write_err(msg_id, -32001, f"HTTP {status}")
        return
    try:
        parsed = json.loads(text)
        if isinstance(parsed, dict) and parsed.get("jsonrpc") == "2.0":
            if is_init:
                note_initialize(parsed)
            write_obj(parsed)
            return
        if has_id:
            err_val = parsed.get("error") if isinstance(parsed, dict) else None
            if isinstance(err_val, dict):
                detail = err_val.get("message") or text
            else:
                detail = err_val or (parsed.get("message") if isinstance(parsed, dict) else None) or text
            write_err(msg_id, -32001, detail)
    except Exception:
        if has_id:
            write_err(msg_id, -32001, f"HTTP {status}: {text[:256]}")

def forward(raw_line, msg, has_id, is_init, wait_init):
    global session_id
    try:
        if wait_init and not is_init:
            init_event.wait(timeout=30)
        headers = {
            "Authorization": "Bearer " + token,
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        headers.update(protocol_headers(msg))
        with session_lock:
            sid = session_id
        if sid and not is_init:
            headers["Mcp-Session-Id"] = sid
        req = urllib.request.Request(url, data=raw_line.encode("utf-8"), headers=headers, method="POST")
        try:
            with opener.open(req, timeout=300) as resp:
                nsid = resp.headers.get("Mcp-Session-Id")
                if nsid:
                    with session_lock:
                        session_id = nsid.strip()
                ct = (resp.headers.get("Content-Type") or "").lower()
                if "text/event-stream" in ct:
                    data_lines = []
                    while True:
                        raw = resp.readline()
                        if not raw:
                            break
                        line = raw.decode("utf-8", errors="replace").rstrip("\r\n")
                        if line == "":
                            if data_lines:
                                emit_sse("\n".join(data_lines), is_init)
                                data_lines = []
                        elif line.startswith("data:"):
                            data_lines.append(line[5:].lstrip())
                    if data_lines:
                        emit_sse("\n".join(data_lines), is_init)
                    return
                handle_body(resp.status, ct, resp.read(), msg.get("id") if isinstance(msg, dict) else None, has_id, is_init)
        except urllib.error.HTTPError as e:
            nsid = e.headers.get("Mcp-Session-Id") if e.headers else None
            if nsid:
                with session_lock:
                    session_id = nsid.strip()
            body = e.read() if e.fp else b""
            ct = (e.headers.get("Content-Type") or "").lower() if e.headers else ""
            handle_body(e.code, ct, body, msg.get("id") if isinstance(msg, dict) else None, has_id, is_init)
        except Exception as e:
            if has_id:
                write_err(msg.get("id") if isinstance(msg, dict) else None, -32603, str(e))
    finally:
        if is_init:
            init_event.set()

workers = []
for raw in sys.stdin:
    trimmed = raw.strip()
    if not trimmed:
        continue
    try:
        msg = json.loads(trimmed)
    except Exception:
        continue
    has_id = isinstance(msg, dict) and ("id" in msg) and (msg["id"] is not None)
    is_init = isinstance(msg, dict) and msg.get("method") == "initialize"
    if is_init:
        init_started = True
        init_event.clear()
    t = threading.Thread(target=forward, args=(trimmed, msg, has_id, is_init, init_started), daemon=True)
    t.start()
    workers.append(t)

for t in workers:
    t.join()

with session_lock:
    sid = session_id
if sid:
    try:
        req = urllib.request.Request(url, headers={"Authorization": "Bearer " + token, "Mcp-Session-Id": sid}, method="DELETE")
        with opener.open(req, timeout=2):
            pass
    except Exception:
        pass
`
