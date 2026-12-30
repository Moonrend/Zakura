// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"gorm.io/gorm"
)

func (h *handler) runSpaceBots(ctx context.Context, tenant, id, session string, raw json.RawMessage, callIDs ...string) (json.RawMessage, error) {
	var input struct {
		Action, Target, Name, Message, Instructions string
		Members                                     []string
		Wait                                        *bool `json:"wait,omitempty"`
		Conclude                                    bool  `json:"conclude,omitempty"`
		TimeoutSeconds                              int   `json:"timeoutSeconds,omitempty"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, err
	}
	if session == "" {
		return nil, errors.New("space_bots requires an active session")
	}
	actor, hasActor := httpx.PrincipalFrom(ctx)
	if hasActor {
		if actor.APIKey || (actor.TenantID != "" && actor.TenantID != tenant) {
			return nil, errors.New("space_bots requires a signed-in chat")
		}
	}
	if err := h.service.checkToolApprovalAccess(ctx, tenant); err != nil {
		return nil, err
	}
	source, err := h.store.GetAgent(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source.SpaceID) == "" {
		return nil, errors.New("bot must belong to a Space")
	}
	if hasActor && actor.UserID != "" {
		if err := httpx.AuthorizeResource(ctx, h.deps, actor, source.SpaceID, id); err != nil {
			return nil, err
		}
	}
	caller, err := h.store.GetSession(ctx, tenant, id, session)
	if err != nil {
		return nil, err
	}
	var origin botOrigin
	if err := json.Unmarshal(caller.Origin, &origin); err != nil {
		return nil, err
	}
	if origin.BotMode {
		if err := h.store.validateBotScope(ctx, tenant, caller, origin); err != nil {
			return nil, err
		}
		switch input.Action {
		case "list":
			return h.listSpaceBots(ctx, tenant, source.SpaceID, id, false)
		case "send":
		default:
			return nil, errors.New("Bot sessions support only space_bots list and send")
		}
	}
	switch input.Action {
	case "list":
		if hasActor && actor.UserID != "" {
			roster, _, err := h.zakuraSpaceRoster(ctx, actor, source.SpaceID)
			if err != nil {
				return nil, err
			}
			for i := range roster {
				if roster[i]["id"] == id {
					roster[i]["isSelf"] = true
				}
			}
			if groups, err := h.store.ListBotGroups(ctx, tenant, source.SpaceID); err == nil {
				for _, g := range groups {
					roster = append(roster, map[string]any{
						"id":          g.ID,
						"name":        g.Name,
						"kind":        "group",
						"isGroup":     true,
						"description": g.Description,
						"spaceId":     g.SpaceID,
						"members":     g.Members,
					})
				}
			}
			return builtinJSON(roster)
		}
		return h.listSpaceBots(ctx, tenant, source.SpaceID, id, true)
	case "send":
		runID, _ := ctx.Value(computerRunKey{}).(string)
		var callID string
		if len(callIDs) != 0 {
			callID = callIDs[0]
		}
		return h.deliverPeerBotMessage(ctx, tenant, id, session, runID, callID, peerSendInput{
			Target:         input.Target,
			Message:        input.Message,
			Wait:           input.Wait,
			Conclude:       input.Conclude,
			TimeoutSeconds: input.TimeoutSeconds,
		}, false)
	case "create", "group", "rename":
		if !hasActor || actor.UserID == "" || actor.APIKey {
			return nil, errors.New("bot management requires a Space administrator")
		}
		_, bindings, err := h.zakuraSpaceRoster(ctx, actor, source.SpaceID)
		if err != nil {
			return nil, err
		}
		_, set, err := httpx.LoadPermissions(ctx, h.deps, tenant, actor.UserID)
		if err != nil || actor.AgentID != "" {
			return nil, errors.New("bot management requires a Space administrator")
		}
		if !set.Has(perm.AgentsManage) {
			return nil, errors.New(httpx.PermissionDeniedMessage("管理 Agent"))
		}
		name := strings.TrimSpace(input.Name)
		if name == "" || len([]rune(name)) > 100 {
			if input.Action == "group" {
				return nil, errors.New("provide a name of 1–100 characters (action \"group\" creates a new group chat and requires both name and 2–8 bot IDs in members; use action \"list\" to list existing bots and groups)")
			}
			return nil, errors.New("provide a name of 1–100 characters")
		}
		if input.Action == "rename" {
			if grp, grpErr := h.store.GetBotGroup(ctx, tenant, input.Target); grpErr == nil && grp.SpaceID == source.SpaceID {
				now := runtimeTimeString(h.store.now())
				if err := h.deps.Gorm.WithContext(ctx).Table("bot_groups").Where("tenant_id = ? AND id = ?", tenant, grp.ID).Updates(map[string]any{"name": name, "updated_at": now}).Error; err != nil {
					return nil, err
				}
				return builtinJSON(map[string]string{"id": grp.ID, "name": name, "kind": "group"})
			}
			if bindings[input.Target] == "" {
				return nil, ErrNotFound
			}
			targetAgent, err := h.store.GetAgent(ctx, tenant, input.Target)
			if err != nil || targetAgent.SpaceID != source.SpaceID {
				return nil, ErrNotFound
			}
			a, err := h.store.UpdateAgent(ctx, tenant, input.Target, map[string]any{"name": name})
			if err != nil {
				return nil, err
			}
			return builtinJSON(map[string]string{"id": a.ID, "name": a.Name})
		}
		if input.Action == "group" {
			resolvedMembers := h.resolveSpaceGroupMembers(ctx, tenant, source.SpaceID, input.Members, bindings)
			grp, err := h.createDecentralizedBotGroup(ctx, tenant, source.SpaceID, actor.UserID, name, input.Instructions, resolvedMembers, bindings)
			if err != nil {
				return nil, err
			}
			return builtinJSON(map[string]any{"id": grp.ID, "name": grp.Name, "kind": "group", "spaceId": grp.SpaceID, "members": grp.Members})
		}
		return h.createSpaceBot(ctx, tenant, source.SpaceID, name, input.Instructions, bindings)
	default:
		return nil, errors.New("unknown bot action")
	}
}

func (h *handler) createSpaceBot(ctx context.Context, tenant, space, name, instructions string, bindings map[string]string) (json.RawMessage, error) {
	_ = bindings
	next := Agent{SpaceID: space, Name: name, EnableMemory: true, Slug: "bot-" + h.store.id()}
	if len([]rune(instructions)) > 4000 {
		return nil, errors.New("instructions exceed 4000 characters")
	}
	instructions = strings.TrimSpace(instructions)
	if instructions != "" {
		next.Config, _ = json.Marshal(map[string]any{"cloud": map[string]any{"systemPrompt": instructions}})
	}
	a, err := h.store.CreateAgent(ctx, tenant, next)
	if err != nil {
		return nil, err
	}
	h.installRecommendedSkills(ctx, tenant, a.ID)
	return builtinJSON(map[string]string{"id": a.ID, "name": a.Name})
}

func (h *handler) createBotGroup(w http.ResponseWriter, r *http.Request) {
	actor := principal(r)
	if actor.APIKey || actor.AgentID != "" {
		httpx.Error(w, 403, "administrator required")
		return
	}
	if !requirePermission(w, r, perm.AgentsManage) {
		return
	}
	var input struct {
		SpaceID, Name, Description string
		Members                    []string
	}
	if httpx.DecodeJSON(r, &input) != nil {
		httpx.Error(w, 400, "invalid group")
		return
	}
	input.SpaceID = strings.TrimSpace(input.SpaceID)
	input.Name = strings.TrimSpace(input.Name)
	if input.SpaceID == "" || input.Name == "" || len([]rune(input.Name)) > 100 || httpx.AuthorizeResource(r.Context(), h.deps, actor, input.SpaceID, "") != nil {
		httpx.Error(w, 400, "invalid group name or Space")
		return
	}
	_, bindings, err := h.zakuraSpaceRoster(r.Context(), actor, input.SpaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	grp, err := h.createDecentralizedBotGroup(r.Context(), actor.TenantID, input.SpaceID, actor.UserID, input.Name, input.Description, input.Members, bindings)
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	httpx.JSON(w, 201, map[string]any{
		"id":          grp.ID,
		"name":        grp.Name,
		"kind":        "group",
		"isGroup":     true,
		"spaceId":     grp.SpaceID,
		"description": grp.Description,
		"members":     grp.Members,
	})
}

// Each receiving agent has its own execution context for this peer. Neither
// admission nor publication touches a person's device binding or chat thread.
func (s *Store) peerInbox(ctx context.Context, tenant string, sender Agent, recipient string) (string, error) {
	return s.ensurePeerInbox(ctx, tenant, sender, recipient, peerScope{})
}

type peerScope struct {
	userID, projectID string
	project           *string
}

func (scope peerScope) inboxID(tenant, space, sender, recipient string) string {
	parts := []string{tenant, space, sender, recipient}
	if scope.userID != "" {
		parts = append(parts, scope.userID, scope.projectID)
	}
	key, _ := json.Marshal(parts)
	return fmt.Sprintf("peer-%x", sha256.Sum256(key))
}

func (s *Store) ensurePeerInbox(ctx context.Context, tenant string, sender Agent, recipient string, scope peerScope) (string, error) {
	sid := scope.inboxID(tenant, sender.SpaceID, sender.ID, recipient)
	fields := map[string]any{"platform": "agent-peer", "senderAgentId": sender.ID, "recipientAgentId": recipient, "spaceId": sender.SpaceID}
	if scope.userID != "" {
		fields["botMode"], fields["userId"], fields["projectId"] = true, scope.userID, scope.projectID
	}
	origin, _ := json.Marshal(fields)
	now := runtimeTimeString(s.now())
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO cloud_agent_sessions(id,tenant_id,agent_id,title,status,kind,origin_json,project,created_by_user_id,draft_text,last_seq,created_at,updated_at) VALUES(?,?,?,?,'active','system',?,?,?,'',0,?,?) ON CONFLICT(id) DO NOTHING`, sid, tenant, recipient, "From "+sender.Name, string(origin), scope.project, nullString(scope.userID), now, now).Error; err != nil {
			return err
		}
		return tx.Exec(computers.InitializeSessionDefaultSQL, sid, tenant).Error
	})
	if err != nil {
		return "", err
	}
	sess, err := s.GetSession(ctx, tenant, recipient, sid)
	if err != nil {
		return "", err
	}
	var saved botOrigin
	if json.Unmarshal(sess.Origin, &saved) != nil || saved.Platform != "agent-peer" || saved.SenderAgentID != sender.ID || saved.RecipientAgentID != recipient || saved.SpaceID != sender.SpaceID ||
		saved.BotMode != (scope.userID != "") || saved.UserID != scope.userID || saved.ProjectID != scope.projectID {
		return "", ErrConflict
	}
	if saved.BotMode {
		if err := s.validateBotScope(ctx, tenant, sess, saved); err != nil {
			return "", err
		}
	}
	return sid, nil
}

