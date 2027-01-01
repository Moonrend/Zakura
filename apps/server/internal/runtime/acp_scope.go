// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Child work can outlive the foreground run. Its approvals must survive a
// parent Stop and must never become approvals for the next prompt.
func (rt *acpLiveRuntime) requestOwnerLocked(params map[string]any) (string, string) {
	if id := acpText(params["sessionId"]); rt.subagents[id] != nil && !strings.HasPrefix(rt.sid, acpTaskPrefix) {
		return id, ""
	}
	return "", rt.currentRunID
}

func insideACPRoots(target, cwd string, dirs []string) bool {
	for _, root := range append([]string{cwd}, dirs...) {
		if root != "" && (target == root || strings.HasPrefix(target, root+"/")) {
			return true
		}
	}
	return false
}

func (rt *acpLiveRuntime) sessionPath(id, value string) (string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	base := rt.workingDir
	if base == "" {
		base = "/workspace"
	}
	cwd, dirs := base, rt.additionalDirectories
	var chain []*acpSubagent
	for child := rt.subagents[id]; child != nil; child = rt.subagents[child.parent] {
		chain = append(chain, child)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		child := chain[i]
		if child.cwd != "" {
			cwd = child.cwd
		}
		if child.directories != nil {
			dirs = child.directories
		}
	}
	if value == "" {
		value = cwd
	} else if !strings.HasPrefix(value, "/") {
		value = cwd + "/" + value
	}
	resolved, err := rt.acpCallbackPath(value)
	if err != nil {
		return "", err
	}
	if !insideACPRoots(resolved, base, rt.additionalDirectories) || !insideACPRoots(resolved, cwd, dirs) {
		return "", errors.New("path outside authorized ACP directories")
	}
	return resolved, nil
}

func (rt *acpLiveRuntime) retainTerminalLocked(t *acpTerminal) {
	key := acpScopedID(t.child, t.id)
	if rt.releasedOutput == nil {
		rt.releasedOutput = map[string]string{}
	}
	for _, ids := range rt.toolTerminals {
		for _, id := range ids {
			if id == key && len(rt.releasedOutput) < 64 {
				t.mu.Lock()
				rt.releasedOutput[id] = acpTruncate(t.output, 65536)
				t.mu.Unlock()
				return
			}
		}
	}
}

func (rt *acpLiveRuntime) forgetTerminalLocked(key string) {
	for _, ids := range rt.toolTerminals {
		for _, id := range ids {
			if id == key {
				return
			}
		}
	}
	delete(rt.releasedOutput, key)
}

func validateACPForm(schema, values map[string]any) error {
	if err := mcpValidateElicitContent(schema, values); err != nil {
		return err
	}
	props, _ := schema["properties"].(map[string]any)
	for id, v := range values {
		prop, _ := props[id].(map[string]any)
		lo, hi := "minimum", "maximum"
		var n float64
		switch x := v.(type) {
		case float64:
			n = x
		case string:
			n = float64(utf8.RuneCountInString(x))
			lo, hi = "minLength", "maxLength"
		case []any:
			n = float64(len(x))
			lo, hi = "minItems", "maxItems"
		default:
			continue
		}
		if min, ok := prop[lo].(float64); ok && n < min {
			return fmt.Errorf("%s: %s is %v", id, lo, min)
		}
		if max, ok := prop[hi].(float64); ok && n > max {
			return fmt.Errorf("%s: %s is %v", id, hi, max)
		}
	}
	return nil
}
