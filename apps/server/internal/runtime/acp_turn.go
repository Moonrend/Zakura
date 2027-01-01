// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var errACPStopConfirmed = errors.New("ACP adapter confirmed cancellation")

func (reply acpRPCReply) cancelled() bool {
	if reply.err != nil {
		var rpc *acpRPCError
		return errors.As(reply.err, &rpc) && rpc.Code == -32800 // RequestCancelled
	}
	var result struct {
		StopReason string `json:"stopReason"`
	}
	return json.Unmarshal(reply.result, &result) == nil && result.StopReason == "cancelled"
}

// session/cancel is a notification, not an acknowledgement. Only the original
// prompt ID can settle the turn. The notification, outstanding decisions and
// callback shutdown all share one budget, independent of the cancelled request.
// A nil reply channel means the caller already received a cancellation reply.
func (rt *acpLiveRuntime) cancelTurn(reply <-chan acpRPCReply) bool {
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), 1500*time.Millisecond)
	defer cancel()
	rt.mu.Lock()
	session, run := rt.acpSessionID, rt.currentRunID
	rt.mu.Unlock()
	if run == "" || session == "" || rt.isClosed() {
		return false
	}
	if reply != nil {
		if err := rt.notify(ctx, "session/cancel", map[string]any{"sessionId": session}); err != nil {
			return false
		}
	}
	store := rt.manager.h.store
	if err := store.cancelApprovals(ctx, rt.tenantID, rt.agentID, rt.sid, run); err != nil {
		return false
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		rt.mu.Lock()
		// Do not race a form being persisted or a decision being written.
		// Permission callbacks unwind themselves when turnDone closes.
		var forms []acpInbound
		active := len(rt.callbackSlots)
		for _, entry := range rt.callbackCancels {
			if entry.child != "" {
				active--
			}
		}
		if active <= 0 {
			for key, request := range rt.inbound {
				if request.child == "" && request.method == "elicitation/create" {
					delete(rt.inbound, key)
					delete(rt.urlElicitations, request.elicitation)
					forms = append(forms, request)
				}
			}
		}
		idle := rt.leases == 1 && active <= 0
		for _, request := range rt.inbound {
			if request.child == "" {
				idle = false
			}
		}
		for _, terminal := range rt.terminals {
			if terminal.child == "" {
				idle = false
			}
		}
		rt.mu.Unlock()
		for _, form := range forms {
			if err := rt.writeContext(ctx, map[string]any{"jsonrpc": "2.0", "id": form.id, "result": map[string]any{"action": "cancel"}}); err != nil {
				return false
			}
			if _, err := store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "elicitation_resolved", &run, map[string]any{"requestId": form.interaction, "cancelled": true}); err != nil {
				return false
			}
		}
		if reply == nil && idle && len(forms) == 0 {
			return ctx.Err() == nil && !rt.retiring.Load() && !rt.isClosed()
		}
		select {
		case response := <-reply:
			if !response.cancelled() {
				return false
			}
			reply = nil
		case <-ctx.Done():
			return false
		case <-rt.done:
			return false
		case <-tick.C:
		}
	}
}

// A model rejection can be remedied with a different model on the same
// session. A generic internal error does not establish what the adapter did.
func acpTurnRejected(err error) bool {
	if acpMethodRejected(err) || acpAuthRequired(err) {
		return true
	}
	var rpc *acpRPCError
	if !errors.As(err, &rpc) {
		return false
	}
	for _, text := range []string{rpc.Message, acpRPCErrorDetail(rpc.Data)} {
		message := strings.ToLower(text)
		if strings.Contains(message, "no available channel for model") || strings.Contains(message, "model not found") || strings.Contains(message, "unsupported model") {
			return true
		}
	}
	return false
}

// A missing model, file or provider is not a missing session. Do not use a
// generic JSON-RPC internal error, or an arbitrary 'not found', as evidence.
func acpSessionGone(err error, sessionID string) bool {
	var rpc *acpRPCError
	if !errors.As(err, &rpc) || acpAuthRequired(err) {
		return false
	}
	if rpc.Code == -32601 {
		return true // session/load itself isn't implemented
	}
	if rpc.Code == -32600 {
		// codex-acp ≥2.14 keeps a chat on the model provider it was created
		// with. After the instance switches between its own account and the
		// Zakura route, the old chat cannot be reopened, only replaced.
		var data struct {
			Reason string `json:"reason"`
		}
		return json.Unmarshal(rpc.Data, &data) == nil && strings.HasPrefix(data.Reason, "model_provider_")
	}
	if rpc.Code == -32002 {
		// ACP "Resource not found" names the missing session in data.sessionId.
		// The same code for another resource (a file, a model) is not a loss.
		var data map[string]any
		if len(rpc.Data) == 0 || string(rpc.Data) == "null" {
			return true
		}
		if json.Unmarshal(rpc.Data, &data) == nil {
			if id, ok := data["sessionId"].(string); ok {
				return id == sessionID
			}
			return len(data) == 0
		}
		return false
	}
	for _, text := range []string{rpc.Message, acpRPCErrorDetail(rpc.Data)} {
		message := strings.ToLower(strings.TrimSpace(text))
		message = strings.TrimPrefix(message, "internal error: ")
		for _, reason := range []string{"session not found", "session does not exist", "unknown session", "unknown session id", "session expired", "session/load not supported", "session/load unsupported"} {
			if message == reason || strings.HasPrefix(message, reason+":") {
				return true
			}
		}
	}
	return false
}

const acpHistoryLostNotice = "ACP 无法恢复之前的会话，已新建会话。聊天记录仍保留在 Zakura，但不会自动传给新的会话。"
