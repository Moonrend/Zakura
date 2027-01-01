// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
)

func acpReplayFingerprint(role, text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(role+"\x00"+text)))
}

// Only a successful load commits replay. Match whole messages, independently
// of how the agent split the live and replay streams into chunks. Counts keep
// repeated identical replies distinct. Never execute a historical callback.
func (rt *acpLiveRuntime) applyReplay(root string, frames []map[string]any) {
	if len(frames) == 0 || strings.HasPrefix(rt.sid, acpTaskPrefix) {
		return
	}
	ctx := rt.manager.h.deps.RunContext()
	store := rt.manager.h.store
	known := map[string]int{}
	var seq int64
	deltas := map[string]*strings.Builder{}
	for {
		events, err := store.ListEvents(ctx, rt.tenantID, rt.agentID, rt.sid, seq, 500)
		if err != nil {
			return
		}
		for _, e := range events {
			seq = e.Seq
			var p map[string]any
			_ = json.Unmarshal(e.Payload, &p)
			if e.Type == "user_message" || e.Type == "assistant_message" {
				known[acpReplayFingerprint(e.Type, acpText(p["content"]))]++
			}
			if e.Type == "reasoning_delta" || e.Type == "assistant_delta" && p["acpBackground"] == true {
				role := "thought"
				if e.Type == "assistant_delta" {
					role = "assistant_message"
				}
				k := role + ":" + acpText(p["messageId"])
				if deltas[k] == nil {
					deltas[k] = &strings.Builder{}
				}
				deltas[k].WriteString(acpText(p["delta"]))
			}
			if k := acpText(p["acpReplayKey"]); k != "" {
				known[k]++
			}
			if e.Type == "tool_call_start" || e.Type == "tool_call_result" {
				known[e.Type+":"+acpText(p["toolCallId"])] = 1
			}
			if e.Type == "acp_subagent_update" || e.Type == "acp_session_message" || e.Type == "acp_plan" {
				delete(p, "acpBackground")
				known[acpReplayFingerprint(e.Type, string(rawJSON(p)))]++
			}
			if e.Type == "acp_subagent" {
				known["child:"+acpText(p["childSessionId"])] = 1
			}
		}
		if len(events) < 500 {
			break
		}
	}
	for key, b := range deltas {
		role, _, _ := strings.Cut(key, ":")
		known[acpReplayFingerprint(role, b.String())]++
	}
	skip := func(event acpTimelineEvent) bool {
		key := acpReplayFingerprint(event.Type, string(rawJSON(event.Payload)))
		if known[key] > 0 {
			known[key]--
			return true
		}
		return false
	}
	var text strings.Builder
	var role, mid string
	flush := func() {
		if text.Len() == 0 {
			return
		}
		value := text.String()
		text.Reset()
		key := acpReplayFingerprint(role, value)
		if known[key] > 0 {
			known[key]--
			return
		}
		if role == "user_message" && strings.HasPrefix(value, "Zakura host rendering capabilities (") {
			return
		}
		_, _ = store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "run_log", nil, map[string]any{"acpBackground": true, "acpReplayKey": key, "message": value, "data": map[string]any{"source": "acp-history", "role": role}})
	}
	for _, frame := range frames {
		session := acpText(frame["sessionId"])
		u, _ := frame["update"].(map[string]any)
		kind := acpText(u["sessionUpdate"])
		if kind == "notice" {
			continue
		}
		if session == root && (kind == "user_message_chunk" || kind == "agent_message_chunk" || kind == "agent_thought_chunk") {
			next := map[string]string{"user_message_chunk": "user_message", "agent_message_chunk": "assistant_message", "agent_thought_chunk": "thought"}[kind]
			id := acpText(u["messageId"])
			if next != role || mid != id {
				flush()
			}
			role, mid = next, id
			part := acpRenderContent(u["content"])
			if !strings.HasPrefix(part, "Zakura host rendering capabilities (") {
				text.WriteString(part)
			}
			continue
		}
		flush()
		if kind == "subagent_update" && known["child:"+acpText(u["sessionId"])] > 0 {
			rt.handleSubagentUpdate(session, u)
			continue
		}
		if kind == "session_message" || kind == "session_message_chunk" {
			if events := sessionMessageEvents(session, u); len(events) > 0 && skip(events[0]) {
				continue
			}
		} else if session != root {
			if events := childUpdateEvents(session, u); len(events) > 0 && skip(events[0]) {
				continue
			}
		} else if kind == "tool_call" || kind == "tool_call_update" {
			id := acpText(u["toolCallId"])
			if known["tool_call_result:"+id] > 0 {
				continue
			}
			if kind == "tool_call" && known["tool_call_start:"+id] > 0 {
				u["sessionUpdate"] = "tool_call_update"
			}
		} else if kind == "plan_update" || kind == "plan_removed" || kind == "plan" {
			effect := translateACPUpdate(u, "", "")
			if len(effect.events) > 0 && skip(effect.events[0]) {
				rt.mu.Lock()
				if rt.plans == nil {
					rt.plans = map[string]bool{}
				}
				if kind == "plan_removed" {
					delete(rt.plans, effect.planID)
				} else if effect.planID != "" {
					rt.plans[effect.planID] = true
				}
				rt.mu.Unlock()
				continue
			}
		}
		rt.handleUpdate(frame)
	}
	flush()
}

// A tool_call_update is a partial update. Keep previous fields for a result
// containing only status, but do not re-emit unchanged arguments on progress.
func (rt *acpLiveRuntime) mergeToolLocked(session string, update map[string]any) map[string]any {
	id := acpText(update["toolCallId"])
	if id == "" {
		return update
	}
	key := acpScopedID(session, id)
	if rt.toolState == nil {
		rt.toolState = map[string]map[string]any{}
	}
	current := rt.toolState[key]
	if current == nil || update["sessionUpdate"] == "tool_call" {
		current = map[string]any{}
	}
	for k, v := range update {
		current[k] = v
	}
	if current["status"] == "completed" || current["status"] == "failed" {
		delete(rt.toolState, key)
		if _, explicit := update["rawInput"]; !explicit {
			delete(current, "rawInput")
		}
		return current
	}
	if len(rt.toolState) < 256 {
		rt.toolState[key] = current
	}
	return update
}
