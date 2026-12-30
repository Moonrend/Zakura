// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

func (h *handler) runBuiltinToolSessions(ctx context.Context, tenant, agent, name string, args map[string]any) (json.RawMessage, error) {
	switch name {
	case "list_sessions":
		return h.runListSessions(ctx, tenant, agent, args)
	case "search_sessions":
		return h.runSearchSessions(ctx, tenant, agent, args)
	case "import_session":
		return h.runImportSession(ctx, tenant, agent, args)
	case "list_routines":
		return h.runListRoutines(ctx, tenant, agent, args)
	case "create_routine":
		return h.runCreateRoutine(ctx, tenant, agent, args)
	case "update_routine":
		return h.runUpdateRoutine(ctx, tenant, agent, args)
	case "pause_routine":
		return h.runPauseRoutine(ctx, tenant, agent, args)
	case "delete_routine":
		return h.runDeleteRoutine(ctx, tenant, agent, args)
	case "run_routine":
		return h.runRunRoutine(ctx, tenant, agent, args)
	case "list_automation_runs":
		return h.runListAutomationRuns(ctx, tenant, agent, args)
	case "apply_patch":
		return h.runApplyPatch(ctx, tenant, agent, args)
	}
	return nil, fmt.Errorf("unknown builtin tool %q", name)
}

func sessionSummary(s Session) map[string]any {
	model := ""
	if s.Model != nil {
		model = *s.Model
	}
	res := map[string]any{
		"id":        s.ID,
		"title":     s.Title,
		"kind":      s.Kind,
		"status":    s.Status,
		"model":     model,
		"createdAt": runtimeTimeString(s.CreatedAt),
		"updatedAt": runtimeTimeString(s.UpdatedAt),
	}
	if strings.HasPrefix(s.ID, "peer-") && len(s.Origin) > 0 {
		var peerOrigin struct {
			Platform      string `json:"platform"`
			SenderAgentID string `json:"senderAgentId"`
		}
		if json.Unmarshal(s.Origin, &peerOrigin) == nil && peerOrigin.Platform == "agent-peer" && peerOrigin.SenderAgentID != "" {
			res["peerAgentId"] = peerOrigin.SenderAgentID
			res["channel"] = "agent-peer"
		}
	}
	if s.MatchType != "" {
		res["snippet"] = s.Snippet
		res["matchType"] = s.MatchType
		res["seq"] = s.MatchSeq
	}
	return res
}

func sessionSummaries(sessions []Session) []map[string]any {
	out := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, sessionSummary(s))
	}
	return out
}

func (h *handler) runListSessions(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	limit := builtinIntArg(args, "limit", 20)
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	kind := strings.TrimSpace(builtinStringArg(args, "kind"))
	var kinds []string
	if kind != "" {
		kinds = []string{kind}
	}
	sessions, err := h.store.ListSessions(context.WithValue(ctx, historyToolKey{}, true), tenant, agent, kinds, limit, 0)
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"sessions": sessionSummaries(sessions)})
}

func (h *handler) historyToolOwner(ctx context.Context, tenant, agent, source string) (string, error) {
	switch source {
	case "", "agent":
		return agent, nil
	case "gateway":
		current, err := h.store.GetAgent(ctx, tenant, agent)
		if err != nil {
			return "", err
		}
		return gatewayOwner(current.SpaceID), nil
	default:
		return "", errors.New("unknown history source")
	}
}

func (h *handler) runSearchSessions(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	query := strings.TrimSpace(builtinStringArg(args, "query"))
	kind := builtinStringArg(args, "kind")
	if query == "" && kind != "error" && kind != "delegate" {
		return nil, errors.New("query is required")
	}
	limit := builtinIntArg(args, "limit", 20)
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	source := builtinStringArg(args, "source")
	if source == "" {
		source = "agent"
	}
	if source == "group" {
		hits, err := h.searchAgentGroupHistory(ctx, tenant, agent, query, builtinStringArg(args, "session_id"), limit)
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"query": query, "source": source, "sessions": hits})
	}
	owner, err := h.historyToolOwner(ctx, tenant, agent, source)
	if err != nil {
		return nil, err
	}
	sessions, err := h.store.searchHistory(context.WithValue(ctx, historyToolKey{}, true), tenant, owner, query, kind, builtinStringArg(args, "session_id"), limit)
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"query": query, "source": source, "sessions": sessionSummaries(sessions)})
}

