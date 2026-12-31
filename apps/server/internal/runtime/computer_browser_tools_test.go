// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

type cdpCall struct {
	Method string
	Params map[string]any
}

// fakeCDP answers the handful of CDP methods the driver uses. Runtime.evaluate
// is answered by recognising which driver expression was sent.
type fakeCDP struct {
	mu    sync.Mutex
	calls []cdpCall
	url   string
}

func (f *fakeCDP) methods() []cdpCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cdpCall(nil), f.calls...)
}

func (f *fakeCDP) evaluate(expr string) any {
	switch {
	case strings.Contains(expr, "__zakuraRefSeq"):
		return `{"url":"https://example.com/","title":"Example","text":"Hello","textTruncated":false,"elements":[{"ref":"e1","role":"a","name":"More information"},{"ref":"e2","role":"input","name":"Search","type":"search"}],"elementsTruncated":false}`
	case strings.Contains(expr, "scrollIntoView"):
		if strings.Contains(expr, `e9\"`) || strings.Contains(expr, `"e9"`) || strings.Contains(expr, "e9]") {
			return nil
		}
		return map[string]any{"x": 100, "y": 50, "w": 20, "h": 10}
	case strings.Contains(expr, "getOwnPropertyDescriptor"):
		return true
	case strings.Contains(expr, "url: location.href"):
		return `{"url":"https://example.com/next","title":"Next"}`
	}
	return nil
}

func startFakeCDP(t *testing.T) *fakeCDP {
	t.Helper()
	f := &fakeCDP{}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"type": "page", "webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/page/1"}})
	})
	mux.HandleFunc("/devtools/page/1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg struct {
				ID     int            `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(data, &msg) != nil {
				return
			}
			f.mu.Lock()
			f.calls = append(f.calls, cdpCall{msg.Method, msg.Params})
			f.mu.Unlock()
			result := map[string]any{}
			switch msg.Method {
			case "Runtime.evaluate":
				expr, _ := msg.Params["expression"].(string)
				result = map[string]any{"result": map[string]any{"value": f.evaluate(expr)}}
			case "Page.getNavigationHistory":
				result = map[string]any{"currentIndex": 1, "entries": []map[string]any{{"id": 10, "url": "https://example.com/"}, {"id": 11, "url": "https://example.com/next"}}}
			case "Page.getLayoutMetrics":
				result = map[string]any{"cssVisualViewport": map[string]any{"clientWidth": 2560, "clientHeight": 1440, "pageX": 0, "pageY": 0}}
			case "Page.captureScreenshot":
				result = map[string]any{"data": "aGVsbG8="}
			}
			reply, _ := json.Marshal(map[string]any{"id": msg.ID, "result": result})
			if conn.Write(ctx, websocket.MessageText, reply) != nil {
				return
			}
			if msg.Method == "Page.navigate" || msg.Method == "Page.navigateToHistoryEntry" {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"method":"Page.loadEventFired","params":{}}`))
			}
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

func runDriver(t *testing.T, cdp *fakeCDP, op string, args map[string]any) map[string]any {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	payload, _ := json.Marshal(args)
	cmd := exec.Command(nodePath, browserDriverArgv(op, payload)...)
	cmd.Env = append(os.Environ(), "ZAKURA_CDP_BASE="+cdp.url)
	out, _ := cmd.Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	result := map[string]any{}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &result); err != nil {
		t.Fatalf("%s output: %q", op, out)
	}
	return result
}

func findCalls(calls []cdpCall, method string) []cdpCall {
	var out []cdpCall
	for _, call := range calls {
		if call.Method == method {
			out = append(out, call)
		}
	}
	return out
}

