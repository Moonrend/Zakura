// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxGroupAutonomousRelays = 3
	maxGroupMentionedRelays  = 4
	maxGroupDeferPerRun      = 2
)

type BotGroup struct {
	ID              string           `json:"id"`
	TenantID        string           `json:"tenantId,omitempty"`
	SpaceID         string           `json:"spaceId"`
	SpaceName       string           `json:"spaceName,omitempty"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	AvatarColor     *string          `json:"avatarColor"`
	AvatarShape     *string          `json:"avatarShape"`
	AvatarURL       *string          `json:"avatarUrl"`
	CreatedByUserID *string          `json:"createdByUserId,omitempty"`
	LastSeq         int64            `json:"lastSeq"`
	ContextSummary  string           `json:"contextSummary,omitempty"`
	SummarySeq      int64            `json:"summarySeq,omitempty"`
	Members         []BotGroupMember `json:"members"`
	CreatedAt       time.Time        `json:"createdAt"`
	UpdatedAt       time.Time        `json:"updatedAt"`
}

type BotGroupMember struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	Description string  `json:"description"`
	AvatarColor *string `json:"avatarColor"`
	AvatarShape *string `json:"avatarShape"`
	AvatarURL   *string `json:"avatarUrl"`
	Position    int     `json:"position"`
}

type BotGroupEvent struct {
	ID               string          `json:"id"`
	GroupID          string          `json:"groupId"`
	SessionID        string          `json:"sessionId"` // Mirrors GroupID so CloudAgentEvent consumers merge cleanly.
	Seq              int64           `json:"seq"`
	Type             string          `json:"type"`
	SenderKind       string          `json:"senderKind,omitempty"`
	SenderID         string          `json:"senderId,omitempty"`
	SenderName       string          `json:"senderName,omitempty"`
	MessageID        *string         `json:"messageId,omitempty"`
	ReplyToMessageID *string         `json:"replyToMessageId,omitempty"`
	RunID            *string         `json:"runId,omitempty"`
	Payload          json.RawMessage `json:"payload"`
	CreatedAt        time.Time       `json:"createdAt"`
}

type groupActiveMemberState struct {
	AgentID     string `json:"id"`
	Name        string `json:"name"`
	Mood        string `json:"mood"`
	RunID       string `json:"runId,omitempty"`
	AvatarColor string `json:"avatarColor,omitempty"`
	AvatarShape string `json:"avatarShape,omitempty"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
}

type groupRoomCoordinator struct {
	mu             sync.Mutex
	locks          map[string]*sync.Mutex
	activeByGroup  map[string]map[string]groupActiveMemberState
	pendingRecheck map[string]int // key: groupId+":"+agentId -> relayDepth
	runDefers      map[string]int // key: runId -> count
	runRelayDepth  map[string]int // key: runId -> relayDepth
	runPrincipal   map[string]httpx.Principal
}

var groupCoordinator = &groupRoomCoordinator{
	locks:          map[string]*sync.Mutex{},
	activeByGroup:  map[string]map[string]groupActiveMemberState{},
	pendingRecheck: map[string]int{},
	runDefers:      map[string]int{},
	runRelayDepth:  map[string]int{},
	runPrincipal:   map[string]httpx.Principal{},
}

func (c *groupRoomCoordinator) roomLock(groupID string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.locks[groupID]
	if l == nil {
		l = &sync.Mutex{}
		c.locks[groupID] = l
	}
	return l
}