func (h *handler) runImportSession(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	title := strings.TrimSpace(builtinStringArg(args, "title"))
	if title == "" {
		title = "Imported session"
	}
	rawMessages, _ := args["messages"].([]any)
	if len(rawMessages) == 0 {
		return nil, errors.New("messages must not be empty")
	}
	type importedMessage struct {
		role    string
		content string
	}
	messages := make([]importedMessage, 0, len(rawMessages))
	for _, item := range rawMessages {
		entry, _ := item.(map[string]any)
		role := strings.TrimSpace(builtinStringArg(entry, "role"))
		if role != "user" && role != "assistant" {
			return nil, errors.New("message role must be user or assistant")
		}
		messages = append(messages, importedMessage{role: role, content: builtinStringArg(entry, "content")})
	}
	sess, err := h.store.CreateSession(ctx, tenant, "", agent, Session{Kind: "chat", Title: title})
	if err != nil {
		return nil, err
	}
	for _, message := range messages {
		eventType := "user_message"
		if message.role == "assistant" {
			eventType = "assistant_message"
		}
		if _, err := h.store.AppendEvent(ctx, tenant, agent, sess.ID, eventType, nil, map[string]any{"content": message.content}); err != nil {
			return nil, err
		}
	}
	return builtinJSON(map[string]any{"sessionId": sess.ID, "imported": len(messages)})
}

