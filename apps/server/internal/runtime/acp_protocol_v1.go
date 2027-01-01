// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// ACP v1 features stabilized in 2026 (schema 1.39.1): session/options,
// session/set_title, session/close, auth/status, the speed config category
// and subagent child sessions.

const acpRPCShortTimeout = 5 * time.Second

// acpSpeedOption is the composer's speed control (category "speed"): a select
// ({currentId, available, configId}) or a boolean toggle ({current, configId}).
func acpSpeedOption(options []any) map[string]any {
	for _, raw := range options {
		option, _ := raw.(map[string]any)
		if option == nil || acpText(option["category"]) != "speed" {
			continue
		}
		id := strings.TrimSpace(acpText(option["id"]))
		if id == "" {
			continue
		}
		switch acpText(option["type"]) {
		case "boolean":
			current, _ := option["currentValue"].(bool)
			return map[string]any{"type": "boolean", "current": current, "configId": id}
		case "", "select":
			available := flattenACPOptions(option["options"])
			if len(available) == 0 {
				continue
			}
			current := acpText(option["currentValue"])
			if current == "" {
				current = available[0].ID
			}
			return map[string]any{"type": "select", "currentId": current, "available": available, "configId": id}
		}
	}
	return nil
}

// --- auth/status -----------------------------------------------------------

// acpAuthStatusView keeps only what the composer needs: whether a sign-in is
// required, and account labels (never tokens).
func acpAuthStatusView(raw map[string]any) map[string]any {
	state := acpText(raw["state"])
	switch state {
	case "authenticated", "unauthenticated", "not_required":
	default:
		state = "unknown" // unrecognized values MUST be treated as unknown
	}
	accounts := []any{}
	list, _ := raw["accounts"].([]any)
	for _, item := range list {
		account, _ := item.(map[string]any)
		if label := strings.TrimSpace(acpText(account["label"])); label != "" && len(accounts) < 8 {
			accounts = append(accounts, map[string]any{"label": acpTruncate(label, 120), "active": account["active"] == true})
		}
	}
	return map[string]any{"state": state, "accounts": accounts}
}

func (rt *acpLiveRuntime) refreshAuthStatus(ctx context.Context) {
	rt.mu.Lock()
	supported, beforeQuery := rt.authStatusSupported, rt.authStatusUpdates
	rt.mu.Unlock()
	if !supported {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, acpRPCShortTimeout)
	defer cancel()
	var out map[string]any
	if err := rt.call(ctx, "auth/status", map[string]any{}, &out); err != nil || out == nil {
		return
	}
	rt.mu.Lock()
	if beforeQuery == rt.authStatusUpdates {
		rt.state["authStatus"] = acpAuthStatusView(out)
	}
	rt.mu.Unlock()
}

func (rt *acpLiveRuntime) handleAuthStatusUpdate(params map[string]any) {
	rt.mu.Lock()
	if !rt.authStatusSupported || params == nil {
		rt.mu.Unlock()
		return
	}
	rt.authStatusUpdates++
	rt.state["authStatus"] = acpAuthStatusView(params)
	rt.mu.Unlock()
	go func() { _ = rt.persistSnapshot(rt.manager.h.deps.RunContext()) }()
}

// --- titles ----------------------------------------------------------------

// acpTitleSource in the session origin: "user" after a rename in Zakura,
// "agent" after an accepted session_info_update title.
func acpTitleSource(sess Session) string {
	var origin struct {
		Source string `json:"acpTitleSource"`
	}
	_ = json.Unmarshal(sess.Origin, &origin)
	return origin.Source
}

func (h *handler) setACPTitleSource(ctx context.Context, tenant, agent, sid, source string) error {
	sess, err := h.store.GetSession(ctx, tenant, agent, sid)
	if err != nil {
		return err
	}
	origin := map[string]any{}
	_ = json.Unmarshal(sess.Origin, &origin)
	origin["acpTitleSource"] = source
	raw, _ := json.Marshal(origin)
	return h.deps.Gorm.WithContext(ctx).Exec(`UPDATE cloud_agent_sessions SET origin_json=? WHERE tenant_id=? AND agent_id=? AND id=?`, string(raw), tenant, agent, sid).Error
}

