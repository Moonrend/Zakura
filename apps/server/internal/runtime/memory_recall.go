// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func gormExprAddOne(column string) clause.Expr {
	return gorm.Expr(column + " + 1")
}

type memoryRecallContextKey struct{}

type memoryTurnScope struct {
	UserID    string
	UserName  string
	AgentID   string
	SpaceID   string
	ScopeKind string // "dm", "group", "chat", or botMemoryScope
	ScopeID   string // groupId, sessionId, or Bot space/project tuple
	GroupName string
}

func withMemoryTurnScope(ctx context.Context, scope memoryTurnScope) context.Context {
	return context.WithValue(ctx, memoryRecallContextKey{}, scope)
}

func memoryTurnScopeFromContext(ctx context.Context) memoryTurnScope {
	scope, _ := ctx.Value(memoryRecallContextKey{}).(memoryTurnScope)
	return scope
}

type memoryRecallOptions struct {
	Query       string
	Layer       string
	ScopeKind   string
	ScopeID     string
	StrictScope bool
	UserID      string
	Limit       int
	Reinforce   bool
}

type recallIntent struct {
	groupCue   bool
	dmCue      bool
	recencyCue bool
}

var recallStopwords = map[string]bool{
	"刚才": true, "刚刚": true, "请问": true, "一下": true, "怎么": true,
	"什么": true, "那个": true, "这个": true, "我们": true, "你们": true,
	"他们": true, "觉得": true, "可以": true, "不是": true, "没有": true,
	"一个": true, "还是": true, "就是": true, "然后": true, "知道": true,
	"记得": true, "看看": true, "说说": true, "群里": true, "群聊": true,
	"私聊": true, "单聊": true, "私下": true, "今天": true, "昨天": true,
	"上次": true, "之前": true, "最近": true, "the": true, "and": true,
	"for": true, "that": true, "this": true, "with": true, "what": true,
	"about": true, "from": true, "have": true,
}

func detectRecallIntent(query string) recallIntent {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return recallIntent{}
	}
	var out recallIntent
	for _, cue := range []string{"群里", "群聊", "在群", "讨论群", "群内", "group chat", "in the group"} {
		if strings.Contains(q, cue) {
			out.groupCue = true
			break
		}
	}
	if !out.groupCue && strings.Contains(q, "群") {
		out.groupCue = true
	}
	for _, cue := range []string{"私聊", "单聊", "私下", "单独", "私信", "悄悄", "dm", "private chat"} {
		if strings.Contains(q, cue) {
			out.dmCue = true
			break
		}
	}
	for _, cue := range []string{"刚才", "刚刚", "方才", "今天", "昨天", "上次", "之前", "最近", "just now", "earlier", "last time", "remember"} {
		if strings.Contains(q, cue) {
			out.recencyCue = true
			break
		}
	}
	return out
}

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		(r >= 0x3040 && r <= 0x30ff) ||
		(r >= 0xac00 && r <= 0xd7af)
}