func (c *groupRoomCoordinator) setActive(groupID string, member Agent, runID, mood string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeByGroup[groupID] == nil {
		c.activeByGroup[groupID] = map[string]groupActiveMemberState{}
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	c.activeByGroup[groupID][member.ID] = groupActiveMemberState{
		AgentID:     member.ID,
		Name:        member.Name,
		Mood:        mood,
		RunID:       runID,
		AvatarColor: deref(member.AvatarColor),
		AvatarShape: deref(member.AvatarShape),
		AvatarURL:   deref(member.AvatarURL),
	}
}

func (c *groupRoomCoordinator) clearActive(groupID, agentID, runID string) (recheck bool, relayDepth int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := c.activeByGroup[groupID]; m != nil {
		if cur, ok := m[agentID]; ok && (runID == "" || cur.RunID == "" || cur.RunID == runID) {
			delete(m, agentID)
		}
		if len(m) == 0 {
			delete(c.activeByGroup, groupID)
		}
	}
	if runID != "" {
		delete(c.runDefers, runID)
		delete(c.runRelayDepth, runID)
		delete(c.runPrincipal, runID)
	}
	key := groupID + ":" + agentID
	if depth, ok := c.pendingRecheck[key]; ok {
		delete(c.pendingRecheck, key)
		return true, depth
	}
	return false, 0
}

func (c *groupRoomCoordinator) markRecheck(groupID, agentID string, relayDepth int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := groupID + ":" + agentID
	if prev, ok := c.pendingRecheck[key]; !ok || relayDepth < prev {
		c.pendingRecheck[key] = relayDepth
	}
}

func (c *groupRoomCoordinator) listActive(groupID string) []groupActiveMemberState {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.activeByGroup[groupID]
	if len(m) == 0 {
		return []groupActiveMemberState{}
	}
	out := make([]groupActiveMemberState, 0, len(m))
	for _, st := range m {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

func (c *groupRoomCoordinator) claimDefer(runID string) bool {
	if runID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runDefers[runID] >= maxGroupDeferPerRun {
		return false
	}
	c.runDefers[runID]++
	return true
}

func (c *groupRoomCoordinator) registerRunMeta(runID string, depth int, actor httpx.Principal) {
	if runID == "" {
		return
	}
	c.mu.Lock()
	c.runRelayDepth[runID] = depth
	c.runPrincipal[runID] = actor
	c.mu.Unlock()
}

func (c *groupRoomCoordinator) runDepth(runID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runRelayDepth[runID]
}

type botGroupRow struct {
	ID              string  `gorm:"column:id"`
	TenantID        string  `gorm:"column:tenant_id"`
	SpaceID         string  `gorm:"column:space_id"`
	SpaceName       string  `gorm:"column:space_name"`
	Name            string  `gorm:"column:name"`
	Description     string  `gorm:"column:description"`
	AvatarColor     *string `gorm:"column:avatar_color"`
	AvatarShape     *string `gorm:"column:avatar_shape"`
	AvatarURL       *string `gorm:"column:avatar_url"`
	CreatedByUserID *string `gorm:"column:created_by_user_id"`
	LastSeq         int64   `gorm:"column:last_seq"`
	ContextSummary  string  `gorm:"column:context_summary"`
	SummarySeq      int64   `gorm:"column:summary_seq"`
	CreatedAt       string  `gorm:"column:created_at"`
	UpdatedAt       string  `gorm:"column:updated_at"`
}

func (r botGroupRow) toGroup(members []BotGroupMember) BotGroup {
	if members == nil {
		members = []BotGroupMember{}
	}
	return BotGroup{
		ID:              r.ID,
		TenantID:        r.TenantID,
		SpaceID:         r.SpaceID,
		SpaceName:       r.SpaceName,
		Name:            r.Name,
		Description:     r.Description,
		AvatarColor:     r.AvatarColor,
		AvatarShape:     r.AvatarShape,
		AvatarURL:       r.AvatarURL,
		CreatedByUserID: r.CreatedByUserID,
		LastSeq:         r.LastSeq,
		ContextSummary:  r.ContextSummary,
		SummarySeq:      r.SummarySeq,
		Members:         members,
		CreatedAt:       parseTime(r.CreatedAt),
		UpdatedAt:       parseTime(r.UpdatedAt),
	}
}

type botGroupMemberJoinRow struct {
	GroupID     string  `gorm:"column:group_id"`
	ID          string  `gorm:"column:id"`
	Name        string  `gorm:"column:name"`
	Slug        string  `gorm:"column:slug"`
	Description string  `gorm:"column:description"`
	AvatarColor *string `gorm:"column:avatar_color"`
	AvatarShape *string `gorm:"column:avatar_shape"`
	AvatarURL   *string `gorm:"column:avatar_url"`
	Position    int     `gorm:"column:position"`
}

func (s *Store) GetBotGroup(ctx context.Context, tenant, groupID string) (BotGroup, error) {
	if strings.TrimSpace(groupID) == "" {
		return BotGroup{}, ErrNotFound
	}
	var row botGroupRow
	err := s.deps.Gorm.WithContext(ctx).Table("bot_groups AS g").
		Select("g.id AS id, g.tenant_id AS tenant_id, g.space_id AS space_id, s.name AS space_name, g.name AS name, g.description AS description, g.avatar_color AS avatar_color, g.avatar_shape AS avatar_shape, g.avatar_url AS avatar_url, g.created_by_user_id AS created_by_user_id, g.last_seq AS last_seq, g.context_summary AS context_summary, g.summary_seq AS summary_seq, g.created_at AS created_at, g.updated_at AS updated_at").
		Joins("JOIN spaces s ON s.id = g.space_id AND s.tenant_id = g.tenant_id").
		Where("g.tenant_id = ? AND g.id = ?", tenant, groupID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return BotGroup{}, ErrNotFound
	}
	if err != nil {
		return BotGroup{}, err
	}
	membersMap, err := s.loadGroupMembersMap(ctx, tenant, []string{groupID})
	if err != nil {
		return BotGroup{}, err
	}
	return row.toGroup(membersMap[groupID]), nil
}

func (s *Store) ListBotGroups(ctx context.Context, tenant, spaceID string) ([]BotGroup, error) {
	var rows []botGroupRow
	q := s.deps.Gorm.WithContext(ctx).Table("bot_groups AS g").
		Select("g.id AS id, g.tenant_id AS tenant_id, g.space_id AS space_id, s.name AS space_name, g.name AS name, g.description AS description, g.avatar_color AS avatar_color, g.avatar_shape AS avatar_shape, g.avatar_url AS avatar_url, g.created_by_user_id AS created_by_user_id, g.last_seq AS last_seq, g.context_summary AS context_summary, g.summary_seq AS summary_seq, g.created_at AS created_at, g.updated_at AS updated_at").
		Joins("JOIN spaces s ON s.id = g.space_id AND s.tenant_id = g.tenant_id").
		Where("g.tenant_id = ?", tenant)
	if spaceID != "" {
		q = q.Where("g.space_id = ?", spaceID)
	}
	if err := q.Order("g.updated_at DESC, g.created_at ASC, g.id ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []BotGroup{}, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	membersMap, err := s.loadGroupMembersMap(ctx, tenant, ids)
	if err != nil {
		return nil, err
	}
	out := make([]BotGroup, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toGroup(membersMap[r.ID]))
	}
	return out, nil
}

func (s *Store) loadGroupMembersMap(ctx context.Context, tenant string, groupIDs []string) (map[string][]BotGroupMember, error) {
	out := make(map[string][]BotGroupMember, len(groupIDs))
	if len(groupIDs) == 0 {
		return out, nil
	}
	var rows []botGroupMemberJoinRow
	err := s.deps.Gorm.WithContext(ctx).Table("bot_group_members AS m").
		Select("m.group_id AS group_id, a.id AS id, a.name AS name, a.slug AS slug, a.description AS description, a.avatar_color AS avatar_color, a.avatar_shape AS avatar_shape, a.avatar_url AS avatar_url, m.position AS position").
		Joins("JOIN agents a ON a.id = m.agent_id AND a.tenant_id = m.tenant_id").
		Where("m.tenant_id = ? AND m.group_id IN ?", tenant, groupIDs).
		Order("m.position ASC, m.created_at ASC, a.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.GroupID] = append(out[r.GroupID], BotGroupMember{
			ID:          r.ID,
			Name:        r.Name,
			Slug:        r.Slug,
			Description: r.Description,
			AvatarColor: r.AvatarColor,
			AvatarShape: r.AvatarShape,
			AvatarURL:   r.AvatarURL,
			Position:    r.Position,
		})
	}
	return out, nil
}

func (h *handler) createDecentralizedBotGroup(ctx context.Context, tenant, spaceID, createdByUserID, name, description string, memberIDs []string, bindings map[string]string) (BotGroup, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return BotGroup{}, errors.New("provide a name of 1–100 characters")
	}
	if utf8.RuneCountInString(description) > 1000 {
		return BotGroup{}, errors.New("description exceeds 1000 characters")
	}
	if len(memberIDs) < 2 || len(memberIDs) > 8 {
		return BotGroup{}, errors.New("choose two to eight members")
	}
	seen := map[string]bool{}
	memberAgents := make([]Agent, 0, len(memberIDs))
	for _, memberID := range memberIDs {
		memberID = strings.TrimSpace(memberID)
		if memberID == "" || seen[memberID] {
			return BotGroup{}, errors.New("group members must be distinct bots in this Space")
		}
		if bindings != nil && bindings[memberID] == "" {
			return BotGroup{}, errors.New("group members must be distinct bots in this Space")
		}
		agent, err := h.store.GetAgent(ctx, tenant, memberID)
		if err != nil || agent.SpaceID != spaceID || agent.Description == "Bot group" {
			return BotGroup{}, errors.New("group members must be distinct bots in this Space")
		}
		seen[memberID] = true
		memberAgents = append(memberAgents, agent)
	}

	groupID := "grp_" + h.store.id()
	now := runtimeTimeString(h.store.now())
	var createdBy any
	if strings.TrimSpace(createdByUserID) != "" {
		createdBy = strings.TrimSpace(createdByUserID)
	}

	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("bot_groups").Create(map[string]any{
			"id":                 groupID,
			"tenant_id":          tenant,
			"space_id":           spaceID,
			"name":               name,
			"description":        description,
			"created_by_user_id": createdBy,
			"last_seq":           0,
			"created_at":         now,
			"updated_at":         now,
		}).Error; err != nil {
			return err
		}
		for idx, member := range memberAgents {
			if err := tx.Table("bot_group_members").Create(map[string]any{
				"group_id":   groupID,
				"tenant_id":  tenant,
				"agent_id":   member.ID,
				"position":   idx,
				"created_at": now,
			}).Error; err != nil {
				return err
			}
			sid := "grpsess_" + groupID + "_" + member.ID
			origin, _ := json.Marshal(map[string]any{
				"platform":  "zakurabot-group",
				"groupId":   groupID,
				"groupName": name,
				"spaceId":   spaceID,
			})
			if err := tx.Table("cloud_agent_sessions").Create(map[string]any{
				"id":                 sid,
				"tenant_id":          tenant,
				"agent_id":           member.ID,
				"title":              "群聊 · " + name,
				"status":             "active",
				"kind":               "system",
				"origin_json":        string(origin),
				"draft_text":         "",
				"created_by_user_id": createdBy,
				"last_seq":           0,
				"created_at":         now,
				"updated_at":         now,
			}).Error; err != nil {
				return err
			}
			if err := tx.Exec(computers.InitializeSessionDefaultSQL, sid, tenant).Error; err != nil {
				return err
			}
			if err := tx.Table("bot_group_member_cursors").Create(map[string]any{
				"group_id":           groupID,
				"agent_id":           member.ID,
				"tenant_id":          tenant,
				"session_id":         sid,
				"last_seen_seq":      0,
				"last_spoken_seq":    0,
				"consecutive_speaks": 0,
				"updated_at":         now,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return BotGroup{}, err
	}
	return h.store.GetBotGroup(ctx, tenant, groupID)
}

func (s *Store) ensureGroupMemberCursor(ctx context.Context, tenant string, group BotGroup, agentID string) (sessionID string, lastSeenSeq int64, consecutiveSpeaks int, err error) {
	var row struct {
		SessionID         string `gorm:"column:session_id"`
		LastSeenSeq       int64  `gorm:"column:last_seen_seq"`
		ConsecutiveSpeaks int    `gorm:"column:consecutive_speaks"`
	}
	err = s.deps.Gorm.WithContext(ctx).Table("bot_group_member_cursors").
		Select("session_id,last_seen_seq,consecutive_speaks").
		Where("tenant_id = ? AND group_id = ? AND agent_id = ?", tenant, group.ID, agentID).
		Take(&row).Error
	if err == nil {
		return row.SessionID, row.LastSeenSeq, row.ConsecutiveSpeaks, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", 0, 0, err
	}
	sid := "grpsess_" + group.ID + "_" + agentID
	origin, _ := json.Marshal(map[string]any{
		"platform":  "zakurabot-group",
		"groupId":   group.ID,
		"groupName": group.Name,
		"spaceId":   group.SpaceID,
	})
	now := runtimeTimeString(s.now())
	err = s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).
			Table("cloud_agent_sessions").Create(map[string]any{
			"id":          sid,
			"tenant_id":   tenant,
			"agent_id":    agentID,
			"title":       "群聊 · " + group.Name,
			"status":      "active",
			"kind":        "system",
			"origin_json": string(origin),
			"draft_text":  "",
			"last_seq":    0,
			"created_at":  now,
			"updated_at":  now,
		}).Error; err != nil {
			return err
		}
		if err := tx.Exec(computers.InitializeSessionDefaultSQL, sid, tenant).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "group_id"}, {Name: "agent_id"}},
			DoNothing: true,
		}).Table("bot_group_member_cursors").Create(map[string]any{
			"group_id":           group.ID,
			"agent_id":           agentID,
			"tenant_id":          tenant,
			"session_id":         sid,
			"last_seen_seq":      group.LastSeq,
			"last_spoken_seq":    0,
			"consecutive_speaks": 0,
			"updated_at":         now,
		}).Error
	})
	return sid, group.LastSeq, 0, err
}

func (s *Store) appendGroupEvent(ctx context.Context, tenant, groupID, typ, senderKind, senderID, senderName, messageID, replyToMessageID string, payload map[string]any) (BotGroupEvent, error) {
	mu := groupCoordinator.roomLock(groupID)
	mu.Lock()
	defer mu.Unlock()

	var created BotGroupEvent
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := s.now()
		nowStr := runtimeTimeString(now)
		res := tx.Table("bot_groups").Where("tenant_id = ? AND id = ?", tenant, groupID).
			Updates(map[string]any{
				"last_seq":   gorm.Expr("last_seq + 1"),
				"updated_at": nowStr,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		var seqRow struct {
			LastSeq int64 `gorm:"column:last_seq"`
		}
		if err := tx.Table("bot_groups").Select("last_seq").Where("tenant_id = ? AND id = ?", tenant, groupID).Take(&seqRow).Error; err != nil {
			return err
		}
		if payload == nil {
			payload = map[string]any{}
		}
		rawPayload, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		evID := s.id()
		var msgPtr, replyPtr *string
		if messageID != "" {
			m := messageID
			msgPtr = &m
		}
		if replyToMessageID != "" {
			r := replyToMessageID
			replyPtr = &r
		}
		if err := tx.Table("bot_group_events").Create(map[string]any{
			"id":                  evID,
			"group_id":            groupID,
			"tenant_id":           tenant,
			"seq":                 seqRow.LastSeq,
			"type":                typ,
			"sender_kind":         senderKind,
			"sender_id":           senderID,
			"sender_name":         senderName,
			"message_id":          nullString(messageID),
			"reply_to_message_id": nullString(replyToMessageID),
			"payload_json":        string(rawPayload),
			"created_at":          nowStr,
		}).Error; err != nil {
			return err
		}
		var runIDPtr *string
		if rid, ok := payload["runId"].(string); ok && rid != "" {
			runIDPtr = &rid
		}
		created = BotGroupEvent{
			ID:               evID,
			GroupID:          groupID,
			SessionID:        groupID,
			Seq:              seqRow.LastSeq,
			Type:             typ,
			SenderKind:       senderKind,
			SenderID:         senderID,
			SenderName:       senderName,
			MessageID:        msgPtr,
			ReplyToMessageID: replyPtr,
			RunID:            runIDPtr,
			Payload:          rawPayload,
			CreatedAt:        now,
		}
		return nil
	})
	return created, err
}

type botGroupEventRow struct {
	ID               string  `gorm:"column:id"`
	GroupID          string  `gorm:"column:group_id"`
	Seq              int64   `gorm:"column:seq"`
	Type             string  `gorm:"column:type"`
	SenderKind       string  `gorm:"column:sender_kind"`
	SenderID         string  `gorm:"column:sender_id"`
	SenderName       string  `gorm:"column:sender_name"`
	MessageID        *string `gorm:"column:message_id"`
	ReplyToMessageID *string `gorm:"column:reply_to_message_id"`
	Payload          string  `gorm:"column:payload_json"`
	CreatedAt        string  `gorm:"column:created_at"`
}

