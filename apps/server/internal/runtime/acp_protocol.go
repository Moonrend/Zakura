// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// acpProtocolVersion is the ACP major version Zakura implements (schema v1).
const acpProtocolVersion = 1

func acpInitializeParams(terminalAuth bool) map[string]any {
	return map[string]any{
		"protocolVersion": acpProtocolVersion,
		"clientCapabilities": map[string]any{
			"auth":        map[string]any{"terminal": terminalAuth},
			"fs":          map[string]any{"readTextFile": true, "writeTextFile": true},
			"terminal":    true,
			"elicitation": map[string]any{"form": map[string]any{}, "url": map[string]any{}},
			// Child sessions are recorded per conversation (acp_subagent events).
			"subagents": map[string]any{},
			// plan_update / plan_removed: acp_plan events keyed by planId.
			"plan": map[string]any{},
			"session": map[string]any{
				"configOptions": map[string]any{"boolean": map[string]any{}},
				// The timeline already renders compaction progress and summaries.
				"compaction": map[string]any{},
				// notice updates become live run_log entries (data.source "acp-notice").
				"notices": map[string]any{},
			},
		},
		"clientInfo": map[string]any{"name": "zakura", "title": "Zakura", "version": "go-rewrite"},
	}
}

// The Agent answers with the requested version or its own latest one. A
// different major version is not something Zakura can speak.
func acpCheckProtocolVersion(initialized map[string]any) error {
	raw, ok := initialized["protocolVersion"]
	if !ok || raw == nil {
		return nil // early adapters omitted the field while speaking v1
	}
	switch value := raw.(type) {
	case float64:
		if value == acpProtocolVersion {
			return nil
		}
	case string:
		if strings.TrimSpace(value) == fmt.Sprint(acpProtocolVersion) {
			return nil
		}
	}
	text, _ := json.Marshal(raw)
	return fmt.Errorf("ACP agent requires protocol version %s; Zakura supports version %d", acpTruncate(string(text), 32), acpProtocolVersion)
}

func acpMethodNotFound(err error) bool {
	var rpc *acpRPCError
	return errors.As(err, &rpc) && rpc.Code == -32601
}

func (rt *acpLiveRuntime) restorable() bool {
	return rt.loadSupported || rt.resumeSupported
}

func acpTerminalItems(content any) ([]any, bool) {
	list, ok := content.([]any)
	if !ok {
		return nil, false
	}
	for _, raw := range list {
		if item, _ := raw.(map[string]any); item["type"] == "terminal" {
			return list, true
		}
	}
	return list, false
}

// embedTerminalOutputLocked resolves ToolCallContent {"type":"terminal"} on a
// finished tool call to the output of the Client terminal it names, so the
// tool result shows what the command printed. The terminal can be released
// before the final update, so remember which terminals each tool embedded.
func acpScopedID(session, id string) string { return string(rawJSON([]string{session, id})) }

func (rt *acpLiveRuntime) embedTerminalOutputLocked(session string, update map[string]any) map[string]any {
	toolCallID := acpScopedID(session, acpText(update["toolCallId"]))
	list, hasTerminal := acpTerminalItems(update["content"])
	if hasTerminal && acpText(update["toolCallId"]) != "" {
		if rt.toolTerminals == nil {
			rt.toolTerminals = map[string][]string{}
		}
		if len(rt.toolTerminals) < 256 {
			ids := []string{}
			for _, raw := range list {
				if item, _ := raw.(map[string]any); item["type"] == "terminal" {
					if id := acpText(item["terminalId"]); id != "" {
						ids = append(ids, acpScopedID(session, id))
					}
				}
			}
			rt.toolTerminals[toolCallID] = ids
		}
	}
	status := acpText(update["status"])
	if status != "completed" && status != "failed" {
		return update
	}
	ids := rt.toolTerminals[toolCallID]
	delete(rt.toolTerminals, toolCallID)
	defer func() {
		for _, key := range ids {
			rt.forgetTerminalLocked(key)
		}
	}()
	if _, explicit := update["content"]; explicit && !hasTerminal {
		return update
	}
	if update["rawOutput"] != nil {
		return update
	}
	output := func(id string) (string, bool) {
		terminal := rt.terminals[id]
		if terminal == nil {
			v, ok := rt.releasedOutput[acpScopedID(session, id)]
			return v, ok
		}
		if terminal.child != session {
			return "", false
		}
		terminal.mu.Lock()
		defer terminal.mu.Unlock()
		return terminal.output, true
	}
	text := func(value string) map[string]any {
		return map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": value}}
	}
	resolved := []any{}
	if hasTerminal {
		for _, raw := range list {
			item, _ := raw.(map[string]any)
			if item["type"] != "terminal" {
				resolved = append(resolved, raw)
			} else if value, ok := output(acpText(item["terminalId"])); ok && value != "" {
				resolved = append(resolved, text(value))
			}
		}
	} else {
		return update
	}
	out := make(map[string]any, len(update))
	for key, value := range update {
		out[key] = value
	}
	out["content"] = resolved
	return out
}

type acpCompaction struct {
	summary         string
	status, message string
	finished        bool
}

