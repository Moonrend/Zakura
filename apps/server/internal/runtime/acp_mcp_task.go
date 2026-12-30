// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

var errACPTaskNoTurn = errors.New("acp_task needs an active ACP turn")

// runACPTaskForACPCaller runs acp_task with the calling ACP conversation as
// the parent. It reuses runACPTask (list/start/status/cancel/retry and the
// recursion, target and project checks) under the grant's original actor and
// the conversation's current run. Results are delivered by wakeACPTasks: as
// the parent's next prompt when it is idle, after its current turn otherwise.
func (h *handler) runACPTaskForACPCaller(ctx context.Context, c acpMCPCaller, raw json.RawMessage) (json.RawMessage, error) {
	rt := c.rt
	if rt == nil || rt.manager == nil || strings.HasPrefix(c.SessionID, acpTaskPrefix) {
		return nil, ErrNotFound
	}
	rt.mu.Lock()
	run := rt.currentRunID
	rt.mu.Unlock()
	if run == "" {
		return nil, errACPTaskNoTurn
	}
	m := rt.manager
	m.mu.Lock()
	grant := m.mcpGrants[rt.mcpGrantHash]
	m.mu.Unlock()
	if grant == nil || grant.actor.UserID != c.UserID {
		return nil, errACPApprovalActor
	}
	actor, err := rt.currentACPActor(ctx, grant.actor, grant.persistedActor, "mcp")
	if err != nil || actor.APIKey || actor.OAuth {
		return nil, errACPApprovalActor
	}
	ctx = context.WithValue(httpx.WithPrincipal(ctx, actor), computerRunKey{}, run)
	return h.runACPTask(ctx, c.TenantID, c.AgentID, c.SessionID, "acp-mcp-"+h.store.id(), raw)
}