func (r botGroupEventRow) toEvent() BotGroupEvent {
	var runPtr *string
	var p map[string]any
	if json.Unmarshal([]byte(r.Payload), &p) == nil {
		if rid, ok := p["runId"].(string); ok && rid != "" {
			runPtr = &rid
		}
	}
	return BotGroupEvent{
		ID:               r.ID,
		GroupID:          r.GroupID,
		SessionID:        r.GroupID,
		Seq:              r.Seq,
		Type:             r.Type,
		SenderKind:       r.SenderKind,
		SenderID:         r.SenderID,
		SenderName:       r.SenderName,
		MessageID:        r.MessageID,
		ReplyToMessageID: r.ReplyToMessageID,
		RunID:            runPtr,
		Payload:          json.RawMessage(r.Payload),
		CreatedAt:        parseTime(r.CreatedAt),
	}
}

func (s *Store) ListGroupEvents(ctx context.Context, tenant, groupID string, afterSeq, beforeSeq int64, limit int) ([]BotGroupEvent, bool, error) {
	if limit < 1 || limit > 1000 {
		limit = 200
	}
	db := s.deps.Gorm.WithContext(ctx).Table("bot_group_events").
		Select("id,group_id,seq,type,sender_kind,sender_id,sender_name,message_id,reply_to_message_id,payload_json,created_at").
		Where("tenant_id = ? AND group_id = ?", tenant, groupID)

	var rows []botGroupEventRow
	hasMore := false
	if beforeSeq > 0 {
		if err := db.Where("seq < ?", beforeSeq).Order("seq DESC").Limit(limit + 1).Scan(&rows).Error; err != nil {
			return nil, false, err
		}
		if len(rows) > limit {
			hasMore = true
			rows = rows[:limit]
		}
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	} else if afterSeq > 0 {
		if err := db.Where("seq > ?", afterSeq).Order("seq ASC").Limit(limit).Scan(&rows).Error; err != nil {
			return nil, false, err
		}
	} else {
		if err := db.Order("seq DESC").Limit(limit + 1).Scan(&rows).Error; err != nil {
			return nil, false, err
		}
		if len(rows) > limit {
			hasMore = true
			rows = rows[:limit]
		}
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	out := make([]BotGroupEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEvent())
	}
	return out, hasMore, nil
}

// Group attachments (stored in bot_group_files + bot_group_file_contents so
// group IDs never collide with agents-only foreign keys).
func (s *Store) storeGroupFile(ctx context.Context, tenant, groupID, uploaderKind, uploaderID, name, mimeType string, data []byte) (map[string]any, error) {
	id := s.id()
	path := "group-files/" + id + "/" + name
	now := runtimeTimeString(s.now())
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("bot_group_files").Create(map[string]any{
			"id":            id,
			"tenant_id":     tenant,
			"group_id":      groupID,
			"uploader_kind": uploaderKind,
			"uploader_id":   uploaderID,
			"path":          path,
			"name":          name,
			"mime":          mimeType,
			"size":          len(data),
			"created_at":    now,
		}).Error; err != nil {
			return err
		}
		return tx.Exec("INSERT INTO bot_group_file_contents(file_id,data) VALUES(?,?)", id, data).Error
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id":   id,
		"name": name,
		"path": path,
		"mime": mimeType,
		"size": len(data),
		"kind": mediaKind(mimeType),
		"type": mediaKind(mimeType),
		"url":  strings.TrimRight(s.deps.PublicURL, "/") + "/api/zakurabot/groups/" + url.PathEscape(groupID) + "/files/" + url.PathEscape(id),
	}, nil
}

func (s *Store) readGroupFile(ctx context.Context, tenant, groupID, fileIDOrPath string, maxBytes int64) (name, mimeType string, data []byte, err error) {
	var meta struct {
		ID   string `gorm:"column:id"`
		Name string `gorm:"column:name"`
		Mime string `gorm:"column:mime"`
		Size int64  `gorm:"column:size"`
	}
	q := s.deps.Gorm.WithContext(ctx).Table("bot_group_files").Select("id,name,mime,size").Where("tenant_id = ? AND group_id = ?", tenant, groupID)
	if strings.HasPrefix(fileIDOrPath, "group-files/") {
		q = q.Where("path = ?", fileIDOrPath)
	} else {
		q = q.Where("id = ?", fileIDOrPath)
	}
	if err = q.Take(&meta).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", "", nil, ErrNotFound
		}
		return "", "", nil, err
	}
	if maxBytes > 0 && meta.Size > maxBytes {
		return "", "", nil, errors.New("attachment exceeds size limit")
	}
	err = s.deps.DB.QueryRowContext(ctx, s.deps.Rebind(`SELECT data FROM bot_group_file_contents WHERE file_id = ?`), meta.ID).Scan(&data)
	return meta.Name, meta.Mime, data, err
}

func (s *Store) resolveGroupReplyFiles(ctx context.Context, tenant, groupID, botID string, inputs []botReplyFile) ([]map[string]any, error) {
	files := make([]map[string]any, 0, len(inputs))
	total := 0
	for _, in := range inputs {
		if in.FileID != "" && in.Text == nil && in.Base64 == nil {
			var meta struct {
				ID   string `gorm:"column:id"`
				Path string `gorm:"column:path"`
				Name string `gorm:"column:name"`
				Mime string `gorm:"column:mime"`
				Size int    `gorm:"column:size"`
			}
			if err := s.deps.Gorm.WithContext(ctx).Table("bot_group_files").Select("id,path,name,mime,size").
				Where("tenant_id = ? AND group_id = ? AND id = ?", tenant, groupID, in.FileID).Take(&meta).Error; err != nil {
				return nil, ErrNotFound
			}
			files = append(files, map[string]any{
				"id":   meta.ID,
				"path": meta.Path,
				"name": meta.Name,
				"mime": meta.Mime,
				"size": meta.Size,
				"kind": mediaKind(meta.Mime),
				"type": mediaKind(meta.Mime),
				"url":  strings.TrimRight(s.deps.PublicURL, "/") + "/api/zakurabot/groups/" + url.PathEscape(groupID) + "/files/" + url.PathEscape(meta.ID),
			})
			continue
		}
		if in.FileID != "" || in.Name == "" || (in.Text == nil) == (in.Base64 == nil) {
			return nil, errors.New("provide a fileId or a name with text or base64")
		}
		var raw []byte
		var err error
		if in.Text != nil {
			raw = []byte(*in.Text)
		} else {
			raw, err = base64.StdEncoding.DecodeString(*in.Base64)
		}
		total += len(raw)
		if err != nil || len(raw) == 0 || total > 16<<20 {
			return nil, errors.New("invalid attachment contents or size")
		}
		safeName := safeUploadName(in.Name)
		mt := mime.TypeByExtension(filepath.Ext(safeName))
		if mt == "" {
			mt = "application/octet-stream"
		}
		saved, err := s.storeGroupFile(ctx, tenant, groupID, "bot", botID, safeName, mt, raw)
		if err != nil {
			return nil, err
		}
		files = append(files, saved)
	}
	return files, nil
}

func parseGroupMentions(text string, members []BotGroupMember) map[string]bool {
	out := map[string]bool{}
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "@") {
		return out
	}
	if strings.Contains(lower, "@all") || strings.Contains(lower, "@所有人") || strings.Contains(lower, "@全体成员") {
		for _, m := range members {
			out[m.ID] = true
		}
		return out
	}
	compactText := compactMentionToken(lower)
	for _, m := range members {
		for _, rawToken := range []string{strings.ToLower(strings.TrimSpace(m.Name)), strings.ToLower(strings.TrimSpace(m.Slug)), strings.ToLower(m.ID)} {
			if rawToken == "" {
				continue
			}
			if strings.Contains(lower, "@"+rawToken) {
				out[m.ID] = true
				break
			}
			if ct := compactMentionToken(rawToken); ct != "" && strings.Contains(compactText, "@"+ct) {
				out[m.ID] = true
				break
			}
		}
	}
	return out
}

func compactMentionToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '_' || r == '-' || r == '·' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// parseHumanNaturalAddressing detects when a human message calls one or more member bots
// naturally by name without an `@` symbol (e.g. "我说新agent你人呢", "zakura记住...") or uses
// deictic peer references (e.g. "另一个记住...", "另一位呢") referring to the bot(s) other
// than whichever bot spoke most recently.
func (h *handler) parseHumanNaturalAddressing(ctx context.Context, tenant string, group BotGroup, text string) map[string]bool {
	out := parseGroupMentions(text, group.Members)
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len(group.Members) == 0 {
		return out
	}
	lower := strings.ToLower(trimmed)
	for _, cue := range []string{"大家", "各位", "所有人", "全体", "你们俩", "你俩", "你们两个", "你们几个", "你们都", "每个bot", "所有bot", "所有agent", "各个bot"} {
		if strings.Contains(lower, cue) {
			for _, m := range group.Members {
				out[m.ID] = true
			}
			return out
		}
	}

	// Sort members by compact name length descending so longer specific names match before shorter substrings.
	type namedMember struct {
		id      string
		compact string
		rawLow  string
	}
	candidates := make([]namedMember, 0, len(group.Members))
	for _, m := range group.Members {
		rawLow := strings.ToLower(strings.TrimSpace(m.Name))
		c := compactMentionToken(rawLow)
		if utf8.RuneCountInString(c) >= 2 {
			candidates = append(candidates, namedMember{id: m.ID, compact: c, rawLow: rawLow})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return len(candidates[i].compact) > len(candidates[j].compact)
	})
	compactMsg := compactMentionToken(lower)
	remaining := compactMsg
	for _, cand := range candidates {
		if strings.Contains(remaining, cand.compact) {
			out[cand.id] = true
			remaining = strings.ReplaceAll(remaining, cand.compact, " ")
		}
	}
	if len(out) > 0 {
		return out
	}

	// Deictic peer reference ("另一个", "另一位", "那另一个", "其他bot"): wake the bot(s)
	// other than the most recent bot speaker in this group!
	for _, cue := range []string{"另一个", "另一位", "另外一个", "另外一位", "其他bot", "别的bot"} {
		if strings.Contains(compactMsg, cue) {
			var lastBot struct {
				SenderID string `gorm:"column:sender_id"`
			}
			err := h.deps.Gorm.WithContext(ctx).Table("bot_group_events").
				Select("sender_id").
				Where("tenant_id = ? AND group_id = ? AND type = 'bot_message' AND sender_kind = 'bot'", tenant, group.ID).
				Order("seq DESC").Take(&lastBot).Error
			if err == nil && lastBot.SenderID != "" {
				for _, m := range group.Members {
					if m.ID != lastBot.SenderID {
						out[m.ID] = true
					}
				}
			}
			break
		}
	}
	return out
}