// applyCompactionLocked maps the ID-addressed compaction entity onto the
// timeline's context_compacting / context_compacted pair. Chunks only store
// their delta, keeping event storage linear in the streamed summary size.
func (rt *acpLiveRuntime) applyCompactionLocked(kind string, update map[string]any) []acpTimelineEvent {
	id := acpText(update["compactionId"])
	if id == "" {
		return nil
	}
	if rt.compactions == nil {
		rt.compactions = map[string]*acpCompaction{}
	}
	entry := rt.compactions[id]
	if entry == nil {
		if len(rt.compactions) >= 64 {
			for key, v := range rt.compactions {
				if v.finished {
					delete(rt.compactions, key)
					break
				}
			}
			if len(rt.compactions) >= 64 {
				return nil
			}
		}
		entry = &acpCompaction{status: "in_progress"}
		rt.compactions[id] = entry
	}
	payload := map[string]any{"source": "auto", "provider": "acp", "compactionId": id}
	if kind == "compaction_summary_chunk" {
		block, _ := update["content"].(map[string]any)
		delta := acpTruncate(acpRenderBlock(block), 20_000)
		entry.summary = acpTruncate(entry.summary+delta, 20_000)
		payload["delta"] = delta
	} else {
		if raw, present := update["summary"]; present {
			entry.summary = acpTruncate(acpRenderContent(raw), 20_000)
			payload["summary"] = entry.summary
		}
		if raw, present := update["error"]; present {
			entry.message = acpTruncate(acpText(raw), 2000)
			payload["error"] = entry.message
		}
		if status := acpText(update["status"]); status != "" {
			entry.status = status
		}
	}
	payload["status"] = entry.status
	// Only an explicit replacement may overwrite a previous connection's
	// summary. The final snapshot is also useful to truncated history windows.
	_, replacement := update["summary"]
	payload["retainSummary"] = !replacement
	entry.finished = entry.status == "completed" || entry.status == "failed" || entry.status == "cancelled"
	if entry.finished && kind != "compaction_summary_chunk" {
		payload["summary"], payload["failed"] = entry.summary, entry.status != "completed"
		return []acpTimelineEvent{{Type: "context_compacted", Payload: payload}}
	}
	payload["phase"] = "summarizing"
	return []acpTimelineEvent{{Type: "context_compacting", Payload: payload}}
}

type acpCallbackCancel struct {
	ctx       context.Context
	child     string
	turn      <-chan struct{}
	cancel    context.CancelFunc
	requested bool
}

func (rt *acpLiveRuntime) registerCallbackLocked(id json.RawMessage, params map[string]any) *acpCallbackCancel {
	key := rpcIDDisplay(id)
	if _, exists := rt.inbound[key]; exists || rt.callbackCancels[key] != nil {
		return nil
	}
	if rt.callbackCancels == nil {
		rt.callbackCancels = map[string]*acpCallbackCancel{}
	}
	ctx, cancel := context.WithCancel(rt.manager.h.deps.RunContext())
	entry := &acpCallbackCancel{ctx: ctx, cancel: cancel, turn: rt.turnDone}
	if session := acpText(params["sessionId"]); rt.subagents[session] != nil {
		entry.child = session
		entry.turn = nil
	}
	rt.callbackCancels[key] = entry
	return entry
}

func (rt *acpLiveRuntime) finishCallback(key string, entry *acpCallbackCancel) {
	rt.mu.Lock()
	delete(rt.callbackCancels, key)
	var pending acpInbound
	if entry.requested {
		pending = rt.takeFormLocked(key)
	}
	rt.mu.Unlock()
	entry.cancel()
	rt.cancelForm(pending)
}

func (rt *acpLiveRuntime) answerCancelled(id json.RawMessage, method string) {
	switch method {
	case "session/request_permission":
		_ = rt.respond(id, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
	case "elicitation/create":
		_ = rt.respond(id, map[string]any{"action": "cancel"}, nil)
	default:
		_ = rt.respond(id, nil, &map[string]any{"code": -32800, "message": "Request cancelled"})
	}
}

func (rt *acpLiveRuntime) callbackCancelRequested(key string) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	entry := rt.callbackCancels[key]
	return entry != nil && entry.requested
}

// cancelInboundRequest handles $/cancel_request for a request the Agent sent
// us. A running callback is interrupted and answers -32800; a form or URL
// elicitation still waiting for the user is answered with the cancel action.
func (rt *acpLiveRuntime) cancelInboundRequest(params map[string]any) {
	raw, ok := params["requestId"]
	if !ok || raw == nil {
		return
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return
	}
	key := rpcIDDisplay(encoded)
	rt.mu.Lock()
	if entry := rt.callbackCancels[key]; entry != nil {
		entry.requested = true
		rt.mu.Unlock()
		entry.cancel()
		return
	}
	pending := rt.takeFormLocked(key)
	rt.mu.Unlock()
	rt.cancelForm(pending)
}

func (rt *acpLiveRuntime) takeFormLocked(key string) acpInbound {
	pending := rt.inbound[key]
	if pending.method != "elicitation/create" {
		return acpInbound{}
	}
	delete(rt.inbound, key)
	delete(rt.urlElicitations, pending.elicitation)
	rt.leases++
	return pending
}

func (rt *acpLiveRuntime) cancelForm(pending acpInbound) {
	if pending.method == "" {
		return
	}
	defer rt.releaseLease()
	if rt.respond(pending.id, map[string]any{"action": "cancel"}, nil) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), 5*time.Second)
	defer cancel()
	_, _ = rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "elicitation_resolved", optionalString(pending.run), map[string]any{"requestId": pending.interaction, "cancelled": true})
}
