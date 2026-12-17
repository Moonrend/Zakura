// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"
)

type botOrigin struct {
	ParentAgent   string `json:"parentAgentId,omitempty"`
	ParentSession string `json:"parentSessionId,omitempty"`
	ParentRun     string `json:"parentRunId,omitempty"`
	SenderAgentID string `json:"senderAgentId,omitempty"`
	Platform      string `json:"platform"`
	BindingID     string `json:"bindingId"`
	UserID        string `json:"userId"`
}

func botOriginTx(tx *gorm.DB, session string) (botOrigin, error) {
	var row struct {
		Origin string `gorm:"column:origin_json"`
	}
	err := tx.Table("cloud_agent_sessions").Select("origin_json").Where("id=?", session).Take(&row).Error
	var origin botOrigin
	_ = json.Unmarshal([]byte(row.Origin), &origin)
	return origin, err
}

func (s *Store) persistBotUserTx(ctx context.Context, tx *gorm.DB, tenant, agent, session, messageID, content string, attachments json.RawMessage) error {
	origin, err := botOriginTx(tx, session)
	if err != nil || origin.Platform != "zakurabot" {
		return err
	}
	var count int64
	if err := tx.Table("zakurabot_messages").Where("tenant_id=? AND device_id=? AND binding_id=? AND agent_id=? AND client_message_id=?", tenant, origin.UserID, origin.BindingID, agent, messageID).Count(&count).Error; err != nil || count > 0 {
		return err
	}
	frame := map[string]any{"type": "message", "message": map[string]any{"id": messageID, "clientMessageId": messageID, "agentId": agent, "role": "user", "kind": "text", "text": content, "attachments": botPublicAttachments(s.deps.PublicURL, agent, attachments), "createdAt": s.now().UnixMilli()}}
	return s.insertBotFrame(ctx, tx, s.id(), tenant, origin.UserID, origin.BindingID, agent, messageID, frame)
}

func (s *Store) persistBotFailureTx(ctx context.Context, tx *gorm.DB, tenant, agent, session, runID string) error {
	origin, err := botOriginTx(tx, session)
	if err != nil || origin.Platform != "zakurabot" {
		return err
	}
	var start struct {
		Payload string `gorm:"column:payload_json"`
	}
	if err := tx.Table("cloud_agent_events").Select("payload_json").Where("session_id=? AND run_id=? AND type='run_start'", session, runID).Take(&start).Error; err != nil {
		return err
	}
	var payload struct {
		ReplyTo string `json:"replyToMessageId"`
	}
	if err := json.Unmarshal([]byte(start.Payload), &payload); err != nil {
		return err
	}
	frame := map[string]any{"type": "error", "agentId": agent, "turnEnded": payload.ReplyTo != "", "message": "Could not finish this reply. Try again."}
	if payload.ReplyTo != "" {
		frame["clientMessageId"] = payload.ReplyTo
	}
	return s.insertBotFrame(ctx, tx, s.id(), tenant, origin.UserID, origin.BindingID, agent, "", frame)
}

func (s *Store) publishBotMessage(ctx context.Context, tenant, agent, session, runID, messageID, content, toolCallID, sourceMessageID, author string, attachments []botReplyFile) error {
	sess, err := s.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return err
	}
	var origin struct {
		Platform  string `json:"platform"`
		BindingID string `json:"bindingId"`
		UserID    string `json:"userId"`
	}
	_ = json.Unmarshal(sess.Origin, &origin)
	if origin.Platform != "zakurabot" || origin.BindingID == "" || origin.UserID == "" {
		return errors.New("this session has no bot conversation")
	}
	var allowed int64
	if err := s.deps.Gorm.WithContext(ctx).Table("agent_channel_bindings").Where("id=? AND tenant_id=? AND agent_id=? AND platform='zakurabot'", origin.BindingID, tenant, agent).Count(&allowed).Error; err != nil {
		return err
	}
	if allowed != 1 {
		return errors.New("bot connection is unavailable")
	}
	bot, err := s.GetAgent(ctx, tenant, author)
	if err != nil {
		return err
	}
	return s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Use the same lock order as run admission: session, then delivery scope.
		if err := tx.Exec("UPDATE cloud_agent_sessions SET updated_at=updated_at WHERE id=?", session).Error; err != nil {
			return err
		}
		id := "zbo:" + session + ":" + messageID
		var count int64
		if err := tx.Table("zakurabot_messages").Where("id=?", id).Count(&count).Error; err != nil || count > 0 {
			return err
		}
		files, err := s.replyFiles(tx, tenant, origin.UserID, origin.BindingID, agent, attachments)
		if err != nil {
			return err
		}
		payload := map[string]any{"attachments": files, "messageId": messageID, "content": content, "platform": "zakurabot", "botName": bot.Name, "senderAgentId": author}
		if toolCallID != "" {
			payload["toolCallId"] = toolCallID
		}
		if sourceMessageID != "" {
			payload["sourceMessageId"] = sourceMessageID
		}
		ev, err := s.appendEventTx(ctx, tx, session, "bot_message", &runID, payload)
		if err != nil {
			return err
		}
		frame := map[string]any{"type": "chat_reply", "agentId": agent, "messageId": messageID, "createdAt": ev.CreatedAt.UnixMilli(), "payload": map[string]any{"attachments": botPublicAttachments(s.deps.PublicURL, agent, files), "text": content, "format": "markdown", "senderAgentId": author}}
		return s.insertBotFrame(ctx, tx, id, tenant, origin.UserID, origin.BindingID, agent, "", frame)
	})
}