func isGroupPrivateDiscussionRequest(content string) bool {
	c := compactMentionToken(strings.ToLower(content))
	if c == "" {
		return false
	}
	for _, cue := range []string{
		"私下讨论", "私聊讨论", "私下商量", "私聊商量", "私下沟通", "私聊沟通",
		"内部讨论", "内部商量", "私下对齐", "私聊对齐", "私下对一下", "私聊对一下",
		"背地里讨论", "后台讨论",
	} {
		if strings.Contains(c, cue) {
			return true
		}
	}
	return false
}

// sendGroupUserMessage commits a human user's message to the shared group log
// and triggers decentralized perception across all member bots.
func (h *handler) sendGroupUserMessage(ctx context.Context, actor httpx.Principal, groupID, clientMessageID, content, replyToMessageID string, attachments json.RawMessage) (BotGroupEvent, bool, error) {
	group, err := h.store.GetBotGroup(ctx, actor.TenantID, groupID)
	if err != nil {
		return BotGroupEvent{}, false, err
	}
	if err := httpx.AuthorizeResource(ctx, h.deps, actor, group.SpaceID, ""); err != nil {
		return BotGroupEvent{}, false, ErrNotFound
	}
	content = strings.TrimSpace(content)
	if content == "" && !hasAttachments(attachments) {
		return BotGroupEvent{}, false, errors.New("content or attachments required")
	}
	if utf8.RuneCountInString(content) > 4000 {
		return BotGroupEvent{}, false, errors.New("use 1–4000 characters per message")
	}
	if clientMessageID == "" {
		clientMessageID = h.store.id()
	}
	if len(clientMessageID) > 200 {
		return BotGroupEvent{}, false, errors.New("messageId too long")
	}

	// Idempotent replay check on (group_id, message_id)
	var existing botGroupEventRow
	err = h.deps.Gorm.WithContext(ctx).Table("bot_group_events").
		Select("id,group_id,seq,type,sender_kind,sender_id,sender_name,message_id,reply_to_message_id,payload_json,created_at").
		Where("tenant_id = ? AND group_id = ? AND type = 'user_message' AND message_id = ?", actor.TenantID, groupID, clientMessageID).
		Take(&existing).Error
	if err == nil {
		ev := existing.toEvent()
		var prev map[string]any
		_ = json.Unmarshal(ev.Payload, &prev)
		if gwStr(prev["content"]) != content {
			return BotGroupEvent{}, false, ErrConflict
		}
		return ev, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return BotGroupEvent{}, false, err
	}

	userName := strings.TrimSpace(actor.Email)
	if actor.UserID != "" {
		var u struct {
			Name  string `gorm:"column:name"`
			Email string `gorm:"column:email"`
		}
		if h.deps.Gorm.WithContext(ctx).Table("users").Select("name,email").Where("id = ?", actor.UserID).Take(&u).Error == nil {
			if strings.TrimSpace(u.Name) != "" {
				userName = strings.TrimSpace(u.Name)
			} else if strings.TrimSpace(u.Email) != "" {
				userName = strings.TrimSpace(u.Email)
			}
		}
	}
	if userName == "" {
		userName = "User"
	}

	mentions := parseGroupMentions(content, group.Members)
	mentionIDs := make([]string, 0, len(mentions))
	for id := range mentions {
		mentionIDs = append(mentionIDs, id)
	}
	sort.Strings(mentionIDs)

	var parsedAtts []any
	if len(attachments) > 0 {
		_ = json.Unmarshal(attachments, &parsedAtts)
	}
	if parsedAtts == nil {
		parsedAtts = []any{}
	}

	payload := map[string]any{
		"messageId":   clientMessageID,
		"content":     content,
		"attachments": parsedAtts,
		"userId":      actor.UserID,
		"userName":    userName,
		"mentions":    mentionIDs,
	}
	if replyToMessageID != "" {
		payload["replyToMessageId"] = replyToMessageID
		if quote := h.lookupGroupMessageQuote(ctx, actor.TenantID, groupID, replyToMessageID); quote != nil {
			payload["replyTo"] = quote
		}
	}

	ev, err := h.store.appendGroupEvent(ctx, actor.TenantID, groupID, "user_message", "user", actor.UserID, userName, clientMessageID, replyToMessageID, payload)
	if err != nil {
		return BotGroupEvent{}, false, err
	}

	// Reset all bots' consecutive-speaks counters on a fresh human message, update rolling group summary,
	// and record cross-chat user relationship footprints for every member bot in the group.
	_ = h.deps.Gorm.WithContext(ctx).Table("bot_group_member_cursors").
		Where("tenant_id = ? AND group_id = ?", actor.TenantID, groupID).
		Updates(map[string]any{"consecutive_speaks": 0, "updated_at": runtimeTimeString(h.store.now())}).Error
	h.store.refreshGroupRollingContext(ctx, actor.TenantID, groupID)
	if actor.UserID != "" {
		for _, m := range group.Members {
			h.store.touchBotUserProfile(ctx, actor.TenantID, m.ID, actor.UserID, userName, "group", groupID, "")
		}
	}

	go h.dispatchGroupEvent(actor, group, ev, 0)
	return ev, false, nil
}

func (h *handler) lookupGroupMessageQuote(ctx context.Context, tenant, groupID, messageID string) map[string]any {
	if messageID == "" {
		return nil
	}
	var row botGroupEventRow
	err := h.deps.Gorm.WithContext(ctx).Table("bot_group_events").
		Select("id,group_id,seq,type,sender_kind,sender_id,sender_name,message_id,reply_to_message_id,payload_json,created_at").
		Where("tenant_id = ? AND group_id = ? AND message_id = ? AND type IN ('user_message','bot_message')", tenant, groupID, messageID).
		Take(&row).Error
	if err != nil {
		return nil
	}
	var p map[string]any
	_ = json.Unmarshal([]byte(row.Payload), &p)
	return map[string]any{
		"messageId":  messageID,
		"senderKind": row.SenderKind,
		"senderId":   row.SenderID,
		"senderName": row.SenderName,
		"text":       truncateText(strings.TrimSpace(gwStr(p["content"])), 160),
	}
}

func (h *handler) addOrRemoveGroupReaction(ctx context.Context, tenant, groupID, messageID, actorKind, actorID, actorName, emoji string, remove bool) (map[string]any, error) {
	if !validEmoji(emoji) || strings.TrimSpace(messageID) == "" {
		return nil, errors.New("valid messageId and emoji required")
	}
	now := h.store.now()
	nowStr := runtimeTimeString(now)
	if remove {
		res := h.deps.Gorm.WithContext(ctx).Table("bot_group_reactions").
			Where("tenant_id = ? AND group_id = ? AND message_id = ? AND actor_kind = ? AND actor_id = ? AND emoji = ?", tenant, groupID, messageID, actorKind, actorID, emoji).
			Delete(nil)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected > 0 {
			_, _ = h.store.appendGroupEvent(ctx, tenant, groupID, "message_reaction", actorKind, actorID, actorName, messageID, "", map[string]any{
				"messageId": messageID,
				"emoji":     emoji,
				"action":    "remove",
				"actorKind": actorKind,
				"actorId":   actorID,
				"actorName": actorName,
				"userId":    actorID,
			})
		}
		return map[string]any{"removed": res.RowsAffected > 0}, nil
	}

	id := h.store.id()
	err := h.deps.Gorm.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "tenant_id"}, {Name: "group_id"}, {Name: "message_id"},
			{Name: "actor_kind"}, {Name: "actor_id"}, {Name: "emoji"},
		},
		DoUpdates: clause.Assignments(map[string]any{"actor_name": actorName, "created_at": nowStr}),
	}).Table("bot_group_reactions").Create(map[string]any{
		"id":         id,
		"tenant_id":  tenant,
		"group_id":   groupID,
		"message_id": messageID,
		"actor_kind": actorKind,
		"actor_id":   actorID,
		"actor_name": actorName,
		"emoji":      emoji,
		"created_at": nowStr,
	}).Error
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"messageId": messageID,
		"emoji":     emoji,
		"action":    "add",
		"actorKind": actorKind,
		"actorId":   actorID,
		"actorName": actorName,
		"userId":    actorID,
		"createdAt": now.UnixMilli(),
	}
	_, _ = h.store.appendGroupEvent(ctx, tenant, groupID, "message_reaction", actorKind, actorID, actorName, messageID, "", payload)
	return payload, nil
}

type groupImpulseDecision struct {
	Decision        string  `json:"decision"` // "speak" | "react" | "silent"
	Relevance       float64 `json:"relevance"`
	Emoji           string  `json:"emoji"`
	TargetMessageID string  `json:"targetMessageId"`
	Intent          string  `json:"intent"`
}

