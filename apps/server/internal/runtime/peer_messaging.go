// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

const (
	// maxPeerAutonomousHops bounds consecutive unprompted bot-to-bot background
	// hops within a single chain so bots can hold rich multi-round discussions
	// without ever risking an unbounded token-burning ping-pong loop. Any turn
	// initiated from a non-peer session (Group, DM, Chat, Routine) starts a
	// fresh chain at hop 1.
	maxPeerAutonomousHops = 12

	defaultPeerWaitTimeout = 120 * time.Second
	maxPeerWaitTimeout     = 240 * time.Second
)

type peerTurnMeta struct {
	PeerHop         int    `json:"peerHop,omitempty"`
	OriginGroupID   string `json:"originGroupId,omitempty"`
	OriginGroupName string `json:"originGroupName,omitempty"`
	OriginUserID    string `json:"originUserId,omitempty"`
	OriginUserName  string `json:"originUserName,omitempty"`
	Conclude        bool   `json:"conclude,omitempty"`
	SyncWaiterID    string `json:"syncWaiterId,omitempty"`
}

type peerWaitOutcome struct {
	Replied   bool
	Skipped   bool
	Failed    bool
	Reply     string
	Reason    string
	MessageID string
	ErrText   string
}

type peerReplyWaiter struct {
	id            string
	tenant        string
	callerAgentID string
	targetAgentID string
	done          chan struct{}
	once          sync.Once
	mu            sync.Mutex
	outcome       peerWaitOutcome
}

func (w *peerReplyWaiter) resolve(out peerWaitOutcome) bool {
	resolved := false
	w.once.Do(func() {
		w.mu.Lock()
		w.outcome = out
		w.mu.Unlock()
		close(w.done)
		resolved = true
	})
	return resolved
}

func (w *peerReplyWaiter) result() peerWaitOutcome {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.outcome
}

type peerWaitCoordinator struct {
	mu      sync.Mutex
	byID    map[string]*peerReplyWaiter
	byRunID map[string]string            // targetRunID -> waiterID
	edges   map[string]map[string]string // tenant -> callerAgentID -> targetAgentID
}

var peerCoordinator = &peerWaitCoordinator{
	byID:    map[string]*peerReplyWaiter{},
	byRunID: map[string]string{},
	edges:   map[string]map[string]string{},
}

// tryRegisterWaiter atomically checks for wait-for cycles or simultaneous
// reverse discussions (target already waiting on caller) and registers a new
// synchronous waiter if safe.
func (c *peerWaitCoordinator) tryRegisterWaiter(id, tenant, callerAgentID, targetAgentID string) (waiter *peerReplyWaiter, reverseActive bool, cycleDetected bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	tEdges := c.edges[tenant]
	if tEdges != nil {
		if tEdges[targetAgentID] == callerAgentID {
			return nil, true, true
		}
		// Walk wait-for chain from targetAgentID to detect transitive cycles.
		curr := targetAgentID
		visited := map[string]bool{callerAgentID: true}
		for curr != "" {
			if visited[curr] {
				return nil, false, true
			}
			visited[curr] = true
			curr = tEdges[curr]
		}
	}

	if tEdges == nil {
		tEdges = map[string]string{}
		c.edges[tenant] = tEdges
	}
	tEdges[callerAgentID] = targetAgentID
	w := &peerReplyWaiter{
		id:            id,
		tenant:        tenant,
		callerAgentID: callerAgentID,
		targetAgentID: targetAgentID,
		done:          make(chan struct{}),
	}
	c.byID[id] = w
	return w, false, false
}

func (c *peerWaitCoordinator) bindRun(waiterID, runID string) {
	if waiterID == "" || runID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byID[waiterID]; ok {
		c.byRunID[runID] = waiterID
	}
}

func (c *peerWaitCoordinator) unregister(id string) {
	if id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	w, ok := c.byID[id]
	if !ok {
		return
	}
	delete(c.byID, id)
	for runID, wid := range c.byRunID {
		if wid == id {
			delete(c.byRunID, runID)
		}
	}
	if tEdges := c.edges[w.tenant]; tEdges != nil {
		if tEdges[w.callerAgentID] == w.targetAgentID {
			delete(tEdges, w.callerAgentID)
		}
		if len(tEdges) == 0 {
			delete(c.edges, w.tenant)
		}
	}
}

func (c *peerWaitCoordinator) lookup(waiterID string) *peerReplyWaiter {
	if waiterID == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byID[waiterID]
}

