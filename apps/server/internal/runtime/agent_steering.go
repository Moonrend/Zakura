// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
)

func steerOptionsCompatible(current, incoming json.RawMessage) bool {
	var have, want map[string]any
	if len(incoming) == 0 {
		return true
	}
	if json.Unmarshal(incoming, &want) != nil {
		return false
	}
	_ = json.Unmarshal(current, &have)
	for key, value := range want {
		if !reflect.DeepEqual(have[key], value) {
			return false
		}
	}
	return true
}

func (s *Service) injectSteers(ctx context.Context, req TurnRequest, run string, messages *[]chatMessage) (int, error) {
	pending, err := s.store.PendingQueue(ctx, req.Tenant, req.Agent, req.Session)
	if err != nil {
		return 0, err
	}
	selected := []QueueMessage{}
	for _, item := range pending {
		if item.Interrupt {
			break
		}
		if item.Mode != queueModeSteer {
			continue
		}
		if !steerOptionsCompatible(req.Options, item.Options) {
			break
		}
		selected = append(selected, item)
	}
	if len(selected) == 0 {
		return 0, nil
	}
	contexts := make([]string, len(selected))
	for i, item := range selected {
		contexts[i], err = s.invokeProjectHooks(ctx, req, run, projectHookInput{Event: "UserPromptSubmit", Prompt: item.Content}, false)
		if err != nil {
			return 0, err
		}
	}
	if err = s.store.consumeSteers(ctx, req.Tenant, req.Agent, req.Session, run, selected); err != nil {
		// An edit or deletion won the race. Re-read at the next boundary, without
		// attaching hook output for the obsolete message snapshot.
		if errors.Is(err, ErrConflict) {
			return 0, nil
		}
		return 0, err
	}
	for i, item := range selected {
		if contexts[i] != "" {
			*messages = append(*messages, chatMessage{Role: "user", Content: "[Configured hook context]\n" + contexts[i]})
		}
		var attachments any
		_ = json.Unmarshal(item.Attachments, &attachments)
		message := userChatMessage(item.Context.render(item.Content), parseChatAttachments(attachments))
		message.UserMessageID = item.ID
		*messages = append(*messages, message)
	}
	return len(selected), nil
}

// consumeSteers commits user history and queue removal together. Hooks run
// outside this transaction and are bound to the exact snapshots passed here.
func (s *Store) consumeSteers(ctx context.Context, tenant, agent, session, run string, selected []QueueMessage) error {
	if len(selected) == 0 {
		return nil
	}
	return s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(`UPDATE cloud_agent_sessions SET updated_at=updated_at WHERE id=? AND tenant_id=? AND agent_id=? AND active_run_id=?`, session, tenant, agent, run)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrConflict
		}
		var active int64
		if err := tx.Table("cloud_agent_runs").Where("id=? AND session_id=? AND status='running' AND cancel_requested=false", run, session).Count(&active).Error; err != nil {
			return err
		}
		if active != 1 {
			return ErrConflict
		}
		items, err := queueState(tx, session)
		if err != nil {
			return err
		}
		kept := make([]QueueMessage, 0, len(items))
		index := 0
		for _, item := range items {
			if index < len(selected) && (item.Interrupt || item.Mode == queueModeSteer) {
				if !reflect.DeepEqual(item, selected[index]) {
					return ErrConflict
				}
				index++
				continue
			}
			kept = append(kept, item)
		}
		if index != len(selected) {
			return ErrConflict
		}
		for _, item := range selected {
			payload := map[string]any{"messageId": item.ID, "content": item.Content, "attachments": json.RawMessage(validJSON(item.Attachments, "[]")), "options": json.RawMessage(validJSON(item.Options, "{}")), "steer": true}
			if item.Context != nil {
				payload["context"] = item.Context
			}
			if item.UserID != "" {
				payload["userId"], payload["userName"] = item.UserID, item.UserName
			}
			if _, err := s.appendEventTx(ctx, tx, session, "user_message", &run, payload); err != nil {
				return err
			}
		}
		_, err = s.appendEventTx(ctx, tx, session, "queue_update", nil, map[string]any{"items": kept})
		return err
	})
}