// userRenamedACPSession records a rename and forwards it with session/set_title
// when the agent advertises sessionCapabilities.title.
func (h *handler) userRenamedACPSession(ctx context.Context, tenant, agent, sid, title string) {
	if h.acp == nil {
		return
	}
	if err := h.setACPTitleSource(ctx, tenant, agent, sid, "user"); err != nil {
		return
	}
	h.acp.mu.Lock()
	rt := h.acp.runtimes[tenant+"\x00"+sid]
	h.acp.mu.Unlock()
	title = strings.TrimSpace(title)
	if rt == nil || !rt.titleSupported || title == "" {
		return
	}
	go func() {
		callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpRPCShortTimeout)
		defer cancel()
		rt.mu.Lock()
		session := rt.acpSessionID
		rt.mu.Unlock()
		if session == "" || rt.isClosed() {
			return
		}
		if err := rt.call(callCtx, "session/set_title", map[string]any{"sessionId": session, "title": acpTruncate(title, 200)}, nil); err != nil {
			slog.Debug("ACP session/set_title failed", "session", sid, "error", err)
		}
	}()
}

// applyAgentTitle accepts a session_info_update title unless the user renamed
// the conversation in Zakura.
func (rt *acpLiveRuntime) applyAgentTitle(title string) {
	title = strings.TrimSpace(strings.Join(strings.Fields(title), " "))
	if title == "" || strings.HasPrefix(rt.sid, acpTaskPrefix) {
		return
	}
	h := rt.manager.h
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), acpRPCShortTimeout)
	defer cancel()
	sess, err := h.store.GetSession(ctx, rt.tenantID, rt.agentID, rt.sid)
	if err != nil || acpTitleSource(sess) == "user" || sess.Title == title {
		return
	}
	if _, err := h.store.UpdateSession(ctx, rt.tenantID, rt.agentID, rt.sid, map[string]any{"title": acpTruncate(title, 200)}); err == nil {
		_ = h.setACPTitleSource(ctx, rt.tenantID, rt.agentID, rt.sid, "agent")
	}
}

// --- session/options -------------------------------------------------------

// getACPOptions answers GET /api/agents/{id}/acp/options?profileId=[&project=]
// with the config options a new session would start with. It asks a live
// adapter of that profile that advertises sessionCapabilities.options, and
// otherwise returns the last options seen for the profile in this Agent.
// It never starts an adapter.
func (h *handler) getACPOptions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agentID := chi.URLParam(r, "id")
	profileID := strings.TrimSpace(r.URL.Query().Get("profileId"))
	if profileID == "" {
		writeACPBadRequest(w, errors.New("profileId required"))
		return
	}
	if _, err := h.acpProfile(r.Context(), p.TenantID, agentID, profileID); err != nil {
		writeACPStartError(w, err)
		return
	}
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil {
		statusErr(w, err)
		return
	}
	cwd := "/workspace"
	project := strings.Trim(r.URL.Query().Get("project"), "/")
	if project != "" {
		if strings.Contains(project, "..") || strings.ContainsAny(project, "\\\x00") {
			writeACPBadRequest(w, errors.New("invalid project"))
			return
		}
		cwd = acpProjectDir(project)
	}
	if h.acp != nil {
		if out, ok := h.acp.liveOptions(r.Context(), p.TenantID, agent.SpaceID, profileID, cwd); ok {
			httpx.JSON(w, 200, out)
			return
		}
	}
	httpx.JSON(w, 200, h.snapshotOptions(r.Context(), p, agentID, profileID))
}

func (m *acpRuntimeManager) liveOptions(ctx context.Context, tenant, space, profile, cwd string) (map[string]any, bool) {
	m.mu.Lock()
	var candidate *acpLiveRuntime
	for _, rt := range m.runtimes {
		if rt.tenantID == tenant && rt.spaceID == space && rt.profileID == profile && rt.optionsSupported && !rt.isClosed() && !strings.HasPrefix(rt.sid, acpTaskPrefix) {
			candidate = rt
			break
		}
	}
	m.mu.Unlock()
	if candidate == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, acpRPCShortTimeout)
	defer cancel()
	var out map[string]any
	if err := candidate.call(ctx, "session/options", map[string]any{"cwd": cwd}, &out); err != nil || out == nil {
		return nil, false
	}
	options, _ := out["configOptions"].([]any)
	result := map[string]any{"source": "agent", "configOptions": options}
	if parsed := parseACPConfigOptions(options); parsed.models != nil {
		result["models"] = parsed.models
		if parsed.reasoning != nil {
			result["reasoning"] = parsed.reasoning
		}
	}
	if speed := acpSpeedOption(options); speed != nil {
		result["speed"] = speed
	}
	if modes := parseACPModes(out["modes"]); modes != nil {
		result["modes"] = modes
	}
	return result, true
}