// dispatchGroupEvent fans out a new group message to all member bots without any
// central moderator speaking. Each bot perceives the shared log independently.
func (h *handler) dispatchGroupEvent(actor httpx.Principal, group BotGroup, trigger BotGroupEvent, relayDepth int) {
	baseCtx := h.deps.RunContext()
	if baseCtx.Err() != nil {
		return
	}
	freshGroup, err := h.store.GetBotGroup(baseCtx, group.TenantID, group.ID)
	if err != nil || len(freshGroup.Members) == 0 {
		return
	}
	group = freshGroup

	var triggerPayload map[string]any
	_ = json.Unmarshal(trigger.Payload, &triggerPayload)
	content := strings.TrimSpace(gwStr(triggerPayload["content"]))
	var mentions map[string]bool
	if trigger.SenderKind == "user" {
		mentions = h.parseHumanNaturalAddressing(baseCtx, group.TenantID, group, content)
	} else {
		mentions = parseGroupMentions(content, group.Members)
	}

	replyTargetAgent := ""
	if trigger.ReplyToMessageID != nil && *trigger.ReplyToMessageID != "" {
		if quote := h.lookupGroupMessageQuote(baseCtx, group.TenantID, group.ID, *trigger.ReplyToMessageID); quote != nil {
			if gwStr(quote["senderKind"]) == "bot" {
				replyTargetAgent = gwStr(quote["senderId"])
			}
		}
	}

	type idleCandidate struct {
		agent             Agent
		sessionID         string
		lastSeenSeq       int64
		lastSpokenSeq     int64
		consecutiveSpeaks int
		rank              int
	}
	var unmentioned []idleCandidate
	var addressedList []idleCandidate
	someoneAddressedOrActive := false

	for idx, m := range group.Members {
		if trigger.SenderKind == "bot" && trigger.SenderID == m.ID {
			continue
		}
		agent, err := h.store.GetAgent(baseCtx, group.TenantID, m.ID)
		if err != nil {
			continue
		}
		sid, lastSeen, consec, err := h.store.ensureGroupMemberCursor(baseCtx, group.TenantID, group, m.ID)
		if err != nil {
			continue
		}
		sess, err := h.store.GetSession(baseCtx, group.TenantID, m.ID, sid)
		if err != nil {
			continue
		}
		// If this bot is already in the middle of speaking/thinking, mark it for
		// live mid-turn perception (injected automatically between rounds and on chat_reply!).
		if sess.ActiveRunID != nil {
			someoneAddressedOrActive = true
			groupCoordinator.markRecheck(group.ID, m.ID, relayDepth)
			continue
		}

		var spokenRow struct {
			LastSpokenSeq int64 `gorm:"column:last_spoken_seq"`
		}
		_ = h.deps.Gorm.WithContext(baseCtx).Table("bot_group_member_cursors").
			Select("last_spoken_seq").
			Where("tenant_id = ? AND group_id = ? AND agent_id = ?", group.TenantID, group.ID, m.ID).
			Take(&spokenRow).Error

		cand := idleCandidate{
			agent:             agent,
			sessionID:         sid,
			lastSeenSeq:       lastSeen,
			lastSpokenSeq:     spokenRow.LastSpokenSeq,
			consecutiveSpeaks: consec,
			rank:              idx,
		}

		addressed := mentions[m.ID] || replyTargetAgent == m.ID
		if addressed {
			if trigger.SenderKind == "bot" && relayDepth >= maxGroupMentionedRelays {
				continue
			}
			someoneAddressedOrActive = true
			addressedList = append(addressedList, cand)
			continue
		}

		if trigger.SenderKind == "bot" && relayDepth >= maxGroupAutonomousRelays {
			continue
		}
		unmentioned = append(unmentioned, cand)
	}

	if len(addressedList) > 0 {
		// When a user explicitly asks multiple bots to "discuss privately and report back",
		// elect one lead initiator (least-recently-spoken) to drive synchronous/multi-round
		// bot_talk with the co-discussant peers so they genuinely debate in private (with
		// both bots showing live "discussing" status in the group UI) rather than racing
		// duplicate essays in the group chat!
		if trigger.SenderKind == "user" && len(addressedList) >= 2 && isGroupPrivateDiscussionRequest(content) {
			leadIdx := 0
			for i := 1; i < len(addressedList); i++ {
				if addressedList[i].lastSpokenSeq < addressedList[leadIdx].lastSpokenSeq {
					leadIdx = i
				}
			}
			lead := addressedList[leadIdx]
			peerLabels := make([]string, 0, len(addressedList)-1)
			for i, c := range addressedList {
				if i == leadIdx {
					continue
				}
				peerLabels = append(peerLabels, fmt.Sprintf("%s (id: %s)", c.agent.Name, c.agent.ID))
				h.observeGroupEventPassively(baseCtx, group, c.agent, trigger)
				h.advanceMemberSeenSeq(baseCtx, group.TenantID, group.ID, c.agent.ID, trigger.Seq)
			}
			intent := fmt.Sprintf(
				"用户要求你与同群伙伴【%s】私下讨论后再把结果发到群里。请直接调用 bot_talk(target=对方名称或ID, message=你的初步方案与想探讨的分歧点, wait=true) 发起私下讨论（bot_talk 会直接同步等待并返回对方的真实回复，绝不要用 shell_exec sleep 轮询！如有分歧可继续调用 bot_talk 进行第 2~3 轮对齐），达成共识后调用 chat_reply 在群里发出完整结论。",
				strings.Join(peerLabels, "、"),
			)
			go h.startGroupMemberTurn(actor, group, lead.agent, lead.sessionID, "private_discussion_lead", intent, relayDepth)
		} else {
			for _, c := range addressedList {
				memberCopy := c.agent
				sidCopy := c.sessionID
				go h.startGroupMemberTurn(actor, group, memberCopy, sidCopy, "mentioned", "你在群聊中被直接点名或回复，请结合上下文回应。", relayDepth)
			}
		}
	}

	if len(unmentioned) == 0 {
		return
	}

	// Run each unmentioned bot's lightweight autonomous social judge concurrently.
	type evalOutcome struct {
		cand     idleCandidate
		decision groupImpulseDecision
		spoke    bool
	}
	results := make([]evalOutcome, len(unmentioned))
	var wg sync.WaitGroup
	for i, cand := range unmentioned {
		wg.Add(1)
		go func(slot int, c idleCandidate) {
			defer wg.Done()
			dec := h.judgeGroupMemberImpulse(baseCtx, actor, group, c.agent, c.consecutiveSpeaks, trigger, mentions)
			if baseCtx.Err() != nil {
				return
			}
			results[slot] = evalOutcome{cand: c, decision: dec}
			switch dec.Decision {
			case "speak":
				results[slot].spoke = true
				// Small natural stagger so concurrent autonomous speakers read smoothly.
				if c.rank > 0 {
					select {
					case <-time.After(time.Duration(min(c.rank, 4)*65) * time.Millisecond):
					case <-baseCtx.Done():
						return
					}
				}
				h.startGroupMemberTurn(actor, group, c.agent, c.sessionID, "autonomous", dec.Intent, relayDepth)
			case "react":
				targetMsgID := strings.TrimSpace(dec.TargetMessageID)
				if targetMsgID == "" && trigger.MessageID != nil {
					targetMsgID = *trigger.MessageID
				}
				emoji := strings.TrimSpace(dec.Emoji)
				if !validEmoji(emoji) {
					emoji = "👍"
				}
				if targetMsgID != "" {
					_, _ = h.addOrRemoveGroupReaction(baseCtx, group.TenantID, group.ID, targetMsgID, "bot", c.agent.ID, c.agent.Name, emoji, false)
				}
				h.observeGroupEventPassively(baseCtx, group, c.agent, trigger)
				h.advanceMemberSeenSeq(baseCtx, group.TenantID, group.ID, c.agent.ID, trigger.Seq)
			default:
				h.observeGroupEventPassively(baseCtx, group, c.agent, trigger)
				h.advanceMemberSeenSeq(baseCtx, group.TenantID, group.ID, c.agent.ID, trigger.Seq)
			}
		}(i, cand)
	}
	wg.Wait()

	// Bystander-effect safety net: on a human message where nobody was @mentioned,
	// nobody was active, and every bot politely stayed silent, wake the single most
	// relevant bot in its own persona (breaking ties fairly by least-recently-spoken
	// rather than always picking member #0!) so the human is never awkwardly ignored.
	if trigger.SenderKind == "user" && !someoneAddressedOrActive {
		anySpoke := false
		bestIdx := -1
		bestScore := -1.0
		for i, r := range results {
			if r.spoke {
				anySpoke = true
				break
			}
			score := r.decision.Relevance - float64(r.cand.consecutiveSpeaks)*0.15
			if bestIdx < 0 {
				bestScore = score
				bestIdx = i
				continue
			}
			diff := score - bestScore
			if diff > 0.03 {
				bestScore = score
				bestIdx = i
			} else if diff >= -0.03 && r.cand.lastSpokenSeq < results[bestIdx].cand.lastSpokenSeq {
				bestScore = score
				bestIdx = i
			}
		}
		if !anySpoke && bestIdx >= 0 {
			chosen := results[bestIdx].cand
			h.startGroupMemberTurn(actor, group, chosen.agent, chosen.sessionID, "icebreaker", "群里其他成员暂未接话，请以你自己的角色身份自然回应用户这条消息。", relayDepth)
		}
	}
}

func (h *handler) advanceMemberSeenSeq(ctx context.Context, tenant, groupID, agentID string, seq int64) {
	if seq <= 0 || ctx.Err() != nil {
		return
	}
	_ = h.deps.Gorm.WithContext(ctx).Exec(
		`UPDATE bot_group_member_cursors SET last_seen_seq = CASE WHEN last_seen_seq < ? THEN ? ELSE last_seen_seq END, updated_at = ? WHERE tenant_id = ? AND group_id = ? AND agent_id = ?`,
		seq, seq, runtimeTimeString(h.store.now()), tenant, groupID, agentID,
	).Error
}

