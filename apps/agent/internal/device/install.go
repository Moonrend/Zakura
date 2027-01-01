package device

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/install"
)

// InstallPlan returns the service suffix to use followed by any superseded
// computers in this installation scope. Never infer ownership from a name alone.
func InstallPlan(ctx context.Context, base string, target Target) ([]string, error) {
	if err := target.validate(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	prefix := "zakura-agent-"
	if runtime.GOOS == "windows" {
		prefix = "bin-"
	}
	next := install.NodeInstance(target.Control, target.ID, target.Kind)
	plan := []string{next}
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.IsDir() || name == next || name == "" {
			continue
		}
		if target.Kind == "server" && name != install.Instance(target.Control) {
			continue
		}
		path := filepath.Join(base, entry.Name())
		if _, err := os.Lstat(filepath.Join(path, "agent.token")); !os.IsNotExist(err) {
			continue
		}
		var previous Target
		err := locked(ctx, filepath.Join(path, "device"), func(_ *os.Root, r *record, exists bool) error {
			if exists {
				previous = r.Target
			}
			return nil
		})
		if err != nil || previous.ID == "" {
			continue
		}
		legacy := install.Instance(previous.Control)
		if name != legacy && name != install.NodeInstance(previous.Control, previous.ID, previous.Kind) {
			continue
		}
		if previous == target {
			// Reinstall an existing host-scoped service in place, preserving its data.
			plan[0] = name
		} else if previous.Kind == "computer" && target.Kind == "computer" {
			plan = append(plan, name)
		}
	}
	return plan, nil
}
