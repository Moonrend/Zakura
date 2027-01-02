// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func sessionBotOrigin(sess Session) botOrigin {
	var origin botOrigin
	_ = json.Unmarshal(sess.Origin, &origin)
	return origin
}

func (h *handler) internalBotSession(r *http.Request) bool {
	sess, err := h.store.GetSession(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "sid"))
	if err != nil {
		return true
	}
	o := sessionBotOrigin(sess)
	return o.Platform == "agent-peer" || o.Platform == "bot-work"
}

// A queue can outlive the login that admitted it. Recheck membership and the
// immutable project identity, not just the slug (which can be reused).
func (s *Store) validateBotScope(ctx context.Context, tenant string, sess Session, o botOrigin) error {
	p, ok := httpx.PrincipalFrom(ctx)
	if !ok || p.APIKey || p.IsResourceBound() || !o.BotMode || p.UserID == "" || p.UserID != o.UserID || p.TenantID != tenant || o.SpaceID == "" || sess.AgentID == "" || httpx.AuthorizeResource(ctx, s.deps, p, o.SpaceID, sess.AgentID) != nil {
		return ErrNotFound
	}
	db := s.deps.Gorm.WithContext(ctx)
	var n int64
	if err := db.Table("tenant_memberships m").Joins("JOIN users u ON u.id=m.user_id JOIN tenants t ON t.id=m.tenant_id").Where("m.tenant_id=? AND m.user_id=? AND m.status='active' AND u.status='active' AND t.status='active'", tenant, p.UserID).Count(&n).Error; err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	if o.ProjectID == "" {
		if sess.Project != nil {
			return ErrNotFound
		}
	} else {
		if sess.Project == nil || *sess.Project == "" {
			return ErrNotFound
		}
		if err := db.Table("space_projects").Where("tenant_id=? AND space_id=? AND id=? AND slug=?", tenant, o.SpaceID, o.ProjectID, *sess.Project).Count(&n).Error; err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
	}
	if o.Platform == "agent-peer" {
		if err := s.checkBotBinding(ctx, tenant, o.SpaceID, o.SenderAgentID, ""); err != nil {
			return err
		}
	}
	return s.checkBotBinding(ctx, tenant, o.SpaceID, sess.AgentID, o.BindingID)
}

