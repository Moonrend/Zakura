// Package desktop controls the logged-in user's main display. No listener is
// opened. Only an opted-in direct Runner can dispatch these requests.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

type request struct {
	Action    string `json:"action"`
	X         *int   `json:"x"`
	Y         *int   `json:"y"`
	Button    string `json:"button"`
	Count     int    `json:"count"`
	MoveFirst bool   `json:"move_first"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	Delay     int    `json:"delay_ms"`
	Scroll    int    `json:"scroll"`
}

var ErrDenied = errors.New("请在直连电脑上开启桌面控制，并允许屏幕录制和辅助功能")

type Controller struct {
	mu      sync.Mutex
	enabled func() bool
}

func WithConsent(enabled func() bool) *Controller { return &Controller{enabled: enabled} }

// Initialize runs inside the LaunchAgent so TCC sees the actual responsible
// executable. The installer can request a prompt once, never over RPC.
func Initialize() *Controller {
	if os.Getenv("ZAKURA_AGENT_DESKTOP") != "1" {
		return nil
	}
	dir := os.Getenv("ZAKURA_AGENT_DEVICE_DIR")
	prompt := dir != "" && os.Remove(filepath.Join(dir, "desktop-request")) == nil
	status := permissions(prompt)
	if dir != "" {
		if f, err := os.CreateTemp(dir, ".desktop-*"); err == nil {
			_, err = f.WriteString(status + "\n")
			if f.Close() == nil && err == nil {
				_ = os.Rename(f.Name(), filepath.Join(dir, "desktop-status"))
			}
			_ = os.Remove(f.Name())
		}
	}
	return &Controller{}
}

func (c *Controller) Ready() bool {
	return c != nil && (c.enabled == nil || c.enabled()) && permissions(false) == "ready"
}

func (c *Controller) Run(ctx context.Context, raw json.RawMessage) (any, error) {
	if !c.Ready() {
		return nil, ErrDenied
	}
	p := request{Count: 1, Button: "left", MoveFirst: true, Delay: 25}
	if len(raw) > 32768 || json.Unmarshal(raw, &p) != nil || p.Delay < 0 || p.Delay > 200 || len(p.Text) > 8192 || len(p.Key) > 64 || p.Count < 1 || p.Count > 3 || p.Scroll < -10 || p.Scroll > 10 {
		return nil, errors.New("invalid desktop request")
	}
	switch p.Action {
	case "frame", "desktop_info":
		return perform(ctx, p)
	case "computer_click", "computer_type", "computer_key", "scroll":
		if !c.mu.TryLock() {
			return nil, errors.New("desktop input busy")
		}
		defer c.mu.Unlock()
		return perform(ctx, p)
	}
	return nil, errors.New("unknown desktop action")
}