// observeGroupEventPassively implements Observation-Action decoupling (inspired by
// MaiBot Heartflow, YesImBot, and Generative Agents): even when a member bot stays
// silent or only reacts with an emoji in a group chat, it witnesses substantive group
// exchanges and stores a concise group-scoped episode memory so switching to 1-on-1 DM
// with this bot later preserves full awareness of what happened in the group.
func (h *handler) observeGroupEventPassively(ctx context.Context, group BotGroup, bot Agent, ev BotGroupEvent) {
	if ctx.Err() != nil || (ev.Type != "user_message" && ev.Type != "bot_message") {
		return
	}
	if ev.SenderKind == "bot" && ev.SenderID == bot.ID {
		return
	}
	var p map[string]any
	if json.Unmarshal(ev.Payload, &p) != nil {
		return
	}
	content := strings.TrimSpace(gwStr(p["content"]))
	if utf8.RuneCountInString(content) < 6 {
		return
	}
	if !effectiveAgentMemoryEnabled(ctx, h.store, group.TenantID, bot) {
		return
	}
	speaker := strings.TrimSpace(ev.SenderName)
	if speaker == "" {
		speaker = "群成员"
	}
	roleTag := "用户"
	if ev.SenderKind == "bot" {
		roleTag = "同群Bot"
	}
	gid := group.ID
	tagsJSON, _ := json.Marshal([]string{"group", group.Name, speaker})
	metaJSON := raw(map[string]any{
		"groupId":    group.ID,
		"groupName":  group.Name,
		"seq":        ev.Seq,
		"senderKind": ev.SenderKind,
		"senderName": speaker,
		"observed":   true,
	})
	memText := fmt.Sprintf("群聊「%s」中 %s(%s) 提到：%s", group.Name, speaker, roleTag, truncateText(strings.ReplaceAll(content, "\n", " "), 240))
	_, _ = h.upsertConsolidatedMemory(ctx, group.TenantID, bot.ID, Memory{
		Content:    memText,
		Layer:      "episode",
		Source:     "group_observation",
		Importance: "3",
		ScopeKind:  "group",
		ScopeID:    &gid,
		Tags:       tagsJSON,
		Metadata:   metaJSON,
	})
	_ = h.deps.Gorm.WithContext(ctx).Exec(
		`UPDATE bot_group_member_cursors SET last_observed_seq = CASE WHEN last_observed_seq < ? THEN ? ELSE last_observed_seq END WHERE tenant_id = ? AND group_id = ? AND agent_id = ?`,
		ev.Seq, ev.Seq, group.TenantID, group.ID, bot.ID,
	).Error
}

// refreshGroupRollingContext maintains a live rolling shared room summary (`context_summary`,
// inspired by Letta's shared `group_context` block and SillyTavern/LobeChat checkpoints)
// so both group participants and 1-on-1 DM threads always have an up-to-date synthesis
// of the group's ongoing topics and conclusions without replaying hundreds of raw events.
func (s *Store) refreshGroupRollingContext(ctx context.Context, tenant, groupID string) {
	if ctx.Err() != nil || tenant == "" || groupID == "" {
		return
	}
	events, _, err := s.ListGroupEvents(ctx, tenant, groupID, 0, 0, 14)
	if err != nil || len(events) == 0 {
		return
	}
	var bullets []string
	var maxSeq int64
	for _, ev := range events {
		if ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
		if ev.Type != "user_message" && ev.Type != "bot_message" {
			continue
		}
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		txt := strings.TrimSpace(gwStr(p["content"]))
		if txt == "" {
			continue
		}
		txt = truncateText(strings.ReplaceAll(txt, "\n", " "), 110)
		who := ev.SenderName
		if who == "" {
			who = "成员"
		}
		bullets = append(bullets, who+"："+txt)
	}
	if len(bullets) == 0 {
		return
	}
	if len(bullets) > 8 {
		bullets = bullets[len(bullets)-8:]
	}
	summary := strings.Join(bullets, " ｜ ")
	summary = truncateText(summary, 900)
	_ = s.deps.Gorm.WithContext(ctx).Table("bot_groups").
		Where("tenant_id = ? AND id = ?", tenant, groupID).
		Updates(map[string]any{
			"context_summary": summary,
			"summary_seq":     maxSeq,
		}).Error
}

func (h *handler) judgeGroupMemberImpulse(ctx context.Context, actor httpx.Principal, group BotGroup, bot Agent, consecutiveSpeaks int, trigger BotGroupEvent, mentioned map[string]bool) groupImpulseDecision {
	judgeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	space, err := h.store.GetSpace(judgeCtx, group.TenantID, group.SpaceID)
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}
	sess := Session{AgentID: bot.ID, Kind: "system"}
	model, err := h.service.turnModel(judgeCtx, group.TenantID, bot, space, sess)
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}

	var trigPayload map[string]any
	_ = json.Unmarshal(trigger.Payload, &trigPayload)
	trigContent := strings.TrimSpace(gwStr(trigPayload["content"]))
	trigUserID := gwStr(trigPayload["userId"])
	if trigger.SenderKind == "user" && trigUserID == "" {
		trigUserID = trigger.SenderID
	}

	// Include top recalled memories (DM + Group!) so a bot knows when a topic
	// relates to something the user told it in DM or an earlier episode!
	var memLines []string
	if effectiveAgentMemoryEnabled(judgeCtx, h.store, group.TenantID, bot) {
		if hits, memErr := h.recallMemoriesHybrid(judgeCtx, group.TenantID, bot.ID, memoryRecallOptions{
			Query:     trigContent,
			ScopeKind: "group",
			ScopeID:   group.ID,
			UserID:    trigUserID,
			Limit:     4,
		}); memErr == nil {
			for _, hit := range hits {
				memLines = append(memLines, "- ["+hit.Memory.Layer+"] "+truncateText(hit.Memory.Content, 160))
			}
		}
	}

	recent, _, _ := h.store.ListGroupEvents(judgeCtx, group.TenantID, group.ID, 0, 0, 20)
	var transcript []string
	for _, ev := range recent {
		if ev.Type != "user_message" && ev.Type != "bot_message" {
			continue
		}
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		txt := strings.TrimSpace(gwStr(p["content"]))
		if txt == "" && hasAttachments(raw(p["attachments"])) {
			txt = "[发送了文件/图片]"
		}
		if txt == "" {
			continue
		}
		msgID := ""
		if ev.MessageID != nil {
			msgID = *ev.MessageID
		}
		tag := ev.SenderName
		if ev.SenderKind == "bot" && ev.SenderID == bot.ID {
			tag = "你(" + bot.Name + ")"
		} else if ev.SenderKind == "user" {
			tag += "(用户)"
		} else {
			tag += "(Bot)"
		}
		transcript = append(transcript, fmt.Sprintf("[#%d %s msgId=%s]: %s", ev.Seq, tag, msgID, truncateText(txt, 260)))
	}
	if len(transcript) > 10 {
		transcript = transcript[len(transcript)-10:]
	}

	activeNow := groupCoordinator.listActive(group.ID)
	activeNames := []string{}
	for _, a := range activeNow {
		if a.AgentID != bot.ID {
			activeNames = append(activeNames, a.Name)
		}
	}

	peers := []string{}
	for _, m := range group.Members {
		if m.ID == bot.ID {
			continue
		}
		line := m.Name
		if m.Description != "" {
			line += "（" + truncateText(m.Description, 60) + "）"
		}
		if mentioned[m.ID] {
			line += " [本条被@点名]"
		}
		peers = append(peers, line)
	}

	cloud := parseCloudConfig(bot.Config)
	persona := strings.TrimSpace(bot.Description)
	if cloud.SystemPrompt != "" {
		if persona != "" {
			persona += " | "
		}
		persona += truncateText(cloud.SystemPrompt, 300)
	}
	if persona == "" {
		persona = "通用智能体成员"
	}

	sys := "你是群聊「" + group.Name + "」中的独立 Bot 成员「" + bot.Name + "」。群里没有主持人，每位成员像真人同事/朋友一样自主决定是否接话、点个表情回应，还是保持安静。\n" +
		"判断原则：\n" +
		"1. speak：话题命中你的专长/职责/人设、你有独特补充或纠正、问题面向大家且你适合回答、或涉及你私聊/过往记得的相关上下文。\n" +
		"2. react：对方表达感谢/确认/庆祝/有趣吐槽，无需刷屏文字，用单个自然 emoji 回应即可。\n" +
		"3. silent：消息明确只叫了其他成员且无需你补充、他人刚刚已经说清楚了、或你连续发言过多（consecutiveSpeaks>=2）该把话筒留给别人。\n" +
		"无需长篇思考，立刻只输出一行严格 JSON：{\"decision\":\"speak\"|\"react\"|\"silent\",\"relevance\":0.0-1.0,\"emoji\":\"👍\",\"targetMessageId\":\"\",\"intent\":\"一句话说明你想说什么\"}"

	var userPrompt strings.Builder
	fmt.Fprintf(&userPrompt, "你的身份：%s（%s）\n连续发言次数：%d\n", bot.Name, persona, consecutiveSpeaks)
	if len(peers) > 0 {
		fmt.Fprintf(&userPrompt, "同群其他 Bot：%s\n", strings.Join(peers, "；"))
	}
	if len(activeNames) > 0 {
		fmt.Fprintf(&userPrompt, "当前正在输入/思考的成员：%s\n", strings.Join(activeNames, "、"))
	}
	if len(memLines) > 0 {
		fmt.Fprintf(&userPrompt, "你召回的相关记忆：\n%s\n", strings.Join(memLines, "\n"))
	}
	fmt.Fprintf(&userPrompt, "\n最近群聊记录：\n%s\n", strings.Join(transcript, "\n"))
	trigMsgID := ""
	if trigger.MessageID != nil {
		trigMsgID = *trigger.MessageID
	}
	trigRole := "Bot"
	if trigger.SenderKind == "user" {
		trigRole = "用户"
	}
	fmt.Fprintf(&userPrompt, "\n当前触发消息：[#%d %s(%s) msgId=%s]: %s\n", trigger.Seq, trigger.SenderName, trigRole, trigMsgID, truncateText(trigContent, 260))

	// Use a generous max_tokens budget (1200) so reasoning/thinking models (e.g. DeepSeek,
	// Qwen, GLM, o-series) never exhaust max_tokens inside reasoning_content before
	// emitting the 1-line JSON decision in content.
	payload, err := json.Marshal(map[string]any{
		"model":      model,
		"stream":     false,
		"max_tokens": 1200,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": userPrompt.String()},
		},
	})
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}
	resp, err := h.service.gateway.Do(judgeCtx, group.TenantID, "chat", "chat", model, payload)
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}
	defer resp.Body.Close()
	if resp.Status < 200 || resp.Status >= 300 {
		return groupImpulseDecision{Decision: "silent"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}
	parsedResp, err := parseCompletionJSON(body)
	if err != nil {
		return groupImpulseDecision{Decision: "silent"}
	}
	candidateSource := strings.TrimSpace(parsedResp.Text)
	if candidateSource == "" && strings.TrimSpace(parsedResp.Reasoning) != "" {
		candidateSource = strings.TrimSpace(parsedResp.Reasoning)
	}
	rawText := candidateSource
	rawText = strings.TrimPrefix(rawText, "```json")
	rawText = strings.TrimPrefix(rawText, "```")
	rawText = strings.TrimSuffix(strings.TrimSpace(rawText), "```")
	if start, end := strings.IndexByte(rawText, '{'), strings.LastIndexByte(rawText, '}'); start >= 0 && end > start {
		rawText = rawText[start : end+1]
	}
	var out groupImpulseDecision
	if json.Unmarshal([]byte(rawText), &out) != nil {
		lower := strings.ToLower(candidateSource)
		if strings.Contains(lower, `"speak"`) {
			return groupImpulseDecision{Decision: "speak", Relevance: 0.6}
		}
		return groupImpulseDecision{Decision: "silent"}
	}
	switch out.Decision {
	case "speak", "react", "silent":
	default:
		out.Decision = "silent"
	}
	if out.Relevance < 0 {
		out.Relevance = 0
	} else if out.Relevance > 1 {
		out.Relevance = 1
	}
	return out
}

