// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

const searchableEventTypesSQL = "('user_message','agent_message','assistant_message','bot_message','tool_call_start','tool_call_args','tool_call_result','run_error','context_compacted')"

// Select only fields that form part of the transcript. Envelope IDs and
// unrelated JSON metadata must never turn into search hits.
const sqliteHistoryText = `CASE e.type
 WHEN 'user_message' THEN e.payload_json->>'$.content'
 WHEN 'agent_message' THEN trim(coalesce(e.payload_json->>'$.senderName','') || ': ' || coalesce(e.payload_json->>'$.content',''))
 WHEN 'assistant_message' THEN e.payload_json->>'$.content'
 WHEN 'bot_message' THEN trim(coalesce(e.payload_json->>'$.botName','') || ': ' || coalesce(e.payload_json->>'$.content',''))
 WHEN 'tool_call_start' THEN trim(coalesce(e.payload_json->>'$.name','') || ' ' || coalesce(e.payload_json->>'$.title','') || ' ' || coalesce(e.payload_json->>'$.arguments',''))
 WHEN 'tool_call_args' THEN e.payload_json->>'$.arguments'
 WHEN 'tool_call_result' THEN trim(coalesce(e.payload_json->>'$.name','') || ' ' || coalesce(e.payload_json->>'$.resultText','') || ' ' || coalesce(e.payload_json->>'$.diffs',''))
 WHEN 'run_error' THEN coalesce(e.payload_json->>'$.message',e.payload_json->>'$.error')
 WHEN 'context_compacted' THEN e.payload_json->>'$.summary' END`

func (s *Store) searchHistory(ctx context.Context, tenant, owner, term, kind, session string, limit int) ([]Session, error) {
	term = strings.TrimSpace(term)
	if limit < 1 || limit > 100 {
		limit = 30
	}
	if utf8.RuneCountInString(term) > 512 {
		return nil, fmt.Errorf("search term exceeds 512 characters")
	}
	db := s.deps.Gorm.WithContext(ctx)
	pg := db.Dialector.Name() == "postgres"
	ext := ""
	if pg && utf8.RuneCountInString(term) >= 3 {
		if err := db.Raw(`SELECT coalesce((SELECT quote_ident(n.nspname) FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_trgm'),'')`).Scan(&ext).Error; err != nil {
			return nil, err
		}
	}
	sessions, events, ownerColumn, columns := "cloud_agent_sessions", "cloud_agent_events", "agent_id", sessionColumnsList
	scope := owner
	space, gateway := gatewaySpace(owner)
	if gateway {
		scope = space
		sessions, events, ownerColumn, columns = "gateway_sessions", "gateway_events", "space_id", gatewaySessionColumns
	}
	body := sqliteHistoryText
	failed := "e.payload_json->>'$.isError' = 1"
	like := " LIKE "
	if pg {
		body = "zakura_history_text(e.type,e.payload_json)"
		failed = "(e.payload_json::jsonb->>'isError') = 'true'"
		like = " ILIKE "
	}
	extra := ""
	switch kind {
	case "", "all":
	case "message":
		extra = " AND e.type IN ('user_message','agent_message','assistant_message','bot_message')"
	case "tool":
		extra = " AND e.type IN ('tool_call_start','tool_call_args','tool_call_result')"
	case "delegate":
		extra = " AND e.type IN ('tool_call_start','tool_call_result') AND e.payload_json->>'$.name'='delegate_agent'"
		if pg {
			extra = " AND e.type IN ('tool_call_start','tool_call_result') AND e.payload_json::jsonb->>'name'='delegate_agent'"
		}
	case "summary":
		extra = " AND e.type='context_compacted'"
	case "error":
		extra = " AND (e.type='run_error' OR (e.type='tool_call_result' AND " + failed + "))"
	default:
		return nil, fmt.Errorf("unknown history search kind")
	}
	if term == "" && kind != "error" && kind != "delegate" {
		return []Session{}, nil
	}
	scoped := "s.tenant_id=? AND s." + ownerColumn + "=?"
	if !gateway {
		scoped += " AND s.id NOT LIKE 'acp-task-%'"
	}
	actor, hasActor := httpx.PrincipalFrom(ctx)
	var visibilityArgs []any
	if hasActor && !gateway {
		cond, condArgs := zakuraBotSessionVisibilitySQL(pg, "s", actor)
		scoped += " AND " + cond
		visibilityArgs = condArgs
	}
	branches := []string{}
	args := []any{}
	add := func(from, text, typ, seq, where string) {
		match := text + like + "? ESCAPE '!'"
		rank := "1.0"
		if ext != "" {
			rank = "CASE WHEN " + match + " THEN 2.0 ELSE " + ext + ".word_similarity(?," + text + ") END"
			args = append(args, literalSearchPattern(term), term)
			match = "(" + match + " OR " + text + " OPERATOR(" + ext + ".%>) ?)"
		}
		stmt := "SELECT s.id AS sid," + seq + " AS seq," + typ + " AS typ," + text + " AS body," + rank + " AS score FROM " + from + " WHERE " + scoped + where
		args = append(args, tenant, scope)
		args = append(args, visibilityArgs...)
		if session != "" {
			stmt += " AND s.id=?"
			args = append(args, session)
		}
		stmt += " AND " + match
		args = append(args, literalSearchPattern(term))
		if ext != "" {
			args = append(args, term)
		}
		branches = append(branches, stmt)
	}
	if extra == "" {
		add(sessions+" s", "s.title", "'title'", "0", "")
		if gateway {
			add(sessions+" s", "s.model", "'model'", "0", "")
			add(sessions+" s", "s.harness", "'harness'", "0", "")
		} else {
			add(sessions+" s", "s.project", "'project'", "0", "")
		}
	}
	add(events+" e JOIN "+sessions+" s ON s.id=e.session_id", body, "e.type", "e.seq", " AND e.type IN "+searchableEventTypesSQL+extra)
	picks := ""
	if session == "" {
		picks = " WHERE m.rn=1"
	}
	position := "instr(lower(body),lower(?))"
	start := "max"
	if pg {
		position = "strpos(lower(body),lower(?))"
		start = "greatest"
	}
	query := `WITH hits AS (` + strings.Join(branches, " UNION ALL ") + `), ranked AS (SELECT sid,seq,typ,score,substr(body,` + start + `(1,` + position + `-64),240) AS snippet,row_number() OVER(PARTITION BY sid ORDER BY score DESC,CASE WHEN typ='title' THEN 0 ELSE 1 END,seq DESC) AS rn FROM hits) SELECT s.` + strings.ReplaceAll(columns, ",", ",s.") + `,m.typ AS match_type,m.seq AS match_seq,m.snippet FROM ranked m JOIN ` + sessions + ` s ON s.id=m.sid` + picks + ` ORDER BY m.score DESC,s.updated_at DESC,s.id DESC,m.seq DESC LIMIT ?`
	args = append(args, term, limit)

	var rows []struct {
		Base      sessionColumns `gorm:"embedded"`
		MatchType string         `gorm:"column:match_type"`
		MatchSeq  int64          `gorm:"column:match_seq"`
		Snippet   string         `gorm:"column:snippet"`
	}
	if err := db.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(rows))
	for _, r := range rows {
		v := r.Base.session()
		if !gateway && hasActor && !canAccessSession(actor, string(v.Origin)) {
			continue
		}
		if gateway {
			v.AgentID = owner
			v.Kind = "chat"
		}
		v.MatchType = r.MatchType
		v.MatchSeq = r.MatchSeq
		v.Snippet = r.Snippet
		out = append(out, v)
	}
	return out, nil
}
