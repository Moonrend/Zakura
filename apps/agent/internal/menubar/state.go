// Package menubar owns local choices for a logged-in Mac user. Only the
// installation's UI writes preferences. Hub notifications never grant consent.
package menubar

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/control"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
)

type preferences struct {
	Desktop      bool `json:"desktop"`
	PauseUpdates bool `json:"pauseUpdates"`
}

type snapshot struct {
	preferences
	control.Settings
	connected, configured bool
	phase                 string
	started               time.Time
}

type Menu struct {
	dir     string
	mu      sync.Mutex
	state   snapshot
	request func()
}

const preferencesFile = "preferences.json"

func newMenu(dir string) (*Menu, error) {
	root, err := statefs.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	m := &Menu{dir: dir}
	err = statefs.Read(root, preferencesFile, &m.state.preferences)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	return m, err
}

func (m *Menu) save(p preferences) error {
	root, err := statefs.OpenRoot(m.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	unlock, err := statefs.Lock(ctx, root)
	if err != nil {
		return err
	}
	defer unlock()
	if err = statefs.Write(root, preferencesFile, &p, true); err != nil {
		return err
	}
	m.mu.Lock()
	m.state.preferences = p
	m.mu.Unlock()
	return nil
}

func (m *Menu) read() snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Menu) DesktopEnabled() bool { return m.read().Desktop }
func (m *Menu) LocalUpdates() bool   { return sys.UpdatesAllowed() && !m.read().PauseUpdates }
func (m *Menu) AllowsAutomatic() bool {
	s := m.read()
	return sys.UpdatesAllowed() && s.configured && s.AutoUpdate && !s.PauseUpdates
}

func (m *Menu) SetRequest(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.request = fn
	m.state.connected = false
	m.state.configured = false
	m.state.phase = ""
}

func (m *Menu) Receive(kind, id string, params json.RawMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.state
	switch kind {
	case "welcome", "ping":
		s.connected = true
	case "runner.settings":
		var settings control.Settings
		if json.Unmarshal(params, &settings) == nil {
			s.Settings = settings
			s.configured = true
			s.connected = true
		}
	case "update.status":
		s.phase = id
		s.started = time.Now()
	}
}

func (m *Menu) manualUpdate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !sys.UpdatesAllowed() || m.request == nil || !m.state.configured || m.state.busy() {
		return
	}
	m.state.phase = "checking"
	m.state.started = time.Now()
	go m.request()
}

func (s snapshot) busy() bool {
	return s.phase == "checking" && time.Since(s.started) < 10*time.Second || (s.phase == "downloading" || s.phase == "busy") && time.Since(s.started) < 12*time.Minute
}

// Run keeps AppKit on the original main thread and stops the Hub before
// uninstalling. The LaunchAgent only restarts abnormal exits.
func (m *Menu) Run(ctx context.Context, run func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx); cancel() }()
	after := m.show(ctx)
	cancel()
	if err := <-done; err != nil {
		return err
	}
	if after != nil {
		return after()
	}
	return nil
}
