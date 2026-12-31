// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
)

const browserDriverTimeoutMS = 30000

// browserToolOps maps each browser tool to its driver operation.
var browserToolOps = map[string]string{
	"browser_open":       "open",
	"browser_snapshot":   "snapshot",
	"browser_click":      "click",
	"browser_type":       "type",
	"browser_back":       "back",
	"browser_screenshot": "screenshot",
}

func isBrowserTool(name string) bool {
	_, ok := browserToolOps[name]
	return ok
}

var browserRefPattern = regexp.MustCompile(`^e[0-9]+$`)

func validBrowserURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func browserStdout(result map[string]any) string {
	if result == nil {
		return ""
	}
	value, _ := result["stdout"].(string)
	return strings.TrimSpace(value)
}

var nodeErrorLine = regexp.MustCompile(`^(?:[A-Za-z]+Error|Error)(?: \[[A-Z0-9_]+\])?: `)

// browserDriverFailure turns a driver crash into a coded error. Node prints
// the source location first ("node:internal/modules/cjs/loader:1228"), then
// a caret line, then "Error: …"; the error line is what explains the crash.
func browserDriverFailure(result map[string]any) error {
	stderr, _ := result["stderr"].(string)
	lines := strings.Split(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n")
	detail := ""
	for _, line := range lines {
		if line = strings.TrimSpace(line); nodeErrorLine.MatchString(line) {
			detail = line
			break
		}
	}
	if detail == "" {
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "at ") || strings.HasPrefix(line, "node:") || strings.Trim(line, "^ ") == "" {
				continue
			}
			detail = line
			break
		}
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "node: not found") || strings.Contains(lower, "node: command not found") || strings.Contains(lower, "executable file not found"):
		return toolCoded("browser_node_missing", "Node.js is not installed in the workspace; the workspace image needs node 22 or newer")
	case strings.Contains(detail, "WebSocket is not defined"):
		return toolCoded("browser_node_outdated", "the workspace Node.js has no WebSocket; the workspace image needs node 22 or newer")
	case detail != "":
		return toolCoded("browser_driver_failed", detail)
	}
	return nil
}

func browserArgError(name string, parsed map[string]any) error {
	ref := strings.TrimSpace(builtinStringArg(parsed, "ref"))
	selector := strings.TrimSpace(builtinStringArg(parsed, "selector"))
	if ref != "" && !browserRefPattern.MatchString(ref) {
		return errors.New("ref must look like e12 (from browser_snapshot)")
	}
	switch name {
	case "browser_open":
		rawURL := strings.TrimSpace(builtinStringArg(parsed, "url"))
		if rawURL == "" {
			return errors.New("url is required")
		}
		if !validBrowserURL(rawURL) {
			return errors.New("url must be http(s)")
		}
	case "browser_click":
		if ref == "" && selector == "" {
			return errors.New("ref or selector is required")
		}
	case "browser_type":
		if builtinStringArg(parsed, "text") == "" {
			return errors.New("text is required")
		}
	}
	return nil
}

// browserDriverArgv runs the driver from argv instead of a file, so the exec
// target is the only workspace involved (a file written through another path
// could land on a different disk than the container mounts).
func browserDriverArgv(op string, payload []byte) []string {
	return []string{"--input-type=module", "-e", browserDriverJS, op, base64.StdEncoding.EncodeToString(payload)}
}

func (h *handler) runBuiltinToolBrowser(ctx context.Context, tenant, agent, name string, args json.RawMessage) (json.RawMessage, error) {
	if err := requireWorkspaceCapability(ctx, computers.Browser, "browser control"); err != nil {
		return nil, err
	}
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	if parsed == nil {
		parsed = map[string]any{}
	}
	op, ok := browserToolOps[name]
	if !ok {
		return nil, fmt.Errorf("unknown builtin tool %q", name)
	}
	if err := browserArgError(name, parsed); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(parsed)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, browserDriverTimeoutMS*time.Millisecond)
	defer cancel()
	result, execErr := h.runtimeExec(runCtx, tenant, agent, "node", browserDriverArgv(op, payload)...)
	if stdout := browserStdout(result); stdout != "" {
		var out map[string]any
		if json.Unmarshal([]byte(stdout[strings.LastIndexByte(stdout, '\n')+1:]), &out) == nil {
			if out["ok"] == true {
				return browserToolResult(ctx, out)
			}
			if message, _ := out["error"].(string); message != "" {
				code, _ := out["code"].(string)
				if code == "" {
					code = "browser_driver_error"
				}
				return nil, toolCoded(code, message)
			}
		}
	}
	if failure := browserDriverFailure(result); failure != nil {
		return nil, failure
	}
	if execErr != nil {
		return nil, execErr
	}
	return nil, toolCoded("browser_driver_failed", "the browser driver produced no result")
}

// browserToolResult moves screenshot bytes out of the JSON: MCP callers get
// them as image content, Zakura's own runs read the saved path instead of
// base64 text in the model context.
func browserToolResult(ctx context.Context, out map[string]any) (json.RawMessage, error) {
	data, _ := out["data"].(string)
	mime, _ := out["mimeType"].(string)
	delete(out, "data")
	if data != "" && wantsToolImages(ctx) {
		out["image"] = map[string]any{"mimeType": mime, "data": data}
	}
	return builtinJSON(out)
}