func (s *Store) insertBotFrame(ctx context.Context, tx *gorm.DB, id, tenant, user, binding, agent, clientID string, frame map[string]any) error {
	if err := tx.Exec("UPDATE agent_channel_bindings SET updated_at=updated_at WHERE id=? AND tenant_id=?", binding, tenant).Error; err != nil {
		return err
	}
	var seq int64
	if err := tx.Table("zakurabot_messages").Select("COALESCE(MAX(seq),0)+1").Where("tenant_id=? AND device_id=? AND binding_id=? AND agent_id=?", tenant, user, binding, agent).Scan(&seq).Error; err != nil {
		return err
	}
	frame["seq"] = seq
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return tx.Table("zakurabot_messages").Create(map[string]any{"id": id, "seq": seq, "tenant_id": tenant, "device_id": user, "binding_id": binding, "agent_id": agent, "client_message_id": nullString(clientID), "frame_json": string(raw), "created_at": runtimeTimeString(s.now())}).Error
}

func (h *handler) runChatReply(ctx context.Context, tenant, agent, session, callID string, args json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Text        string         `json:"text"`
		Attachments []botReplyFile `json:"attachments"`
	}
	if json.Unmarshal(args, &input) != nil || (strings.TrimSpace(input.Text) == "" && len(input.Attachments) == 0) || len(input.Attachments) > 10 || len(input.Text) > 256<<10 {
		return nil, errors.New("provide text or up to 10 attachments")
	}
	runID, _ := ctx.Value(computerRunKey{}).(string)
	if callID == "" || runID == "" {
		return nil, errors.New("chat_reply requires an active run")
	}
	if _, err := h.store.GetRun(ctx, tenant, agent, session, runID); err != nil {
		return nil, err
	}
	messageID := "bot:" + runID + ":" + callID
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return nil, err
	}
	var origin botOrigin
	if err = json.Unmarshal(sess.Origin, &origin); err != nil {
		return nil, err
	}
	if origin.Platform == "agent-peer" && strings.HasPrefix(session, "peer-") {
		if len(input.Attachments) > 0 {
			return nil, errors.New("peer replies support text only")
		}
		sender, err := h.store.GetAgent(ctx, tenant, agent)
		if err != nil {
			return nil, err
		}
		recipient, err := h.store.GetAgent(ctx, tenant, origin.SenderAgentID)
		if err != nil || sender.SpaceID == "" || recipient.SpaceID != sender.SpaceID {
			return nil, ErrNotFound
		}
		sid, err := h.store.peerInbox(ctx, tenant, sender, recipient.ID)
		if err != nil {
			return nil, err
		}
		_, _, err = h.service.Start(ctx, TurnRequest{Tenant: tenant, Agent: recipient.ID, Session: sid, Content: input.Text, MessageID: messageID, Context: &MessageContext{Prefix: "Reply from peer agent " + sender.Name + " (" + sender.ID + ")."}, QueueOnConflict: true, FollowUpMode: queueModeQueue, Options: json.RawMessage(`{"disabledTools":["space_bots","chat_reply"]}`)})
		if err != nil {
			return nil, err
		}
	} else {
		author := agent
		if origin.Platform == "group-member" && sess.Kind == "delegate" {
			memberAgent, err := h.store.GetAgent(ctx, tenant, agent)
			if err != nil || memberAgent.SpaceID == "" {
				return nil, ErrNotFound
			}
			parentAgent, err := h.store.GetAgent(ctx, tenant, origin.ParentAgent)
			if err != nil || parentAgent.SpaceID != memberAgent.SpaceID {
				return nil, ErrNotFound
			}
			parent, err := h.store.GetSession(ctx, tenant, origin.ParentAgent, origin.ParentSession)
			if err != nil || parent.ActiveRunID == nil || *parent.ActiveRunID != origin.ParentRun {
				return nil, ErrConflict
			}
			// Match the server-recorded delegation before delivering into its room.
			var records []string
			if err = h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").Where("session_id=? AND type='tool_call_delegate'", parent.ID).Pluck("payload_json", &records).Error; err != nil {
				return nil, err
			}
			linked := false
			for _, raw := range records {
				var link struct{ ChildSessionID, ChildAgentID string }
				if json.Unmarshal([]byte(raw), &link) == nil && link.ChildSessionID == session && link.ChildAgentID == agent {
					linked = true
					break
				}
			}
			if !linked {
				return nil, ErrNotFound
			}
			agent, session, runID = origin.ParentAgent, origin.ParentSession, origin.ParentRun
		}
		if err := h.store.publishBotMessage(ctx, tenant, agent, session, runID, messageID, input.Text, callID, "", author, input.Attachments); err != nil {
			return nil, err
		}
	}
	return builtinJSON(map[string]any{"messageId": messageID, "sent": true})
}

// Legacy automatic final answers and delegated results remain in the system session.
func visibleBotDeliveries(db *gorm.DB) *gorm.DB {
	return db.Where("(id NOT LIKE 'zbo:%:bot:%' OR id LIKE 'zbo:%:bot:%:%') AND id NOT LIKE 'zbo:%:member:%'")
}
