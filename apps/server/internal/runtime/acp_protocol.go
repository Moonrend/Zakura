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
func (rt *acpLiveRuntime) embedTerminalOutputLocked(update map[string]any) map[string]any {
	toolCallID := acpText(update["toolCallId"])
	list, hasTerminal := acpTerminalItems(update["content"])
	if hasTerminal && toolCallID != "" {
		if rt.toolTerminals == nil {
			rt.toolTerminals = map[string][]string{}
		}
		if len(rt.toolTerminals) < 256 {
			ids := []string{}
			for _, raw := range list {
				if item, _ := raw.(map[string]any); item["type"] == "terminal" {
					if id := acpText(item["terminalId"]); id != "" {
						ids = append(ids, id)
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
	if _, explicit := update["content"]; explicit && !hasTerminal {
		return update
	}
	if update["rawOutput"] != nil {
		return update
	}
	output := func(id string) (string, bool) {
		terminal := rt.terminals[id]
		if terminal == nil {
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
		for _, id := range ids {
			if value, ok := output(id); ok && value != "" {
				resolved = append(resolved, text(value))
			}
		}
		if len(resolved) == 0 {
			return update
		}
	}
	out := make(map[string]any, len(update))
	for key, value := range update {
		out[key] = value
	}
	out["content"] = resolved
	return out
}

type acpCompaction struct {
	summary   string
	announced bool
	finished  bool
}

// applyCompactionLocked maps the ID-addressed compaction entity onto the
// timeline's context_compacting / context_compacted pair. Updates after the
// terminal status cannot patch the persisted event and are dropped.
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
			return nil
		}
		entry = &acpCompaction{}
		rt.compactions[id] = entry
	}
	if entry.finished {
		return nil
	}
	if kind == "compaction_summary_chunk" {
		block, _ := update["content"].(map[string]any)
		entry.summary = acpTruncate(entry.summary+acpRenderBlock(block), 20_000)
	} else if raw, present := update["summary"]; present {
		entry.summary = acpTruncate(acpRenderContent(raw), 20_000) // null and [] clear it
	}
	events := []acpTimelineEvent{}
	status := acpText(update["status"])
	if kind == "compaction_update" && (status == "completed" || status == "failed" || status == "cancelled") {
		entry.finished = true
		payload := map[string]any{"source": "auto", "provider": "acp", "compactionId": id, "status": status, "failed": status != "completed", "summary": entry.summary}
		if message := strings.TrimSpace(acpText(update["error"])); message != "" {
			payload["error"] = acpTruncate(message, 2000)
		}
		return append(events, acpTimelineEvent{Type: "context_compacted", Payload: payload})
	}
	if !entry.announced {
		entry.announced = true
		events = append(events, acpTimelineEvent{Type: "context_compacting", Payload: map[string]any{"phase": "summarizing", "source": "auto", "provider": "acp", "compactionId": id}})
	}
	return events
}

type acpCallbackCancel struct {
	cancel    context.CancelFunc
	requested bool
}

func (rt *acpLiveRuntime) trackCallback(key string, cancel context.CancelFunc) func() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if key == "" || rt.callbackCancels[key] != nil {
		return func() {}
	}
	if rt.callbackCancels == nil {
		rt.callbackCancels = map[string]*acpCallbackCancel{}
	}
	entry := &acpCallbackCancel{cancel: cancel}
	rt.callbackCancels[key] = entry
	return func() {
		rt.mu.Lock()
		if rt.callbackCancels[key] == entry {
			delete(rt.callbackCancels, key)
		}
		rt.mu.Unlock()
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
	pending, waiting := rt.inbound[key]
	if !waiting || pending.method != "elicitation/create" {
		rt.mu.Unlock()
		return
	}
	delete(rt.inbound, key)
	run := rt.currentRunID
	rt.leases++
	rt.mu.Unlock()
	defer rt.releaseLease()
	if rt.respond(pending.id, map[string]any{"action": "cancel"}, nil) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), 5*time.Second)
	defer cancel()
	_, _ = rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "elicitation_resolved", optionalString(run), map[string]any{"requestId": key, "cancelled": true})
}
