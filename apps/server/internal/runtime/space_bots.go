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
	"gorm.io/gorm"
)

func (h *handler) runSpaceBots(ctx context.Context, tenant, id, session string, raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Action, Target, Name, Message, Instructions string
		Members                                     []string
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, err
	}
	actor, ok := httpx.PrincipalFrom(ctx)
	if !ok || actor.APIKey || actor.TenantID != tenant || actor.UserID == "" || session == "" {
		return nil, errors.New("space_bots requires a signed-in chat")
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
	if err := httpx.AuthorizeResource(ctx, h.deps, actor, source.SpaceID, id); err != nil {
		return nil, err
	}
	roster, bindings, err := h.zakuraSpaceRoster(ctx, actor, source.SpaceID)
	if err != nil {
		return nil, err
	}
	switch input.Action {
	case "list":
		return builtinJSON(roster)
	case "send":
		if bindings[input.Target] == "" || input.Target == id {
			return nil, errors.New("select another bot in this Space")
		}
		targetAgent, err := h.store.GetAgent(ctx, tenant, input.Target)
		if err != nil || targetAgent.SpaceID != source.SpaceID {
			return nil, errors.New("select another bot in this Space")
		}
		text := strings.TrimSpace(input.Message)
		if text == "" || len([]rune(text)) > 4000 {
			return nil, errors.New("provide 1–4000 characters")
		}
		sid, err := h.store.peerInbox(ctx, tenant, source, input.Target)
		if err != nil {
			return nil, err
		}
		run, queued, err := h.service.Start(ctx, TurnRequest{Tenant: tenant, Agent: input.Target, Session: sid, Content: text, Context: &MessageContext{Prefix: "Message from peer agent " + source.Name + " (" + source.ID + ")."}, MessageID: h.store.id(), QueueOnConflict: true, FollowUpMode: queueModeQueue, Options: json.RawMessage(`{"disabledTools":["space_bots"]}`)})
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"sessionId": sid, "runId": run.ID, "queued": queued != nil})
	case "create", "group", "rename":
		var allowed int
		err = h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT 1 FROM tenant_memberships WHERE tenant_id=? AND user_id=? AND status='active' AND role IN ('admin','owner')`), tenant, actor.UserID).Scan(&allowed)
		if err != nil || actor.AgentID != "" {
			return nil, errors.New("bot management requires a Space administrator")
		}
		name := strings.TrimSpace(input.Name)
		if name == "" || len([]rune(name)) > 100 {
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
			grp, err := h.createDecentralizedBotGroup(ctx, tenant, source.SpaceID, actor.UserID, name, input.Instructions, input.Members, bindings)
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
	if actor.APIKey || actor.AgentID != "" || (actor.Role != "owner" && actor.Role != "admin") {
		httpx.Error(w, 403, "administrator required")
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
	key, _ := json.Marshal([]string{tenant, sender.SpaceID, sender.ID, recipient})
	sid := fmt.Sprintf("peer-%x", sha256.Sum256(key))
	origin, _ := json.Marshal(map[string]string{"platform": "agent-peer", "senderAgentId": sender.ID, "recipientAgentId": recipient, "spaceId": sender.SpaceID})
	now := runtimeTimeString(s.now())
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO cloud_agent_sessions(id,tenant_id,agent_id,title,status,kind,origin_json,draft_text,last_seq,created_at,updated_at) VALUES(?,?,?,?,'active','system',?,'',0,?,?) ON CONFLICT(id) DO NOTHING`, sid, tenant, recipient, "From "+sender.Name, string(origin), now, now).Error; err != nil {
			return err
		}
		return tx.Exec(computers.InitializeSessionDefaultSQL, sid, tenant).Error
	})
	return sid, err
}
