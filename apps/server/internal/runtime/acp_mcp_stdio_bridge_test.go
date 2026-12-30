// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type bridgeHeaders struct {
	version, method, name string
	hasName               bool
	modernErr             map[string]any
}

// TestACPMCPStdioBridgeProtocolHeaders checks every bridge tier against a fake
// gateway: legacy messages carry the version negotiated by initialize, modern
// (2026-07-28) messages carry the _meta version plus Mcp-Method / Mcp-Name, and
// pass the gateway's own header validation.
func TestACPMCPStdioBridgeProtocolHeaders(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bridgeHeaders{}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		got := bridgeHeaders{version: r.Header.Get("MCP-Protocol-Version"), method: r.Header.Get("Mcp-Method"), name: r.Header.Get("Mcp-Name")}
		_, got.hasName = r.Header["Mcp-Name"]
		if meta, _ := req.Params["_meta"].(map[string]any); meta[mcpMetaProtocolVersion] != nil {
			_, got.modernErr = mcpModernRequestError(r, req.Method, req.Params)
		}
		key := fmt.Sprint(req.ID)
		if req.ID == nil {
			key = req.Method
		}
		mu.Lock()
		seen[key] = got
		mu.Unlock()
		switch {
		case req.Method == "initialize":
			w.Header().Set("Mcp-Session-Id", "legacy-session")
			w.Header().Set("Content-Type", "text/event-stream")
			raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": mcpLegacyProtocolVersion, "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "zakura", "version": "test"}}})
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
		case req.ID == nil:
			w.WriteHeader(http.StatusAccepted)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		}
	}))
	t.Cleanup(gateway.Close)

	modern := func(extra map[string]any) map[string]any {
		params := map[string]any{"_meta": map[string]any{mcpMetaProtocolVersion: mcpProtocolVersion, mcpMetaClientInfo: map[string]any{"name": "codex", "version": "1"}}}
		for k, v := range extra {
			params[k] = v
		}
		return params
	}
	messages := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "codex", "version": "1"}}},
		{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "demo__echo", "arguments": map[string]any{}}},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": modern(map[string]any{"name": "天气", "arguments": map[string]any{"name": "x\"y", "big": strings.Repeat(`a"\b`, 20000)}})},
		{"jsonrpc": "2.0", "id": 4, "method": "resources/read", "params": modern(map[string]any{"uri": "file:///a b"})},
		{"jsonrpc": "2.0", "id": 5, "method": "prompts/get", "params": modern(map[string]any{"name": " lead"})},
		{"jsonrpc": "2.0", "id": 6, "method": "tools/list", "params": modern(nil)},
	}
	want := map[string]bridgeHeaders{
		"1":                         {version: "2025-06-18"},
		"notifications/initialized": {version: mcpLegacyProtocolVersion},
		"2":                         {version: mcpLegacyProtocolVersion},
		"3":                         {version: mcpProtocolVersion, method: "tools/call", name: "=?base64?5aSp5rCU?=", hasName: true},
		"4":                         {version: mcpProtocolVersion, method: "resources/read", name: "file:///a b", hasName: true},
		"5":                         {version: mcpProtocolVersion, method: "prompts/get", name: "=?base64?IGxlYWQ=?=", hasName: true},
		"6":                         {version: mcpProtocolVersion, method: "tools/list"},
	}

	run := func(t *testing.T, bin string, args []string, env []string) {
		mu.Lock()
		seen = map[string]bridgeHeaders{}
		mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		proc := exec.CommandContext(ctx, bin, args...)
		proc.Env = append(env, "ZAKURA_MCP_URL="+gateway.URL+"/mcp", "ZAKURA_MCP_TOKEN=acpm_test", "ZAKURA_MCP_BRIDGE_JS="+acpMCPStdioBridgeJS, "ZAKURA_MCP_BRIDGE_PY="+acpMCPStdioBridgePY)
		stdin, _ := proc.StdinPipe()
		stdout, _ := proc.StdoutPipe()
		var stderr bytes.Buffer
		proc.Stderr = &stderr
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(stdout)
		replies := 0
		for _, message := range messages {
			line, _ := json.Marshal(message)
			if _, err := stdin.Write(append(line, '\n')); err != nil {
				t.Fatal(err)
			}
			if message["id"] == 1 {
				// Every later message must observe the negotiated version.
				if _, err := reader.ReadBytes('\n'); err != nil {
					t.Fatalf("initialize reply: %v %s", err, stderr.String())
				}
				replies++
			}
		}
		for replies < 6 {
			raw, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("reply %d: %v %s", replies, err, stderr.String())
			}
			var decoded map[string]any
			if json.Unmarshal(bytes.TrimSpace(raw), &decoded) != nil || decoded["error"] != nil {
				t.Fatalf("bad reply %q", raw)
			}
			replies++
		}
		_ = stdin.Close()
		_, _ = io.Copy(io.Discard, reader)
		_ = proc.Wait()
		mu.Lock()
		defer mu.Unlock()
		for key, expected := range want {
			got, ok := seen[key]
			if !ok {
				t.Errorf("%s: request %s never reached the gateway", bin, key)
				continue
			}
			if got.modernErr != nil {
				t.Errorf("%s: gateway rejected %s: %v", bin, key, got.modernErr)
			}
			if got.version != expected.version || got.method != expected.method || got.name != expected.name || got.hasName != expected.hasName {
				t.Errorf("%s: %s headers = %+v, want %+v", bin, key, got, expected)
			}
		}
	}

	base := os.Environ()
	if node, err := exec.LookPath("node"); err == nil {
		t.Run("node", func(t *testing.T) { run(t, node, []string{"-e", acpMCPStdioBridgeJS}, base) })
	}
	if python, err := exec.LookPath("python3"); err == nil {
		t.Run("python", func(t *testing.T) { run(t, python, []string{"-u", "-c", acpMCPStdioBridgePY}, base) })
	}
	t.Run("sh-curl", func(t *testing.T) {
		dir := t.TempDir()
		for _, tool := range []string{"curl", "mktemp", "awk", "grep", "sed", "head", "tr", "rm"} {
			src, err := exec.LookPath(tool)
			if err != nil {
				t.Skipf("%s unavailable", tool)
			}
			if err := os.Symlink(src, filepath.Join(dir, tool)); err != nil {
				t.Fatal(err)
			}
		}
		env := []string{}
		for _, kv := range base {
			if !strings.HasPrefix(kv, "PATH=") {
				env = append(env, kv)
			}
		}
		run(t, "/bin/sh", []string{"-c", acpMCPStdioLauncher}, append(env, "PATH="+dir))
	})
}
