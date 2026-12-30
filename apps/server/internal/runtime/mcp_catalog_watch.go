// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// A snapshot also detects changes on servers that only support JSON responses.
// Include discoverable tools because clients may cache tool_search results.
func catalogRevision(tools []agentTool) string {
	definitions := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool.Exposure == "hidden" {
			continue
		}
		data, _ := json.Marshal([]any{mcpListedTool(tool), tool.Exposure, tool.ServerDescription})
		definitions = append(definitions, string(data))
	}
	sort.Strings(definitions)
	sum := sha256.New()
	for _, definition := range definitions {
		fmt.Fprintln(sum, definition)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (h *handler) watchMCPTools(w http.ResponseWriter, r *http.Request, p httpx.Principal, space, sid string, interval time.Duration) {
	h.mcpMu.Lock()
	session, ok := h.mcpSessions[sid]
	if ok && !session.Watching {
		session.Watching = true
		h.mcpSessions[sid] = session
	} else if ok {
		h.mcpMu.Unlock()
		httpx.Error(w, http.StatusConflict, "session already has a catalog stream")
		return
	}
	h.mcpMu.Unlock()
	if !ok {
		httpx.Error(w, 400, "expired session")
		return
	}
	defer func() {
		h.mcpMu.Lock()
		defer h.mcpMu.Unlock()
		if current, ok := h.mcpSessions[sid]; ok {
			current.Watching = false
			h.mcpSessions[sid] = current
		}
	}()
	// Reconnect periodically so the normal HTTP authentication path rechecks the credential.
	until := time.Now().Add(2 * time.Minute)
	if !p.OAuthExpiresAt.IsZero() && p.OAuthExpiresAt.Before(until) {
		until = p.OAuthExpiresAt
	}
	ctx, cancel := context.WithDeadline(r.Context(), until)
	defer cancel()
	r = r.WithContext(ctx)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil || controller.Flush() != nil {
		return
	}
	previous := r.Header.Get("Last-Event-ID")
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// The cache revalidates the covered lists every interval (single-flight,
	// shared with every other caller) and wakes this stream on a change.
	watcher := newMCPToolsWatcher(interval)
	defer watcher.close()
	scoped := mcpScopedPrincipal(p, space, p.AgentID)
	for {
		if instances, err := h.accessibleMCPInstances(r, scoped, space); err == nil {
			watcher.cover(h, instances)
		}
		exposed, err := h.exposedMCPTools(r, p, "", space)
		if err != nil {
			return
		}
		builtins, err := h.mcpBuiltinTools(ctx, p, space)
		if err != nil {
			return
		}
		revision := catalogRevision(append(builtins, mcpDiscoveryCatalog(exposed).Tools...))
		var frame string
		if revision != previous {
			frame = fmt.Sprintf("id: %s\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n", revision)
			previous = revision
		} else {
			frame = ": heartbeat\n\n"
		}
		select {
		case <-session.Done:
			return
		case <-ctx.Done():
			return
		default:
		}
		if _, err = fmt.Fprint(w, frame); err != nil || controller.Flush() != nil {
			return
		}
		select {
		case <-session.Done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-watcher.wake:
		}
	}
}
