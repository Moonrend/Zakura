// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// stdio server requests have no parent call ID. An interactive MCP session
// owns its child process and serializes tool calls so a prompt has one owner.
type stdioInteractiveSession struct {
	parent, bridge *StdioBridge
	sid            string
	life           context.Context
	cancel         context.CancelFunc
	timer          *time.Timer
	once           sync.Once
	gate           sync.Mutex
	mu             sync.Mutex
	events         chan []byte
	callDone       chan struct{}
	prompts        map[string]json.RawMessage
}

func interactiveInitialize(raw []byte) bool {
	var req struct {
		Params struct {
			Capabilities struct {
				Elicitation map[string]any `json:"elicitation"`
			} `json:"capabilities"`
		} `json:"params"`
	}
	return json.Unmarshal(raw, &req) == nil && req.Params.Capabilities.Elicitation != nil
}

func (b *StdioBridge) startInteractive(w http.ResponseWriter, r *http.Request, raw []byte) {
	sid, err := bridgeSessionID()
	if err != nil {
		writeBridgeError(w, 500, nil, -32603, err.Error())
		return
	}
	child, _ := NewStdioBridge(b.opts)
	ctx, cancel := context.WithCancel(context.Background())
	s := &stdioInteractiveSession{parent: b, bridge: child, sid: sid, life: ctx, cancel: cancel}
	child.private = s
	child.sessions[sid] = make(chan []byte, 64)
	b.mu.Lock()
	if b.closed.Load() || len(b.interactive) >= 16 {
		b.mu.Unlock()
		cancel()
		writeBridgeError(w, 503, nil, -32603, "interactive session capacity reached")
		return
	}
	if b.interactive == nil {
		b.interactive = map[string]*stdioInteractiveSession{}
	}
	s.timer = time.AfterFunc(30*time.Minute, s.stop)
	b.interactive[sid] = s
	b.mu.Unlock()
	reply, err := child.initialize(r.Context(), sid, raw)
	if err != nil {
		s.stop()
		writeBridgeError(w, 500, nil, -32603, err.Error())
		return
	}
	w.Header().Set("Mcp-Session-Id", sid)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(reply)
}

func (s *stdioInteractiveSession) stop() {
	s.once.Do(func() {
		s.parent.mu.Lock()
		delete(s.parent.interactive, s.sid)
		s.timer.Stop()
		s.parent.mu.Unlock()
		s.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.bridge.Close(ctx)
	})
}

func (s *stdioInteractiveSession) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		s.stop()
		w.WriteHeader(204)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.life, cancel)
	defer stop()
	s.bridge.ServeHTTP(w, r.WithContext(ctx))
}

func (s *stdioInteractiveSession) receive(method, id string, raw []byte) bool {
	if method != "elicitation/create" && method != "notifications/progress" && method != "notifications/tools/list_changed" {
		return false
	}
	s.mu.Lock()
	events, done := s.events, s.callDone
	if events == nil {
		s.mu.Unlock()
		return false
	}
	if method == "elicitation/create" {
		if id == "" {
			s.mu.Unlock()
			return true
		}
		key := fmt.Sprintf("%s:%d", s.sid, s.bridge.requestSeq.Add(1))
		s.prompts[key] = json.RawMessage(id)
		raw, _ = replaceRPCID(raw, key)
	}
	s.mu.Unlock()
	select {
	case events <- raw:
	case <-done:
	case <-s.life.Done():
	}
	return true
}

func (s *stdioInteractiveSession) answer(w http.ResponseWriter, raw []byte) {
	var a struct {
		ID     string          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &a) != nil || (len(a.Result) == 0) == (len(a.Error) == 0) {
		writeBridgeError(w, 400, nil, -32600, "invalid prompt response")
		return
	}
	s.mu.Lock()
	id, ok := s.prompts[a.ID]
	delete(s.prompts, a.ID)
	s.mu.Unlock()
	if !ok {
		writeBridgeError(w, 400, nil, -32600, "unknown prompt")
		return
	}
	payload, err := replaceRPCID(raw, id)
	if err == nil {
		b := s.bridge
		b.writeMu.Lock()
		b.mu.Lock()
		in := b.stdin
		b.mu.Unlock()
		if in == nil {
			err = errors.New("stdio MCP unavailable")
		} else {
			_, err = in.Write(append(payload, '\n'))
		}
		b.writeMu.Unlock()
	}
	if err != nil {
		writeBridgeError(w, 502, nil, -32603, err.Error())
		return
	}
	w.WriteHeader(202)
}

func (s *stdioInteractiveSession) tool(w http.ResponseWriter, r *http.Request, sid string, raw []byte, id json.RawMessage) {
	events := make(chan []byte)
	done := make(chan struct{})
	s.mu.Lock()
	s.events, s.callDone, s.prompts = events, done, make(map[string]json.RawMessage)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); close(done); s.events = nil; s.prompts = nil; s.mu.Unlock() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	result := make(chan bridgeReply, 1)
	go func() { reply, err := s.bridge.call(ctx, sid, raw); result <- bridgeReply{reply, err} }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	flusher := http.NewResponseController(w)
	for {
		var frame []byte
		terminal := false
		select {
		case <-ctx.Done():
			s.stop()
			return
		case frame = <-events:
		case reply := <-result:
			frame = reply.raw
			terminal = true
			if reply.err != nil {
				frame, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32603, "message": reply.err.Error()}})
				s.stop()
			}
		}
		if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", strings.TrimSpace(string(frame))); err != nil || flusher.Flush() != nil {
			s.stop()
			return
		}
		if terminal {
			return
		}
	}
}