func (h *handler) resolveSpaceGroupMembers(ctx context.Context, tenant, spaceID string, rawMembers []string, bindings map[string]string) []string {
	if len(rawMembers) == 0 {
		return nil
	}
	needsLookup := false
	for _, m := range rawMembers {
		trimmed := strings.TrimSpace(m)
		if trimmed != "" && bindings[trimmed] == "" {
			needsLookup = true
			break
		}
	}
	if !needsLookup {
		return rawMembers
	}
	var rows []agentColumns
	if err := h.deps.Gorm.WithContext(ctx).Table("agents").
		Select(agentColumnsList).
		Where("tenant_id = ? AND space_id = ?", tenant, spaceID).
		Order("created_at ASC, id ASC").
		Scan(&rows).Error; err != nil {
		return rawMembers
	}
	var bots []Agent
	for _, r := range rows {
		a := r.agent()
		if strings.TrimSpace(a.Description) == "Bot group" {
			continue
		}
		if bindings != nil && bindings[a.ID] == "" {
			continue
		}
		bots = append(bots, a)
	}
	out := make([]string, len(rawMembers))
	for i, raw := range rawMembers {
		ref := strings.TrimSpace(raw)
		if ref == "" || (bindings != nil && bindings[ref] != "") {
			out[i] = ref
			continue
		}
		var exact, folded []string
		for _, b := range bots {
			if b.ID == ref || b.Slug == ref || b.Name == ref {
				exact = append(exact, b.ID)
			} else if strings.EqualFold(b.Slug, ref) || strings.EqualFold(b.Name, ref) {
				folded = append(folded, b.ID)
			}
		}
		if len(exact) == 1 {
			out[i] = exact[0]
		} else if len(exact) == 0 && len(folded) == 1 {
			out[i] = folded[0]
		} else {
			out[i] = ref
		}
	}
	return out
}