// snapshotOptions reads the newest persisted runtime state of this profile in
// a conversation the caller can access.
func (h *handler) snapshotOptions(ctx context.Context, p httpx.Principal, agentID, profileID string) map[string]any {
	var rows []struct {
		Raw string `gorm:"column:origin_json"`
	}
	_ = h.deps.Gorm.WithContext(ctx).Table("cloud_agent_sessions").Select("origin_json").
		Where("tenant_id=? AND agent_id=? AND kind='acp' AND COALESCE(created_by_user_id,'')=? AND origin_json LIKE ?", p.TenantID, agentID, p.UserID, "%"+profileID+"%").
		Order("updated_at DESC").Limit(10).Find(&rows).Error
	for _, row := range rows {
		var origin struct {
			ProfileID string         `json:"acpProfileId"`
			State     map[string]any `json:"acpRuntimeState"`
		}
		if json.Unmarshal([]byte(row.Raw), &origin) != nil || origin.ProfileID != profileID || origin.State == nil {
			continue
		}
		options, _ := origin.State["configOptions"].([]any)
		if len(options) == 0 && origin.State["models"] == nil {
			continue
		}
		out := map[string]any{"source": "snapshot", "configOptions": options}
		for _, key := range []string{"models", "reasoning", "speed", "modes"} {
			if value, ok := origin.State[key]; ok {
				out[key] = value
			}
		}
		return out
	}
	return map[string]any{"source": "none", "configOptions": []any{}}
}

// --- elicitation/complete --------------------------------------------------

// handleElicitationComplete closes a URL elicitation card once the agent
// reports the out-of-band interaction finished.
func (rt *acpLiveRuntime) handleElicitationComplete(params map[string]any) {
	id := acpText(params["elicitationId"])
	if id == "" {
		return
	}
	rt.mu.Lock()
	requestID := rt.urlElicitations[id]
	delete(rt.urlElicitations, id)
	run := rt.currentRunID
	rt.mu.Unlock()
	if requestID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), acpRPCShortTimeout)
	defer cancel()
	_, _ = rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "elicitation_resolved", optionalString(run), map[string]any{"requestId": requestID, "completed": true, "cancelled": false})
}

func (rt *acpLiveRuntime) rememberURLElicitation(requestID string, params map[string]any) {
	if acpText(params["mode"]) != "url" {
		return
	}
	id := acpText(params["elicitationId"])
	if id == "" {
		return
	}
	rt.mu.Lock()
	if rt.urlElicitations == nil {
		rt.urlElicitations = map[string]string{}
	}
	if len(rt.urlElicitations) < 64 {
		rt.urlElicitations[id] = requestID
	}
	rt.mu.Unlock()
}

// --- subagents -------------------------------------------------------------

const acpMaxSubagents = 64

type acpSubagent struct {
	parent string
	title  string
}

// isKnownSession reports whether an ACP session id is this conversation's
// session or a child it announced.
func (rt *acpLiveRuntime) isKnownSessionLocked(id string) bool {
	if id == "" {
		return false
	}
	if id == rt.acpSessionID {
		return true
	}
	_, ok := rt.subagents[id]
	return ok
}