func TestBrowserDriverAgainstFakeCDP(t *testing.T) {
	t.Run("open returns a snapshot with refs", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "open", map[string]any{"url": "https://example.com"})
		elements, _ := got["elements"].([]any)
		if got["ok"] != true || got["title"] != "Example" || len(elements) != 2 {
			t.Fatalf("open: %#v", got)
		}
		if nav := findCalls(cdp.methods(), "Page.navigate"); len(nav) != 1 || nav[0].Params["url"] != "https://example.com" {
			t.Fatalf("navigate: %#v", nav)
		}
	})
	t.Run("click by ref uses a real mouse click", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "click", map[string]any{"ref": "e1"})
		if got["ok"] != true || got["clicked"] != "e1" || got["url"] != "https://example.com/next" {
			t.Fatalf("click: %#v", got)
		}
		calls := cdp.methods()
		mouse := findCalls(calls, "Input.dispatchMouseEvent")
		if len(mouse) != 3 || mouse[1].Params["type"] != "mousePressed" || mouse[1].Params["x"] != float64(100) || mouse[1].Params["y"] != float64(50) || mouse[1].Params["button"] != "left" {
			t.Fatalf("mouse events: %#v", mouse)
		}
		if expr, _ := findCalls(calls, "Runtime.evaluate")[0].Params["expression"].(string); !strings.Contains(expr, `[data-zakura-ref=\"e1\"]`) {
			t.Fatalf("ref selector: %s", expr)
		}
	})
	t.Run("a stale ref is coded", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "click", map[string]any{"ref": "e9", "timeout_ms": 1})
		if got["ok"] != false || got["code"] != "browser_ref_stale" {
			t.Fatalf("stale: %#v", got)
		}
	})
	t.Run("type inserts text and submits with Enter", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "type", map[string]any{"ref": "e2", "text": "zakura", "submit": true})
		if got["ok"] != true || got["typed"] != float64(6) || got["submitted"] != true {
			t.Fatalf("type: %#v", got)
		}
		calls := cdp.methods()
		if insert := findCalls(calls, "Input.insertText"); len(insert) != 1 || insert[0].Params["text"] != "zakura" {
			t.Fatalf("insertText: %#v", insert)
		}
		keys := findCalls(calls, "Input.dispatchKeyEvent")
		if len(keys) != 2 || keys[0].Params["key"] != "Enter" || keys[0].Params["type"] != "keyDown" {
			t.Fatalf("enter: %#v", keys)
		}
	})
	t.Run("back goes to the previous history entry", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "back", map[string]any{})
		if got["ok"] != true {
			t.Fatalf("back: %#v", got)
		}
		if nav := findCalls(cdp.methods(), "Page.navigateToHistoryEntry"); len(nav) != 1 || nav[0].Params["entryId"] != float64(10) {
			t.Fatalf("history: %#v", nav)
		}
	})
	t.Run("screenshot is a downscaled JPEG", func(t *testing.T) {
		cdp := startFakeCDP(t)
		got := runDriver(t, cdp, "screenshot", map[string]any{})
		if got["ok"] != true || got["data"] != "aGVsbG8=" || got["mimeType"] != "image/jpeg" || got["width"] != float64(1280) || got["height"] != float64(720) {
			t.Fatalf("screenshot: %#v", got)
		}
		shot := findCalls(cdp.methods(), "Page.captureScreenshot")
		clip, _ := shot[0].Params["clip"].(map[string]any)
		if shot[0].Params["format"] != "jpeg" || clip["scale"] != 0.5 {
			t.Fatalf("capture params: %#v", shot[0].Params)
		}
	})
}