func tokenizeRecallText(text string, filterStopwords bool) []string {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil
	}
	tokens := make([]string, 0, 16)
	seen := map[string]bool{}
	emit := func(tok string) {
		if tok == "" || seen[tok] {
			return
		}
		if filterStopwords && recallStopwords[tok] {
			return
		}
		seen[tok] = true
		tokens = append(tokens, tok)
	}

	var asciiBuf strings.Builder
	var cjkBuf []rune
	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		word := strings.Trim(asciiBuf.String(), "-_.")
		asciiBuf.Reset()
		if len(word) >= 2 {
			emit(word)
		}
	}
	flushCJK := func() {
		n := len(cjkBuf)
		if n == 0 {
			return
		}
		if n == 1 {
			emit(string(cjkBuf))
		} else {
			for i := 0; i+1 < n; i++ {
				emit(string(cjkBuf[i : i+2]))
			}
			for i := 0; i+2 < n; i++ {
				emit(string(cjkBuf[i : i+3]))
			}
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range text {
		switch {
		case isCJKRune(r):
			flushASCII()
			cjkBuf = append(cjkBuf, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

func memorySearchableText(m Memory) string {
	var sb strings.Builder
	sb.WriteString(m.Content)
	if len(m.Tags) > 0 && string(m.Tags) != "[]" && string(m.Tags) != "null" {
		var tags []string
		if json.Unmarshal(m.Tags, &tags) == nil && len(tags) > 0 {
			sb.WriteByte(' ')
			sb.WriteString(strings.Join(tags, " "))
		}
	}
	if len(m.Metadata) > 0 && string(m.Metadata) != "{}" && string(m.Metadata) != "null" {
		var meta map[string]any
		if json.Unmarshal(m.Metadata, &meta) == nil {
			for _, key := range []string{"groupName", "topic", "channel", "title", "senderName"} {
				if v, ok := meta[key].(string); ok && v != "" {
					sb.WriteByte(' ')
					sb.WriteString(v)
				}
			}
			if rawParts, ok := meta["participants"].([]any); ok {
				for _, p := range rawParts {
					if s, ok := p.(string); ok && s != "" {
						sb.WriteByte(' ')
						sb.WriteString(s)
					}
				}
			}
		}
	}
	return sb.String()
}

func memoryVisibleToUser(m Memory, userID string) bool {
	if m.UserID == nil || strings.TrimSpace(*m.UserID) == "" {
		return true
	}
	// User-bound private memories (e.g. learned in 1-on-1 DM) are only visible
	// when the turn involves that same user, never another user.
	return userID != "" && strings.TrimSpace(*m.UserID) == userID
}

type memoryCandidateRow struct {
	ID             string  `gorm:"column:id"`
	AgentID        string  `gorm:"column:agent_id"`
	ProviderID     *string `gorm:"column:provider_id"`
	UserID         *string `gorm:"column:user_id"`
	ScopeKind      string  `gorm:"column:scope_kind"`
	ScopeID        *string `gorm:"column:scope_id"`
	Layer          string  `gorm:"column:layer"`
	Content        string  `gorm:"column:content"`
	Tags           string  `gorm:"column:tags_json"`
	Pinned         bool    `gorm:"column:pinned"`
	Importance     string  `gorm:"column:importance"`
	Source         string  `gorm:"column:source"`
	Metadata       string  `gorm:"column:metadata_json"`
	RecallCount    int     `gorm:"column:recall_count"`
	LastRecalledAt *string `gorm:"column:last_recalled_at"`
	CreatedAt      string  `gorm:"column:created_at"`
	UpdatedAt      string  `gorm:"column:updated_at"`
}

func (c memoryCandidateRow) toMemory() Memory {
	var lastRecalled *time.Time
	if c.LastRecalledAt != nil && *c.LastRecalledAt != "" {
		parsed := parseTime(*c.LastRecalledAt)
		lastRecalled = &parsed
	}
	scopeKind := c.ScopeKind
	if scopeKind == "" {
		scopeKind = "global"
	}
	return Memory{
		ID:             c.ID,
		AgentID:        c.AgentID,
		ProviderID:     c.ProviderID,
		UserID:         c.UserID,
		ScopeKind:      scopeKind,
		ScopeID:        c.ScopeID,
		Layer:          c.Layer,
		Content:        c.Content,
		Tags:           json.RawMessage(c.Tags),
		Pinned:         c.Pinned,
		Importance:     c.Importance,
		Source:         c.Source,
		Metadata:       json.RawMessage(c.Metadata),
		RecallCount:    c.RecallCount,
		LastRecalledAt: lastRecalled,
		CreatedAt:      parseTime(c.CreatedAt),
		UpdatedAt:      parseTime(c.UpdatedAt),
	}
}

// Existing PostgreSQL tables may use boolean for pinned, while fresh schemas use integer.
const memoryPinnedPredicate = "CAST(pinned AS INTEGER) <> 0"

const memoryCandidateColumns = "id,agent_id,provider_id,user_id,scope_kind,scope_id,layer,content,tags_json,pinned,importance,source,metadata_json,recall_count,last_recalled_at,created_at,updated_at"

func (h *handler) loadRecallCandidates(ctx context.Context, tenant, agent string, opts memoryRecallOptions) ([]Memory, error) {
	query := memoryRows(ctx, h.deps.Gorm, tenant, agent).Select(memoryCandidateColumns)
	if opts.Layer != "" {
		query = query.Where("layer = ?", opts.Layer)
	}
	if opts.StrictScope && opts.ScopeKind != "" && opts.ScopeKind != "all" {
		query = query.Where("scope_kind = ?", opts.ScopeKind)
	}
	if opts.StrictScope && opts.ScopeID != "" {
		query = query.Where("scope_id = ?", opts.ScopeID)
	}
	query = query.Order("pinned DESC, updated_at DESC").Session(&gorm.Session{})
	var pinnedRows, recentRows []memoryCandidateRow
	if err := query.Where(memoryPinnedPredicate + " OR layer = 'core'").Limit(20).Scan(&pinnedRows).Error; err != nil {
		return nil, err
	}
	if err := query.Limit(400).Scan(&recentRows).Error; err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(pinnedRows)+len(recentRows))
	out := make([]Memory, 0, len(pinnedRows)+len(recentRows))
	for _, row := range append(pinnedRows, recentRows...) {
		if seen[row.ID] {
			continue
		}
		mem := row.toMemory()
		if !memoryVisibleToUser(mem, opts.UserID) {
			continue
		}
		seen[row.ID] = true
		out = append(out, mem)
	}
	return out, nil
}

func computeBM25Scores(queryTokens []string, candidates []Memory) map[string]float64 {
	scores := make(map[string]float64, len(candidates))
	if len(queryTokens) == 0 || len(candidates) == 0 {
		return scores
	}
	type docInfo struct {
		id     string
		tf     map[string]int
		length int
	}
	docs := make([]docInfo, 0, len(candidates))
	df := make(map[string]int, len(queryTokens))
	totalLen := 0
	for _, m := range candidates {
		toks := tokenizeRecallText(memorySearchableText(m), false)
		tf := make(map[string]int, len(toks))
		for _, tok := range toks {
			tf[tok]++
		}
		for _, qt := range queryTokens {
			if tf[qt] > 0 {
				df[qt]++
			}
		}
		docLen := max(1, len(toks))
		totalLen += docLen
		docs = append(docs, docInfo{id: m.ID, tf: tf, length: docLen})
	}
	avgLen := float64(totalLen) / float64(len(docs))
	const k1 = 1.5
	const b = 0.75
	nDocs := float64(len(docs))
	maxRaw := 0.0
	for _, doc := range docs {
		rawScore := 0.0
		for _, qt := range queryTokens {
			freq := float64(doc.tf[qt])
			if freq == 0 {
				continue
			}
			docFreq := float64(df[qt])
			idf := math.Log(1.0 + (nDocs-docFreq+0.5)/(docFreq+0.5))
			denom := freq + k1*(1.0-b+b*(float64(doc.length)/avgLen))
			rawScore += idf * (freq * (k1 + 1.0)) / denom
		}
		if rawScore > 0 {
			scores[doc.id] = rawScore
			if rawScore > maxRaw {
				maxRaw = rawScore
			}
		}
	}
	if maxRaw > 0 {
		for id, val := range scores {
			// Smooth normalization that preserves distinction between 1-token weak hit and multi-token exact match.
			norm := val / max(maxRaw, 2.5)
			if norm > 1.0 {
				norm = 1.0
			}
			scores[id] = norm
		}
	}
	return scores
}

func (h *handler) recallMemoriesHybrid(ctx context.Context, tenant, agent string, opts memoryRecallOptions) ([]memorySearchHit, error) {
	if scope := memoryTurnScopeFromContext(ctx); scope.ScopeKind == botMemoryScope {
		opts.UserID = scope.UserID
	}
	limit := opts.Limit
	if limit < 1 {
		limit = 8
	}
	if limit > 50 {
		limit = 50
	}
	candidates, err := h.loadRecallCandidates(ctx, tenant, agent, opts)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}

	now := h.store.now()
	query := strings.TrimSpace(opts.Query)
	intent := detectRecallIntent(query)
	queryTokens := tokenizeRecallText(query, true)
	if len(queryTokens) == 0 && query != "" {
		queryTokens = tokenizeRecallText(query, false)
	}

	bm25Map := computeBM25Scores(queryTokens, candidates)
	semanticMap := map[string]float64{}
	hasSemantic := false
	if query != "" {
		if semHits, semErr := h.memoryScoredSearch(ctx, tenant, agent, query, max(limit*3, 20)); semErr == nil && len(semHits) > 0 {
			hasSemantic = true
			for _, hit := range semHits {
				semanticMap[hit.Memory.ID] = hit.Score
			}
		}
	}

	type rankedHit struct {
		hit  memorySearchHit
		rank float64
	}
	lowerQuery := strings.ToLower(query)
	ranked := make([]rankedHit, 0, len(candidates))
	byID := make(map[string]Memory, len(candidates))
	for _, m := range candidates {
		byID[m.ID] = m
		sem := semanticMap[m.ID]
		lex := bm25Map[m.ID]
		if lowerQuery != "" && len([]rune(lowerQuery)) >= 2 && strings.Contains(strings.ToLower(memorySearchableText(m)), lowerQuery) {
			lex = max(lex, 0.95)
		}

		// Temporal decay: episodic chat memories highlight recent interactions;
		// core/preference/fact decay much more slowly.
		ageHours := max(0.0, now.Sub(m.UpdatedAt).Hours())
		halfLifeHours := 720.0 // ~30 days for durable facts/preferences
		if m.Layer == "episode" {
			halfLifeHours = 72.0 // ~3 days half-life for episodic events
		} else if m.Layer == "social" {
			halfLifeHours = 360.0
		}
		recency := math.Exp(-ageHours / halfLifeHours)

		imp := 3
		if parsed, parseErr := strconv.Atoi(strings.TrimSpace(m.Importance)); parseErr == nil && parsed >= 1 && parsed <= 5 {
			imp = parsed
		}
		impBoost := float64(imp-3) * 0.04

		var relevance float64
		if query == "" {
			relevance = 0.35*recency + impBoost
		} else if hasSemantic {
			if sem > 0 {
				relevance = 0.62*sem + 0.28*lex + 0.15
			} else {
				relevance = 0.45 * lex
			}
		} else {
			relevance = 0.78 * lex
		}

		contextBoost := 0.0
		if m.Pinned || m.Layer == "core" {
			contextBoost += 0.52
		}
		if opts.ScopeID != "" && m.ScopeID != nil && *m.ScopeID == opts.ScopeID {
			contextBoost += 0.10
		}
		if intent.groupCue && m.ScopeKind == "group" {
			contextBoost += 0.22
		}
		if intent.dmCue && m.ScopeKind == "dm" {
			contextBoost += 0.22
		}
		if opts.UserID != "" && m.UserID != nil && *m.UserID == opts.UserID {
			contextBoost += 0.08
		}
		recencyWeight := 0.10
		if intent.recencyCue && (m.Layer == "episode" || m.ScopeKind == "group" || m.ScopeKind == "dm") {
			recencyWeight = 0.26
		}

		total := relevance + recencyWeight*recency + impBoost + contextBoost

		// Gate out irrelevant unpinned memories when a specific query was provided,
		// unless the user explicitly asked about recent group/DM context ("刚才群里...").
		contextualEpisodeMatch := intent.recencyCue && ((intent.groupCue && m.ScopeKind == "group") || (intent.dmCue && m.ScopeKind == "dm")) && ageHours <= 48
		if query != "" && !m.Pinned && m.Layer != "core" && sem == 0 && lex == 0 && !contextualEpisodeMatch {
			continue
		}
		if query != "" && !m.Pinned && m.Layer != "core" && total < 0.18 && !contextualEpisodeMatch {
			continue
		}

		displayScore := total
		if sem > 0 {
			displayScore = sem
		}
		ranked = append(ranked, rankedHit{
			hit: memorySearchHit{
				Memory:   m,
				Score:    displayScore,
				Semantic: sem > 0,
			},
			rank: total,
		})
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		if math.Abs(ranked[i].rank-ranked[j].rank) > 1e-6 {
			return ranked[i].rank > ranked[j].rank
		}
		if ranked[i].hit.Memory.Pinned != ranked[j].hit.Memory.Pinned {
			return ranked[i].hit.Memory.Pinned
		}
		return ranked[i].hit.Memory.UpdatedAt.After(ranked[j].hit.Memory.UpdatedAt)
	})
	scored := make([]memorySearchHit, 0, len(ranked))
	for _, r := range ranked {
		scored = append(scored, r.hit)
	}

	// 1-Hop Associative Graph Expansion via memory_edges for top seed hits.
	if len(scored) > 0 && len(scored) < limit {
		scored = h.expandMemoryGraphNeighbors(ctx, tenant, agent, scored, byID, opts, limit)
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}

	if opts.Reinforce && len(scored) > 0 {
		ids := make([]string, 0, len(scored))
		for _, hit := range scored {
			ids = append(ids, hit.Memory.ID)
		}
		nowStr := runtimeTimeString(now)
		_ = memoryRows(ctx, h.deps.Gorm, tenant, agent).Where("id IN ?", ids).
			Updates(map[string]any{
				"recall_count":     gormExprAddOne("recall_count"),
				"last_recalled_at": nowStr,
			}).Error
	}
	return scored, nil
}

func (h *handler) expandMemoryGraphNeighbors(ctx context.Context, tenant, agent string, seeds []memorySearchHit, known map[string]Memory, opts memoryRecallOptions, limit int) []memorySearchHit {
	seedCount := min(len(seeds), 5)
	seedIDs := make([]string, 0, seedCount)
	seedScore := make(map[string]float64, seedCount)
	selected := make(map[string]bool, len(seeds))
	for i, hit := range seeds {
		selected[hit.Memory.ID] = true
		if i < seedCount {
			seedIDs = append(seedIDs, hit.Memory.ID)
			seedScore[hit.Memory.ID] = hit.Score
		}
	}
	var edgeRows []struct {
		FromID string `gorm:"column:from_memory_id"`
		ToID   string `gorm:"column:to_memory_id"`
		Weight string `gorm:"column:weight"`
	}
	err := memoryEdges(ctx, h.deps.Gorm, tenant, agent).
		Select("from_memory_id,to_memory_id,weight").
		Where("from_memory_id IN ? OR to_memory_id IN ?", seedIDs, seedIDs).
		Limit(24).Scan(&edgeRows).Error
	if err != nil || len(edgeRows) == 0 {
		return seeds
	}

	neighborScores := map[string]float64{}
	missingIDs := []string{}
	for _, e := range edgeRows {
		w := 1.0
		if parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(e.Weight), 64); parseErr == nil && parsed > 0 {
			w = min(parsed, 2.0)
		}
		var parentID, neighborID string
		if seedScore[e.FromID] > 0 && !selected[e.ToID] {
			parentID, neighborID = e.FromID, e.ToID
		} else if seedScore[e.ToID] > 0 && !selected[e.FromID] {
			parentID, neighborID = e.ToID, e.FromID
		}
		if neighborID == "" {
			continue
		}
		derived := seedScore[parentID] * 0.72 * min(1.0, w)
		if derived > neighborScores[neighborID] {
			neighborScores[neighborID] = derived
		}
		if _, ok := known[neighborID]; !ok {
			missingIDs = append(missingIDs, neighborID)
		}
	}
	if len(neighborScores) == 0 {
		return seeds
	}
	if len(missingIDs) > 0 {
		var fetched []memoryCandidateRow
		_ = memoryRows(ctx, h.deps.Gorm, tenant, agent).Select(memoryCandidateColumns).
			Where("id IN ?", missingIDs).Scan(&fetched).Error
		for _, row := range fetched {
			mem := row.toMemory()
			if memoryVisibleToUser(mem, opts.UserID) {
				known[mem.ID] = mem
			}
		}
	}
	extras := make([]memorySearchHit, 0, len(neighborScores))
	for id, score := range neighborScores {
		mem, ok := known[id]
		if !ok || !memoryVisibleToUser(mem, opts.UserID) {
			continue
		}
		if opts.Layer != "" && mem.Layer != opts.Layer {
			continue
		}
		if opts.StrictScope && opts.ScopeKind != "" && opts.ScopeKind != "all" && mem.ScopeKind != opts.ScopeKind {
			continue
		}
		if opts.StrictScope && opts.ScopeID != "" && (mem.ScopeID == nil || *mem.ScopeID != opts.ScopeID) {
			continue
		}
		extras = append(extras, memorySearchHit{Memory: mem, Score: score, Semantic: true})
	}
	sort.SliceStable(extras, func(i, j int) bool { return extras[i].Score > extras[j].Score })
	out := append([]memorySearchHit(nil), seeds...)
	for _, ex := range extras {
		if len(out) >= limit {
			break
		}
		out = append(out, ex)
	}
	return out
}

// buildCrossChatDigest bridges recent short-term conversational state between
// 1-on-1 DM/Chat and Space Group Chats for this specific agent, strictly scoped
// to authorized user/Space boundaries.
func (h *handler) buildCrossChatDigest(ctx context.Context, tenant, agentID string, sess Session, userID string) string {
	// Legacy profiles, DM excerpts and group summaries have no project key.
	var origin botOrigin
	_ = json.Unmarshal(sess.Origin, &origin)
	if origin.BotMode || memoryTurnScopeFromContext(ctx).ScopeKind == botMemoryScope {
		return ""
	}
	agent, err := h.store.GetAgent(ctx, tenant, agentID)
	if err != nil || agent.SpaceID == "" {
		return ""
	}
	if userID == "" {
		userID = origin.UserID
	}
	if userID == "" && sess.CreatedByUserID != nil {
		userID = *sess.CreatedByUserID
	}

	db := h.deps.Gorm.WithContext(ctx)
	cutoff := runtimeTimeString(h.store.now().Add(-48 * time.Hour))
	var sections []string

	// 1. Unified per-user relationship profile (inspired by MaiBot person_info & Letta human block),
	// strictly scoped to (tenant, agentID, userID) so User A's profile never leaks to User B.
	if userID != "" {
		if profSection := h.formatUserRelationshipBlock(ctx, tenant, agent.SpaceID, agentID, userID, origin.GroupID); profSection != "" {
			sections = append(sections, profSection)
		}
	}

	// 2. When currently in a Group Chat, surface this room's rolling summary, recent 1-on-1 DM
	// context with the active human speaker (with social tact guidance), plus sibling group activity.
	if origin.Platform == "zakurabot-group" && origin.GroupID != "" {
		if grp, grpErr := h.store.GetBotGroup(ctx, tenant, origin.GroupID); grpErr == nil && strings.TrimSpace(grp.ContextSummary) != "" {
			sections = append(sections, "## 当前群聊滚动记忆摘要（Room Shared Context）\n"+strings.TrimSpace(grp.ContextSummary))
		}
		if userID != "" {
			dmLines := h.recentUserDMExcerpts(ctx, tenant, agentID, userID, cutoff, 6)
			if len(dmLines) > 0 {
				sections = append(sections,
					"## 你与当前发言用户的近期私聊背景（注意社交分寸：可用于心照不宣地理解「按私聊说的办」等上下文或配合偏好；除非用户主动提及，切勿在群内直接外泄私密原话；需要单独发给该用户的内容可调用 `chat_dm` 发往私聊）\n"+strings.Join(dmLines, "\n"))
			}
		}
		groupLines := h.recentGroupExcerptsForAgent(ctx, tenant, agent.SpaceID, agentID, origin.GroupID, cutoff, 2, 4)
		if len(groupLines) > 0 {
			sections = append(sections, "## 你参与的其他群聊近期动态\n"+strings.Join(groupLines, "\n"))
		}
	} else {
		// 3. When in 1-on-1 Bot DM or normal User Chat, bridge shared Space Group Chat topology,
		// rolling group summaries, and recent multi-turn dialogue (including topics you silently
		// observed while lurking!) so "刚才群里聊的..." or "发到群里" works seamlessly.
		if sharedTopology := h.sharedGroupsTopologyForAgent(ctx, tenant, agent.SpaceID, agentID); sharedTopology != "" {
			sections = append(sections, "## 你所在的共同群聊列表（可用 `get_messages(source=\"group\", session_id=groupId)` 查阅完整记录，或应用户要求调用 `chat_group_send` 发消息到群聊）\n"+sharedTopology)
		}
		groupLines := h.recentGroupExcerptsForAgent(ctx, tenant, agent.SpaceID, agentID, "", cutoff, 3, 8)
		if len(groupLines) > 0 {
			sections = append(sections, "## 你所在的群聊近期动态（单聊 ↔ 群聊跨会话实时记忆桥接）\n"+strings.Join(groupLines, "\n"))
		}
		// If currently in normal Agent Chat (not zakurabot DM), also include recent zakurabot DM with the same user.
		if origin.Platform != "zakurabot" && userID != "" {
			dmLines := h.recentUserDMExcerpts(ctx, tenant, agentID, userID, cutoff, 6)
			if len(dmLines) > 0 {
				sections = append(sections, "## 你与该用户在 Bot 私聊中的近期对话\n"+strings.Join(dmLines, "\n"))
			}
		}
	}

	// 4. Surface recent private bot-to-bot discussions (peer-* threads) with Space
	// teammates so the bot immediately remembers private alignment results without
	// wasting multiple list_sessions / get_messages rounds.
	peerLines := h.recentPeerDiscussionsForAgent(ctx, tenant, agent, sess.ID, cutoff, 3, 6)
	if len(peerLines) > 0 {
		sections = append(sections, "## 你与同空间其他 Bot 的近期私下讨论记录（可用 `bot_talk` 继续商讨，或 `get_messages(peer_agent=\"同伴名\")` 查阅完整记录）\n"+strings.Join(peerLines, "\n"))
	}

	if len(sections) == 0 {
		return ""
	}
	_ = db
	return strings.Join(sections, "\n\n")
}

func (h *handler) recentPeerDiscussionsForAgent(ctx context.Context, tenant string, self Agent, excludeSessionID, cutoff string, maxPeers, msgsPerPeer int) []string {
	var peerSessions []struct {
		ID     string `gorm:"column:id"`
		Title  string `gorm:"column:title"`
		Origin string `gorm:"column:origin_json"`
	}
	q := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_sessions").
		Select("id, title, origin_json").
		Where("tenant_id = ? AND agent_id = ? AND id LIKE 'peer-%' AND updated_at >= ?", tenant, self.ID, cutoff)
	if excludeSessionID != "" {
		q = q.Where("id <> ?", excludeSessionID)
	}
	if err := q.Order("updated_at DESC").Limit(maxPeers).Scan(&peerSessions).Error; err != nil || len(peerSessions) == 0 {
		return nil
	}

	var out []string
	for _, ps := range peerSessions {
		var origin botOrigin
		if json.Unmarshal([]byte(ps.Origin), &origin) != nil || origin.BotMode || (origin.SpaceID != "" && origin.SpaceID != self.SpaceID) {
			continue
		}
		peerLabel := strings.TrimPrefix(strings.TrimSpace(ps.Title), "From ")
		if origin.SenderAgentID != "" {
			if peer, err := h.store.GetAgent(ctx, tenant, origin.SenderAgentID); err == nil && strings.TrimSpace(peer.Name) != "" {
				peerLabel = peer.Name
			}
		}
		if peerLabel == "" {
			peerLabel = "同伴 Bot"
		}

		var evs []struct {
			Type    string `gorm:"column:type"`
			Payload string `gorm:"column:payload_json"`
		}
		if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
			Select("type, payload_json").
			Where("session_id = ? AND type IN ('agent_message','bot_message','assistant_message')", ps.ID).
			Order("seq DESC").Limit(msgsPerPeer).Scan(&evs).Error; err != nil || len(evs) == 0 {
			continue
		}
		var lines []string
		for i := len(evs) - 1; i >= 0; i-- {
			var p struct {
				Content       string `json:"content"`
				PeerDirection string `json:"peerDirection"`
			}
			if json.Unmarshal([]byte(evs[i].Payload), &p) != nil || strings.TrimSpace(p.Content) == "" {
				continue
			}
			snippet := strings.Join(strings.Fields(truncateText(strings.TrimSpace(p.Content), 240)), " ")
			if evs[i].Type == "agent_message" {
				lines = append(lines, fmt.Sprintf("  - %s → 你：%s", peerLabel, snippet))
			} else if evs[i].Type == "bot_message" && p.PeerDirection == "outbound" {
				lines = append(lines, fmt.Sprintf("  - 你(%s) → %s：%s", self.Name, peerLabel, snippet))
			} else if evs[i].Type == "assistant_message" {
				lines = append(lines, fmt.Sprintf("  - 你(%s)小结：%s", self.Name, snippet))
			}
		}
		if len(lines) > 0 {
			out = append(out, fmt.Sprintf("【与同伴 Bot「%s」的私聊】\n%s", peerLabel, strings.Join(lines, "\n")))
		}
	}
	return out
}

func (h *handler) recentUserDMExcerpts(ctx context.Context, tenant, agentID, userID, cutoff string, maxMsgs int) []string {
	if userID == "" {
		return nil
	}
	prefix := "zakurabot:" + tenant + ":" + userID + ":%:" + agentID
	var thread struct {
		SessionID string `gorm:"column:session_id"`
		Origin    string `gorm:"column:origin_json"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("agent_channel_threads AS t").
		Select("t.session_id, s.origin_json").
		Joins("JOIN cloud_agent_sessions s ON s.id = t.session_id AND s.tenant_id = t.tenant_id").
		Where("t.tenant_id = ? AND s.agent_id = ? AND t.external_thread_key LIKE ?", tenant, agentID, prefix).
		Order("t.updated_at DESC").Take(&thread).Error
	var origin botOrigin
	if err != nil || thread.SessionID == "" || json.Unmarshal([]byte(thread.Origin), &origin) != nil || origin.BotMode || origin.UserID != userID {
		return nil
	}
	var events []struct {
		Type      string `gorm:"column:type"`
		Payload   string `gorm:"column:payload_json"`
		CreatedAt string `gorm:"column:created_at"`
	}
	err = h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
		Select("type,payload_json,created_at").
		Where("session_id = ? AND created_at >= ? AND type IN ('user_message','bot_message')", thread.SessionID, cutoff).
		Order("seq DESC").Limit(maxMsgs).Scan(&events).Error
	if err != nil || len(events) == 0 {
		return nil
	}
	lines := make([]string, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		var p map[string]any
		if json.Unmarshal([]byte(ev.Payload), &p) != nil {
			continue
		}
		content := strings.TrimSpace(gwStr(p["content"]))
		if content == "" {
			continue
		}
		speaker := "用户"
		if name := strings.TrimSpace(gwStr(p["userName"])); name != "" {
			speaker = name + "(用户)"
		}
		if ev.Type == "bot_message" {
			speaker = "你"
		}
		lines = append(lines, "- "+speaker+"："+truncateText(strings.ReplaceAll(content, "\n", " "), 180))
	}
	return lines
}

func (h *handler) recentGroupExcerptsForAgent(ctx context.Context, tenant, spaceID, agentID, excludeGroupID, cutoff string, maxGroups, msgsPerGroup int) []string {
	var groups []struct {
		ID             string `gorm:"column:id"`
		Name           string `gorm:"column:name"`
		ContextSummary string `gorm:"column:context_summary"`
	}
	q := h.deps.Gorm.WithContext(ctx).Table("bot_groups AS g").
		Select("g.id AS id, g.name AS name, g.context_summary AS context_summary").
		Joins("JOIN bot_group_members m ON m.group_id = g.id AND m.tenant_id = g.tenant_id").
		Where("g.tenant_id = ? AND g.space_id = ? AND m.agent_id = ? AND g.updated_at >= ? AND g.last_seq > 0", tenant, spaceID, agentID, cutoff)
	if excludeGroupID != "" {
		q = q.Where("g.id <> ?", excludeGroupID)
	}
	if err := q.Order("g.updated_at DESC").Limit(maxGroups).Scan(&groups).Error; err != nil || len(groups) == 0 {
		return nil
	}

	var out []string
	for _, g := range groups {
		var rows []struct {
			Seq        int64  `gorm:"column:seq"`
			SenderKind string `gorm:"column:sender_kind"`
			SenderID   string `gorm:"column:sender_id"`
			SenderName string `gorm:"column:sender_name"`
			Payload    string `gorm:"column:payload_json"`
		}
		err := h.deps.Gorm.WithContext(ctx).Table("bot_group_events").
			Select("seq,sender_kind,sender_id,sender_name,payload_json").
			Where("tenant_id = ? AND group_id = ? AND created_at >= ? AND type IN ('user_message','bot_message')", tenant, g.ID, cutoff).
			Order("seq DESC").Limit(msgsPerGroup).Scan(&rows).Error
		if (err != nil || len(rows) == 0) && strings.TrimSpace(g.ContextSummary) == "" {
			continue
		}
		out = append(out, fmt.Sprintf("【群聊「%s」(groupId: %s)】", g.Name, g.ID))
		if strings.TrimSpace(g.ContextSummary) != "" {
			out = append(out, "  [群话题摘要] "+truncateText(strings.ReplaceAll(strings.TrimSpace(g.ContextSummary), "\n", " / "), 360))
		}
		for i := len(rows) - 1; i >= 0; i-- {
			r := rows[i]
			var p map[string]any
			if json.Unmarshal([]byte(r.Payload), &p) != nil {
				continue
			}
			content := strings.TrimSpace(gwStr(p["content"]))
			if content == "" {
				continue
			}
			speaker := r.SenderName
			if speaker == "" {
				speaker = "成员"
			}
			if r.SenderKind == "bot" && r.SenderID == agentID {
				speaker = "你(" + speaker + ")"
			} else if r.SenderKind == "user" {
				speaker += "(用户)"
			} else if r.SenderKind == "bot" {
				speaker += "(Bot)"
			}
			out = append(out, fmt.Sprintf("  - [#%d] %s：%s", r.Seq, speaker, truncateText(strings.ReplaceAll(content, "\n", " "), 240)))
		}
	}
	return out
}

func (h *handler) sharedGroupsTopologyForAgent(ctx context.Context, tenant, spaceID, agentID string) string {
	groups, err := h.store.ListBotGroups(ctx, tenant, spaceID)
	if err != nil || len(groups) == 0 {
		return ""
	}
	var lines []string
	for _, g := range groups {
		isMember := false
		var peers []string
		for _, m := range g.Members {
			if m.ID == agentID {
				isMember = true
			} else {
				peers = append(peers, m.Name)
			}
		}
		if !isMember {
			continue
		}
		peerText := ""
		if len(peers) > 0 {
			peerText = "，同群伙伴：" + strings.Join(peers, "、")
		}
		line := fmt.Sprintf("- 「%s」(groupId: `%s`%s)", g.Name, g.ID, peerText)
		if strings.TrimSpace(g.ContextSummary) != "" {
			line += " — 近期纪要：" + truncateText(strings.ReplaceAll(strings.TrimSpace(g.ContextSummary), "\n", "；"), 180)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

type botUserProfileRow struct {
	TenantID         string  `gorm:"column:tenant_id"`
	AgentID          string  `gorm:"column:agent_id"`
	UserID           string  `gorm:"column:user_id"`
	UserName         string  `gorm:"column:user_name"`
	ProfileSummary   string  `gorm:"column:profile_summary"`
	InteractionCount int64   `gorm:"column:interaction_count"`
	LastDMAt         *string `gorm:"column:last_dm_at"`
	LastGroupID      *string `gorm:"column:last_group_id"`
	LastGroupAt      *string `gorm:"column:last_group_at"`
	UpdatedAt        string  `gorm:"column:updated_at"`
}

func (s *Store) touchBotUserProfile(ctx context.Context, tenant, agentID, userID, userName, channelKind, groupID, note string) {
	userID = strings.TrimSpace(userID)
	agentID = strings.TrimSpace(agentID)
	if tenant == "" || agentID == "" || userID == "" || ctx.Err() != nil || memoryTurnScopeFromContext(ctx).ScopeKind == botMemoryScope {
		return
	}
	nowStr := runtimeTimeString(s.now())
	var existing botUserProfileRow
	err := s.deps.Gorm.WithContext(ctx).Table("bot_user_profiles").
		Select("tenant_id,agent_id,user_id,user_name,profile_summary,interaction_count,last_dm_at,last_group_id,last_group_at,updated_at").
		Where("tenant_id = ? AND agent_id = ? AND user_id = ?", tenant, agentID, userID).
		Take(&existing).Error

	cleanName := strings.TrimSpace(userName)
	if cleanName == "" && err == nil {
		cleanName = existing.UserName
	}
	summary := ""
	if err == nil {
		summary = strings.TrimSpace(existing.ProfileSummary)
	}
	note = strings.TrimSpace(note)
	if note != "" && !strings.Contains(strings.ToLower(summary), strings.ToLower(note)) {
		if summary == "" {
			summary = "- " + note
		} else {
			lines := strings.Split(summary, "\n")
			merged := false
			for i, l := range lines {
				if tokenJaccardSimilarity(l, note) >= 0.62 {
					lines[i] = "- " + note
					merged = true
					break
				}
			}
			if !merged {
				lines = append(lines, "- "+note)
			}
			if len(lines) > 8 {
				lines = lines[len(lines)-8:]
			}
			summary = strings.Join(lines, "\n")
		}
	}

	if errors.Is(err, gorm.ErrRecordNotFound) {
		row := map[string]any{
			"tenant_id":         tenant,
			"agent_id":          agentID,
			"user_id":           userID,
			"user_name":         cleanName,
			"profile_summary":   summary,
			"interaction_count": 1,
			"updated_at":        nowStr,
		}
		if channelKind == "dm" {
			row["last_dm_at"] = nowStr
		} else if channelKind == "group" {
			row["last_group_at"] = nowStr
			if groupID != "" {
				row["last_group_id"] = groupID
			}
		}
		_ = s.deps.Gorm.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "agent_id"}, {Name: "user_id"}},
			DoUpdates: clause.Assignments(map[string]any{"updated_at": nowStr}),
		}).Table("bot_user_profiles").Create(row).Error
		return
	}
	if err != nil {
		return
	}

	updates := map[string]any{
		"interaction_count": existing.InteractionCount + 1,
		"updated_at":        nowStr,
	}
	if cleanName != "" {
		updates["user_name"] = cleanName
	}
	if summary != existing.ProfileSummary {
		updates["profile_summary"] = summary
	}
	if channelKind == "dm" {
		updates["last_dm_at"] = nowStr
	} else if channelKind == "group" {
		updates["last_group_at"] = nowStr
		if groupID != "" {
			updates["last_group_id"] = groupID
		}
	}
	_ = s.deps.Gorm.WithContext(ctx).Table("bot_user_profiles").
		Where("tenant_id = ? AND agent_id = ? AND user_id = ?", tenant, agentID, userID).
		Updates(updates).Error
}

func (h *handler) formatUserRelationshipBlock(ctx context.Context, tenant, spaceID, agentID, userID, currentGroupID string) string {
	var row botUserProfileRow
	err := h.deps.Gorm.WithContext(ctx).Table("bot_user_profiles").
		Select("tenant_id,agent_id,user_id,user_name,profile_summary,interaction_count,last_dm_at,last_group_id,last_group_at,updated_at").
		Where("tenant_id = ? AND agent_id = ? AND user_id = ?", tenant, agentID, userID).
		Take(&row).Error
	if err != nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## 你与当前用户的跨会话关系印象（单聊 + 群聊统一档案）\n")
	label := row.UserName
	if label == "" {
		label = userID
	}
	var footprints []string
	if row.LastDMAt != nil && *row.LastDMAt != "" {
		footprints = append(footprints, "有过一对一私聊互动")
	}
	if row.LastGroupID != nil && *row.LastGroupID != "" && *row.LastGroupID != currentGroupID {
		if grp, grpErr := h.store.GetBotGroup(ctx, tenant, *row.LastGroupID); grpErr == nil {
			footprints = append(footprints, "近期在群聊「"+grp.Name+"」共同交流过")
		}
	} else if row.LastGroupAt != nil && *row.LastGroupAt != "" {
		footprints = append(footprints, "在群聊中有过共同讨论")
	}
	footText := ""
	if len(footprints) > 0 {
		footText = "（" + strings.Join(footprints, "；") + "）"
	}
	fmt.Fprintf(&sb, "- 互动对象：%s，累计跨会话互动 %d 次%s\n", label, max(int(row.InteractionCount), 1), footText)
	if strings.TrimSpace(row.ProfileSummary) != "" {
		sb.WriteString("- 已知偏好与共识：\n" + strings.TrimSpace(row.ProfileSummary))
	}
	return strings.TrimSpace(sb.String())
}

func tokenJaccardSimilarity(a, b string) float64 {
	ta := tokenizeRecallText(a, true)
	tb := tokenizeRecallText(b, true)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(ta))
	for _, t := range ta {
		setA[t] = true
	}
	inter := 0
	union := len(setA)
	seenB := make(map[string]bool, len(tb))
	for _, t := range tb {
		if seenB[t] {
			continue
		}
		seenB[t] = true
		if setA[t] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// upsertConsolidatedMemory updates an existing memory when a new fact/preference/social
// observation supersedes or refines a closely matching existing entry, preventing
// duplicate or contradictory memory bloat.
func (h *handler) upsertConsolidatedMemory(ctx context.Context, tenant, agent string, in Memory) (Memory, error) {
	in.Content = strings.TrimSpace(in.Content)
	if in.Content == "" {
		return Memory{}, ErrNotFound
	}
	if err := bindMemoryScope(ctx, agent, &in); err != nil {
		return Memory{}, err
	}
	if in.Layer == "preference" || in.Layer == "fact" || in.Layer == "social" || in.Layer == "episode" {
		var existing []memoryCandidateRow
		q := memoryRows(ctx, h.deps.Gorm, tenant, agent).Select(memoryCandidateColumns).Where("layer = ?", in.Layer)
		// Never merge private details into a shared row.
		if in.UserID != nil && strings.TrimSpace(*in.UserID) != "" {
			q = q.Where("user_id = ?", strings.TrimSpace(*in.UserID))
		} else {
			q = q.Where("(user_id IS NULL OR user_id = '')")
		}
		if err := q.Order("updated_at DESC").Limit(60).Scan(&existing).Error; err != nil {
			return Memory{}, err
		}

		threshold := 0.65
		if in.Layer == "episode" {
			threshold = 0.80 // Only merge episodes if nearly identical summary of same event.
		}
		bestIdx := -1
		bestSim := 0.0
		for i, cand := range existing {
			if strings.EqualFold(strings.TrimSpace(cand.Content), in.Content) {
				return cand.toMemory(), nil
			}
			sim := tokenJaccardSimilarity(cand.Content, in.Content)
			if sim >= threshold && sim > bestSim {
				bestSim = sim
				bestIdx = i
			}
		}
		if bestIdx >= 0 {
			target := existing[bestIdx]
			now := h.store.now()
			updates := map[string]any{
				"content":      in.Content,
				"content_hash": nil,
				"updated_at":   runtimeTimeString(now),
			}
			if len(in.Tags) > 0 && string(in.Tags) != "[]" {
				updates["tags_json"] = validJSON(in.Tags, "[]")
			}
			if len(in.Metadata) > 0 && string(in.Metadata) != "{}" {
				updates["metadata_json"] = validJSON(in.Metadata, "{}")
			}
			if in.Importance != "" {
				updates["importance"] = in.Importance
			}
			if result := memoryRows(ctx, h.deps.Gorm, tenant, agent).Where("id = ?", target.ID).Updates(updates); result.Error == nil && result.RowsAffected > 0 {
				if cfg, cfgErr := h.agentEmbeddingConfig(ctx, tenant, agent); cfgErr == nil && cfg != nil {
					if vector, model, embedErr := h.embedMemoryText(ctx, tenant, cfg, in.Content); embedErr == nil {
						_ = h.setMemoryEmbedding(ctx, tenant, agent, target.ID, in.Content, vector, model)
					}
				}
				updated := target.toMemory()
				updated.Content = in.Content
				updated.UpdatedAt = now
				return updated, nil
			}
		}
	}
	return h.writeAgentMemory(ctx, tenant, agent, in)
}