func (h *handler) runGetMessages(ctx context.Context, tenant, agent, session string, args json.RawMessage) (json.RawMessage, error) {
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	sessionID := strings.TrimSpace(builtinStringArg(parsed, "session_id"))
	if strings.HasPrefix(sessionID, acpTaskPrefix) {
		return nil, ErrNotFound
	}
	source := strings.TrimSpace(builtinStringArg(parsed, "source"))
	var peerCtx peerScope
	var callerOrigin botOrigin
	if session != "" {
		caller, err := h.store.GetSession(ctx, tenant, agent, session)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(caller.Origin, &callerOrigin); err != nil {
			return nil, err
		}
		peerCtx, err = h.store.peerScopeFor(ctx, tenant, caller, callerOrigin)
		if err != nil {
			return nil, err
		}
		if callerOrigin.BotMode && ((source != "" && source != "agent") || strings.HasPrefix(sessionID, "grp_")) {
			return nil, ErrNotFound
		}
	}
	if peerRef := strings.TrimSpace(builtinStringArg(parsed, "peer_agent")); peerRef != "" {
		selfAgent, err := h.store.GetAgent(ctx, tenant, agent)
		if err != nil {
			return nil, err
		}
		peerAgent, err := h.store.resolvePeerBotInSpace(ctx, tenant, selfAgent, peerRef)
		if err != nil {
			return nil, err
		}
		if callerOrigin.BotMode && callerOrigin.Platform == "agent-peer" && callerOrigin.SenderAgentID != peerAgent.ID {
			return nil, ErrNotFound
		}
		peerSID, err := h.store.ensurePeerInbox(ctx, tenant, peerAgent, selfAgent.ID, peerCtx)
		if err != nil {
			return nil, err
		}
		sessionID = peerSID
		source = "agent"
	}
	if source == "group" && (sessionID == "" || !strings.HasPrefix(sessionID, "grp_")) {
		if session != "" {
			if curSess, err := h.store.GetSession(ctx, tenant, agent, session); err == nil {
				var origin botOrigin
				if json.Unmarshal(curSess.Origin, &origin) == nil && origin.GroupID != "" {
					sessionID = origin.GroupID
				}
			}
			if !strings.HasPrefix(sessionID, "grp_") {
				runID, _ := ctx.Value(computerRunKey{}).(string)
				if meta, ok := h.store.readRunPeerMeta(ctx, session, runID); ok && meta.OriginGroupID != "" {
					sessionID = meta.OriginGroupID
				}
			}
		}
	}
	if sessionID == "" {
		sessionID = session
	}
	if sessionID == "" {
		return nil, errors.New("session_id is required")
	}
	limit := builtinIntArg(parsed, "limit", 200)
	if limit < 1 {
		limit = 200
	}
	var events []struct {
		Seq       int64  `gorm:"column:seq"`
		Type      string `gorm:"column:type"`
		Payload   string `gorm:"column:payload_json"`
		CreatedAt string `gorm:"column:created_at"`
	}
	if source == "group" || strings.HasPrefix(sessionID, "grp_") {
		return h.runGetGroupMessages(ctx, tenant, agent, sessionID, parsed)
	}
	owner, err := h.historyToolOwner(ctx, tenant, agent, source)
	if err != nil {
		return nil, err
	}
	targetSess, err := h.store.GetSession(ctx, tenant, owner, sessionID)
	if err != nil {
		return nil, err
	}
	var targetOrigin botOrigin
	if len(targetSess.Origin) != 0 && json.Unmarshal(targetSess.Origin, &targetOrigin) != nil {
		return nil, ErrNotFound
	}
	if targetOrigin.BotMode || callerOrigin.BotMode {
		if !callerOrigin.BotMode || !targetOrigin.BotMode || owner != agent {
			return nil, ErrNotFound
		}
		if sessionID != session {
			if callerOrigin.Platform == "agent-peer" || targetOrigin.Platform != "agent-peer" || targetOrigin.UserID != peerCtx.userID || targetOrigin.ProjectID != peerCtx.projectID || targetOrigin.SpaceID != callerOrigin.SpaceID {
				return nil, ErrNotFound
			}
			if _, err := h.store.peerScopeFor(ctx, tenant, targetSess, targetOrigin); err != nil {
				return nil, err
			}
		}
	}
	from := " FROM cloud_agent_events e JOIN cloud_agent_sessions s ON s.id=e.session_id WHERE s.tenant_id=? AND s.agent_id=? AND s.id=?"
	scope := agent
	if space, ok := gatewaySpace(owner); ok {
		from = " FROM gateway_events e JOIN gateway_sessions s ON s.id=e.session_id WHERE s.tenant_id=? AND s.space_id=? AND s.id=?"
		scope = space
	}
	messageTypes, aroundTypes := `('user_message','agent_message','assistant_message','bot_message')`, searchableEventTypesSQL
	if targetOrigin.BotMode && targetOrigin.Platform == "agent-peer" {
		// Neither query may reveal private completions or tool calls in a peer inbox.
		messageTypes = `('agent_message','bot_message')`
		aroundTypes = messageTypes
	}
	if seq := builtinIntArg(parsed, "around_seq", 0); seq > 0 {
		body := sqliteHistoryText
		if h.deps.Gorm.Dialector.Name() == "postgres" {
			body = "zakura_history_text(e.type,e.payload_json)"
		}
		type eventRow struct {
			Seq  int64  `json:"seq" gorm:"column:seq"`
			Type string `json:"type" gorm:"column:type"`
			Text string `json:"text" gorm:"column:body"`
		}
		rows := make([]eventRow, 0)
		err := h.deps.Gorm.WithContext(ctx).Raw(`SELECT e.seq,e.type,substr(`+body+`,1,8192) AS body`+from+` AND e.seq BETWEEN ? AND ? AND e.type IN `+aroundTypes+` ORDER BY e.seq`, tenant, scope, sessionID, max(1, seq-4), int64(seq)+4).Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"events": rows, "sessionId": sessionID})
	}
	query := `SELECT e.seq,e.type,e.payload_json,e.created_at` + from + ` AND e.type IN ` + messageTypes
	params := []any{tenant, scope, sessionID}
	if text := strings.TrimSpace(builtinStringArg(parsed, "query")); text != "" {
		field := "json_extract(e.payload_json,'$.content')"
		if h.deps.Gorm.Dialector.Name() == "postgres" {
			field = "(CAST(e.payload_json AS jsonb)->>'content')"
		}
		query += " AND LOWER(" + field + ") LIKE LOWER(?) ESCAPE '!'"
		params = append(params, literalSearchPattern(text))
	}
	err = h.deps.Gorm.WithContext(ctx).Raw(query+" ORDER BY e.seq DESC LIMIT ?", append(params, min(limit, 1000))...).Scan(&events).Error
	if err != nil {
		return nil, err
	}
	agentNameCache := map[string]string{}
	resolveAgentName := func(id string) string {
		if id == "" {
			return ""
		}
		if n, ok := agentNameCache[id]; ok {
			return n
		}
		if a, aErr := h.store.GetAgent(ctx, tenant, id); aErr == nil && strings.TrimSpace(a.Name) != "" {
			agentNameCache[id] = a.Name
			return a.Name
		}
		agentNameCache[id] = id
		return id
	}
	messages := make([]map[string]any, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		role := ""
		switch ev.Type {
		case "user_message", "agent_message":
			role = "user"
		case "assistant_message", "bot_message":
			role = "assistant"
		default:
			continue
		}
		var payload struct {
			Options          json.RawMessage `json:"options"`
			MessageID        string          `json:"messageId"`
			Content          string          `json:"content"`
			BotName          string          `json:"botName"`
			SenderAgentID    string          `json:"senderAgentId"`
			SenderName       string          `json:"senderName"`
			RecipientAgentID string          `json:"recipientAgentId"`
			PeerDirection    string          `json:"peerDirection"`
		}
		if json.Unmarshal([]byte(ev.Payload), &payload) != nil {
			continue
		}
		entry := map[string]any{"seq": ev.Seq, "role": role, "content": payload.Content, "createdAt": ev.CreatedAt}
		if targetOrigin.Platform == "agent-peer" && (ev.Type == "agent_message" || ev.Type == "bot_message") {
			entry["messageId"] = payload.MessageID
			entry["senderAgentId"] = payload.SenderAgentID
			entry["recipientAgentId"] = payload.RecipientAgentID
			if meta, ok := extractPeerMetaFromOptions(payload.Options); ok {
				entry["threadId"] = meta.ThreadID
				if meta.ReplyToMessageID != "" {
					entry["replyToMessageId"] = meta.ReplyToMessageID
				}
				entry["expectsReply"] = !meta.Conclude
			}
		}
		if ev.Type == "agent_message" {
			speaker := strings.TrimSpace(payload.SenderName)
			if speaker == "" {
				speaker = resolveAgentName(payload.SenderAgentID)
			}
			if speaker != "" {
				entry["speaker"] = speaker
			}
			if payload.SenderAgentID != "" {
				entry["senderAgentId"] = payload.SenderAgentID
			}
			entry["peerDirection"] = "inbound"
		} else if ev.Type == "bot_message" {
			if payload.BotName != "" {
				entry["speaker"] = payload.BotName
			}
			if payload.PeerDirection != "" {
				entry["peerDirection"] = payload.PeerDirection
			}
			if payload.RecipientAgentID != "" {
				entry["recipientAgentId"] = payload.RecipientAgentID
			}
		}
		messages = append(messages, entry)
	}
	return builtinJSON(map[string]any{"sessionId": sessionID, "messages": messages})
}