func (h *handler) listSpaceBots(ctx context.Context, tenant, spaceID, currentID string, includeGroups bool) (json.RawMessage, error) {
	var rows []agentColumns
	if err := h.deps.Gorm.WithContext(ctx).Table("agents").
		Select(agentColumnsList).
		Where("tenant_id = ? AND space_id = ?", tenant, spaceID).
		Order("created_at ASC, id ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		a := r.agent()
		if strings.TrimSpace(a.Description) == "Bot group" || strings.Contains(string(a.Config), `"botGroupMembers"`) {
			continue
		}
		entry := map[string]any{
			"id":          a.ID,
			"name":        a.Name,
			"slug":        a.Slug,
			"kind":        "bot",
			"description": a.Description,
			"spaceId":     a.SpaceID,
		}
		if currentID != "" && a.ID == currentID {
			entry["isSelf"] = true
		}
		out = append(out, entry)
	}
	if !includeGroups {
		return builtinJSON(out)
	}
	if groups, err := h.store.ListBotGroups(ctx, tenant, spaceID); err == nil {
		for _, g := range groups {
			out = append(out, map[string]any{
				"id":          g.ID,
				"name":        g.Name,
				"kind":        "group",
				"isGroup":     true,
				"description": g.Description,
				"spaceId":     g.SpaceID,
				"members":     g.Members,
			})
		}
	}
	return builtinJSON(out)
}
