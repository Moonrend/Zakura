// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

// Only the stored calling session supplies the scope. Tool arguments, message
// text, model options and the target bot cannot select a user or project.
func (s *Store) peerScopeFor(ctx context.Context, tenant string, sess Session, origin botOrigin) (peerScope, error) {
	var scope peerScope
	if origin.BotMode {
		actor, ok := httpx.PrincipalFrom(ctx)
		if !ok || actor.APIKey || actor.TenantID != tenant || actor.UserID == "" || actor.UserID != origin.UserID {
			return scope, ErrNotFound
		}
		if err := s.validateBotScope(ctx, tenant, sess, origin); err != nil {
			return scope, err
		}
		scope = peerScope{userID: origin.UserID, projectID: origin.ProjectID, project: sess.Project}
	}
	if origin.Platform == "agent-peer" || strings.HasPrefix(sess.ID, "peer-") {
		if origin.Platform != "agent-peer" || origin.SenderAgentID == "" || origin.RecipientAgentID != sess.AgentID ||
			sess.ID != scope.inboxID(tenant, origin.SpaceID, origin.SenderAgentID, sess.AgentID) {
			return peerScope{}, ErrNotFound
		}
	}
	return scope, nil
}

// Queue entries may outlive a bot or a workspace move. Re-authorize both
// participants and verify provenance against the committed sender transcript.
func (s *Store) validatePeerAdmission(ctx context.Context, req TurnRequest, sess Session, origin botOrigin) error {
	scope, err := s.peerScopeFor(ctx, req.Tenant, sess, origin)
	if err != nil {
		return err
	}
	meta, ok := extractPeerMetaFromOptions(req.Options)
	if !ok || !req.fromBotQueue || meta.MessageID == "" || meta.MessageID != req.MessageID || meta.ThreadID == "" ||
		meta.PeerHop < 1 || meta.PeerHop > maxPeerAutonomousHops || meta.Conclude ||
		meta.SenderAgentID != origin.SenderAgentID || meta.RecipientAgentID != sess.AgentID || meta.OriginUserID != scope.userID {
		return ErrNotFound
	}
	sender, err := s.GetAgent(ctx, req.Tenant, origin.SenderAgentID)
	if err != nil || sender.SpaceID != origin.SpaceID || sender.ID == sess.AgentID {
		return ErrNotFound
	}
	outbox := scope.inboxID(req.Tenant, origin.SpaceID, sess.AgentID, sender.ID)
	prior, _, err := readPeerMessage(s.deps.Gorm.WithContext(ctx), outbox, "bot_message", meta.MessageID)
	original, ok := extractPeerMetaFromOptions(prior.Options)
	if err != nil || !ok || original != meta || prior.Content != req.Content || !maps.Equal(disabledToolSet(prior.Options), disabledToolSet(req.Options)) {
		return ErrNotFound
	}
	return nil
}

func (scope peerScope) waitKey(tenant, space string) string {
	key, _ := json.Marshal([]string{tenant, space, scope.userID, scope.projectID})
	return string(key)
}

type peerMessage struct {
	MessageID        string          `json:"messageId"`
	Content          string          `json:"content"`
	SenderAgentID    string          `json:"senderAgentId"`
	RecipientAgentID string          `json:"recipientAgentId"`
	Options          json.RawMessage `json:"options"`
}

// Look up a specific message, never an unrelated latest outbound excerpt.
func readPeerMessage(db *gorm.DB, sessionID, kind, messageID string) (peerMessage, string, error) {
	field := "payload_json->>'$.messageId'"
	if db.Dialector.Name() == "postgres" {
		field = "payload_json::jsonb->>'messageId'"
	}
	var row struct {
		Payload string `gorm:"column:payload_json"`
		RunID   string `gorm:"column:run_id"`
	}
	var msg peerMessage
	err := db.Table("cloud_agent_events").Select("payload_json,run_id").Where("session_id=? AND type=? AND "+field+"=?", sessionID, kind, messageID).Take(&row).Error
	if err != nil {
		return msg, "", err
	}
	err = json.Unmarshal([]byte(row.Payload), &msg)
	return msg, row.RunID, err
}

type peerDelivery struct {
	tenant                      string
	sender, recipient           Agent
	ownerSession, targetSession string
	sourceSession, runID        string
	text                        string
	meta                        peerTurnMeta
	context                     *MessageContext
	wake                        bool
	settled                     bool // only a plain-text reply synthesized at run completion
}