func (h *handler) runListRoutines(ctx context.Context, tenant, agent string, _ map[string]any) (json.RawMessage, error) {
	rows, err := h.listScheduleRows(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	routines := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		routines = append(routines, map[string]any{
			"id":                 row.ID,
			"name":               row.Name,
			"enabled":            row.Enabled,
			"schedule":           row.Pattern,
			"nextRunAt":          row.NextRunAt,
			"lastRunAt":          row.LastRunAt,
			"lastStatus":         row.LastStatus,
			"bypassToolApproval": row.BypassToolApproval,
		})
	}
	return builtinJSON(map[string]any{"routines": routines})
}

func (h *handler) runCreateRoutine(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	name := strings.TrimSpace(builtinStringArg(args, "name"))
	prompt := strings.TrimSpace(builtinStringArg(args, "prompt"))
	schedule := strings.TrimSpace(builtinStringArg(args, "schedule"))
	if name == "" || prompt == "" || schedule == "" {
		return nil, errors.New("name, prompt and schedule are required")
	}
	if rawBypass, exists := args["bypassToolApproval"]; exists {
		on, ok := rawBypass.(bool)
		if !ok || on {
			return nil, errors.New("agent tools cannot enable bypassToolApproval")
		}
	}
	created, err := h.createScheduleInternal(ctx, tenant, agent, Schedule{Name: name, Prompt: prompt, Pattern: schedule, TriggerKind: "cron", Timezone: "UTC", Enabled: true, BypassToolApproval: false})
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"id": created.ID, "name": created.Name, "schedule": created.Pattern, "nextRunAt": created.NextRunAt, "bypassToolApproval": created.BypassToolApproval})
}

func (h *handler) runUpdateRoutine(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	id := strings.TrimSpace(builtinStringArg(args, "id"))
	if id == "" {
		return nil, errors.New("id is required")
	}
	patch := map[string]any{}
	if value, ok := args["name"]; ok {
		patch["name"] = value
	}
	if value, ok := args["prompt"]; ok {
		patch["prompt"] = value
	}
	if value, ok := args["schedule"]; ok {
		patch["pattern"] = value
	}
	if value, ok := args["enabled"]; ok {
		patch["enabled"] = value
	}
	if value, ok := args["bypassToolApproval"]; ok {
		on, isBool := value.(bool)
		if !isBool || on {
			return nil, errors.New("agent tools cannot enable bypassToolApproval")
		}
		patch["bypassToolApproval"] = false
	}
	updated, err := h.patchScheduleInternal(ctx, tenant, agent, id, patch)
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"id": updated.ID, "enabled": updated.Enabled, "schedule": updated.Pattern, "nextRunAt": updated.NextRunAt, "bypassToolApproval": updated.BypassToolApproval})
}