// handleSubagentUpdate registers or patches a child announced on a known
// (parent or child) session and persists it for the chat.
func (rt *acpLiveRuntime) handleSubagentUpdate(parent string, update map[string]any) []acpTimelineEvent {
	child := acpText(update["sessionId"])
	rt.mu.Lock()
	if child == "" || child == parent || child == rt.acpSessionID || !rt.isKnownSessionLocked(parent) {
		rt.mu.Unlock()
		return nil
	}
	if rt.subagents == nil {
		rt.subagents = map[string]*acpSubagent{}
	}
	entry := rt.subagents[child]
	if entry == nil {
		if len(rt.subagents) >= acpMaxSubagents {
			rt.mu.Unlock()
			return nil
		}
		entry = &acpSubagent{parent: parent}
		rt.subagents[child] = entry
	} else if entry.parent != parent {
		rt.mu.Unlock()
		return nil // a child never moves to another parent
	}
	payload := map[string]any{"childSessionId": child, "parentSessionId": parent}
	if parent == rt.acpSessionID {
		payload["parentSessionId"] = nil // the conversation itself
	}
	for _, key := range []string{"title", "description", "cwd"} {
		if value, present := update[key]; present {
			text := acpTruncate(acpText(value), 300)
			payload[key] = text
			if key == "title" {
				entry.title = text
			}
		}
	}
	if state, present := update["state"]; present {
		payload["state"] = acpChildState(state)
	}
	rt.mu.Unlock()
	return []acpTimelineEvent{{Type: "acp_subagent", Payload: payload}}
}

func acpChildState(raw any) any {
	state, _ := raw.(map[string]any)
	if state == nil {
		return nil
	}
	return map[string]any{"status": acpText(state["status"])}
}

// childUpdateEvents records a child session's own updates in the parent
// conversation without mixing them into the parent's reply.
func childUpdateEvents(child string, update map[string]any) []acpTimelineEvent {
	kind := acpText(update["sessionUpdate"])
	payload := map[string]any{"childSessionId": child, "sessionUpdate": kind}
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		text := acpRenderContent(update["content"])
		if text == "" {
			return nil
		}
		payload["text"] = acpTruncate(text, 4000)
		if id := acpText(update["messageId"]); id != "" {
			payload["messageId"] = id
		}
	case "tool_call", "tool_call_update":
		payload["toolCallId"] = acpText(update["toolCallId"])
		for _, key := range []string{"title", "status", "kind"} {
			if value := acpText(update[key]); value != "" {
				payload[key] = acpTruncate(value, 300)
			}
		}
	case "plan":
		payload["entries"] = update["entries"]
	default:
		return nil
	}
	return []acpTimelineEvent{{Type: "acp_subagent_update", Payload: payload}}
}

// sessionMessageEvents persists session-directed messages between sessions.
func sessionMessageEvents(view string, update map[string]any) []acpTimelineEvent {
	kind := acpText(update["sessionUpdate"])
	id := acpText(update["messageId"])
	if id == "" {
		return nil
	}
	payload := map[string]any{"viewSessionId": view, "messageId": id, "sessionUpdate": kind}
	switch kind {
	case "session_message":
		for _, key := range []string{"senderSessionId", "recipientSessionId", "senderMessageId", "recipientMessageId"} {
			if value, present := update[key]; present {
				payload[key] = value
			}
		}
		if content, present := update["content"]; present {
			payload["text"] = acpTruncate(acpRenderContent(content), 4000)
		}
	case "session_message_chunk":
		text := acpRenderContent(update["content"])
		if text == "" {
			return nil
		}
		payload["text"] = acpTruncate(text, 4000)
	}
	return []acpTimelineEvent{{Type: "acp_session_message", Payload: payload}}
}

// handleSessionScopedUpdate takes subagent_update, session messages and every
// update for an announced child. It returns true when the update was consumed.
func (rt *acpLiveRuntime) handleSessionScopedUpdate(params, update map[string]any) bool {
	session := acpText(params["sessionId"])
	kind := acpText(update["sessionUpdate"])
	rt.mu.Lock()
	own := rt.acpSessionID == "" || session == rt.acpSessionID
	_, child := rt.subagents[session]
	run := rt.currentRunID
	rt.mu.Unlock()
	var events []acpTimelineEvent
	switch {
	case kind == "subagent_update" && (own || child):
		events = rt.handleSubagentUpdate(session, update)
	case kind == "session_message" || kind == "session_message_chunk":
		if !own && !child {
			return true
		}
		events = sessionMessageEvents(session, update)
	case child:
		events = childUpdateEvents(session, update)
	default:
		return false
	}
	if len(events) == 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), acpRPCShortTimeout)
	defer cancel()
	for _, event := range events {
		if _, err := rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, event.Type, optionalString(run), event.Payload); err != nil {
			return true
		}
	}
	return true
}
