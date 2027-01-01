// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
)

const (
	agentDesktopButtonDefault = "left"
	agentDesktopTypeDelayMS   = 25
)

func (h *handler) runBuiltinToolDesktop(ctx context.Context, tenant, agent, name string, args map[string]any) (json.RawMessage, error) {
	if exec := pinnedExecution(ctx); exec != nil && exec.computer.Provider == computers.RemoteAgent {
		return h.runHostDesktop(ctx, exec, name, args)
	}
	if err := requireWorkspaceCapability(ctx, computers.Desktop, "desktop control"); err != nil {
		return nil, err
	}
	switch name {
	case "computer_screenshot":
		return h.runComputerScreenshot(ctx, tenant, agent, args)
	case "computer_click":
		return h.runComputerClick(ctx, tenant, agent, args)
	case "computer_type":
		return h.runComputerType(ctx, tenant, agent, args)
	case "computer_key":
		return h.runComputerKey(ctx, tenant, agent, args)
	case "desktop_info":
		return h.runDesktopInfo(ctx, tenant, agent, args)
	}
	return nil, fmt.Errorf("unknown builtin tool %q", name)
}

func builtinRequiredIntArg(args map[string]any, key string) (int, bool) {
	switch value := args[key].(type) {
	case float64:
		return int(value), true
	case json.Number:
		if n, err := value.Int64(); err == nil {
			return int(n), true
		}
	}
	return 0, false
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func validDesktopKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '+' {
			continue
		}
		return false
	}
	return true
}