func (h *handler) runPauseRoutine(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	id := strings.TrimSpace(builtinStringArg(args, "id"))
	if id == "" {
		return nil, errors.New("id is required")
	}
	updated, err := h.patchScheduleInternal(ctx, tenant, agent, id, map[string]any{"enabled": false})
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"id": updated.ID, "enabled": updated.Enabled})
}

func (h *handler) runDeleteRoutine(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	id := strings.TrimSpace(builtinStringArg(args, "id"))
	if id == "" {
		return nil, errors.New("id is required")
	}
	if err := h.deleteScheduleInternal(ctx, tenant, agent, id); err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"deleted": true, "id": id})
}

func (h *handler) runRunRoutine(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	id := strings.TrimSpace(builtinStringArg(args, "id"))
	if id == "" {
		return nil, errors.New("id is required")
	}
	run, err := h.runScheduleInternal(ctx, tenant, agent, id)
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"runId": run.ID, "id": run.ID, "sessionId": run.SessionID, "status": run.Status, "prompt": run.Prompt})
}

func (h *handler) runListAutomationRuns(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	limit := builtinIntArg(args, "limit", 20)
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	runs, err := h.listAutomationRunsInternal(ctx, tenant, agent, "", limit)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		out = append(out, map[string]any{
			"id":         run.ID,
			"kind":       run.Kind,
			"status":     run.Status,
			"prompt":     run.Prompt,
			"resultText": run.ResultText,
			"error":      run.Error,
			"createdAt":  runtimeTimeString(run.CreatedAt),
		})
	}
	return builtinJSON(map[string]any{"runs": out})
}

func (h *handler) findDelegateAgent(ctx context.Context, tenant, parent, ref string) (Agent, error) {
	scope := h.deps.Gorm.WithContext(ctx).Table("agents").Select("space_id").Where("tenant_id = ? AND id = ? AND space_id <> ''", tenant, parent)
	for _, field := range []string{"id", "slug", "name"} {
		var row agentColumns
		err := h.deps.Gorm.WithContext(ctx).Table("agents").Select(agentColumnsList).
			Where("tenant_id = ? AND space_id IN (?)", tenant, scope).Where(field+" = ?", ref).
			Order("created_at DESC, id DESC").Take(&row).Error
		if err == nil {
			return row.agent(), nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return Agent{}, err
		}
	}
	return Agent{}, fmt.Errorf("unknown agent %q", ref)
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func (h *handler) lastAssistantMessage(ctx context.Context, tenant, agent, session string) (string, error) {
	events, err := h.store.ListEvents(ctx, tenant, agent, session, 0, 1000)
	if err != nil {
		return "", err
	}
	text := ""
	for _, ev := range events {
		if ev.Type != "assistant_message" {
			continue
		}
		var payload struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(ev.Payload, &payload) == nil {
			text = payload.Content
		}
	}
	return text, nil
}

func (h *handler) runDelegateAgent(ctx context.Context, tenant, agent, session, toolCallID string, args json.RawMessage) (json.RawMessage, error) {
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	ref := strings.TrimSpace(builtinStringArg(parsed, "agent"))
	prompt := builtinStringArg(parsed, "prompt")
	child, err := h.startDelegatedRun(ctx, tenant, agent, session, ref, prompt, nil, false)
	if err != nil {
		return nil, err
	}
	if toolCallID != "" {
		_, _ = h.store.AppendEvent(ctx, tenant, agent, session, "tool_call_result", nil, map[string]any{"toolCallId": toolCallID, "childSessionId": child.session, "childAgentId": child.agent})
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	current, err := h.awaitRun(waitCtx, tenant, child.agent, child.session, child.run, 10*time.Minute)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, errors.New("delegation timed out")
		}
		return nil, err
	}
	switch current.Status {
	case "completed":
		response, err := h.lastAssistantMessage(waitCtx, tenant, child.agent, child.session)
		if err != nil {
			return nil, err
		}
		return builtinJSON(map[string]any{"childSessionId": child.session, "childAgentId": child.agent, "status": current.Status, "response": response})
	case "failed":
		message := ""
		if current.Error != nil {
			message = *current.Error
		}
		return nil, errors.New("delegated run failed: " + message)
	case "cancelled":
		return nil, errors.New("delegated run cancelled")
	}
	return nil, errors.New("delegation timed out")
}