func TestBrowserDriverFailureReportsTheErrorLine(t *testing.T) {
	stderr := "node:internal/modules/cjs/loader:1228\n  throw err;\n  ^\n\nError: Cannot find module '/workspace/.zakura/browser/driver.mjs'\n    at Module._resolveFilename (node:internal/modules/cjs/loader:1225:15)\n"
	err := browserDriverFailure(map[string]any{"stderr": stderr})
	if err == nil || err.Error() != "browser_driver_failed: Error: Cannot find module '/workspace/.zakura/browser/driver.mjs'" {
		t.Fatalf("detail: %v", err)
	}
	if err := browserDriverFailure(map[string]any{"stderr": "bash: line 1: node: command not found"}); err == nil || !strings.HasPrefix(err.Error(), "browser_node_missing") {
		t.Fatalf("missing node: %v", err)
	}
	if err := browserDriverFailure(map[string]any{"stderr": "file:///[eval1]:51\nReferenceError: WebSocket is not defined"}); err == nil || !strings.HasPrefix(err.Error(), "browser_node_outdated") {
		t.Fatalf("old node: %v", err)
	}
	if err := browserDriverFailure(map[string]any{"stderr": ""}); err != nil {
		t.Fatalf("empty stderr: %v", err)
	}
}

func TestBrowserArgumentChecks(t *testing.T) {
	h := &handler{}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"browser_click", map[string]any{}, "ref or selector is required"},
		{"browser_click", map[string]any{"ref": "button"}, "ref must look like e12"},
		{"browser_type", map[string]any{"ref": "e2"}, "text is required"},
	} {
		if _, err := h.runBuiltinTool(context.Background(), "tenant", "agent", tc.name, raw(tc.args)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s %v: %v", tc.name, tc.args, err)
		}
	}
}

// Zakura's own runs get the saved path; MCP and ACP callers also get the
// image, which the MCP result carries as image content, not text.
func TestBrowserScreenshotImageOnlyForMCPCallers(t *testing.T) {
	h, agent, _ := browserHarness(t, func([]string) (map[string]any, error) {
		return map[string]any{"exitCode": 0, "stdout": `{"ok":true,"url":"u","title":"t","width":1280,"height":720,"mimeType":"image/jpeg","path":"/workspace/.zakura/screenshots/b.jpg","data":"aGVsbG8="}`}, nil
	})
	plain, err := h.runBuiltinToolBrowser(context.Background(), "tenant", agent.ID, "browser_screenshot", raw(map[string]any{}))
	if err != nil || strings.Contains(string(plain), "aGVsbG8=") || !strings.Contains(string(plain), "b.jpg") {
		t.Fatalf("agent run result: %s %v", plain, err)
	}
	mcpRaw, err := h.runBuiltinToolBrowser(withToolImages(context.Background()), "tenant", agent.ID, "browser_screenshot", raw(map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	result := mcpBuiltinCallResult(mcpRaw)
	content, _ := result["content"].([]map[string]any)
	if len(content) != 2 || content[1]["type"] != "image" || content[1]["data"] != "aGVsbG8=" || content[1]["mimeType"] != "image/jpeg" {
		t.Fatalf("mcp content: %#v", content)
	}
	if text, _ := content[0]["text"].(string); strings.Contains(text, "aGVsbG8=") {
		t.Fatalf("image bytes left in text: %s", text)
	}
	if structured, _ := result["structuredContent"].(json.RawMessage); strings.Contains(string(structured), "aGVsbG8=") {
		t.Fatalf("image bytes left in structuredContent: %s", structured)
	}
	if plainResult := mcpBuiltinCallResult(json.RawMessage(`{"ok":true}`)); len(plainResult["content"].([]map[string]any)) != 1 {
		t.Fatalf("plain result: %#v", plainResult)
	}
}

func TestXdotoolClickArgv(t *testing.T) {
	h, agent, last := desktopHarness(t, func(string) (map[string]any, error) {
		return map[string]any{"exitCode": 0, "stdout": "", "stderr": ""}, nil
	})
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"x": 1, "y": 2, "button": "middle"}, "export DISPLAY=:99; xdotool mousemove 1 2 click --repeat 1 2"},
		{map[string]any{"x": 3, "y": 4, "count": 2}, "export DISPLAY=:99; xdotool mousemove 3 4 click --repeat 2 1"},
		{map[string]any{"x": 3, "y": 4, "button": "right", "move_first": false}, "export DISPLAY=:99; xdotool click --repeat 1 3"},
	} {
		if _, err := h.runBuiltinTool(context.Background(), "tenant", agent.ID, "computer_click", raw(tc.args)); err != nil {
			t.Fatal(err)
		}
		if *last != tc.want || strings.Contains(*last, "--button") {
			t.Fatalf("%v: %q", tc.args, *last)
		}
	}
}