// The sender transcript is the durable receipt. Lock both inboxes in the same
// order for A->B and B->A, then append the outbound and either a passive
// inbound or a queue item in ONE transaction. A crash cannot leave a receipt
// with nothing to deliver. The normal session queue owns execution/recovery.
func (s *Store) recordPeerDelivery(ctx context.Context, d peerDelivery) (bool, error) {
	duplicate := false
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if d.wake {
			if err := s.guardAgentWorkspaceTx(tx, d.tenant, d.recipient.ID); err != nil {
				return err
			}
		}
		ids := []string{d.ownerSession, d.targetSession}
		if d.sourceSession != d.ownerSession {
			ids = append(ids, d.sourceSession)
		}
		sort.Strings(ids)
		for _, id := range ids {
			res := tx.Exec(`UPDATE cloud_agent_sessions SET updated_at=updated_at WHERE tenant_id=? AND id=?`, d.tenant, id)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrNotFound
			}
		}
		// Cancellation or replacement may race the initial sender check.
		status := "running"
		if d.settled {
			status = "completed"
		}
		var valid int64
		if err := tx.Table("cloud_agent_runs").Where("id=? AND session_id=? AND status=? AND cancel_requested=?", d.runID, d.sourceSession, status, false).Count(&valid).Error; err != nil {
			return err
		}
		if valid != 1 {
			return ErrConflict
		}
		// For a main/worker/group turn the receipt is a reference only, not a
		// copy of private message text in the user-facing transcript.
		kind := "peer_sent"
		if d.sourceSession == d.ownerSession {
			kind = "bot_message"
		}
		prev, _, err := readPeerMessage(tx, d.sourceSession, kind, d.meta.MessageID)
		if err == nil {
			if prev.RecipientAgentID != d.recipient.ID {
				return ErrConflict
			}
			if d.sourceSession != d.ownerSession {
				prev, _, err = readPeerMessage(tx, d.ownerSession, "bot_message", d.meta.MessageID)
				if err != nil {
					return err
				}
			}
			old, ok := extractPeerMetaFromOptions(prev.Options)
			if !ok || prev.Content != d.text || old.ReplyToMessageID != d.meta.ReplyToMessageID || old.Conclude != d.meta.Conclude {
				return ErrConflict
			}
			duplicate = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if strings.HasPrefix(d.sourceSession, "peer-") {
			// Only one outbound action per inbound peer turn. A depth cap
			// alone would still let each hop fan out exponentially.
			var count int64
			if err := tx.Table("cloud_agent_events").Where("session_id=? AND run_id=? AND type IN ('bot_message','peer_sent')", d.sourceSession, d.runID).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return errors.New("this peer turn has already sent its reply")
			}
		}
		var run *string
		if d.sourceSession == d.ownerSession {
			run = &d.runID
		} else {
			receipt := map[string]any{"messageId": d.meta.MessageID, "recipientAgentId": d.recipient.ID, "peerSessionId": d.ownerSession}
			if _, err := s.appendEventTx(ctx, tx, d.sourceSession, "peer_sent", &d.runID, receipt); err != nil {
				return err
			}
		}
		options := marshalPeerOptions(ctx, d.meta)
		payload := map[string]any{
			"messageId": d.meta.MessageID, "content": d.text, "options": options,
			"senderAgentId": d.sender.ID, "senderName": d.sender.Name, "botName": d.sender.Name,
			"recipientAgentId": d.recipient.ID, "recipientName": d.recipient.Name,
			"platform": "agent-peer", "peerDirection": "outbound",
		}
		if _, err := s.appendEventTx(ctx, tx, d.ownerSession, "bot_message", run, payload); err != nil {
			return err
		}
		if !d.wake {
			delete(payload, "botName")
			payload["peerDirection"], payload["context"], payload["attachments"] = "inbound", d.context, []any{}
			_, err := s.appendEventTx(ctx, tx, d.targetSession, "agent_message", nil, payload)
			return err
		}
		items, err := queueState(tx, d.targetSession)
		if err != nil {
			return err
		}
		msg, err := normalizeQueueMessage(QueueMessage{
			ID: d.meta.MessageID, Content: d.text, Context: d.context, Options: options,
			Mode: queueModeQueue, UserID: d.meta.OriginUserID, UserName: d.meta.OriginUserName,
		}, d.meta.MessageID, runtimeTimeString(s.now()))
		if err != nil {
			return err
		}
		_, err = s.appendEventTx(ctx, tx, d.targetSession, "queue_update", nil, map[string]any{"items": append(items, msg)})
		return err
	})
	return duplicate, err
}
