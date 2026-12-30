// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type mcpRelayKey struct{}
type mcpCallRelay struct {
	h        *handler
	session  string
	owner    mcpSessionOwner
	writer   http.ResponseWriter
	progress any
	started  bool
	// progressCount numbers notifications/progress the relay itself emits.
	progressCount int64
}

func (s *mcpCallRelay) emit(frame any) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if !s.started {
		s.writer.Header().Set("Content-Type", "text/event-stream")
		s.writer.Header().Set("Cache-Control", "no-store")
		s.writer.Header().Set("X-Accel-Buffering", "no")
		s.started = true
	}
	if _, err = fmt.Fprintf(s.writer, "event: message\ndata: %s\n\n", data); err != nil {
		return err
	}
	return http.NewResponseController(s.writer).Flush()
}

type mcpWireFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

// Only the POST that initiated the tool call may receive its progress or prompts.
// The upstream ID never leaves this call. Clients reply using a gateway ID.
func (s *mcpCallRelay) ask(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var question struct {
		Mode            string         `json:"mode"`
		Message         string         `json:"message"`
		RequestedSchema map[string]any `json:"requestedSchema"`
		URL             string         `json:"url"`
	}
	if err := json.Unmarshal(params, &question); err != nil || question.Message == "" {
		return nil, errors.New("unsupported elicitation form")
	}
	urlMode := question.Mode == "url"
	if urlMode {
		if _, ok := mcpSafeElicitationURL(question.URL); !ok {
			return nil, errors.New("unsupported elicitation URL")
		}
	} else if question.RequestedSchema == nil || (question.Mode != "" && question.Mode != "form") {
		return nil, errors.New("unsupported elicitation form")
	}
	id := s.h.store.id()
	answer := make(chan json.RawMessage, 1)
	s.h.mcpMu.Lock()
	session, ok := s.h.mcpSessions[s.session]
	allowed := session.Elicit
	if urlMode {
		allowed = session.ElicitURL
	}
	if !ok || session.Owner != s.owner || !allowed || len(session.Pending) >= 16 || !session.Expires.After(s.h.store.now()) {
		s.h.mcpMu.Unlock()
		return nil, errors.New("elicitation unavailable")
	}
	session.Pending[id] = answer
	s.h.mcpMu.Unlock()
	defer func() { s.h.mcpMu.Lock(); delete(session.Pending, id); s.h.mcpMu.Unlock() }()
	if err := s.emit(rpcEnvelope{JSONRPC: "2.0", ID: id, Method: "elicitation/create", Params: params}); err != nil {
		return nil, err
	}
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	select {
	case result := <-answer:
		return result, nil
	case <-session.Done:
		return nil, errors.New("MCP session closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("elicitation expired")
	}
}

func (h *handler) acceptMCPAnswer(id string, owner mcpSessionOwner, req rpcEnvelope) bool {
	key, ok := req.ID.(string)
	if !ok || req.JSONRPC != "2.0" || (len(req.Result) == 0) == (len(req.Error) == 0) {
		return false
	}
	result := req.Result
	if len(req.Error) > 0 {
		result = json.RawMessage(`{"action":"cancel"}`)
	}
	var value struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(result, &value) != nil || (value.Action != "accept" && value.Action != "decline" && value.Action != "cancel") {
		return false
	}
	h.mcpMu.Lock()
	defer h.mcpMu.Unlock()
	sess, ok := h.mcpSessions[id]
	if !ok || sess.Owner != owner || !sess.Expires.After(h.store.now()) {
		return false
	}
	ch := sess.Pending[key]
	if ch == nil {
		return false
	}
	delete(sess.Pending, key)
	ch <- result
	return true
}

func readMCPStream(body io.Reader, id any, event func(mcpWireFrame) error) ([]byte, error) {
	limit := &io.LimitedReader{R: body, N: maxMCPResponseBytes + 1}
	reader := gwNewSSEReader(limit)
	expected, _ := json.Marshal(id)
	for {
		ev, err := reader.Next()
		if limit.N == 0 {
			return nil, errors.New("MCP response exceeds size limit")
		}
		if err != nil {
			return nil, fmt.Errorf("MCP stream ended before its response: %w", err)
		}
		if strings.TrimSpace(ev.Data) == "" {
			// 2025-11-25 servers prime resumable streams with an empty event.
			continue
		}
		var f mcpWireFrame
		if json.Unmarshal([]byte(ev.Data), &f) != nil || f.JSONRPC != "2.0" {
			return nil, errors.New("invalid MCP stream frame")
		}
		if f.Method != "" {
			if err = event(f); err != nil {
				return nil, err
			}
			continue
		}
		if string(f.ID) == string(expected) {
			return []byte(ev.Data), nil
		}
	}
}

func mcpUpstreamEvents(ctx context.Context, client *http.Client, req *http.Request, respHeader http.Header, relay *mcpCallRelay, broker mcpInputBroker, inst mcpInstance, callMethod string) func(mcpWireFrame) error {
	return func(frame mcpWireFrame) error {
		if len(frame.ID) == 0 {
			if frame.Method == "notifications/tools/list_changed" {
				invalidateMCPTools(inst.ID)
			}
			if frame.Method == "notifications/message" && broker != nil {
				var msg struct {
					Level  string          `json:"level"`
					Logger string          `json:"logger"`
					Data   json.RawMessage `json:"data"`
				}
				if json.Unmarshal(frame.Params, &msg) == nil {
					broker.log(ctx, inst, msg.Level, msg.Logger, msg.Data)
				}
				return nil
			}
			if relay != nil && callMethod == "tools/call" {
				switch frame.Method {
				case "notifications/tools/list_changed":
					return relay.emit(rpcEnvelope{JSONRPC: "2.0", Method: frame.Method})
				case "notifications/progress":
					var p map[string]any
					if json.Unmarshal(frame.Params, &p) == nil && relay.progress != nil && p["progressToken"] == relay.progress {
						p["progressToken"] = relay.progress
						return relay.emit(rpcEnvelope{JSONRPC: "2.0", Method: frame.Method, Params: p})
					}
				}
			}
			return nil
		}
		answer := map[string]any{"jsonrpc": "2.0", "id": frame.ID, "error": map[string]any{"code": -32601, "message": "unsupported server request"}}
		switch {
		case relay != nil && broker == nil && callMethod == "tools/call" && frame.Method == "elicitation/create":
			result, err := relay.ask(ctx, frame.Params)
			if err == nil {
				delete(answer, "error")
				answer["result"] = result
			}
		case broker != nil && frame.Method == "elicitation/create":
			// A legacy server asking mid-call: the same user-facing path as a
			// multi round-trip elicitation (relay, ACP conversation, or run).
			result := mcpDeclineResult
			if elicitation, ok := mcpParseElicitation(frame.Params); ok {
				if form, urlMode := broker.elicitModes(ctx); elicitation.Mode == "form" && form || elicitation.Mode == "url" && urlMode {
					answered, err := broker.elicit(ctx, inst, elicitation)
					if err != nil {
						return err
					}
					result = answered
				}
			}
			delete(answer, "error")
			answer["result"] = result
		case frame.Method == "roots/list":
			delete(answer, "error")
			answer["result"] = map[string]any{"roots": []any{}}
		}
		payload, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		post, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL.String(), bytes.NewReader(payload))
		if err != nil {
			return err
		}
		post.Header = req.Header.Clone()
		if next := respHeader.Get("Mcp-Session-Id"); next != "" {
			post.Header.Set("Mcp-Session-Id", next)
		}
		ack, err := client.Do(post)
		if err != nil {
			return err
		}
		defer ack.Body.Close()
		if ack.StatusCode/100 != 2 {
			return fmt.Errorf("MCP response delivery status %d", ack.StatusCode)
		}
		return nil
	}
}