func TestComputerScreenshotFailuresAndImage(t *testing.T) {
	var reply map[string]any
	h, agent, last := desktopHarness(t, func(string) (map[string]any, error) { return reply, nil })
	ctx := context.Background()

	reply = map[string]any{"exitCode": 0, "stdout": "0\n"}
	if _, err := h.runBuiltinTool(ctx, "tenant", agent.ID, "computer_screenshot", raw(map[string]any{})); err == nil || !strings.HasPrefix(err.Error(), "desktop_screenshot_failed") {
		t.Fatalf("empty capture: %v", err)
	}
	reply = map[string]any{"exitCode": 3, "stdout": "", "stderr": "could not capture the display (import and scrot failed)\n"}
	if _, err := h.runBuiltinTool(ctx, "tenant", agent.ID, "computer_screenshot", raw(map[string]any{})); err == nil || err.Error() != "desktop_screenshot_failed: could not capture the display (import and scrot failed)" {
		t.Fatalf("failed capture: %v", err)
	}

	reply = map[string]any{"exitCode": 0, "stdout": "2048\naGVsbG8=\n"}
	out, err := h.runBuiltinTool(withToolImages(ctx), "tenant", agent.ID, "computer_screenshot", raw(map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*last, "convert \"$tmp\" -resize '1280x>'") || !strings.HasPrefix(*last, "export DISPLAY=:99; ") {
		t.Fatalf("script: %q", *last)
	}
	content := mcpBuiltinCallResult(out)["content"].([]map[string]any)
	if len(content) != 2 || content[1]["data"] != "aGVsbG8=" || content[1]["mimeType"] != "image/jpeg" {
		t.Fatalf("content: %#v", content)
	}
}

func TestDesktopInfoExportsDisplay(t *testing.T) {
	h, agent, last := desktopHarness(t, func(string) (map[string]any, error) {
		return map[string]any{"exitCode": 0, "stdout": "1280 720\n---\nx\n---\nup"}, nil
	})
	if _, err := h.runBuiltinTool(context.Background(), "tenant", agent.ID, "desktop_info", raw(map[string]any{})); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(*last, "export DISPLAY=:99; xdotool getdisplaygeometry; echo ---; xdotool getwindowfocus") {
		t.Fatalf("script: %q", *last)
	}
	for _, script := range []string{screenshotScript("/workspace/x.png", false), desktopScript("xdotool key Return")} {
		if strings.Contains(script, "DISPLAY=:99 ") {
			t.Fatalf("unexported DISPLAY: %q", script)
		}
	}
}

// MCP calls on the Space server computer resolve the same v2 workspace binding
// runtimeExec uses, so files they write are what the container sees.
func TestMCPServerComputerUsesWorkspaceBinding(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	ctx := context.Background()
	space, err := NewStore(d).CreateSpace(ctx, "tenant", Space{Name: "V2"})
	if err != nil {
		t.Fatal(err)
	}
	h := builtinToolHarness(t, d, "rnr_mcp_binding", func(method string, _ map[string]any) (any, error) {
		if method == "sys.info" {
			return map[string]any{"kind": "server", "goos": "linux", "storageRoot": "/workspace-data", "capabilities": map[string]any{}}, nil
		}
		return nil, fmt.Errorf("unexpected RPC %s", method)
	})
	instance := attachTestWorkspace(t, h, space.ID, "disk", "instance")
	exec, err := h.mcpBuiltinComputer(ctx, "tenant", space.ID, "fs_write", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !exec.legacy || exec.workspace == nil || exec.workspace.Target != instance.Target {
		t.Fatalf("binding: %+v", exec)
	}
}
