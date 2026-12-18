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
//     unified "/mcp" server ("zakura") gated by a short-lived acpm_ grant.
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
	if rt.runner == nil || rt.runner.nodeID == "" || rt.manager == nil || rt.manager.h == nil {
		return false
	}
	h := rt.manager.h
	var raw string
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT COALESCE(host_info_json,'') FROM runtime_nodes WHERE tenant_id=? AND id=?`), rt.tenantID, rt.runner.nodeID).Scan(&raw); err != nil || raw == "" {
		return false
	}
	var info map[string]any
	if json.Unmarshal([]byte(raw), &info) != nil {
		return false
	}
	platform, _ := info["platform"].(string)
	platform = strings.ToLower(strings.TrimSpace(platform))
	return platform == "windows" || platform == "win32"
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
cleanup() {
  if [ -n "$sid" ] && command -v curl >/dev/null 2>&1; then
    curl -sS -m 2 -X DELETE \
      -H "Authorization: Bearer $ZAKURA_MCP_TOKEN" \
      -H "Mcp-Session-Id: $sid" \
      "$ZAKURA_MCP_URL" >/dev/null 2>&1 || true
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
  if [ -n "$sid" ]; then
    code="$(curl -sS -N -D "$hdr" -o "$body" -w '%{http_code}' \
      -X POST \
      -H "Authorization: Bearer $ZAKURA_MCP_TOKEN" \
      -H "Content-Type: application/json" \
      -H "Accept: application/json, text/event-stream" \
      -H "MCP-Protocol-Version: 2025-06-18" \
      -H "Mcp-Session-Id: $sid" \
      --data-binary "@$req" \
      "$ZAKURA_MCP_URL" 2>/dev/null || printf '000')"
  else
    code="$(curl -sS -N -D "$hdr" -o "$body" -w '%{http_code}' \
      -X POST \
      -H "Authorization: Bearer $ZAKURA_MCP_TOKEN" \
      -H "Content-Type: application/json" \
      -H "Accept: application/json, text/event-stream" \
      -H "MCP-Protocol-Version: 2025-06-18" \
      --data-binary "@$req" \
      "$ZAKURA_MCP_URL" 2>/dev/null || printf '000')"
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
const inFlight = new Set();

function writeLine(obj) {
  process.stdout.write(JSON.stringify(obj) + "\n");
}

function writeError(id, code, message) {
  writeLine({ jsonrpc: "2.0", id, error: { code, message: String(message || "MCP bridge error") } });
}

function emitSSEPayload(raw) {
  const trimmed = raw.trim();
  if (!trimmed) return;
  try {
    const parsed = JSON.parse(trimmed);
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
    "MCP-Protocol-Version": "2025-06-18",
  };
  if (sessionId && !isInit) {
    headers["Mcp-Session-Id"] = sessionId;
  }
  let res;
  try {
    res = await fetch(url, { method: "POST", headers, body: rawLine });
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
              emitSSEPayload(dataLines.join("\n"));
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
        emitSSEPayload(dataLines.join("\n"));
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
      await fetch(url, {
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

const acpMCPStdioBridgePY = `import json, os, sys, threading, urllib.error, urllib.request

url = os.environ.get("ZAKURA_MCP_URL", "")
token = os.environ.get("ZAKURA_MCP_TOKEN", "")
if not url or not token:
    sys.stderr.write("[zakura-mcp-bridge] missing ZAKURA_MCP_URL or ZAKURA_MCP_TOKEN\n")
    sys.exit(1)

session_id = ""
session_lock = threading.Lock()
out_lock = threading.Lock()
init_event = threading.Event()
init_started = False

def write_obj(obj):
    line = json.dumps(obj, separators=(",", ":"), ensure_ascii=False)
    with out_lock:
        sys.stdout.write(line + "\n")
        sys.stdout.flush()

def write_err(req_id, code, message):
    write_obj({"jsonrpc": "2.0", "id": req_id, "error": {"code": code, "message": str(message or "MCP bridge error")}})

def emit_sse(raw):
    trimmed = raw.strip()
    if not trimmed:
        return
    try:
        write_obj(json.loads(trimmed))
    except Exception:
        with out_lock:
            sys.stdout.write(" ".join(trimmed.splitlines()) + "\n")
            sys.stdout.flush()

def handle_body(status, ct, body_bytes, msg_id, has_id):
    text = body_bytes.decode("utf-8", errors="replace").strip()
    if not text:
        if (status < 200 or status >= 300) and has_id:
            write_err(msg_id, -32001, f"HTTP {status}")
        return
    try:
        parsed = json.loads(text)
        if isinstance(parsed, dict) and parsed.get("jsonrpc") == "2.0":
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
            "MCP-Protocol-Version": "2025-06-18",
        }
        with session_lock:
            sid = session_id
        if sid and not is_init:
            headers["Mcp-Session-Id"] = sid
        req = urllib.request.Request(url, data=raw_line.encode("utf-8"), headers=headers, method="POST")
        try:
            with urllib.request.urlopen(req, timeout=300) as resp:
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
                                emit_sse("\n".join(data_lines))
                                data_lines = []
                        elif line.startswith("data:"):
                            data_lines.append(line[5:].lstrip())
                    if data_lines:
                        emit_sse("\n".join(data_lines))
                    return
                handle_body(resp.status, ct, resp.read(), msg.get("id") if isinstance(msg, dict) else None, has_id)
        except urllib.error.HTTPError as e:
            nsid = e.headers.get("Mcp-Session-Id") if e.headers else None
            if nsid:
                with session_lock:
                    session_id = nsid.strip()
            body = e.read() if e.fp else b""
            ct = (e.headers.get("Content-Type") or "").lower() if e.headers else ""
            handle_body(e.code, ct, body, msg.get("id") if isinstance(msg, dict) else None, has_id)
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
        with urllib.request.urlopen(req, timeout=2):
            pass
    except Exception:
        pass
`