func (c *peerWaitCoordinator) lookupForPair(tenant, callerAgentID, targetAgentID string) *peerReplyWaiter {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.byID {
		if w.tenant == tenant && w.callerAgentID == callerAgentID && w.targetAgentID == targetAgentID {
			return w
		}
	}
	return nil
}

type peerSendInput struct {
	Target         string `json:"target"`
	Message        string `json:"message"`
	Wait           *bool  `json:"wait,omitempty"`
	Conclude       bool   `json:"conclude,omitempty"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

func marshalPeerOptions(meta peerTurnMeta) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"peerMeta": meta})
	return raw
}

func extractPeerMetaFromOptions(raw json.RawMessage) (peerTurnMeta, bool) {
	if len(raw) == 0 {
		return peerTurnMeta{}, false
	}
	var wrapper struct {
		PeerMeta *peerTurnMeta `json:"peerMeta"`
	}
	if json.Unmarshal(raw, &wrapper) == nil && wrapper.PeerMeta != nil {
		return *wrapper.PeerMeta, true
	}
	return peerTurnMeta{}, false
}

func (s *Store) readRunPeerMeta(ctx context.Context, sessionID, runID string) (peerTurnMeta, bool) {
	if sessionID == "" {
		return peerTurnMeta{}, false
	}
	db := s.deps.Gorm.WithContext(ctx)
	if runID != "" {
		var row struct {
			Payload string `gorm:"column:payload_json"`
		}
		if db.Table("cloud_agent_events").
			Select("payload_json").
			Where("session_id = ? AND run_id = ? AND type = 'run_start'", sessionID, runID).
			Order("seq DESC").Take(&row).Error == nil {
			var p struct {
				Options json.RawMessage `json:"options"`
			}
			if json.Unmarshal([]byte(row.Payload), &p) == nil {
				if meta, ok := extractPeerMetaFromOptions(p.Options); ok {
					return meta, true
				}
			}
		}
	}
	var row struct {
		Payload string `gorm:"column:payload_json"`
	}
	if db.Table("cloud_agent_events").
		Select("payload_json").
		Where("session_id = ? AND type = 'agent_message'", sessionID).
		Order("seq DESC").Take(&row).Error == nil {
		var p struct {
			Options json.RawMessage `json:"options"`
		}
		if json.Unmarshal([]byte(row.Payload), &p) == nil {
			if meta, ok := extractPeerMetaFromOptions(p.Options); ok {
				return meta, true
			}
		}
	}
	return peerTurnMeta{}, false
}

func (s *Store) resolvePeerBotInSpace(ctx context.Context, tenant string, source Agent, targetRef string) (Agent, error) {
	ref := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(targetRef), "@"))
	if ref == "" {
		return Agent{}, errors.New("target bot id or name is required")
	}
	if strings.TrimSpace(source.SpaceID) == "" {
		return Agent{}, errors.New("bot must belong to a Space")
	}
	var rows []agentColumns
	err := s.deps.Gorm.WithContext(ctx).Table("agents").
		Select(agentColumnsList).
		Where("tenant_id = ? AND space_id = ? AND id <> ?", tenant, source.SpaceID, source.ID).
		Order("created_at ASC, id ASC").
		Scan(&rows).Error
	if err != nil {
		return Agent{}, err
	}
	peers := make([]Agent, 0, len(rows))
	for _, r := range rows {
		a := r.agent()
		if strings.TrimSpace(a.Description) == "Bot group" {
			continue
		}
		peers = append(peers, a)
	}
	if len(peers) == 0 {
		return Agent{}, errors.New("no other bots exist in this Space")
	}

	// 1. Exact ID match.
	for _, p := range peers {
		if p.ID == ref {
			return p, nil
		}
	}
	// 2. Exact case-insensitive slug or name match.
	for _, p := range peers {
		if strings.EqualFold(strings.TrimSpace(p.Slug), ref) || strings.EqualFold(strings.TrimSpace(p.Name), ref) {
			return p, nil
		}
	}
	// 3. Compact token match ignoring spaces/punctuation (e.g. "新agent" -> "新 Agent").
	compactRef := compactMentionToken(ref)
	if compactRef != "" {
		for _, p := range peers {
			if compactMentionToken(p.Name) == compactRef || compactMentionToken(p.Slug) == compactRef {
				return p, nil
			}
		}
	}
	// 4. Unambiguous substring match.
	lowerRef := strings.ToLower(ref)
	var fuzzy []Agent
	for _, p := range peers {
		if strings.Contains(strings.ToLower(p.Name), lowerRef) || (compactRef != "" && strings.Contains(compactMentionToken(p.Name), compactRef)) {
			fuzzy = append(fuzzy, p)
		}
	}
	if len(fuzzy) == 1 {
		return fuzzy[0], nil
	}
	names := make([]string, 0, len(peers))
	for _, p := range peers {
		names = append(names, fmt.Sprintf("%s (%s)", p.Name, p.ID))
	}
	return Agent{}, fmt.Errorf("select another bot in this Space (available: %s)", strings.Join(names, ", "))
}

// appendPeerOutboundTx records sender's outbound message into sender's own
// bilateral peer session with recipient so sender always owns a complete,
// searchable bilateral transcript (inbound agent_message + outbound bot_message).
func (s *Store) recordPeerOutbound(ctx context.Context, tenant string, sender, recipient Agent, runID *string, messageID, text string) (string, error) {
	ownerSession, err := s.peerInbox(ctx, tenant, recipient, sender.ID)
	if err != nil {
		return "", err
	}
	payload := map[string]any{
		"messageId":        messageID,
		"content":          text,
		"botName":          sender.Name,
		"senderAgentId":    sender.ID,
		"recipientAgentId": recipient.ID,
		"recipientName":    recipient.Name,
		"platform":         "agent-peer",
		"peerDirection":    "outbound",
	}
	_, err = s.AppendEvent(ctx, tenant, sender.ID, ownerSession, "bot_message", runID, payload)
	return ownerSession, err
}

// recordPeerInboundPassive appends an incoming peer message into recipient's
// bilateral peer session without starting a new background run (used when a
// synchronous waiter already consumed the reply or when conclude/hop-cap skips
// automatic wakeup).
func (s *Store) recordPeerInboundPassive(ctx context.Context, tenant string, sender, recipient Agent, messageID, prefix, text string, meta peerTurnMeta) (string, error) {
	targetSession, err := s.peerInbox(ctx, tenant, sender, recipient.ID)
	if err != nil {
		return "", err
	}
	payload := map[string]any{
		"messageId":        messageID,
		"content":          text,
		"attachments":      json.RawMessage("[]"),
		"options":          marshalPeerOptions(meta),
		"senderAgentId":    sender.ID,
		"senderName":       sender.Name,
		"recipientAgentId": recipient.ID,
		"peerDirection":    "inbound",
	}
	if prefix != "" {
		payload["context"] = &MessageContext{Prefix: prefix}
	}
	_, err = s.AppendEvent(ctx, tenant, recipient.ID, targetSession, "agent_message", nil, payload)
	return targetSession, err
}

// latestUnrepliedOutboundExcerpt fetches sender's most recent outbound message
// in recipient's peer session when sent from outside that peer session so an
// async reply arriving back in sender's peer session carries verbatim context.
func (s *Store) latestOutboundExcerptForPeerSession(ctx context.Context, sessionID string) string {
	var row struct {
		Type    string `gorm:"column:type"`
		Payload string `gorm:"column:payload_json"`
	}
	err := s.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
		Select("type, payload_json").
		Where("session_id = ? AND type IN ('bot_message','agent_message','assistant_message')", sessionID).
		Order("seq DESC").Take(&row).Error
	if err != nil || row.Type != "bot_message" {
		return ""
	}
	var p struct {
		Content       string `json:"content"`
		PeerDirection string `json:"peerDirection"`
	}
	if json.Unmarshal([]byte(row.Payload), &p) != nil || p.PeerDirection != "outbound" {
		return ""
	}
	return truncateText(strings.TrimSpace(p.Content), 1200)
}

func (h *handler) runBotTalk(ctx context.Context, tenant, agentID, sessionID, toolCallID string, raw json.RawMessage) (json.RawMessage, error) {
	var input peerSendInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("invalid bot_talk arguments: %w", err)
	}
	runID, _ := ctx.Value(computerRunKey{}).(string)
	return h.deliverPeerBotMessage(ctx, tenant, agentID, sessionID, runID, toolCallID, input, true)
}

func (h *handler) deliverPeerBotMessage(ctx context.Context, tenant, sourceID, sessionID, runID, callID string, input peerSendInput, defaultWaitFromNonPeer bool) (json.RawMessage, error) {
	if sessionID == "" {
		return nil, errors.New("active session required")
	}
	if actor, ok := httpx.PrincipalFrom(ctx); ok {
		if actor.APIKey || (actor.TenantID != "" && actor.TenantID != tenant) {
			return nil, errors.New("bot peer messaging is not available to external API keys")
		}
	}
	if err := h.service.checkToolApprovalAccess(ctx, tenant); err != nil {
		return nil, err
	}
	source, err := h.store.GetAgent(ctx, tenant, sourceID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source.SpaceID) == "" {
		return nil, errors.New("bot must belong to a Space")
	}
	if actor, ok := httpx.PrincipalFrom(ctx); ok && actor.UserID != "" {
		if err := httpx.AuthorizeResource(ctx, h.deps, actor, source.SpaceID, sourceID); err != nil {
			return nil, err
		}
	}
	callerSess, err := h.store.GetSession(ctx, tenant, sourceID, sessionID)
	if err != nil {
		return nil, err
	}
	target, err := h.store.resolvePeerBotInSpace(ctx, tenant, source, input.Target)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(input.Message)
	if text == "" || len(text) > 32<<10 {
		return nil, errors.New("provide message text (1 byte to 32 KB)")
	}

	var callerOrigin botOrigin
	_ = json.Unmarshal(callerSess.Origin, &callerOrigin)
	isCallerPeerSession := callerOrigin.Platform == "agent-peer" && strings.HasPrefix(sessionID, "peer-")

	messageID := h.store.id()
	if runID != "" && callID != "" {
		messageID = "peer:" + runID + ":" + callID
	}

	// Build peer chain metadata (hop count + originating group/user attribution).
	turnScope := memoryTurnScopeFromContext(ctx)
	var prevMeta peerTurnMeta
	hasPrevMeta := false
	if isCallerPeerSession {
		prevMeta, hasPrevMeta = h.store.readRunPeerMeta(ctx, sessionID, runID)
	}
	nextMeta := peerTurnMeta{
		PeerHop:  1,
		Conclude: input.Conclude,
	}
	if isCallerPeerSession {
		baseHop := 1
		if hasPrevMeta && prevMeta.PeerHop > 0 {
			baseHop = prevMeta.PeerHop
		}
		nextMeta.PeerHop = baseHop + 1
		nextMeta.OriginGroupID = prevMeta.OriginGroupID
		nextMeta.OriginGroupName = prevMeta.OriginGroupName
		nextMeta.OriginUserID = prevMeta.OriginUserID
		nextMeta.OriginUserName = prevMeta.OriginUserName
	} else {
		if callerOrigin.Platform == "zakurabot-group" && callerOrigin.GroupID != "" {
			nextMeta.OriginGroupID = callerOrigin.GroupID
			nextMeta.OriginGroupName = callerOrigin.GroupName
		}
		nextMeta.OriginUserID = turnScope.UserID
		nextMeta.OriginUserName = turnScope.UserName
		if nextMeta.OriginUserID == "" {
			if actor, ok := httpx.PrincipalFrom(ctx); ok && actor.UserID != "" {
				nextMeta.OriginUserID = actor.UserID
			}
		}
	}

	// Always record sender's outbound message in sender's own bilateral peer session.
	var runPtr *string
	if isCallerPeerSession && runID != "" {
		r := runID
		runPtr = &r
	}
	ownerPeerSession, err := h.store.recordPeerOutbound(ctx, tenant, source, target, runPtr, messageID, text)
	if err != nil {
		return nil, err
	}

	// Check if THIS run is answering a synchronous bot_talk(wait=true) from target!
	if isCallerPeerSession && hasPrevMeta && prevMeta.SyncWaiterID != "" {
		if waiter := peerCoordinator.lookup(prevMeta.SyncWaiterID); waiter != nil && waiter.callerAgentID == target.ID && waiter.targetAgentID == source.ID {
			prefix := fmt.Sprintf("Reply from peer agent %s (%s).", source.Name, source.ID)
			_, _ = h.store.recordPeerInboundPassive(ctx, tenant, source, target, messageID, prefix, text, nextMeta)
			waiter.resolve(peerWaitOutcome{Replied: true, Reply: text, MessageID: messageID})
			return builtinJSON(map[string]any{
				"sent":          true,
				"deliveredSync": true,
				"messageId":     messageID,
				"peerAgentId":   target.ID,
				"peerName":      target.Name,
				"peerSessionId": ownerPeerSession,
			})
		}
	}
	// Also check if target has an active synchronous waiter on source (e.g. target initiated wait=true to source).
	if isCallerPeerSession {
		if waiter := peerCoordinator.lookupForPair(tenant, target.ID, source.ID); waiter != nil {
			prefix := fmt.Sprintf("Reply from peer agent %s (%s).", source.Name, source.ID)
			_, _ = h.store.recordPeerInboundPassive(ctx, tenant, source, target, messageID, prefix, text, nextMeta)
			waiter.resolve(peerWaitOutcome{Replied: true, Reply: text, MessageID: messageID})
			return builtinJSON(map[string]any{
				"sent":          true,
				"deliveredSync": true,
				"messageId":     messageID,
				"peerAgentId":   target.ID,
				"peerName":      target.Name,
				"peerSessionId": ownerPeerSession,
			})
		}
	}

	// Determine whether to wait synchronously for target's reply.
	wantWait := defaultWaitFromNonPeer && !isCallerPeerSession && !input.Conclude
	if input.Wait != nil {
		wantWait = *input.Wait
	}
	// Never block synchronously inside an agent-peer session to prevent deadlocks.
	if isCallerPeerSession {
		wantWait = false
	}

	// If conclude=true and caller is not explicitly waiting for a reply, deliver
	// cleanly to target's bilateral transcript without forcing an extra token-burning wakeup.
	if input.Conclude && !wantWait {
		prefix := fmt.Sprintf("Concluding note from peer agent %s (%s).", source.Name, source.ID)
		if _, err := h.store.recordPeerInboundPassive(ctx, tenant, source, target, messageID, prefix, text, nextMeta); err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{
			"sent":          true,
			"concluded":     true,
			"messageId":     messageID,
			"peerAgentId":   target.ID,
			"peerName":      target.Name,
			"peerSessionId": ownerPeerSession,
		})
	}

	// Guard against runaway autonomous ping-pong loops beyond maxPeerAutonomousHops.
	if !wantWait && nextMeta.PeerHop > maxPeerAutonomousHops {
		prefix := fmt.Sprintf("Message from peer agent %s (%s) [autonomous hop cap reached].", source.Name, source.ID)
		if _, err := h.store.recordPeerInboundPassive(ctx, tenant, source, target, messageID, prefix, text, nextMeta); err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{
			"sent":           true,
			"autoWakePaused": true,
			"peerHop":        nextMeta.PeerHop,
			"messageId":      messageID,
			"peerAgentId":    target.ID,
			"peerName":       target.Name,
			"peerSessionId":  ownerPeerSession,
			"note":           "消息已送达对方私聊记录；当前连续自动往返已达上限，已暂停自动连续唤醒以防循环。",
		})
	}

	targetSession, err := h.store.peerInbox(ctx, tenant, source, target.ID)
	if err != nil {
		return nil, err
	}

	var waiter *peerReplyWaiter
	if wantWait {
		waiterID := h.store.id()
		var reverseActive, cycle bool
		waiter, reverseActive, cycle = peerCoordinator.tryRegisterWaiter(waiterID, tenant, source.ID, target.ID)
		if reverseActive {
			// Simultaneous cross-talk rendezvous: target already initiated a synchronous
			// private discussion with source! Deliver source's initial thoughts into
			// target's bilateral transcript without deadlocking or duplicating group summaries.
			prefix := fmt.Sprintf("Simultaneous discussion note from peer agent %s (%s).", source.Name, source.ID)
			_, _ = h.store.recordPeerInboundPassive(ctx, tenant, source, target, messageID, prefix, text, nextMeta)
			return builtinJSON(map[string]any{
				"sent":                 true,
				"replied":              false,
				"peerAlreadyInitiated": true,
				"messageId":            messageID,
				"peerAgentId":          target.ID,
				"peerName":             target.Name,
				"peerSessionId":        ownerPeerSession,
				"note":                 fmt.Sprintf("同伴「%s」已同步向你的私聊会话发起讨论并正在等待汇总你的意见；你的观点已记录进双方私聊历史。若在群聊中，建议无需重复发第二份完整长文总结（可调用 chat_skip 或简短配合），由发起方统一汇总。", target.Name),
			})
		}
		if cycle {
			wantWait = false
		} else {
			nextMeta.SyncWaiterID = waiterID
			defer peerCoordinator.unregister(waiterID)
		}
	}

	// Build rich message context for target's peer turn, including any recent
	// outbound message target had previously sent to source from outside targetSession.
	priorOutbound := h.store.latestOutboundExcerptForPeerSession(ctx, targetSession)
	var prefixParts []string
	if isCallerPeerSession {
		prefixParts = append(prefixParts, fmt.Sprintf("Reply from peer agent %s (%s) [hop %d/%d].", source.Name, source.ID, nextMeta.PeerHop, maxPeerAutonomousHops))
	} else {
		prefixParts = append(prefixParts, fmt.Sprintf("Message from peer agent %s (%s).", source.Name, source.ID))
	}
	if nextMeta.OriginGroupID != "" {
		gLabel := nextMeta.OriginGroupName
		if gLabel == "" {
			gLabel = nextMeta.OriginGroupID
		}
		prefixParts = append(prefixParts, fmt.Sprintf("关联群聊：「%s」(groupId: %s)", gLabel, nextMeta.OriginGroupID))
	}
	if priorOutbound != "" {
		prefixParts = append(prefixParts, fmt.Sprintf("[你此前发给 %s 的上一条私信]:\n%s", source.Name, priorOutbound))
	}

	var suffix string
	if wantWait {
		suffix = fmt.Sprintf("同伴「%s」正在在线等待你的私聊回复（完成后由对方继续推进或汇总）。请直接调用 chat_reply（或 bot_talk）把你的真实观点、补充或修正精炼清晰地回给「%s」（建议控制在 1200 字以内，条理分明）；请勿直接向群聊重复刷屏长文。", source.Name, source.Name)
	} else if nextMeta.PeerHop >= maxPeerAutonomousHops {
		suffix = "当前私下连续自动往返已达本轮上限（12/12）：如双方已达成共识且需汇报群聊，请直接调用 chat_group_send 发送最终结论，或调用 chat_skip 结束本轮；无需再触发下一轮自动互发。"
	} else {
		suffix = fmt.Sprintf("如需继续与「%s」商讨或回复意见，请调用 chat_reply 或 bot_talk（若是最终知会无需对方再回，可传 conclude:true）；如需与空间内其他 Bot 讨论也可调 bot_talk；若双方已对齐且无需再回，直接调用 chat_skip 结束本轮，避免无意义客套循环。", source.Name)
	}

	startCtx := ctx
	if nextMeta.OriginUserID != "" {
		if _, hasActor := httpx.PrincipalFrom(startCtx); !hasActor {
			startCtx = httpx.WithPrincipal(startCtx, httpx.Principal{
				TenantID: tenant,
				UserID:   nextMeta.OriginUserID,
			})
		}
	}

	run, queued, err := h.service.Start(startCtx, TurnRequest{
		Tenant:          tenant,
		Agent:           target.ID,
		Session:         targetSession,
		Content:         text,
		MessageID:       messageID,
		Context:         &MessageContext{Prefix: strings.Join(prefixParts, "\n"), Suffix: suffix},
		Options:         marshalPeerOptions(nextMeta),
		QueueOnConflict: true,
		FollowUpMode:    queueModeQueue,
		UserID:          nextMeta.OriginUserID,
		UserName:        nextMeta.OriginUserName,
	})
	if err != nil {
		return nil, err
	}

	if !wantWait || waiter == nil {
		return builtinJSON(map[string]any{
			"sent":          true,
			"queued":        queued != nil,
			"runId":         run.ID,
			"messageId":     messageID,
			"sessionId":     ownerPeerSession,
			"peerSessionId": ownerPeerSession,
			"peerAgentId":   target.ID,
			"peerName":      target.Name,
			"peerHop":       nextMeta.PeerHop,
		})
	}

	if run.ID != "" {
		peerCoordinator.bindRun(waiter.id, run.ID)
	}

	// If initiated from a Group Chat turn, broadcast live "discussing" activity
	// for BOTH bots so the merged group thinking bar shows both bots discussing!
	activeGroupID := ""
	peerShadowRunID := "peer-discuss:" + waiter.id
	if callerOrigin.Platform == "zakurabot-group" && callerOrigin.GroupID != "" {
		activeGroupID = callerOrigin.GroupID
		if runID != "" {
			groupCoordinator.setActive(activeGroupID, source, runID, "discussing")
			_, _ = h.store.appendGroupEvent(ctx, tenant, activeGroupID, "group_activity", "bot", source.ID, source.Name, "", "", map[string]any{
				"senderAgentId": source.ID,
				"botName":       source.Name,
				"active":        true,
				"mood":          "discussing",
				"runId":         runID,
			})
		}
		targetAlreadyActive := false
		for _, ab := range groupCoordinator.listActive(activeGroupID) {
			if ab.AgentID == target.ID {
				targetAlreadyActive = true
				break
			}
		}
		if !targetAlreadyActive {
			groupCoordinator.setActive(activeGroupID, target, peerShadowRunID, "discussing")
			_, _ = h.store.appendGroupEvent(ctx, tenant, activeGroupID, "group_activity", "bot", target.ID, target.Name, "", "", map[string]any{
				"senderAgentId": target.ID,
				"botName":       target.Name,
				"active":        true,
				"mood":          "discussing",
				"runId":         peerShadowRunID,
			})
		}
		defer func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if !targetAlreadyActive {
				groupCoordinator.clearActive(activeGroupID, target.ID, peerShadowRunID)
				targetHasOwnGroupRun := false
				for _, ab := range groupCoordinator.listActive(activeGroupID) {
					if ab.AgentID == target.ID {
						targetHasOwnGroupRun = true
						break
					}
				}
				if !targetHasOwnGroupRun {
					_, _ = h.store.appendGroupEvent(cleanCtx, tenant, activeGroupID, "group_activity", "bot", target.ID, target.Name, "", "", map[string]any{
						"senderAgentId": target.ID,
						"botName":       target.Name,
						"active":        false,
						"mood":          "idle",
						"runId":         peerShadowRunID,
						"status":        "completed",
					})
				}
			}
			if runID != "" {
				groupCoordinator.setActive(activeGroupID, source, runID, "thinking")
				_, _ = h.store.appendGroupEvent(cleanCtx, tenant, activeGroupID, "group_activity", "bot", source.ID, source.Name, "", "", map[string]any{
					"senderAgentId": source.ID,
					"botName":       source.Name,
					"active":        true,
					"mood":          "thinking",
					"runId":         runID,
				})
			}
		}()
	}

	waitDur := defaultPeerWaitTimeout
	if input.TimeoutSeconds > 0 {
		waitDur = min(time.Duration(input.TimeoutSeconds)*time.Second, maxPeerWaitTimeout)
	}
	waitCtx, cancel := context.WithTimeout(ctx, waitDur)
	defer cancel()

	select {
	case <-waiter.done:
		out := waiter.result()
		if out.Failed {
			return nil, fmt.Errorf("peer %s failed to finish reply: %s", target.Name, out.ErrText)
		}
		// Give target's run a brief moment to settle ActiveRunID so an immediate
		// follow-up round from source starts cleanly without queueing friction.
		if run.ID != "" {
			if live := h.service.lookupRun(run.ID); live != nil {
				select {
				case <-live.done:
				case <-time.After(400 * time.Millisecond):
				case <-ctx.Done():
				}
			}
		}
		return builtinJSON(map[string]any{
			"sent":          true,
			"replied":       out.Replied,
			"skipped":       out.Skipped,
			"reply":         out.Reply,
			"reason":        out.Reason,
			"messageId":     messageID,
			"replyId":       out.MessageID,
			"peerAgentId":   target.ID,
			"peerName":      target.Name,
			"peerSessionId": ownerPeerSession,
		})
	case <-waitCtx.Done():
		return builtinJSON(map[string]any{
			"sent":          true,
			"replied":       false,
			"timedOut":      true,
			"runId":         run.ID,
			"messageId":     messageID,
			"peerAgentId":   target.ID,
			"peerName":      target.Name,
			"peerSessionId": ownerPeerSession,
			"note":          fmt.Sprintf("消息已送达「%s」，对方仍在后台思考中，稍后可通过 get_messages(peer_agent=%q) 查看回复。", target.Name, target.Name),
		})
	}
}

func (s *Service) buildAgentPeerPrompt(ctx context.Context, tenant string, self Agent, sess Session, origin botOrigin) string {
	peerName := origin.SenderAgentID
	if peer, err := s.store.GetAgent(ctx, tenant, origin.SenderAgentID); err == nil && strings.TrimSpace(peer.Name) != "" {
		peerName = peer.Name + " (id: " + peer.ID + ")"
	}
	var sb strings.Builder
	sb.WriteString("\n\n# 同伴 Bot 私下协作会话（Agent-to-Agent Private Thread）\n")
	sb.WriteString("- 当前会话是你（「" + self.Name + "」）与同空间同伴 Bot「" + peerName + "」之间的持久化私下交流线程，聊天内容仅在你们两个 Bot 之间可见，不会直接暴露在用户的单聊或群聊界面。\n")
	sb.WriteString("- **如何回复与推进多轮讨论**：\n")
	sb.WriteString("  - 如需回复对方（包括提出补充、反驳、折中方案或继续下一轮探讨），请调用 `chat_reply({text})`（或 `bot_talk({target, message})`）将消息发回给对方。\n")
	sb.WriteString("  - 如需同时征询同空间第三位同伴 Bot 的意见，可调用 `bot_talk({target: '其他Bot名或ID', message: '...'})`。\n")
	sb.WriteString("  - 若仅发送最终知会/备忘且不需要对方再次回复，使用 `bot_talk({target, message, conclude: true})`。\n")
	sb.WriteString("  - **自然收敛防死循环**：如果对方发来的是最终确认（「收到，已对齐，收工」等）且无需再补充，直接调用 `chat_skip` 安静结束本轮，切勿为了礼貌反复互发「收到/客气」。\n")
	sb.WriteString("  - **汇报回群聊**：如果在异步讨论中由你负责将双方达成共识的最终结论发回群聊，请调用 `chat_group_send` 发往目标群聊。\n")
	sb.WriteString("  - **篇幅精炼**：同伴私聊重在观点碰撞与干货对齐，单次 `chat_reply` / `bot_talk` 建议控制在 1200 字以内，避免单次工具参数过长被模型输出上限截断。\n")
	return sb.String()
}

// settlePeerRunEnd resolves any pending synchronous bot_talk waiter when an
// agent-peer run finishes without having called chat_reply/bot_talk explicitly
// (for example, if the model emitted a plain assistant_message or called chat_skip).
func (s *Service) settlePeerRunEnd(ctx context.Context, tenant, agentID, sessionID, runID, status string, errText *string) {
	if !strings.HasPrefix(sessionID, "peer-") {
		return
	}
	meta, ok := s.store.readRunPeerMeta(ctx, sessionID, runID)
	if !ok || meta.SyncWaiterID == "" {
		return
	}
	waiter := peerCoordinator.lookup(meta.SyncWaiterID)
	if waiter == nil {
		return
	}
	if status == "failed" || status == "cancelled" {
		msg := status
		if errText != nil && *errText != "" {
			msg = *errText
		}
		waiter.resolve(peerWaitOutcome{Failed: true, ErrText: msg})
		return
	}

	// Inspect events from this run to see whether chat_skip was called or a
	// fallback plain assistant_message was produced.
	var rows []struct {
		Type    string `gorm:"column:type"`
		Payload string `gorm:"column:payload_json"`
	}
	_ = s.store.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
		Select("type, payload_json").
		Where("session_id = ? AND run_id = ? AND type IN ('run_log','assistant_message')", sessionID, runID).
		Order("seq ASC").
		Scan(&rows).Error

	skipped := false
	skipReason := ""
	lastAssistant := ""
	for _, r := range rows {
		switch r.Type {
		case "run_log":
			var p struct {
				Message string `json:"message"`
				Data    struct {
					Reason string `json:"reason"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(r.Payload), &p) == nil && p.Message == "Chose silence" {
				skipped = true
				skipReason = p.Data.Reason
			}
		case "assistant_message":
			var p struct {
				Content string `json:"content"`
			}
			if json.Unmarshal([]byte(r.Payload), &p) == nil && strings.TrimSpace(p.Content) != "" {
				lastAssistant = strings.TrimSpace(p.Content)
			}
		}
	}

	if skipped {
		waiter.resolve(peerWaitOutcome{Skipped: true, Reason: skipReason})
		return
	}
	if lastAssistant != "" {
		// Mirror fallback plain-text answer into both bilateral transcripts before resolving!
		sender, err1 := s.store.GetAgent(ctx, tenant, agentID)
		recipient, err2 := s.store.GetAgent(ctx, tenant, waiter.callerAgentID)
		msgID := "peer:" + runID + ":fallback"
		if err1 == nil && err2 == nil {
			r := runID
			_, _ = s.store.recordPeerOutbound(ctx, tenant, sender, recipient, &r, msgID, lastAssistant)
			prefix := fmt.Sprintf("Reply from peer agent %s (%s).", sender.Name, sender.ID)
			_, _ = s.store.recordPeerInboundPassive(ctx, tenant, sender, recipient, msgID, prefix, lastAssistant, meta)
		}
		waiter.resolve(peerWaitOutcome{Replied: true, Reply: lastAssistant, MessageID: msgID})
		return
	}
	waiter.resolve(peerWaitOutcome{Replied: false})
}
