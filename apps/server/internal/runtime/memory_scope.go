// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"strings"

	"gorm.io/gorm"
)

// Reserve a namespace in the existing indexed scope columns. A Bot conversation
// can have several sessions (including workers and peers); its memory belongs to
// the user, agent and project, not to a particular session or platform.
const botMemoryScope = "bot-project"

func withSessionMemoryScope(ctx context.Context, sess Session) context.Context {
	if len(sess.Origin) == 0 {
		return ctx
	}
	var origin botOrigin
	if err := json.Unmarshal(sess.Origin, &origin); err != nil {
		// An unreadable origin must not downgrade to agent-wide memory.
		return withMemoryTurnScope(ctx, memoryTurnScope{ScopeKind: botMemoryScope})
	}
	if !origin.BotMode {
		return ctx
	}
	scope := memoryTurnScope{
		UserID:    strings.TrimSpace(origin.UserID),
		AgentID:   sess.AgentID,
		SpaceID:   strings.TrimSpace(origin.SpaceID),
		ScopeKind: botMemoryScope,
	}
	if prev := memoryTurnScopeFromContext(ctx); prev.UserID == scope.UserID {
		scope.UserName = prev.UserName
	}
	// A tuple avoids delimiter collisions. The empty project is the default
	// project, never a wildcard. Tenant, agent and user use their own columns.
	scope.ScopeID = string(raw([2]string{scope.SpaceID, origin.ProjectID}))
	return withMemoryTurnScope(ctx, scope)
}

func (s memoryTurnScope) validBotMemory(agent string) bool {
	return agent != "" && s.AgentID == agent && s.SpaceID != "" && s.UserID != "" && s.ScopeID != ""
}

// Bind writes before both consolidation and insertion. In particular neither a
// tool argument nor the general memory API may opt into a Bot namespace.
func bindMemoryScope(ctx context.Context, agent string, m *Memory) error {
	scope := memoryTurnScopeFromContext(ctx)
	if scope.ScopeKind != botMemoryScope {
		if m.ScopeKind == botMemoryScope {
			return ErrNotFound
		}
		return nil
	}
	if !scope.validBotMemory(agent) {
		return ErrNotFound
	}
	m.UserID, m.ScopeKind, m.ScopeID = &scope.UserID, botMemoryScope, &scope.ScopeID
	return nil
}

// Apply the boundary in SQL before ranking, limiting, aggregating or mutating.
// Legacy agent memory (including unscoped MCP and HTTP access) never includes
// private Bot rows, even for the same user or a pinned/core memory.
func memoryRows(ctx context.Context, db *gorm.DB, tenant, agent string) *gorm.DB {
	q := db.WithContext(ctx).Table("memories").Where("tenant_id = ? AND agent_id = ?", tenant, agent)
	scope := memoryTurnScopeFromContext(ctx)
	if scope.ScopeKind != botMemoryScope {
		return q.Where("scope_kind <> ?", botMemoryScope)
	}
	if !scope.validBotMemory(agent) {
		q.AddError(ErrNotFound)
		return q
	}
	return q.Where("scope_kind = ? AND scope_id = ? AND user_id = ?", botMemoryScope, scope.ScopeID, scope.UserID)
}

func memoryEdges(ctx context.Context, db *gorm.DB, tenant, agent string) *gorm.DB {
	visible := memoryRows(ctx, db, tenant, agent).Select("id")
	return db.WithContext(ctx).Table("memory_edges").Where("tenant_id = ? AND agent_id = ?", tenant, agent).
		Where("from_memory_id IN (?) AND to_memory_id IN (?)", visible, visible)
}