func (s *Store) checkBotBinding(ctx context.Context, tenant, space, agent, binding string) error {
	q := s.deps.Gorm.WithContext(ctx).Table("agent_channel_bindings").Where("tenant_id=? AND space_id=? AND agent_id=? AND platform='zakurabot' AND enabled=?", tenant, space, agent, true)
	if binding != "" {
		q = q.Where("id=?", binding)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// The default key is the existing DM key: opening Bot mode never forks or
// discards an existing history. Projects use separate, persistent threads.
func (h *handler) openBotMain(ctx context.Context, p httpx.Principal, agent, binding, project string) (Session, error) {
	return h.openBotThread(ctx, p, agent, binding, project, false)
}

func (h *handler) openBotThread(ctx context.Context, p httpx.Principal, agent, binding, project string, fresh bool) (Session, error) {
	a, err := h.store.GetAgent(ctx, p.TenantID, agent)
	if err != nil {
		return Session{}, err
	}
	o := botOrigin{Platform: "zakurabot", BindingID: binding, UserID: p.UserID, SpaceID: a.SpaceID, BotMode: true}
	candidate := Session{AgentID: agent, Title: "Zakura Bot", Status: "active", Kind: "system", CreatedByUserID: &p.UserID}
	key := "zakurabot:" + p.TenantID + ":" + p.UserID + ":" + binding + ":" + agent
	db := h.deps.Gorm.WithContext(ctx)
	if project != "" {
		if project != slugify(project) {
			return Session{}, ErrNotFound
		}
		if err := db.Table("space_projects").Select("id").Where("tenant_id=? AND space_id=? AND slug=?", p.TenantID, a.SpaceID, project).Scan(&o.ProjectID).Error; err != nil {
			return Session{}, err
		}
		if o.ProjectID == "" {
			return Session{}, ErrNotFound
		}
		candidate.Project = &project
		key += "/project/" + o.ProjectID
	}
	if err = h.store.validateBotScope(ctx, p.TenantID, candidate, o); err != nil {
		return Session{}, err
	}
	mu := h.service.sessionLock("bot-thread:" + key)
	mu.Lock()
	defer mu.Unlock()
	err = db.Transaction(func(tx *gorm.DB) error {
		// Also serialize concurrent openers from different server connections.
		if err := tx.Exec("UPDATE agent_channel_bindings SET updated_at=updated_at WHERE tenant_id=? AND id=?", p.TenantID, binding).Error; err != nil {
			return err
		}
		if fresh {
			// Replace only the mapping. The old main still owns its history and work.
			if err := tx.Exec("DELETE FROM agent_channel_threads WHERE tenant_id=? AND binding_id=? AND external_thread_key=? AND external_user_key=?", p.TenantID, binding, key, p.UserID).Error; err != nil {
				return err
			}
		}
		var thread struct {
			ID string `gorm:"column:session_id"`
		}
		err := tx.Table("agent_channel_threads").Select("session_id").Where("tenant_id=? AND binding_id=? AND external_thread_key=?", p.TenantID, binding, key).Take(&thread).Error
		if err == nil {
			candidate.ID = thread.ID
			var row sessionColumns
			if err := tx.Table("cloud_agent_sessions").Select(sessionColumnsList).Where("tenant_id=? AND agent_id=? AND id=?", p.TenantID, agent, thread.ID).Take(&row).Error; err != nil {
				return err
			}
			prev := row.session()
			existing := sessionBotOrigin(prev)
			if existing.Platform != "zakurabot" || existing.UserID != o.UserID || existing.BindingID != binding || existing.ProjectID != o.ProjectID || (existing.SpaceID != "" && existing.SpaceID != o.SpaceID) || (prev.Project == nil) != (candidate.Project == nil) || prev.Project != nil && *prev.Project != project {
				return ErrConflict
			}
			if existing.BotMode {
				return nil
			}
			var fields map[string]any
			if json.Unmarshal(prev.Origin, &fields) != nil {
				return ErrConflict
			}
			fields["botMode"] = true
			fields["spaceId"] = o.SpaceID
			return tx.Table("cloud_agent_sessions").Where("id=?", thread.ID).Update("origin_json", string(raw(fields))).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now := h.store.now()
		candidate.ID = h.store.id()
		candidate.CreatedAt = now
		candidate.Origin = raw(o)
		if err := insertSessionTx(tx, p.TenantID, agent, candidate); err != nil {
			return err
		}
		return tx.Table("agent_channel_threads").Create(map[string]any{"id": h.store.id(), "tenant_id": p.TenantID, "binding_id": binding, "session_id": candidate.ID, "external_thread_key": key, "external_user_key": p.UserID, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
	})
	if err != nil {
		return Session{}, err
	}
	return h.store.GetSession(ctx, p.TenantID, agent, candidate.ID)
}

// User conversations inherit the Agent catalog. Keep internal delivery and
// peer inbox restrictions consistent across discovery and dispatch.
func scopedBotTool(o botOrigin, name string) bool {
	switch o.Platform {
	case "zakurabot":
		// Project messages stay in the project thread, outside global DMs and groups.
		switch name {
		case "chat_dm", "chat_group_send", "chat_read_file", "chat_react":
			return o.ProjectID == ""
		}
		return true
	case "bot-work":
		// The server delivers the result once and workers cannot spawn more workers.
		return !strings.HasPrefix(name, "chat_") && name != "bot_work" && name != "delegate_agent" && name != "acp_task"
	case "agent-peer":
		// A message from another Agent does not authorize workspace operations.
		switch name {
		case "memory_search", "memory_remember", "bot_talk", "get_messages", "space_bots", "chat_reply", "chat_skip":
			return true
		}
	}
	return false
}

func scopedBotCatalog(c agentCatalog, o botOrigin) agentCatalog {
	out := agentCatalog{Tools: make([]agentTool, 0, len(c.Tools)+1)}
	for _, tool := range c.Tools {
		if scopedBotTool(o, tool.Name) {
			out.Tools = append(out.Tools, tool)
		}
		// Work uses the same capability gate as synchronous delegation. Do not
		// add it to sandbox-only catalogs or to ordinary conversations.
		if tool.Name == "delegate_agent" && tool.Exposure == "direct" && o.Platform == "zakurabot" {
			out.Tools = append(out.Tools, botWorkTool())
		}
	}
	return out
}

func (h *handler) botToolContext(ctx context.Context, tenant, agent, session, name string, args json.RawMessage) (context.Context, error) {
	if session == "" {
		return ctx, nil
	}
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return ctx, err
	}
	o := sessionBotOrigin(sess)
	if !o.BotMode {
		return ctx, nil
	}
	if err = h.store.validateBotScope(ctx, tenant, sess, o); err != nil {
		return ctx, err
	}
	if !scopedBotTool(o, name) || name == "bot_work" && toolDisabled(ctx, "delegate_agent") {
		return ctx, ErrNotFound
	}
	if name == "chat_reply" && o.ProjectID != "" {
		var in chatReplyInput
		if json.Unmarshal(args, &in) != nil || len(in.Attachments) > 0 {
			return ctx, ErrNotFound
		}
	}
	return withSessionMemoryScope(ctx, sess), nil
}

func (s *Service) recoverBotQueues(ctx context.Context) {
	var rows []struct {
		ID     string `gorm:"column:id"`
		Tenant string `gorm:"column:tenant_id"`
		Agent  string `gorm:"column:agent_id"`
		Origin string `gorm:"column:origin_json"`
	}
	err := s.store.deps.Gorm.WithContext(ctx).Table("cloud_agent_sessions AS s").Select("s.id,s.tenant_id,s.agent_id,s.origin_json").Where("s.active_run_id IS NULL AND EXISTS (SELECT 1 FROM cloud_agent_events e WHERE e.session_id=s.id AND e.type='queue_update') AND (s.origin_json LIKE ? OR s.id LIKE ?)", `%"botMode"%`, "peer-%").Find(&rows).Error
	if err != nil {
		panic(err)
	}
	for _, row := range rows {
		var o botOrigin
		if json.Unmarshal([]byte(row.Origin), &o) == nil && (o.BotMode || o.Platform == "agent-peer" && strings.HasPrefix(row.ID, "peer-")) {
			s.startNext(ctx, row.Tenant, row.Agent, row.ID)
		}
	}
}
