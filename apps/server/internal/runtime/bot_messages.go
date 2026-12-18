// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type botOrigin struct {
	ParentAgent   string `json:"parentAgentId,omitempty"`
	ParentSession string `json:"parentSessionId,omitempty"`
	ParentRun     string `json:"parentRunId,omitempty"`
	SenderAgentID string `json:"senderAgentId,omitempty"`
	GroupID       string `json:"groupId,omitempty"`
	GroupName     string `json:"groupName,omitempty"`
	SpaceID       string `json:"spaceId,omitempty"`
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

type chatReplyInput struct {
	Text              string         `json:"text"`
	ReplyToMessageID  string         `json:"replyToMessageId"`
	AcknowledgeLatest bool           `json:"acknowledgeLatest"`
	Attachments       []botReplyFile `json:"attachments"`
}

func (h *handler) runChatReply(ctx context.Context, tenant, agent, session, callID string, args json.RawMessage) (json.RawMessage, error) {
	var input chatReplyInput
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
	if origin.Platform == "zakurabot-group" && origin.GroupID != "" {
		return h.runGroupChatReply(ctx, tenant, agent, session, runID, callID, messageID, origin.GroupID, input)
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

func (h *handler) runGroupChatReply(ctx context.Context, tenant, agentID, sessionID, runID, callID, messageID, groupID string, input chatReplyInput) (json.RawMessage, error) {
	group, err := h.store.GetBotGroup(ctx, tenant, groupID)
	if err != nil {
		return nil, err
	}
	isMember := false
	for _, m := range group.Members {
		if m.ID == agentID {
			isMember = true
			break
		}
	}
	if !isMember {
		return nil, errors.New("bot is no longer a member of this group")
	}
	bot, err := h.store.GetAgent(ctx, tenant, agentID)
	if err != nil {
		return nil, err
	}

	// Pre-commit live inbox check: if other humans or bots spoke while we were
	// generating this reply, surface those messages immediately before committing
	// so we can avoid duplicate answers or respond naturally to interruptions.
	_, lastSeen, _, err := h.store.ensureGroupMemberCursor(ctx, tenant, group, agentID)
	if err != nil {
		return nil, err
	}
	if !input.AcknowledgeLatest && group.LastSeq > lastSeen {
		unseen, _, listErr := h.store.ListGroupEvents(ctx, tenant, groupID, lastSeen, 0, 50)
		if listErr == nil {
			var arrived []map[string]any
			var latestSeq int64
			for _, ev := range unseen {
				if ev.Seq > latestSeq {
					latestSeq = ev.Seq
				}
				if (ev.Type != "user_message" && ev.Type != "bot_message") || (ev.SenderKind == "bot" && ev.SenderID == agentID) {
					continue
				}
				var p map[string]any
				_ = json.Unmarshal(ev.Payload, &p)
				msgID := gwStr(p["messageId"])
				if msgID == "" && ev.MessageID != nil {
					msgID = *ev.MessageID
				}
				arrived = append(arrived, map[string]any{
					"seq":        ev.Seq,
					"messageId":  msgID,
					"senderKind": ev.SenderKind,
					"senderId":   ev.SenderID,
					"senderName": ev.SenderName,
					"text":       gwStr(p["content"]),
				})
			}
			if len(arrived) > 0 && groupCoordinator.claimDefer(runID) {
				h.advanceMemberSeenSeq(ctx, tenant, groupID, agentID, latestSeq)
				batchText, _, _, _, _ := h.formatGroupEventsBatch(agentID, unseen)
				if batchText != "" {
					_, _ = h.store.AppendEvent(ctx, tenant, agentID, sessionID, "user_message", &runID, map[string]any{
						"messageId": fmt.Sprintf("grpsteer:%s:%d", runID, latestSeq),
						"content":   "[群聊实时插播消息]\n" + batchText,
						"steer":     true,
					})
				}
				return builtinJSON(map[string]any{
					"sent":        false,
					"status":      "new_messages_arrived",
					"latestSeq":   latestSeq,
					"newMessages": arrived,
					"instruction": "在你生成这条回复期间，群里刚出现了上述新消息。若他人已完整回答或无需再说，请调用 chat_skip 结束；若仍需补充、修正或回应新消息，请调整内容后再次调用 chat_reply（可传 acknowledgeLatest:true）。",
				})
			}
		}
	}

	files, err := h.store.resolveGroupReplyFiles(ctx, tenant, groupID, agentID, input.Attachments)
	if err != nil {
		return nil, err
	}
	replyToID := strings.TrimSpace(input.ReplyToMessageID)
	payload := map[string]any{
		"messageId":     messageID,
		"content":       input.Text,
		"attachments":   files,
		"platform":      "zakurabot-group",
		"groupId":       groupID,
		"botName":       bot.Name,
		"senderAgentId": bot.ID,
		"toolCallId":    callID,
		"runId":         runID,
	}
	if bot.AvatarColor != nil {
		payload["avatarColor"] = *bot.AvatarColor
	}
	if bot.AvatarShape != nil {
		payload["avatarShape"] = *bot.AvatarShape
	}
	if bot.AvatarURL != nil {
		payload["avatarUrl"] = *bot.AvatarURL
	}
	if replyToID != "" {
		payload["replyToMessageId"] = replyToID
		if quote := h.lookupGroupMessageQuote(ctx, tenant, groupID, replyToID); quote != nil {
			payload["replyTo"] = quote
		}
	}

	_, err = h.store.AppendEvent(ctx, tenant, agentID, sessionID, "bot_message", &runID, payload)
	if err != nil {
		return nil, err
	}
	groupEv, err := h.store.appendGroupEvent(ctx, tenant, groupID, "bot_message", "bot", bot.ID, bot.Name, messageID, replyToID, payload)
	if err != nil {
		return nil, err
	}

	nowStr := runtimeTimeString(h.store.now())
	_ = h.deps.Gorm.WithContext(ctx).Exec(
		`UPDATE bot_group_member_cursors SET last_seen_seq = CASE WHEN last_seen_seq < ? THEN ? ELSE last_seen_seq END, last_spoken_seq = ?, consecutive_speaks = consecutive_speaks + 1, updated_at = ? WHERE tenant_id = ? AND group_id = ? AND agent_id = ?`,
		groupEv.Seq, groupEv.Seq, groupEv.Seq, nowStr, tenant, groupID, agentID,
	).Error
	_ = h.deps.Gorm.WithContext(ctx).Table("bot_group_member_cursors").
		Where("tenant_id = ? AND group_id = ? AND agent_id <> ?", tenant, groupID, agentID).
		Updates(map[string]any{"consecutive_speaks": 0, "updated_at": nowStr}).Error

	actor, _ := httpx.PrincipalFrom(ctx)
	if actor.TenantID == "" {
		actor.TenantID = tenant
	}
	depth := groupCoordinator.runDepth(runID) + 1
	go h.dispatchGroupEvent(actor, group, groupEv, depth)

	return builtinJSON(map[string]any{"messageId": messageID, "seq": groupEv.Seq, "sent": true})
}

func (h *handler) runChatReact(ctx context.Context, tenant, agent, session string, args json.RawMessage) (json.RawMessage, error) {
	var input struct {
		MessageID string `json:"messageId"`
		Emoji     string `json:"emoji"`
	}
	if json.Unmarshal(args, &input) != nil || strings.TrimSpace(input.MessageID) == "" || !validEmoji(input.Emoji) {
		return nil, errors.New("provide messageId and a valid emoji")
	}
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return nil, err
	}
	bot, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	var origin botOrigin
	_ = json.Unmarshal(sess.Origin, &origin)
	if origin.Platform == "zakurabot-group" && origin.GroupID != "" {
		reaction, err := h.addOrRemoveGroupReaction(ctx, tenant, origin.GroupID, strings.TrimSpace(input.MessageID), "bot", bot.ID, bot.Name, strings.TrimSpace(input.Emoji), false)
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"reacted": true, "reaction": reaction})
	}
	if origin.Platform == "zakurabot" && origin.BindingID != "" && origin.UserID != "" {
		now := h.store.now()
		id := h.store.id()
		err := h.deps.Gorm.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "device_id"}, {Name: "binding_id"}, {Name: "agent_id"}, {Name: "message_id"}, {Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"emoji", "created_at"}),
		}).Table("message_reactions").Create(map[string]any{
			"id":         id,
			"tenant_id":  tenant,
			"device_id":  origin.UserID,
			"binding_id": origin.BindingID,
			"agent_id":   agent,
			"message_id": strings.TrimSpace(input.MessageID),
			"user_id":    "bot:" + bot.ID,
			"emoji":      strings.TrimSpace(input.Emoji),
			"created_at": runtimeTimeString(now),
		}).Error
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"reacted": true, "messageId": strings.TrimSpace(input.MessageID), "emoji": strings.TrimSpace(input.Emoji)})
	}
	return nil, errors.New("chat_react is only available in Bot conversations")
}

func (h *handler) runChatSkip(ctx context.Context, tenant, agent, session string, args json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(args, &input)
	runID, _ := ctx.Value(computerRunKey{}).(string)
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err == nil {
		var origin botOrigin
		if json.Unmarshal(sess.Origin, &origin) == nil && origin.Platform == "zakurabot-group" && origin.GroupID != "" {
			if grp, grpErr := h.store.GetBotGroup(ctx, tenant, origin.GroupID); grpErr == nil {
				h.advanceMemberSeenSeq(ctx, tenant, grp.ID, agent, grp.LastSeq)
			}
		}
	}
	if runID != "" {
		_, _ = h.store.AppendEvent(ctx, tenant, agent, session, "run_log", &runID, map[string]any{
			"level":   "info",
			"message": "Chose silence",
			"data":    map[string]any{"reason": strings.TrimSpace(input.Reason)},
		})
	}
	return builtinJSON(map[string]any{"skipped": true})
}