func desktopStderr(result map[string]any) string {
	if result == nil {
		return ""
	}
	for _, key := range []string{"stderr", "stdout"} {
		value, ok := result[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		detail := strings.TrimSpace(value)
		if idx := strings.IndexByte(detail, '\n'); idx >= 0 {
			detail = strings.TrimSpace(detail[:idx])
		}
		if detail != "" {
			return detail
		}
	}
	return ""
}

func desktopExecError(action string, result map[string]any, err error) error {
	if err == nil {
		return nil
	}
	if detail := desktopStderr(result); detail != "" {
		return fmt.Errorf("%s failed: %s", action, detail)
	}
	return fmt.Errorf("%s failed: %v", action, err)
}

// desktopScript runs cmd against the workspace display. DISPLAY must be
// exported: "DISPLAY=:99 a=b; cmd" only sets a shell variable.
func desktopScript(cmd string) string {
	return "export DISPLAY=:99; " + cmd
}

// xdotoolButton maps a button name to the X11 button number xdotool expects.
func xdotoolButton(button string) (int, bool) {
	switch button {
	case "left":
		return 1, true
	case "middle":
		return 2, true
	case "right":
		return 3, true
	}
	return 0, false
}

const (
	screenshotImageWidth   = 1280
	screenshotImageMaxB64  = 1500000
	screenshotImageQuality = 75
)

// X11 may answer before the desktop paints. Check RGB pixels even when the
// capture command succeeds and writes a nonempty PNG.
const captureX11 = `
has_pixels() {
  [ -s "$tmp" ] && [ "$(convert "$tmp" -alpha off -format '%[fx:maxima>0]' info: 2>/dev/null)" = 1 ]
}
capture_display() {
  import -window root "$tmp" 2>/dev/null && has_pixels && return 0
  for delay in 0.15 0.4 0.8; do
    sleep "$delay"
    scrot -o "$tmp" 2>/dev/null && has_pixels && return 0
  done
  rm -f "$tmp"
  echo 'desktop returned an empty or black image, check display readiness' >&2
  exit 3
}
capture_display
`

// screenshotScript prints the PNG size and optionally a downscaled JPEG.
func screenshotScript(path string, image bool) string {
	script := "mkdir -p /workspace/.zakura/screenshots; tmp=" + shellSingleQuote(path) + "; " + captureX11 +
		`size=$(stat -c%s "$tmp" 2>/dev/null || echo 0); [ "$size" -gt 0 ] || { echo 'the screenshot is empty' >&2; exit 4; }; echo "$size"`
	if image {
		script += fmt.Sprintf(`; convert "$tmp" -resize '%dx>' -quality %d jpg:- 2>/dev/null | base64 -w0`, screenshotImageWidth, screenshotImageQuality)
	}
	return desktopScript(script)
}

func (h *handler) runComputerScreenshot(ctx context.Context, tenant, agent string, _ map[string]any) (json.RawMessage, error) {
	nonce := make([]byte, 4)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	path := "/workspace/.zakura/screenshots/shot-" + hex.EncodeToString(nonce) + ".png"
	image := wantsToolImages(ctx)
	result, err := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", screenshotScript(path, image))
	if err != nil {
		if detail := desktopStderr(result); detail != "" {
			return nil, toolCoded("desktop_screenshot_failed", detail)
		}
		return nil, toolCoded("desktop_screenshot_failed", err.Error())
	}
	stdout, _ := result["stdout"].(string)
	lines := strings.SplitN(strings.TrimSpace(stdout), "\n", 2)
	size, _ := strconv.Atoi(strings.TrimSpace(lines[0]))
	if size <= 0 {
		return nil, toolCoded("desktop_screenshot_failed", "the screenshot is empty")
	}
	out := map[string]any{"path": path, "size": size}
	if image && len(lines) == 2 {
		if data := strings.TrimSpace(lines[1]); data != "" && len(data) <= screenshotImageMaxB64 {
			out["image"] = map[string]any{"mimeType": "image/jpeg", "data": data}
		}
	}
	return builtinJSON(out)
}

func (h *handler) runComputerClick(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	x, ok := builtinRequiredIntArg(args, "x")
	if !ok {
		return nil, errors.New("x is required")
	}
	y, ok := builtinRequiredIntArg(args, "y")
	if !ok {
		return nil, errors.New("y is required")
	}
	button := strings.ToLower(strings.TrimSpace(builtinStringArg(args, "button")))
	if button == "" {
		button = agentDesktopButtonDefault
	}
	buttonNumber, ok := xdotoolButton(button)
	if !ok {
		return nil, errors.New("button must be left, right or middle")
	}
	count := builtinIntArg(args, "count", 1)
	if count < 1 {
		count = 1
	}
	if count > 3 {
		count = 3
	}
	moveFirst := true
	if value, ok := args["move_first"].(bool); ok {
		moveFirst = value
	}
	script := "xdotool "
	if moveFirst {
		script += fmt.Sprintf("mousemove %d %d ", x, y)
	}
	script += fmt.Sprintf("click --repeat %d %d", count, buttonNumber)
	result, err := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", desktopScript(script))
	if err != nil {
		return nil, desktopExecError("click", result, err)
	}
	return builtinJSON(map[string]any{"ok": true, "x": x, "y": y})
}

func (h *handler) runComputerType(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	text := builtinStringArg(args, "text")
	delay := builtinIntArg(args, "delay_ms", agentDesktopTypeDelayMS)
	if delay < 0 {
		delay = 0
	}
	if delay > 200 {
		delay = 200
	}
	script := "xdotool type --delay " + strconv.Itoa(delay) + " -- " + shellSingleQuote(text)
	result, err := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", desktopScript(script))
	if err != nil {
		return nil, desktopExecError("type", result, err)
	}
	return builtinJSON(map[string]any{"ok": true, "typed": len(text)})
}

func (h *handler) runComputerKey(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	key := builtinStringArg(args, "key")
	if !validDesktopKey(key) {
		return nil, errors.New("invalid key")
	}
	script := "xdotool key -- " + shellSingleQuote(key)
	result, err := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", desktopScript(script))
	if err != nil {
		return nil, desktopExecError("key", result, err)
	}
	return builtinJSON(map[string]any{"ok": true, "key": key})
}

func (h *handler) runDesktopInfo(ctx context.Context, tenant, agent string, _ map[string]any) (json.RawMessage, error) {
	script := "xdotool getdisplaygeometry; echo ---; xdotool getwindowfocus getwindowname 2>/dev/null; echo ---; uptime"
	result, err := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", desktopScript(script))
	if err != nil {
		return nil, desktopExecError("desktop_info", result, err)
	}
	stdout := ""
	if value, ok := result["stdout"].(string); ok {
		stdout = value
	}
	parts := strings.SplitN(stdout, "---", 3)
	var geometry, focusedWindow, uptime any
	if len(parts) > 0 {
		if value := strings.TrimSpace(parts[0]); value != "" {
			geometry = value
		}
	}
	if len(parts) > 1 {
		if value := strings.TrimSpace(parts[1]); value != "" {
			focusedWindow = value
		}
	}
	if len(parts) > 2 {
		if value := strings.TrimSpace(parts[2]); value != "" {
			uptime = value
		}
	}
	return builtinJSON(map[string]any{"geometry": geometry, "focusedWindow": focusedWindow, "uptime": uptime, "display": ":99"})
}