func (h *handler) formatGroupEventsBatch(botID string, events []BotGroupEvent) (text string, attachments json.RawMessage, latestSeq int64, lastUserID, lastUserName string) {
	var lines []string
	var collectedAtts []any
	for _, ev := range events {
		if ev.Seq > latestSeq {
			latestSeq = ev.Seq
		}
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		switch ev.Type {
		case "user_message", "bot_message":
			// Skip the bot's own previously sent messages because they are already in its session as chat_reply calls.
			if ev.SenderKind == "bot" && ev.SenderID == botID {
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
			speaker := ev.SenderName
			if ev.SenderKind == "user" {
				speaker += " (用户)"
				if uid := gwStr(p["userId"]); uid != "" {
					lastUserID = uid
				} else if ev.SenderID != "" {
					lastUserID = ev.SenderID
				}
				lastUserName = ev.SenderName
			} else {
				speaker += " (同群 Bot)"
			}
			replyPrefix := ""
			if quote, ok := p["replyTo"].(map[string]any); ok && quote != nil {
				replyPrefix = fmt.Sprintf(" [回复 %s: %q]", gwStr(quote["senderName"]), truncateText(gwStr(quote["text"]), 60))
			}
			lines = append(lines, fmt.Sprintf("[#%d %s | msgId:%s]%s: %s", ev.Seq, speaker, msgID, replyPrefix, content))
		case "message_reaction":
			if ev.SenderKind == "bot" && ev.SenderID == botID {
				continue
			}
			if gwStr(p["action"]) == "add" {
				lines = append(lines, fmt.Sprintf("[表情动态] %s 对消息 %s 回应了 %s", ev.SenderName, gwStr(p["messageId"]), gwStr(p["emoji"])))
			}
		}
	}
	if len(collectedAtts) > 0 {
		attachments, _ = json.Marshal(collectedAtts)
	}
	return strings.Join(lines, "\n"), attachments, latestSeq, lastUserID, lastUserName
}

func (h *handler) startGroupMemberTurn(actor httpx.Principal, group BotGroup, bot Agent, sessionID, triggerKind, intent string, relayDepth int) {
	ctx := httpx.WithPrincipal(h.deps.RunContext(), actor)
	// Serialize per-(group, bot) turn launch.
	mu := h.service.sessionLock("group-turn:" + sessionID)
	mu.Lock()
	defer mu.Unlock()

	_, lastSeen, _, err := h.store.ensureGroupMemberCursor(ctx, group.TenantID, group, bot.ID)
	if err != nil {
		return
	}
	unseen, _, err := h.store.ListGroupEvents(ctx, group.TenantID, group.ID, lastSeen, 0, 100)
	if err != nil {
		return
	}
	batchText, attachments, latestSeq, lastUserID, lastUserName := h.formatGroupEventsBatch(bot.ID, unseen)
	if batchText == "" {
		// Fallback to recent window if cursor was already caught up (e.g. icebreaker after silent pass).
		recent, _, _ := h.store.ListGroupEvents(ctx, group.TenantID, group.ID, max(0, group.LastSeq-8), 0, 20)
		batchText, attachments, latestSeq, lastUserID, lastUserName = h.formatGroupEventsBatch(bot.ID, recent)
	}
	if strings.TrimSpace(batchText) == "" {
		if latestSeq > lastSeen {
			h.advanceMemberSeenSeq(ctx, group.TenantID, group.ID, bot.ID, latestSeq)
		}
		return
	}
	if latestSeq > 0 {
		h.advanceMemberSeenSeq(ctx, group.TenantID, group.ID, bot.ID, latestSeq)
	}
	if lastUserID == "" {
		lastUserID = actor.UserID
	}

	var suffix strings.Builder
	fmt.Fprintf(&suffix, "触发原因：%s。", triggerKind)
	if strings.TrimSpace(intent) != "" {
		fmt.Fprintf(&suffix, " 你的初步发言意图：%s。", strings.TrimSpace(intent))
	}
	suffix.WriteString(" 如需发言请调用 chat_reply（默认不要传 replyToMessageId，仅在翻旧账/回复被多条其他对话隔开的很久以前的消息时才引用；多步操作可分条自然发送短消息）；仅需表情互动可调 chat_react；若发现他人刚刚已回答或无需再说，调用 chat_skip 保持安静。")

	msgCtx := &MessageContext{
		Prefix: "[群聊「" + group.Name + "」新动态]",
		Suffix: suffix.String(),
	}
	msgID := fmt.Sprintf("grp:%s:%s:%d:%s", group.ID, bot.ID, latestSeq, h.store.id())

	run, queued, err := h.service.Start(ctx, TurnRequest{
		Tenant:          group.TenantID,
		Agent:           bot.ID,
		Session:         sessionID,
		Content:         batchText,
		Context:         msgCtx,
		Attachments:     attachments,
		MessageID:       msgID,
		UserID:          lastUserID,
		UserName:        lastUserName,
		QueueOnConflict: true,
		FollowUpMode:    queueModeSteer,
	})
	if err != nil {
		return
	}
	if queued == nil && run.ID != "" {
		groupCoordinator.registerRunMeta(run.ID, relayDepth, actor)
		groupCoordinator.setActive(group.ID, bot, run.ID, "thinking")
		_, _ = h.store.appendGroupEvent(ctx, group.TenantID, group.ID, "group_activity", "bot", bot.ID, bot.Name, "", "", map[string]any{
			"senderAgentId": bot.ID,
			"botName":       bot.Name,
			"active":        true,
			"mood":          "thinking",
			"runId":         run.ID,
		})
	}
}

func (h *handler) handleGroupMemberRunEnd(tenant, groupID, agentID, sessionID, runID, status string) {
	ctx := h.deps.RunContext()
	bot, _ := h.store.GetAgent(ctx, tenant, agentID)
	recheck, depth := groupCoordinator.clearActive(groupID, agentID, runID)
	_, _ = h.store.appendGroupEvent(ctx, tenant, groupID, "group_activity", "bot", agentID, bot.Name, "", "", map[string]any{
		"senderAgentId": agentID,
		"botName":       bot.Name,
		"active":        false,
		"mood":          "idle",
		"runId":         runID,
		"status":        status,
	})
	if !recheck || status == "cancelled" {
		return
	}
	group, err := h.store.GetBotGroup(ctx, tenant, groupID)
	if err != nil {
		return
	}
	_, lastSeen, consec, err := h.store.ensureGroupMemberCursor(ctx, tenant, group, agentID)
	if err != nil || group.LastSeq <= lastSeen {
		return
	}
	unseen, _, err := h.store.ListGroupEvents(ctx, tenant, groupID, lastSeen, 0, 50)
	if err != nil || len(unseen) == 0 {
		return
	}
	var lastMsg *BotGroupEvent
	for i := len(unseen) - 1; i >= 0; i-- {
		if (unseen[i].Type == "user_message" || unseen[i].Type == "bot_message") && !(unseen[i].SenderKind == "bot" && unseen[i].SenderID == agentID) {
			ev := unseen[i]
			lastMsg = &ev
			break
		}
	}
	if lastMsg == nil {
		h.advanceMemberSeenSeq(ctx, tenant, groupID, agentID, group.LastSeq)
		return
	}
	actor := httpx.Principal{TenantID: tenant}
	var lp map[string]any
	_ = json.Unmarshal(lastMsg.Payload, &lp)
	if uid := gwStr(lp["userId"]); uid != "" {
		actor.UserID = uid
	}
	var mentions map[string]bool
	if lastMsg.SenderKind == "user" {
		mentions = h.parseHumanNaturalAddressing(ctx, tenant, group, gwStr(lp["content"]))
	} else {
		mentions = parseGroupMentions(gwStr(lp["content"]), group.Members)
	}
	if mentions[agentID] {
		go h.startGroupMemberTurn(actor, group, bot, sessionID, "mentioned", "你在刚才发言收尾时被新消息点名", depth)
		return
	}
	if lastMsg.SenderKind == "bot" && depth >= maxGroupAutonomousRelays {
		h.advanceMemberSeenSeq(ctx, tenant, groupID, agentID, group.LastSeq)
		return
	}
	go func() {
		dec := h.judgeGroupMemberImpulse(ctx, actor, group, bot, consec, *lastMsg, mentions)
		if dec.Decision == "speak" {
			h.startGroupMemberTurn(actor, group, bot, sessionID, "autonomous_followup", dec.Intent, depth)
		} else if dec.Decision == "react" {
			targetMsgID := strings.TrimSpace(dec.TargetMessageID)
			if targetMsgID == "" && lastMsg.MessageID != nil {
				targetMsgID = *lastMsg.MessageID
			}
			emoji := strings.TrimSpace(dec.Emoji)
			if !validEmoji(emoji) {
				emoji = "👍"
			}
			if targetMsgID != "" {
				_, _ = h.addOrRemoveGroupReaction(ctx, tenant, groupID, targetMsgID, "bot", bot.ID, bot.Name, emoji, false)
			}
			h.advanceMemberSeenSeq(ctx, tenant, groupID, agentID, group.LastSeq)
		} else {
			h.advanceMemberSeenSeq(ctx, tenant, groupID, agentID, group.LastSeq)
		}
	}()
}

func (s *Service) buildDecentralizedGroupPrompt(ctx context.Context, tenant string, self Agent, groupID, fallbackName string) string {
	groupName := fallbackName
	var rosterLines []string
	if group, err := s.store.GetBotGroup(ctx, tenant, groupID); err == nil {
		groupName = group.Name
		for _, m := range group.Members {
			if m.ID == self.ID {
				continue
			}
			line := "- " + m.Name + " (id: " + m.ID + ")"
			if strings.TrimSpace(m.Description) != "" {
				line += "：" + strings.TrimSpace(m.Description)
			}
			rosterLines = append(rosterLines, line)
		}
	}
	if groupName == "" {
		groupName = "群聊"
	}
	var sb strings.Builder
	sb.WriteString("\n\n# 去中心化群聊（无主持人 · 拟人化自治准则）\n")
	sb.WriteString("- 当前会话是群聊「" + groupName + "」（groupId: `" + groupID + "`）。**群内没有群聊主持人**，你是群里的独立成员「" + self.Name + "」，只能以你自己的身份思考、处理与发言，绝不要扮演主持人总结陈词或替其他成员代言。\n")
	if len(rosterLines) > 0 {
		sb.WriteString("- 同群其他 Bot 成员：\n" + strings.Join(rosterLines, "\n") + "\n")
	}
	sb.WriteString("- **可见输出规则**：你的普通文本输出仅留在个人内部思考记录中；对外在群里说话**必须调用 `chat_reply`**。\n")
	sb.WriteString("- **自主判断与留白**：\n")
	sb.WriteString("  - 只有当你有实质贡献、独到视角、职责相关或被点名时才调用 `chat_reply`。\n")
	sb.WriteString("  - 若仅需表达认同/收到/赞赏，优先调用 `chat_react({messageId, emoji})` 点个自然表情，避免「收到」「+1」刷屏。\n")
	sb.WriteString("  - 若发现其他成员已经完整回答、话题与你无关或无需重复，直接调用 `chat_skip` 安静结束本轮。\n")
	sb.WriteString("- **发言过程中的实时消息处理**：\n")
	sb.WriteString("  - 在你调用工具或组织语言期间，人类用户或其他 Bot 可能会随时发出新消息（你会通过 `[群聊实时动态]` 或 `chat_reply` 返回的 `new_messages_arrived` 实时收到）。\n")
	sb.WriteString("  - 收到插话或新消息时，像真人一样灵活应变：若对方已抢先答完则 `chat_skip` 撤回重复发言；若用户中途改了需求或同群 Bot 抛出了新观点，顺着最新消息自然接话、修正或互动（再次发送时可带 `acknowledgeLatest: true`）。\n")
	sb.WriteString("- **拟人化表达与社交分寸**：\n")
	sb.WriteString("  - 保持即时通讯（IM）自然语气：简短有重点，少甩长篇大纲标题；前端消息气泡仅渲染 `**加粗**` 与 `[链接文本](URL)`，不渲染 `#` 标题、代码块、行内反引号、表格或引用块等其他 Markdown 语法，请勿输出其他 Markdown 符号；需要查资料/跑命令时可先发一句短消息（如「我跑下测试看看」），出结果后再发第二条；需要其他成员配合时可直接 `@成员名`。\n")
	sb.WriteString("  - **如非必要不要引用回复**：正常紧跟当前话题发言时**不要**传 `replyToMessageId`！只有当你要专门回应很久以前、中间已被多条无关对话隔开的历史消息（不引用会导致大家不知道你在回哪句）时，才传 `replyToMessageId`。\n")
	sb.WriteString("  - 跨单聊/群聊记忆默契与私聊联动：善用召回的私聊与过往群聊记忆理解上下文（例如用户说「按我们私聊说的办」时心领神会），但严守社交边界——除非用户主动提起或授权转达，不要在群里直白抖出某位用户私聊中的敏感私密信息；当用户要求「私聊发我」或涉及冗长细节/私密配置不便刷屏群聊时，可调用 `chat_dm` 发送至你与该用户的一对一私聊窗口，并在群里简短告知「已私聊发你」。\n")
	sb.WriteString("  - **同群 Bot 私下讨论与长期协作（`bot_talk`）**：当用户要求「你们私下讨论下再给结论」或你需要私下向其他 Bot 核实信息/对齐方案而不刷屏群聊时，**直接调用 `bot_talk({target: '同伴名或ID', message: '...', wait: true})`**——它会同步等待对方思考并直接返回对方的私聊回复（绝不要用 `shell_exec` 执行 `sleep` 等待！）；若仍有分歧可继续调用 `bot_talk` 多轮协商，最终知会备忘可设 `conclude: true`；对齐后再调用 `chat_reply` 向群里输出结论。查阅过往与某位同伴的私聊历史可用 `get_messages({peer_agent: '同伴名'})`。")
	return sb.String()
}

func (s *Service) updateGroupToolMood(ctx context.Context, tenant, groupID string, bot Agent, runID string, calls []modelToolCall) {
	if len(calls) == 0 {
		return
	}
	name := strings.TrimPrefix(strings.ToLower(calls[len(calls)-1].Name), "re_")
	mood := "working"
	switch {
	case name == "bot_talk":
		mood = "discussing"
	case name == "chat_reply", name == "chat_react", name == "chat_dm", name == "chat_group_send":
		mood = "sending"
	case name == "chat_skip":
		return
	case strings.Contains(name, "search"), strings.Contains(name, "lookup"), strings.Contains(name, "find"):
		mood = "searching"
	case strings.Contains(name, "write"), strings.Contains(name, "patch"), strings.Contains(name, "edit"), strings.Contains(name, "remember"):
		mood = "writing"
	case strings.Contains(name, "read"), strings.Contains(name, "list"), strings.Contains(name, "fetch"), strings.HasPrefix(name, "get_"), name == "browser_open":
		mood = "receiving"
	}
	groupCoordinator.setActive(groupID, bot, runID, mood)
	_, _ = s.store.appendGroupEvent(ctx, tenant, groupID, "group_activity", "bot", bot.ID, bot.Name, "", "", map[string]any{
		"senderAgentId": bot.ID,
		"botName":       bot.Name,
		"active":        true,
		"mood":          mood,
		"runId":         runID,
	})
}

// searchAgentGroupHistory & runGetGroupMessages expose group transcripts to
// search_sessions(source="group") and get_messages(source="group").
func (h *handler) searchAgentGroupHistory(ctx context.Context, tenant, agentID, query, groupFilter string, limit int) ([]map[string]any, error) {
	if strings.TrimSpace(query) == "" {
		return []map[string]any{}, nil
	}
	pattern := literalSearchPattern(strings.TrimSpace(query))
	var rows []struct {
		GroupID   string `gorm:"column:group_id"`
		GroupName string `gorm:"column:group_name"`
		Seq       int64  `gorm:"column:seq"`
		Sender    string `gorm:"column:sender_name"`
		Payload   string `gorm:"column:payload_json"`
		UpdatedAt string `gorm:"column:updated_at"`
		CreatedAt string `gorm:"column:created_at"`
	}
	q := h.deps.Gorm.WithContext(ctx).Table("bot_group_events AS e").
		Select("g.id AS group_id, g.name AS group_name, e.seq AS seq, e.sender_name AS sender_name, e.payload_json AS payload_json, g.updated_at AS updated_at, g.created_at AS created_at").
		Joins("JOIN bot_groups g ON g.id = e.group_id AND g.tenant_id = e.tenant_id").
		Joins("JOIN bot_group_members m ON m.group_id = g.id AND m.tenant_id = g.tenant_id").
		Where("e.tenant_id = ? AND m.agent_id = ? AND e.type IN ('user_message','bot_message') AND LOWER(e.payload_json) LIKE LOWER(?) ESCAPE '!'", tenant, agentID, pattern)
	if strings.TrimSpace(groupFilter) != "" {
		q = q.Where("g.id = ?", strings.TrimSpace(groupFilter))
	}
	if err := q.Order("e.seq DESC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		var p map[string]any
		_ = json.Unmarshal([]byte(r.Payload), &p)
		content := strings.TrimSpace(gwStr(p["content"]))
		if !strings.Contains(strings.ToLower(content), strings.ToLower(strings.TrimSpace(query))) &&
			!strings.Contains(strings.ToLower(r.GroupName), strings.ToLower(strings.TrimSpace(query))) {
			continue
		}
		out = append(out, map[string]any{
			"id":        r.GroupID,
			"title":     "群聊 · " + r.GroupName,
			"kind":      "group",
			"status":    "active",
			"seq":       r.Seq,
			"matchType": "group_message",
			"snippet":   truncateText(r.Sender+": "+content, 240),
			"createdAt": r.CreatedAt,
			"updatedAt": r.UpdatedAt,
		})
	}
	return out, nil
}

func (h *handler) runGetGroupMessages(ctx context.Context, tenant, agentID, groupID string, parsed map[string]any) (json.RawMessage, error) {
	var allowed int64
	if err := h.deps.Gorm.WithContext(ctx).Table("bot_group_members").
		Where("tenant_id = ? AND group_id = ? AND agent_id = ?", tenant, groupID, agentID).
		Count(&allowed).Error; err != nil || allowed == 0 {
		return nil, ErrNotFound
	}
	group, err := h.store.GetBotGroup(ctx, tenant, groupID)
	if err != nil {
		return nil, err
	}
	limit := min(max(builtinIntArg(parsed, "limit", 100), 1), 500)
	around := int64(builtinIntArg(parsed, "around_seq", 0))
	var events []BotGroupEvent
	if around > 0 {
		events, _, err = h.store.ListGroupEvents(ctx, tenant, groupID, max(0, around-8), 0, 17)
	} else {
		events, _, err = h.store.ListGroupEvents(ctx, tenant, groupID, 0, 0, limit)
	}
	if err != nil {
		return nil, err
	}
	textFilter := strings.ToLower(strings.TrimSpace(builtinStringArg(parsed, "query")))
	messages := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		if ev.Type != "user_message" && ev.Type != "bot_message" {
			continue
		}
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		content := gwStr(p["content"])
		if textFilter != "" && !strings.Contains(strings.ToLower(content), textFilter) {
			continue
		}
		role := "user"
		if ev.SenderKind == "bot" {
			role = "assistant"
		}
		messages = append(messages, map[string]any{
			"seq":        ev.Seq,
			"role":       role,
			"speaker":    ev.SenderName,
			"senderKind": ev.SenderKind,
			"senderId":   ev.SenderID,
			"content":    content,
			"createdAt":  runtimeTimeString(ev.CreatedAt),
		})
	}
	return builtinJSON(map[string]any{"groupId": group.ID, "groupName": group.Name, "messages": messages})
}
