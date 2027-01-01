// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

// runnerHub is the native Go control plane for the existing zakura-agent. Agents
// dial this endpoint, so nodes behind NAT never need to expose an inbound port.
type runnerHub struct {
	deps        *appdeps.Dependencies
	mu          sync.RWMutex
	sessions    map[string]*runnerSession
	seq         atomic.Uint64
	admissionMu sync.Mutex             // serialize claims without blocking lookups during SQL
	installed   []func(*runnerSession) // guarded by mu; run after a connection is installed
}

// onInstalled registers a callback for every newly installed connection.
func (h *runnerHub) onInstalled(fn func(*runnerSession)) {
	h.mu.Lock()
	h.installed = append(h.installed, fn)
	h.mu.Unlock()
}

type runnerFrame struct {
	TimeDevice   bool            `json:"timeDevice,omitempty"`
	DeviceMicros int64           `json:"deviceMicros,omitempty"`
	Type         string          `json:"type"`
	ID           string          `json:"id,omitempty"`
	Method       string          `json:"method,omitempty"`
	Params       json.RawMessage `json:"params,omitempty"`
	OK           *bool           `json:"ok,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Error        string          `json:"error,omitempty"`
	Stream       string          `json:"stream,omitempty"`
	Chan         string          `json:"chan,omitempty"`
	Data         string          `json:"data,omitempty"`
}

type runnerReply struct {
	deviceMicros int64
	result       json.RawMessage
	err          error
}

// Stream delivery is serialized per stream, but never runs on the runner read
// loop: consumers may issue runner RPCs while handling an event. Keep startup
// output until onStream subscribes (start replies and output can race).
const runnerStreamMaxBytes = 1 << 20
const runnerStreamMaxPendingBytes = 8 << 20
const runnerStreamMaxPending = 128

type runnerStreamEvent struct {
	channel string
	data    []byte
}

type runnerStream struct {
	callback   func(string, []byte)
	onOverflow func()
	events     []runnerStreamEvent
	bytes      int
	draining   bool
}

type runnerSession struct {
	acpPulls        sync.Map // image -> *acpImageLookup, only while a pull is in progress
	hub             *runnerHub
	nodeID          string
	conn            net.Conn
	rw              *bufio.ReadWriter
	writeGate       chan struct{}
	mu              sync.Mutex
	pending         map[string]chan runnerReply
	streamQueues    map[string]*runnerStream
	streamBytes     int
	retiredStreams  map[string]uint64
	retiredIDs      [2 * runnerStreamMaxPending]string
	retiredSeq      uint64
	done            chan struct{}
	closeOne        sync.Once
	ready           atomic.Bool
	configChanged   chan struct{}
	updateRequested chan struct{}
	lastSeen        atomic.Int64
	// Immutable after admission. Generation fences other hubs with the same DB.
	tokenHash, installation string
	generation              int64
	refreshMu               sync.Mutex
	info                    atomic.Pointer[runnerInfo]
}

func newRunnerHub(deps *appdeps.Dependencies) *runnerHub {
	hub := &runnerHub{deps: deps, sessions: map[string]*runnerSession{}}
	if deps != nil {
		deps.LiveRunners = hub.presence
	}
	return hub
}

func (h *runnerHub) presence() []appdeps.RunnerPresence {
	h.mu.RLock()
	defer h.mu.RUnlock()
	live := make([]appdeps.RunnerPresence, 0, len(h.sessions))
	for id, s := range h.sessions {
		if s.online() {
			live = append(live, appdeps.RunnerPresence{ID: id, Generation: s.generation, LastSeenAt: runtimeTimeString(time.UnixMilli(s.lastSeen.Load()))})
		}
	}
	return live
}

func (h *handler) runnerHubHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		httpx.Error(w, http.StatusUpgradeRequired, "websocket upgrade required")
		return
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || len(r.Header.Values("Authorization")) != 1 || r.URL.RawQuery != "" || !strings.HasPrefix(token, "rnr_") || len(token) > 4096 {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	var node runnerRecord
	err := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Select("id,kind,incarnation,connection_generation").Where("token_hash=? AND kind<>'local'", hash).Take(&node).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if err != nil {
		statusErr(w, err)
		return
	}
	nodeID := *node.ID
	installationIncarnation, err := h.cacheRuntimeNodeToken(r.Context(), nodeID, token)
	if err != nil || !h.hubIdentity(r, nodeID, installationIncarnation) {
		httpx.Error(w, http.StatusForbidden, "node enrollment is unavailable")
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	hijacker, ok := w.(http.Hijacker)
	if !ok || key == "" {
		httpx.Error(w, http.StatusBadRequest, "invalid websocket handshake")
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	sumAccept := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sumAccept[:])
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return
	}
	s := &runnerSession{writeGate: make(chan struct{}, 1), hub: h.hub, nodeID: nodeID, conn: conn, rw: rw, pending: map[string]chan runnerReply{}, streamQueues: map[string]*runnerStream{}, done: make(chan struct{})}
	s.tokenHash, s.installation = hash, installationIncarnation
	s.configChanged = make(chan struct{}, 1)
	s.updateRequested = make(chan struct{}, 1)
	s.generation = node.Generation + 1
	s.lastSeen.Store(time.Now().UnixMilli())
	stopShutdown := context.AfterFunc(h.deps.RunContext(), func() { s.close(errors.New("server stopped")) })
	defer stopShutdown()
	defer expireRunnerTLS(r, s)()
	defer func() {
		s.close(errors.New("runner disconnected"))
		h.hub.remove(s)
	}()
	go s.readLoop()
	if err := s.writeJSON(runnerFrame{Type: "welcome", ID: nodeID}); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	err = h.admitRunner(ctx, s, node)
	cancel()
	if err != nil {
		return
	}
	// The credential remains node authentication material, but it is no longer
	// retained as retrievable installation material after successful enrollment.
	runnerTokenCache.Delete(nodeID)
	h.sendRunnerSettings(s)
	h.autoUpdateRunner(s)
	var lastRequest time.Time
	nextUpdate := time.Now().Add(15 * time.Minute)
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.configChanged:
			h.sendRunnerSettings(s)
			h.autoUpdateRunner(s)
		case <-s.updateRequested:
			if time.Since(lastRequest) >= 5*time.Second {
				lastRequest = time.Now()
				h.requestRunnerUpdate(s)
			}
		case <-ticker.C:
			refreshCtx, refreshCancel := context.WithTimeout(h.deps.RunContext(), 8*time.Second)
			refreshErr := h.refreshRunnerSession(refreshCtx, s)
			refreshCancel()
			if errors.Is(refreshErr, errInstallationRevoked) {
				return
			}
			// Failed probes do not advance a checkpoint. The read loop alone
			// updates liveness, including when only pong succeeds.
			if !s.online() {
				return
			}
			if refreshErr == nil && time.Now().After(nextUpdate) {
				h.sendRunnerSettings(s)
				h.autoUpdateRunner(s)
				nextUpdate = time.Now().Add(15 * time.Minute)
			}
			if err := s.writeJSON(runnerFrame{Type: "ping", ID: "beat"}); err != nil {
				return
			}
		}
	}
}

func (h *runnerHub) install(session *runnerSession) {
	h.mu.Lock()
	previous := h.sessions[session.nodeID]
	h.sessions[session.nodeID] = session
	hooks := append([]func(*runnerSession){}, h.installed...)
	h.mu.Unlock()
	if previous != nil {
		previous.close(errors.New("runner connection replaced"))
	}
	for _, fn := range hooks {
		go fn(session)
	}
}

func (h *runnerHub) remove(s *runnerSession) {
	h.mu.Lock()
	if h.sessions[s.nodeID] != s {
		h.mu.Unlock()
		return
	}
	delete(h.sessions, s.nodeID)
	h.mu.Unlock()
	if s.generation == 0 || h.deps == nil || h.deps.Gorm == nil {
		return
	}
	// A reconnect may have already claimed this node on another server.
	// Checkpoint the last received frame, even on orderly server shutdown.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(h.deps.RunContext()), 3*time.Second)
	defer cancel()
	_ = h.deps.Gorm.WithContext(ctx).Exec(`UPDATE runtime_nodes SET status=CASE WHEN status='draining' THEN status ELSE 'offline' END,last_seen_at=?,updated_at=? WHERE id=? AND kind<>'local' AND token_hash=? AND connection_generation=?`,
		runtimeTimeString(time.UnixMilli(s.lastSeen.Load())), runtimeTimeString(time.Now()), s.nodeID, s.tokenHash, s.generation).Error
}

func (s *runnerSession) online() bool {
	if s == nil || !s.ready.Load() || time.Since(time.UnixMilli(s.lastSeen.Load())) > 60*time.Second {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (h *runnerHub) get(nodeID string) (*runnerSession, error) {
	if h != nil {
		h.mu.RLock()
		s := h.sessions[nodeID]
		h.mu.RUnlock()
		if s.online() {
			return s, nil
		}
	}
	return nil, errors.New("runtime node agent is offline")
}

// Read paths already holding the row can reject a replaced connection even
// before this hub's next authorization check.
func (h *runnerHub) current(id string, generation int64) *runnerSession {
	s, err := h.get(id)
	if err != nil || s.generation != generation {
		return nil
	}
	return s
}

func runnerStatus(stored string, s *runnerSession) string {
	if stored == "draining" {
		return stored
	}
	if s != nil {
		return "online"
	}
	return "offline"
}

func (s *runnerSession) close(reason error) {
	s.closeOne.Do(func() {
		s.ready.Store(false)
		close(s.done)
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.mu.Lock()
		for id, pending := range s.pending {
			delete(s.pending, id)
			select {
			case pending <- runnerReply{err: reason}:
			default:
			}
		}
		listeners := []func(string, []byte){}
		for _, stream := range s.streamQueues {
			if stream.callback != nil {
				listeners = append(listeners, stream.callback)
			}
		}
		s.streamQueues = map[string]*runnerStream{}
		s.streamBytes = 0
		s.mu.Unlock()
		for _, listener := range listeners {
			go listener("error", []byte(reason.Error()))
		}
	})
}

func (s *runnerSession) writeJSON(frame runnerFrame) error {
	return s.writeJSONContext(context.Background(), frame)
}

func (s *runnerSession) writeJSONContext(ctx context.Context, frame runnerFrame) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return s.writeFrameContext(ctx, 0x1, raw)
}

// Bound both waiting for the writer and the socket write itself. An RPC budget
// cannot be enforced by selecting ctx.Done only after an unbounded write.
func (s *runnerSession) writeFrameContext(ctx context.Context, opcode byte, raw []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case s.writeGate <- struct{}{}:
		defer func() { <-s.writeGate }()
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("runtime node agent is offline")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetWriteDeadline(time.Now()); close(interrupted) })
	defer func() {
		if !stop() {
			<-interrupted
		}
		_ = s.conn.SetWriteDeadline(time.Time{})
	}()
	err := writeWSFrame(s.rw.Writer, opcode, raw)
	if err != nil {
		// A partially written frame cannot safely be reused by another RPC.
		s.close(err)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return err
}

func (s *runnerSession) readLoop() {
	defer s.close(errors.New("runner connection closed"))
	var fragmented []byte
	var fragmentOpcode byte
	for {
		final, opcode, payload, err := readWSFrameParts(s.rw.Reader, 16<<20)
		if err != nil {
			return
		}
		if opcode == 0x8 {
			return
		}
		if opcode == 0x9 {
			if err := s.writeFrameContext(context.Background(), 0xA, payload); err != nil {
				return
			}
			continue
		}
		if opcode == 0xA {
			continue
		}
		switch opcode {
		case 0x1, 0x2:
			if fragmentOpcode != 0 {
				return
			}
			if !final {
				fragmentOpcode = opcode
				fragmented = payload
				continue
			}
		case 0x0:
			if fragmentOpcode == 0 || len(fragmented)+len(payload) > 16<<20 {
				return
			}
			fragmented = append(fragmented, payload...)
			if !final {
				continue
			}
			payload = fragmented
			fragmented = nil
			fragmentOpcode = 0
		default:
			return
		}
		var frame runnerFrame
		if json.Unmarshal(payload, &frame) != nil {
			continue
		}
		s.lastSeen.Store(time.Now().UnixMilli())
		switch frame.Type {
		case "update.request":
			// Only a request for this connection's bundled release. Ignore all
			// caller-supplied ids, URLs and other parameters.
			if s.ready.Load() {
				select {
				case s.updateRequested <- struct{}{}:
				default:
				}
			}
		case "pong", "hello":
			continue
		case "res":
			s.mu.Lock()
			pending := s.pending[frame.ID]
			delete(s.pending, frame.ID)
			s.mu.Unlock()
			if pending != nil {
				if frame.OK != nil && !*frame.OK {
					pending <- runnerReply{deviceMicros: frame.DeviceMicros, err: errors.New(frame.Error)}
				} else {
					pending <- runnerReply{deviceMicros: frame.DeviceMicros, result: frame.Result}
				}
			}
		case "stream":
			data, err := base64.StdEncoding.DecodeString(frame.Data)
			if err != nil {
				continue
			}
			s.queueStream(frame.Stream, frame.Chan, data)
		}
	}
}

func (s *runnerSession) call(ctx context.Context, method string, params any, out any) error {
	if method == "docker.create" || method == "docker.run" {
		var err error
		params, err = s.tenantContainerParams(ctx, method, params)
		if err != nil {
			return err
		}
	}
	return s.callRPC(ctx, method, params, out)
}

func (s *runnerSession) callRPC(ctx context.Context, method string, params any, out any) error {
	defer acpPhase(ctx, "rpc."+method)()
	if ctx.Value(acpStartupKey{}) != nil && method != "docker.pull" {
		budget := 10 * time.Second
		if method == "docker.create" {
			budget = 30 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A caller may retain this socket across a takeover on another replica.
	// Admission and periodic probes perform their own binding checks.
	if s.ready.Load() && s.generation != 0 && method != "sys.info" && method != "workspace.identity" {
		if err := s.checkOwner(ctx); err != nil {
			return err
		}
	}
	id := fmt.Sprintf("%d", s.hub.seq.Add(1))
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	pending := make(chan runnerReply, 1)
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		return errors.New("runtime node agent is offline")
	default:
	}
	s.pending[id] = pending
	s.mu.Unlock()
	tr, _ := ctx.Value(acpTimingKey{}).(*acpTimings)
	endWrite := acpPhase(ctx, "rpc.queue+write")
	writeErr := s.writeJSONContext(ctx, runnerFrame{Type: "req", ID: id, Method: method, Params: raw, TimeDevice: tr != nil})
	endWrite()
	if err := writeErr; err != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		return err
	}
	select {
	case reply := <-pending:
		if tr != nil && reply.deviceMicros > 0 && reply.deviceMicros <= computerImagePullTimeout.Microseconds() {
			tr.record("device."+method, time.Duration(reply.deviceMicros)*time.Microsecond)
		}
		if reply.err != nil {
			return reply.err
		}
		if out == nil || len(reply.result) == 0 || string(reply.result) == "null" {
			return nil
		}
		return json.Unmarshal(reply.result, out)
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		{
			go func() {
				budget, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = s.writeJSONContext(budget, runnerFrame{Type: "cancel", ID: id})
			}()
		}
		return ctx.Err()
	case <-s.done:
		return errors.New("runtime node agent is offline")
	}
}

func (s *runnerSession) queueStream(id, channel string, data []byte) {
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		return
	default:
	}
	if _, retired := s.retiredStreams[id]; retired {
		s.mu.Unlock()
		return
	}
	if s.streamQueues == nil {
		s.streamQueues = map[string]*runnerStream{}
	}
	q := s.streamQueues[id]
	if q == nil {
		if len(s.streamQueues) >= runnerStreamMaxPending {
			s.mu.Unlock()
			s.close(errors.New("runner stream backlog exhausted"))
			return
		}
		q = &runnerStream{}
		s.streamQueues[id] = q
	}
	// Overflow is a transport failure, never silent truncation of ACP JSON or
	// loss of a short-lived process's exit. Include event overhead in the bound.
	size := len(data) + 32
	if q.bytes+size > runnerStreamMaxBytes || s.streamBytes+size > runnerStreamMaxPendingBytes {
		// A slow desktop viewer can reconnect for a fresh framebuffer. Retire
		// that stream before closing it so late chunks cannot fill a new queue.
		if abort := q.onOverflow; abort != nil {
			s.retireStreamLocked(id, q)
			s.mu.Unlock()
			go abort()
			return
		}
		s.mu.Unlock()
		s.close(errors.New("runner stream backlog exhausted"))
		return
	}
	q.events = append(q.events, runnerStreamEvent{channel, append([]byte(nil), data...)})
	q.bytes += size
	s.streamBytes += size
	s.startStreamLocked(id, q)
	s.mu.Unlock()
}

func (s *runnerSession) startStreamLocked(id string, q *runnerStream) {
	if q.callback != nil && !q.draining && len(q.events) > 0 {
		q.draining = true
		go s.drainStream(id, q)
	}
}

func (s *runnerSession) drainStream(id string, q *runnerStream) {
	for {
		s.mu.Lock()
		if s.streamQueues[id] != q || q.callback == nil || len(q.events) == 0 {
			q.draining = false
			s.mu.Unlock()
			return
		}
		event, callback := q.events[0], q.callback
		q.events[0] = runnerStreamEvent{}
		q.events = q.events[1:]
		size := len(event.data) + 32
		q.bytes -= size
		s.streamBytes -= size
		s.mu.Unlock()
		callback(event.channel, event.data)
	}
}

func (s *runnerSession) onStream(id string, callback func(string, []byte)) func() {
	return s.onStreamWithOverflow(id, callback, nil)
}

func (s *runnerSession) onStreamWithOverflow(id string, callback func(string, []byte), onOverflow func()) func() {
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		go callback("error", []byte("runtime node agent is offline"))
		return func() {}
	default:
	}
	if s.streamQueues == nil {
		s.streamQueues = map[string]*runnerStream{}
	}
	delete(s.retiredStreams, id)
	q := s.streamQueues[id]
	if q == nil {
		q = &runnerStream{}
		s.streamQueues[id] = q
	}
	q.callback = callback
	q.onOverflow = onOverflow
	s.startStreamLocked(id, q)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		s.retireStreamLocked(id, q)
		s.mu.Unlock()
	}
}

func (s *runnerSession) retireStreamLocked(id string, q *runnerStream) {
	if s.streamQueues[id] != q {
		return
	}
	s.streamBytes -= q.bytes
	delete(s.streamQueues, id)
	// Exit often races explicit detach. Do not turn late frames back into
	// never-subscribed startup queues, which eventually disconnect the node.
	if s.retiredStreams == nil {
		s.retiredStreams = make(map[string]uint64)
	}
	seq := s.retiredSeq
	slot := seq % uint64(len(s.retiredIDs))
	old := s.retiredIDs[slot]
	if n, ok := s.retiredStreams[old]; ok && n+uint64(len(s.retiredIDs)) == seq {
		delete(s.retiredStreams, old)
	}
	s.retiredStreams[id] = seq
	s.retiredIDs[slot] = id
	s.retiredSeq++
}

func readWSFrameSized(r *bufio.Reader, limit uint64) (byte, []byte, error) {
	_, opcode, payload, err := readWSFrameParts(r, limit)
	return opcode, payload, err
}

func readWSFrameParts(r *bufio.Reader, limit uint64) (bool, byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return false, 0, nil, err
	}
	opcode := head[0] & 0x0f
	if head[0]&0x70 != 0 {
		return false, 0, nil, errors.New("unsupported websocket extensions")
	}
	if opcode >= 0x8 && (head[0]&0x80 == 0 || head[1]&0x7f > 125) {
		return false, 0, nil, errors.New("invalid websocket control frame")
	}
	masked := head[1]&0x80 != 0
	if !masked {
		return false, 0, nil, errors.New("client websocket frames must be masked")
	}
	n := uint64(head[1] & 0x7f)
	if n == 126 {
		var value [2]byte
		if _, err := io.ReadFull(r, value[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(value[:]))
	} else if n == 127 {
		var value [8]byte
		if _, err := io.ReadFull(r, value[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(value[:])
	}
	if n > limit {
		return false, 0, nil, errors.New("websocket frame too large")
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return false, 0, nil, err
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return false, 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0]&0x80 != 0, opcode, payload, nil
}