// injectGroupUpdates streams new group chat messages from humans or fellow bots
// directly into an active group member turn so the bot perceives and reacts to
// others' messages while thinking, calling tools, or speaking multi-bubble replies.
func (s *Service) injectGroupUpdates(ctx context.Context, req TurnRequest, runID, groupID string, messages *[]chatMessage) (int, error) {
	if groupID == "" {
		return 0, nil
	}
	group, err := s.store.GetBotGroup(ctx, req.Tenant, groupID)
	if err != nil {
		return 0, nil
	}
	_, lastSeen, _, err := s.store.ensureGroupMemberCursor(ctx, req.Tenant, group, req.Agent)
	if err != nil || group.LastSeq <= lastSeen {
		return 0, nil
	}
	unseen, _, err := s.store.ListGroupEvents(ctx, req.Tenant, groupID, lastSeen, 0, 100)
	if err != nil || len(unseen) == 0 {
		return 0, nil
	}
	var lines []string
	var collectedAtts []any
	latestSeq := lastSeen
	for _, ev := range unseen {
		if ev.Seq > latestSeq {
			latestSeq = ev.Seq
		}
		if (ev.Type != "user_message" && ev.Type != "bot_message") || (ev.SenderKind == "bot" && ev.SenderID == req.Agent) {
			continue
		}
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		content := strings.TrimSpace(gwStr(p["content"]))
		if atts, ok := p["attachments"].([]any); ok && len(atts) > 0 {
			collectedAtts = append(collectedAtts, atts...)
			if content == "" {
				content = "[发送了附件]"
			}
		}
		if content == "" {
			continue
		}
		msgID := ""
		if ev.MessageID != nil {
			msgID = *ev.MessageID
		}
		roleTag := "用户"
		if ev.SenderKind == "bot" {
			roleTag = "同群 Bot"
		}
		lines = append(lines, fmt.Sprintf("- [#%d %s (%s) | msgId:%s]: %s", ev.Seq, ev.SenderName, roleTag, msgID, content))
	}

	_ = s.store.deps.Gorm.WithContext(ctx).Exec(
		`UPDATE bot_group_member_cursors SET last_seen_seq = CASE WHEN last_seen_seq < ? THEN ? ELSE last_seen_seq END, updated_at = ? WHERE tenant_id = ? AND group_id = ? AND agent_id = ?`,
		latestSeq, latestSeq, runtimeTimeString(s.store.now()), req.Tenant, groupID, req.Agent,
	).Error

	if len(lines) == 0 {
		return 0, nil
	}

	livePrompt := "[群聊实时动态 — 在你思考/发言期间群内刚收到以下新消息]\n" +
		strings.Join(lines, "\n") +
		"\n（请结合最新消息自然调整：若其他成员已完整回答或话题已解决，直接调用 chat_skip 结束避免重复刷屏；若需回应插话、修正结论或继续补充，请调用 chat_reply 自然接话。）"

	var rawAtts json.RawMessage
	if len(collectedAtts) > 0 {
		rawAtts, _ = json.Marshal(collectedAtts)
	}
	steerID := fmt.Sprintf("grplive:%s:%d", runID, latestSeq)
	if _, err := s.store.AppendEvent(ctx, req.Tenant, req.Agent, req.Session, "user_message", &runID, map[string]any{
		"messageId":   steerID,
		"content":     livePrompt,
		"attachments": json.RawMessage(validJSON(rawAtts, "[]")),
		"steer":       true,
	}); err != nil {
		return 0, err
	}
	var parsedAtts any
	_ = json.Unmarshal(rawAtts, &parsedAtts)
	msg := userChatMessage(livePrompt, parseChatAttachments(parsedAtts))
	msg.UserMessageID = steerID
	*messages = append(*messages, msg)
	return len(lines), nil
}