// startDelegatedRun creates the child session and starts its run. A delegated
// session can never delegate again, which bounds every chain. origin, when
// set, links the child to an ACP conversation (acpCaller); such a caller is
// not a Zakura run of its Agent, so it may hand work to that same Agent.
func (h *handler) startDelegatedRun(ctx context.Context, tenant, agent, session, ref, prompt string, origin json.RawMessage, acpCaller bool) (delegatedChild, error) {
	if ref == "" || strings.TrimSpace(prompt) == "" {
		return delegatedChild{}, errors.New("agent and prompt are required")
	}
	if session == "" {
		return delegatedChild{}, errors.New("delegate_agent requires an active session")
	}
	current, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return delegatedChild{}, err
	}
	if current.Kind == "delegate" {
		return delegatedChild{}, errors.New("delegation is not available in delegated sessions")
	}
	child, err := h.findDelegateAgent(ctx, tenant, agent, ref)
	if err != nil {
		return delegatedChild{}, err
	}
	if child.ID == agent && !acpCaller {
		return delegatedChild{}, errors.New("cannot delegate to yourself")
	}
	parentAgent, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return delegatedChild{}, err
	}
	var group struct {
		Members []string `json:"botGroupMembers"`
	}
	if err := json.Unmarshal(parentAgent.Config, &group); err != nil {
		return delegatedChild{}, err
	}
	if group.Members != nil && !slices.Contains(group.Members, child.ID) {
		return delegatedChild{}, errors.New("target is not a member of this group")
	}
	spec := Session{Kind: "delegate", Title: "Delegated: " + truncateText(prompt, 60), Origin: origin}
	var parent botOrigin
	if !acpCaller && group.Members != nil && json.Unmarshal(current.Origin, &parent) == nil && parent.Platform == "zakurabot" && current.ActiveRunID != nil {
		spec.Origin, _ = json.Marshal(botOrigin{Platform: "group-member", ParentAgent: agent, ParentSession: session, ParentRun: *current.ActiveRunID})
	}
	childSession, err := h.store.CreateSession(ctx, tenant, "", child.ID, spec)
	if err != nil {
		return delegatedChild{}, err
	}
	// An ACP conversation's timeline belongs to its adapter; the child link is
	// returned to the caller instead of being written into it.
	if !acpCaller {
		_, _ = h.store.AppendEvent(ctx, tenant, agent, session, "tool_call_delegate", nil, map[string]any{"childSessionId": childSession.ID, "childAgentId": child.ID})
	}
	run, queued, err := h.service.StartTurn(ctx, tenant, child.ID, childSession.ID, prompt, nil, nil, false)
	if err != nil {
		return delegatedChild{}, err
	}
	if queued != nil {
		return delegatedChild{}, errors.New("target agent is busy")
	}
	return delegatedChild{agent: child.ID, session: childSession.ID, run: run.ID}, nil
}

func runtimeOutputSummary(results ...map[string]any) string {
	for _, result := range results {
		if result == nil {
			continue
		}
		for _, key := range []string{"stderr", "stdout"} {
			if value, ok := result[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return "patch did not apply"
}

func (h *handler) runApplyPatch(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	patch := builtinStringArg(args, "patch")
	if strings.TrimSpace(patch) == "" {
		return nil, errors.New("patch is required")
	}
	nonce := make([]byte, 4)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	rel := ".zakura/patches/" + hex.EncodeToString(nonce) + ".patch"
	if _, err := h.writeWorkspaceFile(ctx, tenant, agent, "/"+rel, []byte(patch)); err != nil {
		return nil, err
	}
	result, applyErr := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", "git apply --whitespace=nowarn "+rel)
	if applyErr != nil {
		fallback, fallbackErr := h.runtimeExec(ctx, tenant, agent, "bash", "-lc", "patch -p1 --fuzz=3 < "+rel)
		if fallbackErr != nil {
			_, _ = h.runtimeExec(ctx, tenant, agent, "bash", "-lc", "rm -f "+rel)
			return nil, fmt.Errorf("apply_patch failed: %s", runtimeOutputSummary(fallback, result))
		}
		result = fallback
	}
	_, _ = h.runtimeExec(ctx, tenant, agent, "bash", "-lc", "rm -f "+rel)
	stdout := ""
	if result != nil {
		if value, ok := result["stdout"].(string); ok {
			stdout = value
		}
	}
	return builtinJSON(map[string]any{"applied": true, "stdout": stdout})
}
