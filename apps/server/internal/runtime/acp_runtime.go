// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// acpRuntimeManager owns long-lived ACP adapter processes on selected runtime
// nodes.  The Go server only transports JSON-RPC; commands always execute in
// the agent's jailed host workspace or workspace container.
type acpExistingOnlyKey struct{}

var errACPRuntimeBusy = errors.New("ACP authentication or prompt is active")

type acpRuntimeManager struct {
	warm        *acpWarmPool
	images      map[acpImageKey]*acpImageLookup
	authChanged chan struct{}
	h           *handler
	mu          sync.Mutex
	runtimes    map[string]*acpLiveRuntime
	starting    map[string]*acpRuntimeStart
	drains      map[acpProfileKey]bool
	stopped     bool
	mcpGrants   map[string]*acpMCPGrant
	standby     *acpStandbyPool
	startedMs   int64           // process start: older uncertain intents belong to earlier instances
	reconciling map[string]bool // tenant\x00space -> a background cleanup reconcile runs
	closed      chan struct{}   // closed by closeAll (see closedCh)
	shutdownOne sync.Once
	connectedAt map[string]int64 // node -> when its current connection was installed
}

type acpRuntimeStart struct {
	done      chan struct{}
	rt        *acpLiveRuntime
	err       error
	cancel    context.CancelFunc
	preEffect atomic.Bool
	claiming  atomic.Bool // waiting for credentials, including device completion
	deleted   atomic.Bool
	retired   bool // guarded by the manager's mutex
	tenantID  string
	spaceID   string
	profileID string
}

type acpRPCReply struct {
	result json.RawMessage
	err    error
}

type acpRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Prefer the adapter's explanation over the generic JSON-RPC message. Both
// fields are untrusted and may be persisted in a session snapshot.
func (e *acpRPCError) Error() string {
	text := acpErrorText(e.Message)
	if detail := acpRPCErrorDetail(e.Data); detail != "" {
		text = detail
	}
	return fmt.Sprintf("ACP error %d: %s", e.Code, text)
}

// Only JSON-RPC rejections known to precede execution authorize a fallback.
// An internal error, timeout or lost response may follow a remote effect.
func acpMethodRejected(err error) bool {
	var e *acpRPCError
	return errors.As(err, &e) && (e.Code == -32601 || e.Code == -32602)
}
func acpAuthRequired(err error) bool {
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	if rpcErr.Code == -32000 {
		return true
	}
	// Only an explicit HTTP status counts. A model error mentioning a 401,
	// for example, must not send the user through the login flow.
	var data struct {
		Status int `json:"http_status"`
	}
	return json.Unmarshal(rpcErr.Data, &data) == nil && (data.Status == 401 || data.Status == 403)
}

type acpInbound struct {
	method                                     string
	id                                         json.RawMessage
	options                                    map[string]string
	interaction, child, run, mode, elicitation string
	schema                                     map[string]any
}

type acpLiveRuntime struct {
	homePublished, homeAttempted                         atomic.Bool
	homeBinding                                          *acpHomeBinding
	shell                                                *acpShell
	idleTimer                                            *time.Timer
	manager                                              *acpRuntimeManager
	tenantID, agentID, sid                               string
	profileID, acpSessionID                              string
	adapterImage                                         string
	runner                                               *runnerSession
	remote                                               *remoteWorkspace
	streamOwner                                          string
	processID                                            string
	containerID                                          string
	workspaceContainerID                                 string // borrowed custom command target, never remove it
	computerID                                           string
	writeMethod, closeMethod                             string
	detach                                               func()
	seq                                                  atomic.Uint64
	mu                                                   sync.Mutex
	pending                                              map[string]chan acpRPCReply
	inbound                                              map[string]acpInbound
	buffer                                               []byte
	done                                                 chan struct{}
	closeOne                                             sync.Once
	closeErr                                             error
	state                                                map[string]any
	currentRunID                                         string
	turnDone                                             <-chan struct{} // cancels callbacks without destroying the transport
	firstUpdate                                          func()
	retired                                              atomic.Bool // no new work, active operations may finish
	retiring                                             atomic.Bool // transport is closing, discard late frames
	leases                                               int
	launchFingerprint                                    string
	assistant                                            strings.Builder
	assistantID, thoughtID                               string
	userID                                               string
	toolStarted                                          map[string]time.Time
	toolRecorded                                         map[string]bool
	spaceID, workingDir                                  string
	previousSessionID                                    string
	preferredModel                                       string
	loadSupported                                        bool
	resumeSupported                                      bool
	closeSupported                                       bool   // sessionCapabilities.close
	systemPromptSupported                                bool   // sessionCapabilities.systemPrompt (append mode)
	authStatusSupported                                  bool   // agentCapabilities.auth.status
	authStatusUpdates                                    uint64 // notifications received under mu
	titleSupported                                       bool   // sessionCapabilities.title
	optionsSupported                                     bool   // sessionCapabilities.options
	listSupported, deleteSupported, directoriesSupported bool
	additionalDirectories                                []string
	initialOptions                                       map[string]any
	remoteSessions                                       map[string]acpRemoteRef
	legacyModes                                          map[string]any
	configRevision                                       uint64
	loadingID, loadRPC, promptRPC, newRPC                string
	replaying, promptEnded                               bool
	replayFrames                                         []map[string]any
	replayBytes                                          int
	backgroundID, backgroundMessage                      string
	toolState                                            map[string]map[string]any
	releasedOutput                                       map[string]string
	titleRevision                                        atomic.Uint64
	urlElicitations                                      map[string]acpURLCard
	subagents                                            map[string]*acpSubagent   // announced child sessions
	projectSwitching                                     atomic.Bool               // detached by a project switch; ensure waits for close
	standby                                              atomic.Bool               // preloaded for the Space default, not bound to a conversation
	adopted                                              atomic.Bool               // a conversation adopted this runtime from the standby pool
	prompted                                             atomic.Bool               // at least one prompt was sent (a draft is never prompted)
	pendingSwitch                                        *acpProjectSwitch         // first prompt carries the transcript excerpt
	agentMessageID                                       string                    // last ContentChunk messageId of the agent's reply
	plans                                                map[string]bool           // identified plans shown by acp_plan (plan_update)
	compactions                                          map[string]*acpCompaction // compaction_update entities of the current turn
	toolTerminals                                        map[string][]string       // toolCallId -> embedded terminal IDs
	callbackCancels                                      map[string]*acpCallbackCancel
	authMu                                               sync.Mutex
	approvalMu                                           sync.Mutex
	approvalUpdatePending                                atomic.Bool
	terminals                                            map[string]*acpTerminal
	callbackSlots                                        chan struct{}
	snapshotMu                                           sync.Mutex
	mcpHTTP                                              bool
	mcpSkipped                                           bool
	mcpWarning                                           string // Zakura MCP not attached (gateway unreachable)
	previousMCPWarning                                   string
	mcpActor                                             *httpx.Principal
	mcpGrantHash                                         string
	stderr                                               acpStderrTail
	loginPrompt                                          *acpLoginPrompt // transient, only during authenticate
	zakuraRouted                                         bool
	initialAccount                                       *bool // explicit initialize hint, never saved to session history
}

func newACPRuntimeManager(h *handler) *acpRuntimeManager {
	m := &acpRuntimeManager{h: h, warm: newACPWarmPool(), runtimes: map[string]*acpLiveRuntime{}, starting: map[string]*acpRuntimeStart{}}
	if h.store != nil {
		m.startedMs = h.store.now().UnixMilli()
	}
	if h.hub != nil {
		// Sweep orphaned standbys and preload the Spaces of each connected node.
		h.hub.onInstalled(func(s *runnerSession) { m.standbys().runnerConnected(s) })
	}
	go func() {
		<-h.deps.RunContext().Done()
		// Remove containers while the runner sockets are still open (the
		// server's BeforeShutdown joins this), then close what is left.
		ctx, cancel := context.WithTimeout(context.Background(), acpShutdownCleanupBudget)
		m.shutdown(ctx)
		cancel()
		m.closeAll()
	}()
	return m
}

func (m *acpRuntimeManager) closeAll() {
	m.mu.Lock()
	if !m.stopped && m.closed != nil {
		close(m.closed)
	}
	m.stopped = true
	m.cancelStartsLocked("")
	var flights []chan struct{}
	for _, flight := range m.starting {
		flights = append(flights, flight.done)
	}
	items := make([]*acpLiveRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		items = append(items, rt)
	}
	m.runtimes = map[string]*acpLiveRuntime{}
	pool := m.standby
	m.mu.Unlock()
	if pool != nil {
		pool.closeAll()
	}
	m.warm.drain("")
	for _, rt := range items {
		rt.close(errors.New("server shutting down"))
	}
	// Starts already past their first remote effect finish (they were told to
	// stop at the next safe point) and close what they launched.
	deadline := time.After(20 * time.Second)
	for _, done := range flights {
		select {
		case <-done:
		case <-deadline:
			return
		}
	}
}

func (m *acpRuntimeManager) ensure(ctx context.Context, tenantID, agentID, sid string) (*acpLiveRuntime, error) {
	ctx, finishTrace := traceACP(ctx, "ensure")
	defer finishTrace()
	agent, err := m.h.store.GetAgent(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	required, policyErr := sandboxRequiredForAgent(agent)
	if policyErr != nil {
		return nil, policyErr
	}
	if required {
		return nil, errors.New("ACP adapters are unavailable for sandbox agents")
	}
	if strings.HasPrefix(sid, acpTaskPrefix) {
		run, _ := ctx.Value(computerRunKey{}).(string)
		if run == "" {
			return nil, ErrNotFound
		}
	}
	// Check ownership before consulting either the live or in-flight cache.
	// A cached process must never make a session usable by another agent.
	sess, err := m.h.store.GetSession(ctx, tenantID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if sess.Kind != "acp" {
		return nil, errors.New("not an ACP session")
	}
	var origin struct {
		ProfileID    string `json:"acpProfileId"`
		ACPSessionID string `json:"acpSessionId"`
	}
	_ = json.Unmarshal(sess.Origin, &origin)
	key := tenantID + "\x00" + sid
	m.mu.Lock()
	// Check admission and register the start in the same critical section,
	// before resolving a configuration that a credential change invalidates.
	if m.stopped {
		m.mu.Unlock()
		return nil, context.Canceled
	}
	if m.drains[acpProfileKey{tenantID, agent.SpaceID, origin.ProfileID}] && ctx.Value(acpExistingOnlyKey{}) == nil {
		m.mu.Unlock()
		return nil, errACPCredentialBusy
	}
	if current := m.runtimes[key]; current != nil {
		select {
		case <-current.done:
			m.mu.Unlock()
			if ctx.Value(acpExistingOnlyKey{}) != nil {
				return nil, ErrNotFound
			}
			// done revokes callbacks before cleanup finishes. Wait for its outcome
			// before replacing the process, and retain unconfirmed cleanup.
			if err := current.close(nil); err != nil {
				m.reconcileCleanupLater(map[acpProfileKey]bool{current.profileKey(): true})
				if !replacingACPLogin(ctx, current.profileKey()) {
					return nil, err
				}
			}
			current.mu.Lock()
			busy := current.leases != 0 || len(current.callbackSlots) != 0
			current.mu.Unlock()
			if busy {
				return nil, errACPRuntimeBusy
			}
			m.mu.Lock()
			if m.runtimes[key] == current {
				delete(m.runtimes, key)
			}
			m.mu.Unlock()
			return m.ensure(ctx, tenantID, agentID, sid)
		default:
			m.mu.Unlock()
			if current.projectSwitching.Load() {
				// A project switch closes this process; wait for it, never
				// run a second adapter in another mount.
				if ctx.Value(acpExistingOnlyKey{}) != nil {
					return nil, ErrNotFound
				}
				_ = current.close(nil)
				m.mu.Lock()
				if m.runtimes[key] == current {
					delete(m.runtimes, key)
				}
				m.mu.Unlock()
				return m.ensure(ctx, tenantID, agentID, sid)
			}
			if current.retiring.Load() {
				return nil, errACPRuntimeBusy
			}
			if err := current.validateMCPCaller(ctx); err != nil {
				return nil, err
			}
			// A retired turn can still need an answer to a pending form.
			// Resolving one must never launch a replacement adapter.
			if ctx.Value(acpExistingOnlyKey{}) != nil {
				return current, nil
			}
			if err := m.checkLaunch(ctx, current); err != nil {
				return nil, err
			}
			if current.isClosed() {
				return m.ensure(ctx, tenantID, agentID, sid)
			}
			// Returning a pointer is not an operation. Only a completed lease
			// refreshes the idle budget, never an observation or a failed try.
			return current, nil
		}
	}
	if ctx.Value(acpExistingOnlyKey{}) != nil {
		m.mu.Unlock()
		return nil, ErrNotFound
	}
	if inFlight := m.starting[key]; inFlight != nil {
		m.mu.Unlock()
		defer acpPhase(ctx, "start.queue")()
		select {
		case <-inFlight.done:
			if inFlight.err == nil && inFlight.rt != nil {
				if err := inFlight.rt.validateMCPCaller(ctx); err != nil {
					return nil, err
				}
			}
			return inFlight.rt, inFlight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	inFlight := &acpRuntimeStart{done: make(chan struct{}), tenantID: tenantID, spaceID: agent.SpaceID, profileID: origin.ProfileID}
	inFlight.preEffect.Store(true)
	m.starting[key] = inFlight
	m.mu.Unlock()
	if origin.ProfileID == "" {
		return m.finishStart(key, inFlight, nil, errors.New("ACP session has no profile"))
	}

	// Detach adapter startup (especially first-time image pulls) from short HTTP
	// request timeouts so a slow pull continues in the background while callers
	// observe {"state": "starting"} via snapshot().
	startCtx, cancelStart := context.WithTimeout(context.WithoutCancel(ctx), computerImagePullTimeout)
	m.mu.Lock()
	inFlight.cancel = cancelStart
	if inFlight.deleted.Load() {
		cancelStart()
	}
	m.mu.Unlock()
	stopOnShutdown := func() bool { return false }
	if runCtx := m.h.deps.RunContext(); runCtx != nil {
		stopOnShutdown = context.AfterFunc(runCtx, cancelStart)
	}
	go func() {
		defer func() { _ = stopOnShutdown() }()
		defer cancelStart()
		// The HTTP caller may already have returned a starting snapshot.
		startCtx, finishStartup := traceACP(context.WithValue(startCtx, acpTimingKey{}, (*acpTimings)(nil)), "startup")
		defer finishStartup()
		resolveCtx := context.WithValue(startCtx, acpStartupKey{}, inFlight)
		profile, err := m.h.acpProfile(resolveCtx, tenantID, agentID, origin.ProfileID)
		if err != nil {
			err = acpStartStoppedError{err}
			failed := &acpLiveRuntime{manager: m, tenantID: tenantID, agentID: agentID, sid: sid, profileID: origin.ProfileID,
				state: map[string]any{"runtimeId": "", "sessionId": sid, "profileId": origin.ProfileID, "processClosed": true}}
			setACPErrorState(failed.state, err, acpStartFailure(err))
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(startCtx), 5*time.Second)
			_ = failed.persistSnapshot(persistCtx)
			cancel()
			_, _ = m.finishStart(key, inFlight, nil, err)
			return
		}
		// A preloaded standby for this profile and mount skips process start.
		rt, err := m.adoptStandby(startCtx, tenantID, agentID, sid, origin.ProfileID, origin.ACPSessionID, sess, profile)
		if rt == nil && err == nil {
			rt, err = m.startTracked(startCtx, tenantID, agentID, sid, origin.ProfileID, origin.ACPSessionID, sess, profile, inFlight)
		}
		if err != nil && rt != nil {
			// Final lease release can fail after initialization. Never cache that
			// adapter as ready while its startup is quarantined.
			_ = rt.close(err)
		}
		if err != nil && rt == nil {
			var stopped acpStartStoppedError
			failed := &acpLiveRuntime{manager: m, tenantID: tenantID, agentID: agentID, sid: sid, profileID: origin.ProfileID,
				state: map[string]any{"runtimeId": "", "sessionId": sid, "profileId": origin.ProfileID, "processClosed": errors.As(err, &stopped)}}
			setACPErrorState(failed.state, err, acpStartFailure(err))
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(startCtx), 5*time.Second)
			_ = failed.persistSnapshot(persistCtx)
			cancel()
		}
		_, _ = m.finishStart(key, inFlight, rt, err)
	}()

	select {
	case <-inFlight.done:
		return inFlight.rt, inFlight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// snapshot is a read-only GET hook: it never relaunches an exited adapter.
// A nil snapshot means a session has never started and the caller may ensure it.
func (m *acpRuntimeManager) snapshot(ctx context.Context, tenantID, agentID, sid string) (map[string]any, error) {
	sess, err := m.h.store.GetSession(ctx, tenantID, agentID, sid)
	if err != nil {
		return nil, err
	}
	if sess.Kind != "acp" {
		return nil, errors.New("not an ACP session")
	}
	m.mu.Lock()
	rt := m.runtimes[tenantID+"\x00"+sid]
	starting := m.starting[tenantID+"\x00"+sid] != nil
	m.mu.Unlock()
	if starting {
		var origin struct {
			ProfileID string `json:"acpProfileId"`
		}
		_ = json.Unmarshal(sess.Origin, &origin)
		return map[string]any{"runtimeId": "", "sessionId": sid, "profileId": origin.ProfileID, "state": "starting"}, nil
	}
	if rt != nil {
		state := rt.snapshot()
		// Report both outcomes so a client can clear a banner from an earlier read.
		err := rt.validateMCPCaller(ctx)
		state["mcpReconnectRequired"] = err != nil
		if errors.Is(err, errACPMCPGrantExpired) {
			state["mcpGrantExpired"] = true
		}
		return state, nil
	}
	var origin map[string]any
	_ = json.Unmarshal(sess.Origin, &origin)
	state, _ := origin["acpRuntimeState"].(map[string]any)
	// A prior process cannot still be live after server restart. Keep the
	// durable terminal states, and let ensure recover prior live sessions.
	if state != nil && (state["state"] == "closed" || state["state"] == "error") {
		return sanitizeACPRuntimeSnapshot(state), nil
	}
	return nil, nil
}

func (m *acpRuntimeManager) finishStart(key string, inFlight *acpRuntimeStart, rt *acpLiveRuntime, err error) (*acpLiveRuntime, error) {
	// Install the first idle timer before waking callers. Otherwise a drain
	// racing the timer setup can see a busy mutex on a truly idle process.
	if rt != nil && err == nil {
		rt.touchIdle()
	}
	var closeDeleted *acpLiveRuntime
	m.mu.Lock()
	if m.starting[key] == inFlight {
		delete(m.starting, key)
		if inFlight.deleted.Load() && rt != nil {
			rt.retired.Store(true)
			if !m.stopped {
				m.runtimes[key] = rt // retain cleanup ownership, never admit work
			}
			closeDeleted = rt
			rt = nil
			if err == nil {
				err = errors.New("ACP session deleted")
			}
		}
		if rt != nil {
			m.runtimes[key] = rt
			if inFlight.retired && err == nil {
				// Keep the generation visible until close confirms cleanup, but
				// no waiter can take a lease on credentials we already retired.
				rt.retired.Store(true)
				closeDeleted, rt, err = rt, nil, errACPCredentialBusy
			}
		}
		inFlight.rt, inFlight.err = rt, err
		close(inFlight.done)
	}
	m.mu.Unlock()
	if closeDeleted != nil {
		if inFlight.deleted.Load() {
			go m.closeAndForget(closeDeleted, errors.New("ACP adapter closed"))
		} else {
			go closeDeleted.closeRetired()
		}
	}
	return rt, err
}

func (m *acpRuntimeManager) hasInFlightProfileStart(tenantID, spaceID, profileID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inFlight := range m.starting {
		if inFlight.tenantID == tenantID && inFlight.spaceID == spaceID && inFlight.profileID == profileID {
			return true
		}
	}
	return false
}

// A late startup may settle an outstanding effect, but must never republish
// a live process after shutdown or tenant teardown.
func (m *acpRuntimeManager) cancelStartsLocked(tenant string) {
	for _, flight := range m.starting {
		if tenant != "" && tenant != flight.tenantID {
			continue
		}
		flight.deleted.Store(true)
		if flight.preEffect.Load() && flight.cancel != nil {
			flight.cancel()
		}
	}
}

func (m *acpRuntimeManager) closeTenant(tenantID string) {
	m.mu.Lock()
	m.cancelStartsLocked(tenantID)
	items := []*acpLiveRuntime{}
	for _, rt := range m.runtimes {
		if rt.tenantID == tenantID {
			rt.retired.Store(true)
			items = append(items, rt)
		}
	}
	m.mu.Unlock()
	for _, rt := range items {
		m.closeAndForget(rt, errors.New("tenant runtime stopped"))
	}
	m.warm.drain(tenantID)
}

func stringSlice(value any) []string {
	if list, ok := value.([]string); ok {
		return append([]string(nil), list...)
	}
	list, _ := value.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok && text != "" {
			out = append(out, text)
		}
	}
	return out
}

func stringMap(value any) map[string]string {
	if object, ok := value.(map[string]string); ok {
		out := map[string]string{}
		for key, text := range object {
			out[key] = text
		}
		return out
	}
	object, _ := value.(map[string]any)
	out := map[string]string{}
	for key, item := range object {
		if text, ok := item.(string); ok {
			out[key] = text
		}
	}
	return out
}

// Only a completed startup cleanup (or a failure before effects) proves absence.
type acpStartStoppedError struct{ error }

func (e acpStartStoppedError) Unwrap() error { return e.error }

func (m *acpRuntimeManager) cancelDeletedSession(tenantID, sid string) {
	key := tenantID + "\x00" + sid
	var cancel context.CancelFunc
	var rt *acpLiveRuntime
	m.mu.Lock()
	if inFlight := m.starting[key]; inFlight != nil {
		inFlight.deleted.Store(true)
		if inFlight.preEffect.Load() {
			cancel = inFlight.cancel
		}
	}
	if current := m.runtimes[key]; current != nil {
		current.retired.Store(true)
		rt = current
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if rt != nil {
		go m.closeAndForget(rt, errors.New("ACP adapter closed"))
	}
}

func (m *acpRuntimeManager) acquireACPStartLease(ctx context.Context, tenantID, spaceID string) (*workspaceLease, error) {
	defer acpPhase(ctx, "workspace.lock")()
	const retryInterval = 150 * time.Millisecond
	const maxWait = 15 * time.Second
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	for {
		lease, err := m.h.acquireSpaceInfrastructure(ctx, tenantID, spaceID)
		if err == nil || !errors.Is(err, errWorkspaceStarting) {
			return lease, err
		}
		if !m.h.workspaceLeaseTransient(ctx, tenantID, spaceID) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, err
		case <-time.After(retryInterval):
		}
	}
}

func (m *acpRuntimeManager) start(ctx context.Context, tenantID, agentID, sid, profileID, previousACPSessionID string, sess Session, profile map[string]any) (*acpLiveRuntime, error) {
	return m.startTracked(ctx, tenantID, agentID, sid, profileID, previousACPSessionID, sess, profile, nil)
}

func (m *acpRuntimeManager) startTracked(ctx context.Context, tenantID, agentID, sid, profileID, previousACPSessionID string, sess Session, profile map[string]any, inFlight *acpRuntimeStart) (_ *acpLiveRuntime, startErr error) {
	ctx = context.WithValue(ctx, acpStartupKey{}, true)
	startedRemote := false
	defer func() {
		if startErr != nil && !startedRemote {
			var stopped acpStartStoppedError
			if !errors.As(startErr, &stopped) {
				startErr = acpStartStoppedError{startErr}
			}
		}
	}()
	command, _ := profile["command"].(string)
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("ACP profile command required")
	}
	argv := append([]string{command}, stringSlice(profile["args"])...)
	env := stringMap(profile["env"])
	workingDir := acpProjectDir(acpSessionProject(sess))
	agent, err := m.h.store.GetAgent(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	if inFlight != nil && agent.SpaceID != inFlight.spaceID {
		return nil, errors.New("ACP session Space changed during startup")
	}
	lease, err := m.acquireACPStartLease(ctx, tenantID, agent.SpaceID)
	if err != nil {
		return nil, err
	}
	defer lease.release()
	ctx = context.WithValue(ctx, workspaceRequestTargetKey{}, lease.Space)
	standbyStart := ctx.Value(acpStandbyStartKey{}) != nil
	setupOpts := readACPSetup(sess)
	directories, err := m.h.acpAdditionalRoots(ctx, tenantID, agent.SpaceID, acpSessionProject(sess), setupOpts.Projects)
	if err != nil {
		return nil, err
	}
	hostSession := sid
	if standbyStart {
		hostSession = "" // no conversation row yet
	}
	exec, acpErr := resolveACPHost(ctx, m.h, tenantID, agentID, hostSession)
	if acpErr != nil {
		return nil, acpErr
	}
	if exec.spaceID != lease.Space.ID {
		return nil, errors.New("ACP session Space changed during startup")
	}
	var pinnedHost string
	if len(sess.Origin) > 0 {
		var origin struct {
			ACPComputerID string `json:"acpComputerId"`
		}
		_ = json.Unmarshal(sess.Origin, &origin)
		pinnedHost = origin.ACPComputerID
	}
	if strings.HasPrefix(sid, acpTaskPrefix) {
		var t acpTask
		if err := m.h.deps.Gorm.WithContext(ctx).Table("acp_tasks").Where("id=? AND status='running'", sid).Take(&t).Error; err != nil {
			return nil, err
		}
		e := t.executor()
		if e.NodeID != exec.nodeID || e.Generation != lease.Space.WorkspaceGeneration || e.WorkingDir != workingDir || e.ProfileID != profileID {
			return nil, errors.New("ACP task target changed")
		}
	}
	resolvedHost := ""
	if exec != nil {
		resolvedHost = exec.computer.ID
	}
	if pinnedHost != "" && pinnedHost != resolvedHost {
		return nil, errors.New("ACP session host computer changed; start a new session")
	}
	runner, err := m.h.hub.get(exec.nodeID)
	if err != nil {
		return nil, err
	}
	remote := m.h.executionRemote(runner, exec)
	streamOwner := ""
	if exec.workspace != nil {
		streamOwner, err = workspaceStreamOwner(ctx, runner)
		if err != nil {
			return nil, err
		}
		// A standby has no conversation yet; adoption pins it.
		if !standbyStart {
			if err := m.h.pinACPSessionWorkspace(ctx, lease, agentID, sid, exec); err != nil {
				return nil, err
			}
		}
	}
	// Overlap only read-only probes. Pulls and all other effects require both claims.
	image, _ := profile["image"].(string)
	var imageID string
	if image != "" {
		if err := lease.check(ctx); err != nil {
			return nil, err
		}
		imageID, err = m.resolveImage(ctx, runner, image)
		if err != nil {
			return nil, acpImageError{err}
		}
	}
	authToken := m.h.store.id()
	if inFlight != nil {
		inFlight.claiming.Store(true)
	}
	err = m.h.acquireACPTransientAuthLock(ctx, tenantID, exec.spaceID, profileID, "protocol", authToken, workspaceLeaseDuration, exec)
	if inFlight != nil {
		inFlight.claiming.Store(false)
	}
	if err != nil {
		return nil, err
	}
	if err = lease.bindSharedProfile(ctx, profileID); err != nil {
		_ = m.h.releaseACPAuthLock(context.WithoutCancel(ctx), tenantID, exec.spaceID, profileID, authToken)
		return nil, err
	}
	remoteEffect := false
	setRemoteEffect := func(active bool) {
		remoteEffect = active
		startedRemote = active
		if inFlight != nil {
			inFlight.preEffect.Store(!active)
		}
	}
	defer func() {
		if startErr != nil && remoteEffect {
			// A timeout, missing process ID, or failed initialization does not prove
			// remote writes/processes stopped. Keep both durable claims for recovery.
			startedRemote = true
			startErr = lease.uncertain(startErr)
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := m.h.releaseACPAuthLock(cleanupCtx, tenantID, exec.spaceID, profileID, authToken); err != nil {
			startedRemote = true
			startErr = lease.uncertain(errors.Join(startErr, err))
		} else if startErr != nil {
			startErr = acpStartStoppedError{startErr}
		}
	}()
	ctx, finishOwner, err := m.h.watchACPAuthOwner(ctx, acpProfileKey{tenantID, exec.spaceID, profileID}, authToken)
	if err != nil {
		return nil, err
	}
	defer finishOwner()
	var params map[string]any
	var containerID string
	var shell *acpShell
	var binding *acpHomeBinding
	var subpaths []string // non-nil: the adapter sees only these workspace subpaths
	unconfined := ""
	startMethod, writeMethod, closeMethod := "host.pty.start", "host.pty.write", "host.pty.close"
	preferred := acpSessionPreferredModel(sess)
	if inFlight != nil && inFlight.deleted.Load() {
		return nil, context.Canceled
	}
	// The project directory exists before anything is launched in it (created
	// when missing, as Zakura's own runs do). A failure here has no effect.
	legacyProjectDir, err := prepareACPProjectDir(ctx, remote, acpSessionProject(sess))
	if err != nil {
		return nil, err
	}
	for _, project := range setupOpts.Projects {
		if _, err := prepareACPProjectDir(ctx, remote, project); err != nil {
			return nil, err
		}
	}
	if image != "" && imageID == "" {
		if err := lease.check(ctx); err != nil {
			return nil, err
		}
		if err := pullACPAdapterImage(ctx, runner, image, ""); err != nil {
			return nil, acpImageError{err}
		}
	}
	ctx, cancelLaunch := context.WithTimeout(ctx, 75*time.Second)
	defer cancelLaunch()
	if image != "" {
		setup, _ := profile["setup"].(acpSetup)
		if err := lease.check(ctx); err != nil {
			return nil, err
		}
		var eligibility acpShellEligibility
		force, _ := ctx.Value(acpFreshLoginKey{}).(bool)
		binding, err = m.h.lookupACPHome(ctx, runner, exec, setup, acpHomeActor(ctx, sess), force)
		if err != nil {
			return nil, err
		}
		env, err = m.h.prepareACPFilesTracked(ctx, runner, exec, profileID, setup, preferred, acpManagedFS{binding: binding, launch: true, onMutate: setRemoteEffect, shell: &eligibility})
		if err != nil {
			return nil, err
		}
		if setup.ModelProvider == "zakura" && preferred == "" {
			// Agents with their own model registry (pi) start on a vendor default
			// unless the session selects the gateway model resolved for the launch.
			preferred = strings.TrimSpace(env["ZAKURA_MODEL"])
		}
		if inFlight != nil && inFlight.deleted.Load() {
			return nil, context.Canceled
		}
		project := acpSessionProject(sess)
		if project != "" && binding.fs.projectMount {
			subpaths = acpWorkspaceSubpaths(project, binding.fs.home)
			for _, dir := range directories {
				subpaths = append(subpaths, strings.TrimPrefix(dir, "/workspace/"))
			}
		} else if project != "" && binding.fs.projectMountReported {
			unconfined = acpUnconfinedDocker
		} else if project != "" {
			unconfined = acpUnconfinedRunner
		}
		if eligibility.enabled && image == acpAdapterImage("codex", "") && !standbyStart {
			shell = m.warm.candidate(ctx, remote, exec, lease.Space, agent, sess, setup, imageID, workingDir, env, eligibility.files, subpaths...)
		}
		startMethod, writeMethod, closeMethod = "docker.attach", "docker.exec.write", "docker.exec.close"
		if shell != nil {
			if err := m.warm.acquire(ctx, m.h, exec, shell, setRemoteEffect); err != nil {
				if shell.id != "" {
					cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					defer cancel()
					setRemoteEffect(cleanupWorkspaceContainer(cleanup, runner, remote, shell.id) != nil)
				}
				return nil, err
			}
			containerID = shell.id
			// Keep CODEX_HOME durable for OAuth and session/load. General HOME,
			// XDG state and scratch space disappear at release.
			env["HOME"] = "/home/acp"
			env["XDG_CONFIG_HOME"] = "/home/acp/.config"
			env["XDG_DATA_HOME"] = "/home/acp/.local/share"
			startMethod = "docker.exec.start"
			params = map[string]any{"id": containerID, "command": []string{"/usr/local/bin/acp-entrypoint"}, "workingDir": workingDir, "env": env}
		} else {
			setRemoteEffect(true)
			containerID, err = m.h.startACPContainer(ctx, runner, exec, sid, setup, image, workingDir, env, subpaths...)
			if err != nil {
				if acpCreateRefusedBeforeEffect(err) {
					// The runner answered that it refused the request while
					// validating it: no container exists.
					setRemoteEffect(false)
					return nil, acpProjectUnavailableError{err}
				}
				return nil, err
			}
			params = map[string]any{"id": containerID}
		}
	} else {
		space := lease.Space
		unconfined = acpUnconfinedCustom
		if space.WorkspaceKind == "host" {
			unconfined = acpUnconfinedHost
		}
		params = map[string]any{"spaceId": exec.spaceID, "command": argv, "workingDir": workingDir, "env": env, "cols": 120, "rows": 40}
		if space.WorkspaceKind != "host" {
			observation, observeErr := m.h.observeSpaceWorkspace(ctx, space)
			if observeErr != nil {
				return nil, observeErr
			}
			workspaceID := observation.Container.DockerID
			if workspaceID == "" || observation.Container.Status != "running" {
				return nil, errors.New("workspace container is not running")
			}
			startMethod, writeMethod, closeMethod = "docker.exec.start", "docker.exec.write", "docker.exec.close"
			params = map[string]any{"id": workspaceID, "command": argv, "workingDir": workingDir, "env": env}
		} else {
			// Legacy ACP startup is a trusted control-plane path. Interactive
			// workspace terminals never receive this host-execution opt-in.
			params["allowHostWorkspace"] = true
		}
	}
	var started struct {
		ID string `json:"id"`
	}
	if containerID != "" {
		defer func() {
			if started.ID == "" {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer cancel()
				if err := cleanupWorkspaceContainer(cleanupCtx, runner, remote, containerID); err == nil {
					setRemoteEffect(false)
				}
			}
		}()
	}
	if err = lease.check(ctx); err != nil {
		return nil, err
	}
	if inFlight != nil && inFlight.deleted.Load() {
		return nil, context.Canceled
	}
	// A warm shell is already running: check its mounts before the adapter starts.
	if shell != nil && len(subpaths) > 0 {
		if err := verifyACPWorkspaceMounts(ctx, runner, containerID, subpaths); err != nil {
			return nil, err
		}
	}
	setRemoteEffect(true)
	if err := remote.call(ctx, startMethod, params, &started); err != nil {
		started.ID = ""
		return nil, err
	}
	if started.ID == "" {
		return nil, errors.New("runtime node returned no ACP process id")
	}
	// A per-session container starts with the process; check before the
	// handshake. On failure the deferred cleanup removes it (and the process).
	if shell == nil && containerID != "" && len(subpaths) > 0 {
		if err := verifyACPWorkspaceMounts(ctx, runner, containerID, subpaths); err != nil {
			started.ID = ""
			return nil, err
		}
	}
	userID := ""
	if sess.CreatedByUserID != nil {
		userID = *sess.CreatedByUserID
	}
	rt := &acpLiveRuntime{manager: m, tenantID: tenantID, agentID: agentID, sid: sid, profileID: profileID, runner: runner, processID: started.ID, containerID: containerID, computerID: resolvedHost, writeMethod: writeMethod, closeMethod: closeMethod, pending: map[string]chan acpRPCReply{}, inbound: map[string]acpInbound{}, done: make(chan struct{}), state: map[string]any{"runtimeId": started.ID, "sessionId": sid, "profileId": profileID, "state": "starting"}, userID: userID, toolStarted: map[string]time.Time{}, toolRecorded: map[string]bool{}}
	rt.shell = shell
	rt.additionalDirectories, rt.initialOptions = directories, setupOpts.Initial
	rt.state["additionalDirectories"] = directories
	if image == "" && startMethod == "docker.exec.start" {
		rt.workspaceContainerID, _ = params["id"].(string)
	}
	rt.homeBinding = binding
	if legacyProjectDir != "" {
		rt.state["legacyProjectDir"] = legacyProjectDir
	}
	acpConfinementState(rt.state, acpSessionProject(sess), len(subpaths) > 0, unconfined)
	// A reaper or restart between session/new and the next prompt must not
	// swallow the notice. Only carry our own fixed message, not origin text.
	var saved struct {
		Runtime struct {
			HistoryWarning string `json:"historyWarning"`
			MCPWarning     string `json:"mcpWarning"`
		} `json:"acpRuntimeState"`
	}
	if json.Unmarshal(sess.Origin, &saved) == nil && saved.Runtime.HistoryWarning == acpHistoryLostNotice {
		rt.state["historyWarning"] = acpHistoryLostNotice
	}
	rt.previousMCPWarning = saved.Runtime.MCPWarning
	rt.pendingSwitch = acpPendingProjectSwitch(sess)
	if acpLaunchFingerprint != nil {
		rt.launchFingerprint = acpLaunchFingerprint(profile)
	}
	rt.remote, rt.streamOwner = remote, streamOwner
	rt.spaceID, rt.workingDir, rt.previousSessionID, rt.preferredModel = exec.spaceID, workingDir, previousACPSessionID, preferred
	rt.adapterImage, _ = profile["image"].(string)
	if routeSetup, ok := profile["setup"].(acpSetup); ok {
		rt.zakuraRouted = routeSetup.ModelProvider == "zakura"
	}
	if actor, exists := httpx.PrincipalFrom(ctx); exists {
		rt.mcpActor = &actor
	}
	rt.terminals = map[string]*acpTerminal{}
	rt.callbackSlots = make(chan struct{}, 32)
	rt.mu.Lock()
	rt.applySessionState(nil)
	rt.mu.Unlock()
	first := acpPhase(ctx, "process.first_output")
	var firstOnce sync.Once
	lines := make(chan runnerStreamEvent, 128)
	rt.detach = runner.onStream(started.ID, func(channel string, data []byte) {
		if channel == "stderr" {
			rt.handleACPStderr(data)
			return
		}
		if channel == "stdout" || channel == "exit" || channel == "error" {
			firstOnce.Do(first)
			select {
			case lines <- runnerStreamEvent{channel: channel, data: append([]byte(nil), data...)}:
			case <-rt.done:
			}
		}
	})
	go rt.consume(lines)

	initCtx, cancel := context.WithTimeout(ctx, acpLoginHandshake)
	defer cancel()
	var initialized map[string]any
	canLoginInTerminal := image != "" || rt.workspaceContainerID != "" && acpTerminalProgramSupported(command)
	initialize := acpInitializeParams(canLoginInTerminal)
	if err := rt.call(initCtx, "initialize", initialize, &initialized); err != nil {
		setRemoteEffect(rt.close(err) != nil)
		return rt, fmt.Errorf("ACP initialize: %w", err)
	}
	if initialized == nil {
		// A missing response is not a capability declaration. In particular it
		// must not turn a resumable session into an unconditional session/new.
		err := errors.New("ACP initialize returned no capabilities response")
		setRemoteEffect(rt.close(err) != nil)
		return rt, err
	}
	if err := acpCheckProtocolVersion(initialized); err != nil {
		setRemoteEffect(rt.close(err) != nil)
		return rt, err
	}
	rt.mu.Lock()
	rt.initialAccount = acpInitialAccount(acpAdapterID(profileID), initialized)
	rt.state["terminalAuthSupported"] = canLoginInTerminal
	rt.state["authMethods"] = normalizeACPAuthMethods(acpAdapterID(profileID), rt.adapterImage, initialized["authMethods"])
	rt.state["authRequired"], rt.state["authenticated"] = false, false
	// Transport preferences cannot grant a capability omitted by the agent.
	rt.mcpHTTP = false
	if caps, _ := initialized["agentCapabilities"].(map[string]any); caps != nil {
		rt.loadSupported, _ = caps["loadSession"].(bool)
		if !rt.loadSupported {
			rt.loadSupported, _ = caps["load_session"].(bool)
		}
		mcpCaps, _ := caps["mcpCapabilities"].(map[string]any)
		if mcpCaps == nil {
			mcpCaps, _ = caps["mcp_capabilities"].(map[string]any)
		}
		if httpCap, _ := mcpCaps["http"].(bool); httpCap {
			rt.mcpHTTP = true
		}
		sessionCaps, _ := caps["sessionCapabilities"].(map[string]any)
		_, rt.resumeSupported = sessionCaps["resume"].(map[string]any)
		_, rt.closeSupported = sessionCaps["close"].(map[string]any)
		_, rt.systemPromptSupported = sessionCaps["systemPrompt"].(map[string]any)
		_, rt.titleSupported = sessionCaps["title"].(map[string]any)
		_, rt.optionsSupported = sessionCaps["options"].(map[string]any)
		_, rt.listSupported = sessionCaps["list"].(map[string]any)
		_, rt.deleteSupported = sessionCaps["delete"].(map[string]any)
		_, rt.directoriesSupported = sessionCaps["additionalDirectories"].(map[string]any)
		rt.state["sessionCapabilities"] = map[string]bool{"list": rt.listSupported, "delete": rt.deleteSupported, "additionalDirectories": rt.directoriesSupported, "options": rt.optionsSupported}
		rt.state["promptCapabilities"] = caps["promptCapabilities"]
		auth, _ := caps["auth"].(map[string]any)
		_, logoutSupported := auth["logout"].(map[string]any)
		_, rt.authStatusSupported = auth["status"].(map[string]any)
		rt.state["logoutSupported"] = logoutSupported
	}
	// Grok advertises auth: {} without auth/status. A standby has no
	// session/new yet, so surface its explicit signed-out hint to the draft.
	if !rt.authStatusSupported && acpAdapterID(profileID) == "grok" && nativeGrokAccount(profile) && rt.initialAccount != nil && !*rt.initialAccount {
		rt.state["authStatus"] = acpAuthStatusView(map[string]any{"state": "unauthenticated"})
	}
	rt.mu.Unlock()
	// Lets the composer show "needs login" before the first prompt.
	rt.refreshAuthStatus(initCtx)
	if standbyStart {
		// Ready for session/new: adoption binds the conversation, MCP grant,
		// actor and system prompt (see adoptStandby).
		rt.standby.Store(true)
		rt.mu.Lock()
		rt.state["state"] = "standby"
		rt.mu.Unlock()
		return rt, nil
	}
	if err := rt.openSession(initCtx); err != nil {
		if !acpAuthRequired(err) {
			setRemoteEffect(rt.close(err) != nil)
			return rt, fmt.Errorf("ACP open session: %w", err)
		}
		// Authentication is a live protocol exchange. Keep this initialized
		// adapter so a later authenticate call can unblock session creation.
		rt.mu.Lock()
		rt.state["state"], rt.state["authRequired"] = "auth_required", true
		rt.mu.Unlock()
		rt.flagZakuraRouteNotApplied()
	} else {
		rt.restorePreferredModel(initCtx)
	}
	endReady := acpPhase(ctx, "ready.persist")
	defer endReady()
	if (inFlight != nil && inFlight.deleted.Load()) || rt.retiring.Load() {
		err := errors.New("ACP startup interrupted")
		setRemoteEffect(rt.close(err) != nil)
		return rt, err
	}
	if err := rt.persistSnapshot(context.WithoutCancel(ctx)); err != nil {
		setRemoteEffect(rt.close(err) != nil)
		return rt, err
	}
	if binding != nil && !binding.native && binding.candidate && rt.snapshot()["authRequired"] != true {
		if err := m.h.confirmACPHome(ctx, binding, authToken); err != nil {
			setRemoteEffect(rt.close(err) != nil)
			return rt, err
		}
		binding.candidate = false
	}
	return rt, nil
}

func normalizeACPAuthMethods(profileID, adapterImage string, raw any) []any {
	methods, ok := raw.([]any)
	if !ok || methods == nil {
		return []any{}
	}
	methods = acpAuthMethodsWithTypes(methods)
	if profileID == "cursor" && adapterImage != "" {
		// Without saved credentials cursor_login tries to open a browser in
		// the container. The profile terminal runs the CLI and relays its URL.
		return slices.DeleteFunc(methods, func(item any) bool {
			method, _ := item.(map[string]any)
			return method["id"] == "cursor_login" && method["type"] != "terminal"
		})
	}
	if profileID != "codex" || adapterImage == "" {
		return methods
	}
	// Containerized codex-acp runs headless (NO_BROWSER=1) without reachable
	// localhost OAuth callback ports; non-terminal authenticate RPCs always fail
	// or hang. Use device-code or terminal auth.
	filtered := make([]any, 0, len(methods))
	for _, item := range methods {
		method, _ := item.(map[string]any)
		if method != nil && method["type"] == "terminal" {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func (rt *acpLiveRuntime) openSession(ctx context.Context) (openErr error) {
	// Both fresh and prewarmed connections can require sign-in before
	// session/new. Check before issuing any tool grants.
	rt.mu.Lock()
	status, _ := rt.state["authStatus"].(map[string]any)
	methods, _ := rt.state["authMethods"].([]any)
	needsLogin := status["state"] == "unauthenticated" && len(methods) != 0
	rt.mu.Unlock()
	if needsLogin {
		return &acpRPCError{Code: -32000, Message: "ACP authentication required"}
	}
	servers, err := rt.mcpSessionServers(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if openErr != nil {
			rt.revokeMCPGrant()
		}
	}()
	params := map[string]any{"cwd": rt.workingDir, "mcpServers": servers}
	if len(rt.additionalDirectories) > 0 {
		if !rt.directoriesSupported {
			return errors.New("ACP agent does not support additional directories")
		}
		params["additionalDirectories"] = rt.additionalDirectories
	}
	rt.mu.Lock()
	delete(rt.state, "initialConfig")
	rt.mu.Unlock()
	if rt.optionsSupported {
		rt.setupConfigOptions(ctx, params, rt.previousSessionID)
	}
	if rt.systemPromptSupported {
		rt.mu.Lock()
		confined, _ := rt.state["confined"].(bool)
		rt.mu.Unlock()
		prompt := acpSystemPrompt(rt.workingDir, confined && len(rt.additionalDirectories) == 0, len(servers) > 0)
		if len(rt.additionalDirectories) > 0 {
			prompt += "\nAdditional authorized project directories: " + strings.Join(rt.additionalDirectories, ", ")
		}
		params["systemPrompt"] = map[string]any{"mode": "append", "content": []any{map[string]any{"type": "text", "text": prompt}}}
	}
	var opened map[string]any
	restorable := rt.loadSupported || rt.resumeSupported
	if rt.previousSessionID != "" && restorable {
		params["sessionId"] = rt.previousSessionID
		// Prefer resume. A load replay is reconciled with the local timeline.
		if rt.resumeSupported {
			err = rt.call(ctx, "session/resume", params, &opened)
			if rt.loadSupported && ctx.Err() == nil && acpMethodNotFound(err) {
				opened = nil
				err = rt.call(ctx, "session/load", params, &opened)
			}
		} else {
			err = rt.call(ctx, "session/load", params, &opened)
		}
		if acpAuthRequired(err) {
			rt.refineAuthMethods(err)
			return &acpRPCError{Code: -32000, Message: "ACP authentication required"}
		}
	}
	create := rt.previousSessionID == "" || !restorable || acpSessionGone(err, rt.previousSessionID)
	if create {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delete(params, "sessionId")
		if rt.optionsSupported && restorable && rt.previousSessionID != "" {
			delete(params, "configOptions")
			rt.mu.Lock()
			delete(rt.state, "initialConfig")
			rt.mu.Unlock()
			rt.setupConfigOptions(ctx, params, "")
		}
		opened = nil
		err = rt.call(ctx, "session/new", params, &opened)
	}
	if err != nil {
		rt.refineAuthMethods(err)
		// Keep only the failure category. The adapter can echo MCP grants in
		// its diagnostic, even when it fails before the first tool call.
		var rpcErr *acpRPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == -32600 && strings.Contains(rpcErr.Message, "Workspace Trust Required:") {
			return errACPWorkspaceTrust
		}
		if len(servers) != 0 {
			if acpAuthRequired(err) {
				return &acpRPCError{Code: -32000, Message: "ACP authentication required"}
			}
			// An adapter error may echo request headers or env. Never persist a grant
			// through lifecycle snapshots/events or return it to the dashboard.
			// Keep the JSON-RPC code (without message/data) so callers can still
			// tell an adapter reply from a lost response.
			if errors.As(err, &rpcErr) {
				return acpMCPUnavailableError{&acpRPCError{Code: rpcErr.Code, Message: "ACP session initialization with MCP failed; reopen the session"}}
			}
			return acpMCPUnavailableError{errors.New("ACP session initialization with MCP failed; reopen the session")}
		}
		return err
	}
	if opened["error"] != nil {
		return errors.New("ACP adapter did not confirm the session")
	}
	id, _ := opened["sessionId"].(string)
	if _, supplied := opened["sessionId"]; !create && opened != nil && !supplied {
		// A successful ACP LoadSessionResponse need not echo the request ID.
		id = rt.previousSessionID
	}
	if strings.TrimSpace(id) == "" {
		return errors.New("ACP adapter returned no session id")
	}
	historyLost := rt.previousSessionID != "" && (create || id != rt.previousSessionID)
	if historyLost {
		if _, err := rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "run_log", nil, map[string]any{"level": "warn", "message": acpHistoryLostNotice}); err != nil {
			return err
		}
	}
	rt.mu.Lock()
	mcpWarning, announced := rt.mcpWarning, rt.previousMCPWarning
	rt.mu.Unlock()
	if mcpWarning != "" && mcpWarning != announced {
		// One notice per change; the snapshot's mcpWarning keeps it visible.
		if _, err := rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "run_log", nil, map[string]any{"level": "warn", "message": mcpWarning, "data": map[string]any{"source": "acp-notice", "severity": "warning", "code": acpCodeMCPUnavailable}}); err != nil {
			return err
		}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	select {
	case <-rt.done:
		return errors.New("ACP adapter closed")
	default:
	}
	if historyLost {
		rt.state["historyWarning"] = acpHistoryLostNotice
	}
	rt.acpSessionID = id
	rt.previousSessionID = "" // the restore candidate has been consumed; never reload it after logout
	rt.mcpSkipped = len(servers) == 0
	rt.applySessionState(opened)
	rt.state["state"], rt.state["acpSessionId"] = "idle", id
	rt.state["mcpAttached"] = len(servers) > 0
	if rt.mcpWarning != "" {
		rt.state["mcpWarning"], rt.state["mcpWarningCode"] = rt.mcpWarning, acpCodeMCPUnavailable
	} else {
		delete(rt.state, "mcpWarning")
		delete(rt.state, "mcpWarningCode")
	}
	rt.previousMCPWarning = rt.mcpWarning
	if len(servers) > 0 {
		if rt.mcpHTTP {
			rt.state["mcpTransport"] = "http"
		} else {
			rt.state["mcpTransport"] = "stdio"
		}
	} else {
		delete(rt.state, "mcpTransport")
	}
	rt.state["authRequired"] = false
	delete(rt.state, "error")
	return nil
}

func (rt *acpLiveRuntime) checkAuthMethod(methodID string) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.currentRunID != "" {
		return errACPRuntimeBusy
	}
	methods, _ := rt.state["authMethods"].([]any)
	for _, raw := range methods {
		method, _ := raw.(map[string]any)
		kind := acpAuthMethodType(method)
		if methodID != "" && method["id"] == methodID && (kind == "" || kind == "agent") {
			return nil
		}
	}
	return errors.New("unsupported ACP authentication method")
}

// Hold admission, including the profile drain, until the sign-in RPC (or the
// full device flow and its container cleanup) has settled.
func (rt *acpLiveRuntime) beginAuthentication(ctx context.Context, methodID string) (func(), error) {
	if !rt.beginOperation() {
		return nil, errACPRuntimeBusy
	}
	if err := rt.checkAuthMethod(methodID); err != nil {
		rt.endOperation()
		return nil, err
	}
	unblock, err := rt.manager.drainProfile(ctx, rt.tenantID, rt.spaceID, rt.profileID, rt)
	if err != nil {
		rt.endOperation()
		return nil, err
	}
	if b := rt.homeBinding; b != nil && (!b.native || !b.candidate || !rt.homeAttempted.CompareAndSwap(false, true)) {
		unblock()
		rt.endOperation()
		return nil, errACPManagedConflict
	}
	return func() { unblock(); rt.endOperation() }, nil
}

func (rt *acpLiveRuntime) authenticate(ctx context.Context, methodID string) error {
	return rt.authenticateSession(ctx, methodID, nil)
}

func (rt *acpLiveRuntime) authenticateSession(ctx context.Context, methodID string, login *acpLoginSession) error {
	ctx, releaseOwner, err := rt.credentialContext(ctx)
	if err != nil {
		return err
	}
	defer releaseOwner()
	finish, err := rt.beginAuthentication(ctx, methodID)
	if err != nil {
		return err
	}
	defer finish()
	rt.mu.Lock()
	beforeAuth := rt.authStatusUpdates
	rt.mu.Unlock()
	if err := rt.authenticateRPC(ctx, methodID, login); err != nil {
		return &acpAuthStepError{Step: "authenticate", Err: err}
	}
	// An old negative status must not survive a successful authenticate if
	// the optional status refresh fails. Preserve any newer notification.
	rt.mu.Lock()
	if status, _ := rt.state["authStatus"].(map[string]any); rt.authStatusUpdates == beforeAuth && status["state"] == "unauthenticated" {
		delete(rt.state, "authStatus")
	}
	rt.mu.Unlock()
	rt.refreshAuthStatus(ctx)
	rt.mu.Lock()
	if status, _ := rt.state["authStatus"].(map[string]any); status["state"] == "unauthenticated" {
		rt.state["authenticated"], rt.state["authRequired"] = false, true
		rt.mu.Unlock()
		return &acpAuthStepError{Step: "auth/status", Err: errors.New("Agent 仍报告未登录，请检查账号或改用终端登录。")}
	}
	rt.state["authenticated"], rt.state["authRequired"] = true, false
	needsSession := rt.acpSessionID == ""
	if !needsSession && rt.state["state"] == "auth_required" {
		rt.state["state"] = "idle"
		delete(rt.state, "error")
	}
	rt.mu.Unlock()
	if needsSession {
		ctx, cancel := context.WithTimeout(ctx, acpLoginHandshake)
		defer cancel()
		if err := rt.openSession(ctx); err != nil {
			rt.mu.Lock()
			rt.state["state"], rt.state["error"] = "error", err.Error()
			if acpAuthRequired(err) {
				rt.state["state"], rt.state["authRequired"] = "auth_required", true
			}
			rt.mu.Unlock()
			_ = rt.persistSnapshot(context.WithoutCancel(ctx))
			return &acpAuthStepError{Step: "session/new", Err: err}
		}
		rt.restorePreferredModel(ctx)
		if rt.retiring.Load() {
			// Authentication itself answered. Don't report a ready session or
			// retry the credential RPC after an uncertain configuration change.
			return &acpAuthStepError{Step: "session/new", Err: errors.New("ACP session closed while restoring configuration")}
		}
	}
	return rt.persistSnapshot(context.WithoutCancel(ctx))
}

func (rt *acpLiveRuntime) logout(ctx context.Context) error {
	ctx, releaseOwner, err := rt.credentialContext(ctx)
	if err != nil {
		return err
	}
	defer releaseOwner()
	if !rt.beginOperation() {
		return errACPRuntimeBusy
	}
	defer rt.endOperation()
	rt.mu.Lock()
	supported, active := rt.state["logoutSupported"] == true, rt.currentRunID != ""
	rt.mu.Unlock()
	if !supported {
		return errors.New("ACP adapter does not support logout")
	}
	if active {
		return errACPRuntimeBusy
	}
	unblock, err := rt.manager.drainProfile(ctx, rt.tenantID, rt.spaceID, rt.profileID, rt)
	if err != nil {
		return err
	}
	defer unblock()
	rt.revokeMCPGrant()
	if err := rt.call(ctx, "logout", map[string]any{}, nil); err != nil {
		return &acpAuthStepError{Step: "logout", Err: err}
	}
	// The login belongs to the Space: clear it for every member. This process
	// keeps its directory (the CLI just cleared it) for an immediate re-login.
	if err := rt.manager.h.clearSpaceACPLogin(ctx, rt.homeBinding, false); err != nil {
		return err
	}
	rt.mu.Lock()
	rt.acpSessionID = ""
	rt.subagents, rt.remoteSessions, rt.urlElicitations = nil, nil, nil
	rt.authStatusUpdates++
	rt.toolState, rt.releasedOutput, rt.toolTerminals, rt.plans, rt.compactions = nil, nil, nil, nil, nil
	delete(rt.state, "usage")
	rt.mcpSkipped = false
	rt.state["acpSessionId"] = ""
	delete(rt.state, "authStatus")
	rt.state["authenticated"], rt.state["authRequired"], rt.state["state"] = false, true, "auth_required"
	rt.mu.Unlock()
	return rt.persistSnapshot(context.WithoutCancel(ctx))
}

func (rt *acpLiveRuntime) consume(chunks <-chan runnerStreamEvent) {
	for {
		select {
		case <-rt.done:
			return
		case event, ok := <-chunks:
			// Consume preceding output before exit. A closed stream without an
			// exit frame is also terminal, not an endless stream of empty chunks.
			if !ok || event.channel == "exit" || event.channel == "error" {
				rt.streamEnded(event.channel)
				return
			}
			chunk := event.data
			rt.mu.Lock()
			rt.buffer = append(rt.buffer, chunk...)
			for {
				index := bytes.IndexByte(rt.buffer, '\n')
				if index > 4<<20 || index < 0 && len(rt.buffer) > 4<<20 {
					rt.mu.Unlock()
					rt.close(errors.New("ACP protocol line exceeds limit"))
					return
				}
				if index < 0 {
					break
				}
				line := append([]byte(nil), bytes.TrimSpace(rt.buffer[:index])...)
				rt.buffer = rt.buffer[index+1:]
				rt.mu.Unlock()
				if len(line) != 0 {
					rt.handleLine(line)
				}
				rt.mu.Lock()
			}
			rt.mu.Unlock()
		}
	}
}

func rpcIDKey(raw json.RawMessage) string { return string(bytes.TrimSpace(raw)) }

func rpcIDDisplay(raw json.RawMessage) string {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		if text == "" || strings.HasPrefix(text, "#") {
			return "#s" + text
		}
		return text
	}
	return "#n" + rpcIDKey(raw)
}

func (rt *acpLiveRuntime) handleLine(line []byte) {
	if rt.retiring.Load() {
		return
	}
	var message struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   *acpRPCError    `json:"error"`
	}
	if json.Unmarshal(line, &message) != nil || message.JSONRPC != "2.0" {
		return
	}
	if message.Method == "" {
		// Our outgoing IDs are strings. A numeric ID with the same display
		// text must not acknowledge a different request, especially a Stop.
		var key string
		if json.Unmarshal(message.ID, &key) != nil || key == "" {
			return
		}
		rt.mu.Lock()
		pending := rt.pending[key]
		if pending != nil && key == rt.newRPC && message.Error == nil {
			var created struct {
				Session string `json:"sessionId"`
			}
			if json.Unmarshal(message.Result, &created) == nil {
				rt.acpSessionID = created.Session
			}
		}
		if pending != nil && key == rt.loadRPC && message.Error == nil && rt.replaying {
			rt.acpSessionID = rt.loadingID
			root, frames := rt.loadingID, rt.replayFrames
			rt.replayFrames = nil
			rt.mu.Unlock()
			rt.applyReplay(root, frames)
			rt.mu.Lock()
			pending = rt.pending[key]
		}
		if key == rt.loadRPC && pending != nil {
			rt.replaying = false
			rt.loadRPC = ""
			if message.Error != nil {
				rt.subagents = nil
				rt.acpSessionID = ""
			}
			rt.loadingID = ""
			rt.replayFrames = nil
			rt.replayBytes = 0
		}
		if key == rt.promptRPC && pending != nil {
			rt.promptEnded = true
		}
		delete(rt.pending, key)
		rt.mu.Unlock()
		if pending != nil {
			if message.Error != nil {
				pending <- acpRPCReply{err: message.Error}
			} else {
				pending <- acpRPCReply{result: message.Result}
			}
		}
		return
	}
	var params map[string]any
	_ = json.Unmarshal(message.Params, &params)
	if message.Method == "$/cancel_request" || message.Method == "elicitation/create" {
		var scope struct {
			ID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(message.Params, &scope) == nil && len(scope.ID) > 0 && string(scope.ID) != "null" {
			params["requestId"] = scope.ID
		}
	}
	if len(message.ID) == 0 {
		switch message.Method {
		case "session/update":
			rt.mu.Lock()
			if rt.replaying {
				rt.replayBytes += len(line)
				if rt.replayBytes <= 32<<20 && len(rt.replayFrames) < 50000 {
					rt.replayFrames = append(rt.replayFrames, params)
					// Requests during load are live. Register only the association
					// now, keeping historical state and capabilities out of it.
					if u, _ := params["update"].(map[string]any); u["sessionUpdate"] == "subagent_update" {
						rt.mu.Unlock()
						rt.handleSubagentUpdate(acpText(params["sessionId"]), map[string]any{"sessionId": u["sessionId"]})
						return
					}
				} else {
					rt.mu.Unlock()
					go rt.close(errors.New("ACP history exceeds replay limit"))
					return
				}
				rt.mu.Unlock()
				return
			}
			rt.mu.Unlock()
			rt.handleUpdate(params)
		case "$/cancel_request":
			rt.cancelInboundRequest(params)
		case "auth/status_update":
			rt.handleAuthStatusUpdate(params)
		case "elicitation/complete":
			rt.handleElicitationComplete(params)
		}
		return
	}
	if params == nil {
		params = map[string]any{}
	}
	// Callback work can call runner RPCs or wait for a terminal. It must never
	// block parsing a following ACP response (including initialize/authenticate).
	id := append(json.RawMessage(nil), message.ID...)
	rt.mu.Lock()
	// Register under the same lock as Drain's idle check. A retired turn may
	// still receive callbacks, but an idle retired adapter cannot start work.
	if rt.retiring.Load() || rt.retired.Load() && rt.quietLocked() {
		rt.mu.Unlock()
		return
	}
	select {
	case <-rt.turnDone:
		if rt.subagents[acpText(params["sessionId"])] == nil && message.Method != "terminal/release" && message.Method != "terminal/kill" {
			rt.mu.Unlock()
			go rt.answerCancelled(id, message.Method)
			return
		}
	default:
	}
	if rt.callbackSlots != nil {
		select {
		case rt.callbackSlots <- struct{}{}:
		default:
			rt.retiring.Store(true)
			rt.mu.Unlock()
			go rt.close(errors.New("too many pending ACP callbacks"))
			return
		}
	}
	callback := rt.registerCallbackLocked(id, params)
	rt.mu.Unlock()
	go func() {
		if rt.callbackSlots != nil {
			defer func() {
				<-rt.callbackSlots
				if rt.retired.Load() {
					_ = rt.closeRetired()
				}
			}()
		}
		rt.runCallback(message.Method, id, params, callback)
	}()
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (rt *acpLiveRuntime) handleUpdate(params map[string]any) {
	if rt.retiring.Load() {
		return
	}
	update, _ := params["update"].(map[string]any)
	if update == nil {
		return
	}
	if rt.handleSessionScopedUpdate(params, update) || !rt.validSession(params) {
		return
	}
	rt.mu.Lock()
	run := rt.currentRunID
	kind := acpText(update["sessionUpdate"])
	if rt.promptEnded {
		run = ""
	}
	select {
	case <-rt.done:
		rt.mu.Unlock()
		return
	case <-rt.turnDone:
		if kind != "tool_call_update" {
			rt.mu.Unlock()
			return
		}
	default:
	}
	if kind == "user_message_chunk" || kind == "user_message" || run == "" && !acpStateOnlyUpdate(kind) && (rt.acpSessionID == "" || strings.HasPrefix(rt.sid, acpTaskPrefix)) {
		rt.mu.Unlock()
		return
	}
	if run != "" && rt.firstUpdate != nil {
		rt.firstUpdate()
		rt.firstUpdate = nil
	}
	// A changed ContentChunk messageId starts a new agent message.
	var flushed []acpTimelineEvent
	if kind == "agent_message_chunk" && run != "" {
		if id := acpText(update["messageId"]); id != "" {
			if rt.agentMessageID != "" && id != rt.agentMessageID && rt.assistant.Len() > 0 && !strings.HasPrefix(rt.sid, acpTaskPrefix) {
				flushed = append(flushed, acpTimelineEvent{Type: "assistant_message", Payload: map[string]any{"messageId": rt.assistantID, "content": rt.assistant.String(), "provider": "acp"}})
				rt.assistant.Reset()
				rt.assistantID, rt.thoughtID = newEventID(), newEventID()
			}
			rt.agentMessageID = id
		}
	}
	if kind == "tool_call" || kind == "tool_call_update" {
		update = rt.mergeToolLocked("", update)
		update = rt.embedTerminalOutputLocked("", update)
	}
	// Use the same timeline vocabulary for live delivery and history. Finish
	// the current text segment before a tool so the final answer cannot repeat it.
	assistant, thought := rt.assistantID, rt.thoughtID
	if run == "" {
		if mid := acpText(update["messageId"]); rt.backgroundID == "" || mid != rt.backgroundMessage {
			rt.backgroundID, rt.backgroundMessage = newEventID(), mid
		}
		assistant, thought = rt.backgroundID, rt.backgroundID+"-thought"
	}
	effect := translateACPUpdate(update, assistant, thought)
	effect.events = append(flushed, effect.events...)
	switch kind {
	case "plan_update":
		if effect.planID != "" {
			if rt.plans == nil {
				rt.plans = map[string]bool{}
			}
			if !rt.plans[effect.planID] && len(rt.plans) >= 64 {
				effect.events = nil // bounded: drop new plans past the limit
			} else {
				rt.plans[effect.planID] = true
			}
		}
	case "plan_removed":
		// Clients MUST ignore a removal for an unknown plan ID.
		if effect.planID == "" || !rt.plans[effect.planID] {
			effect.events = nil
		} else {
			delete(rt.plans, effect.planID)
		}
	case "compaction_update", "compaction_summary_chunk":
		effect.events = rt.applyCompactionLocked(kind, update)
	}
	if run != "" && effect.rotateAssistant && !strings.HasPrefix(rt.sid, acpTaskPrefix) {
		if rt.assistant.Len() > 0 {
			effect.events = append([]acpTimelineEvent{{Type: "assistant_message", Payload: map[string]any{"messageId": rt.assistantID, "content": rt.assistant.String(), "provider": "acp"}}}, effect.events...)
			rt.assistant.Reset()
		}
		rt.assistantID, rt.thoughtID = newEventID(), newEventID()
	}
	if run != "" && effect.assistantText != "" {
		rt.assistant.WriteString(effect.assistantText)
		rt.thoughtID = newEventID()
	}
	var usage *appdeps.UsageRecord
	switch {
	case effect.modeID != "":
		modes, _ := rt.state["modes"].(map[string]any)
		if modes == nil {
			modes = map[string]any{"available": []any{}}
		}
		modes["currentId"] = effect.modeID
		rt.state["modes"] = modes
	case effect.hasConfig:
		if options, ok := effect.configOptions.([]any); ok {
			rt.applyConfigOptionsLocked(options)
		}
	case kind == "available_commands_update":
		rt.state["availableCommands"] = effect.commands
	case kind == "usage_update":
		usage, _ := rt.state["usage"].(map[string]any)
		if usage == nil {
			usage = map[string]any{}
		}
		usage["used"], usage["size"] = update["used"], update["size"]
		if cost, ok := update["cost"]; ok {
			usage["cost"] = cost
		}
		rt.state["usage"] = usage
	case kind == "tool_call":
		if id := fmt.Sprint(update["toolCallId"]); id != "" {
			rt.toolStarted[id] = rt.manager.h.store.now()
		}
	case kind == "tool_call_update" && !rt.replaying:
		id, status := fmt.Sprint(update["toolCallId"]), fmt.Sprint(update["status"])
		if id != "" && (status == "completed" || status == "failed") && !rt.toolRecorded[id] && rt.userID != "" {
			rt.toolRecorded[id] = true
			duration := int64(0)
			if started := rt.toolStarted[id]; !started.IsZero() {
				duration = rt.manager.h.store.now().Sub(started).Milliseconds()
			}
			usageStatus := "ok"
			if status == "failed" {
				usageStatus = "error"
			}
			usage = &appdeps.UsageRecord{TenantID: rt.tenantID, UserID: rt.userID, ActorKind: "user", Category: "tool", Action: "tool_called", Status: usageStatus, DurationMS: duration, AgentID: rt.agentID, SessionID: rt.sid, ResourceKind: "tool_call", ResourceID: id, Summary: fmt.Sprint(update["title"])}
		}
	}
	rt.mu.Unlock()
	eventCtx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), 5*time.Second)
	defer cancel()
	for _, event := range effect.events {
		if run == "" {
			event.Payload["acpBackground"] = true
		}
		if event.Type == "run_status" {
			event.Payload["runId"] = run
		}
		if _, err := rt.manager.h.store.AppendEvent(eventCtx, rt.tenantID, rt.agentID, rt.sid, event.Type, optionalString(run), event.Payload); err != nil {
			_ = rt.close(errors.New("ACP update persistence failed"))
			return
		}
	}
	if usage != nil && rt.manager.h.deps.RecordUsage != nil {
		_ = rt.manager.h.deps.RecordUsage(eventCtx, *usage)
	}
	if kind == "session_info_update" && effect.sessionTitle != "" {
		go rt.applyAgentTitle(effect.sessionTitle)
	}
	if effect.modeID != "" || effect.hasConfig || kind == "available_commands_update" {
		_ = rt.persistSnapshot(rt.manager.h.deps.RunContext())
	}
	if (effect.modeID != "" || effect.hasConfig) && rt.auditedClaudeACP() && rt.approvalUpdatePending.CompareAndSwap(false, true) {
		// Keep response parsing available while a policy check closes the process.
		go func() {
			defer rt.approvalUpdatePending.Store(false)
			rt.enforceActiveApprovalPolicy()
		}()
	}
}

func (rt *acpLiveRuntime) call(ctx context.Context, method string, params any, out any) (callErr error) {
	defer acpPhase(ctx, "protocol."+method)()
	config := strings.HasPrefix(method, "session/set_")
	if config {
		// Cover both compatibility fallbacks and automatic model/mode changes.
		// A local validation failure never gets here and needs no teardown.
		defer func() {
			if callErr != nil && !acpTurnRejected(callErr) {
				_ = rt.close(errors.New("ACP configuration outcome unknown"))
			}
		}()
	}
	id := fmt.Sprintf("%d", rt.seq.Add(1))
	result := make(chan acpRPCReply, 1)
	rt.mu.Lock()
	if rt.retiring.Load() || rt.isClosed() {
		rt.mu.Unlock()
		return errors.New("ACP adapter closed")
	}
	rt.pending[id] = result
	if method == "authenticate" && rt.loginPrompt != nil {
		rt.loginPrompt.request = id
	}
	if method == "session/new" {
		rt.newRPC = id
	}
	if method == "session/load" || method == "session/resume" {
		rt.loadRPC = id
		rt.loadingID = rt.previousSessionID
		rt.replaying = method == "session/load"
		rt.subagents = nil
		if !rt.replaying {
			rt.acpSessionID = rt.loadingID
		}
	}
	if method == "session/prompt" {
		rt.promptRPC = id
		rt.promptEnded = false
	}
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		delete(rt.pending, id)
		if rt.loadRPC == id {
			rt.loadRPC, rt.loadingID, rt.acpSessionID = "", "", ""
			rt.replaying = false
			rt.subagents = nil
			rt.replayFrames = nil
			rt.replayBytes = 0
		}
		rt.mu.Unlock()
	}()
	if err := rt.writeContext(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		// A cancelled write can still have reached the adapter. Keep its ID
		// registered while looking for the original prompt's acknowledgement.
		if method != "session/prompt" || ctx.Err() == nil {
			return err
		}
	}
	select {
	case reply := <-result:
		if method == "session/prompt" && ctx.Err() != nil {
			if reply.cancelled() && rt.cancelTurn(nil) {
				return errACPStopConfirmed
			}
			return ctx.Err()
		}
		if reply.err != nil {
			return rt.replyError(ctx, reply.err)
		}
		if (out != nil || config) && len(reply.result) == 0 {
			return errors.New("ACP response is missing a result")
		}
		if out != nil {
			return json.Unmarshal(reply.result, out)
		}
		return nil
	case <-ctx.Done():
		if method == "session/prompt" && rt.cancelTurn(result) {
			return errACPStopConfirmed
		}
		if method != "session/prompt" && !rt.isClosed() {
			cancelCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer stop()
			_ = rt.notify(cancelCtx, "$/cancel_request", map[string]any{"requestId": id})
		}
		return ctx.Err()
	case <-rt.done:
		return errors.New("ACP adapter closed")
	}
}

func (rt *acpLiveRuntime) notify(ctx context.Context, method string, params any) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return rt.writeContext(ctx, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}
}

func (rt *acpLiveRuntime) respond(id json.RawMessage, result any, rpcError *map[string]any) error {
	message := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
	if rpcError != nil {
		message["error"] = *rpcError
	} else {
		message["result"] = result
	}
	err := rt.write(message)
	if err != nil && !rt.isClosed() && !rt.retiring.Swap(true) {
		go rt.close(errors.New("ACP callback response was not delivered"))
	}
	return err
}

func (rt *acpLiveRuntime) write(message any) error {
	ctx, cancel := context.WithTimeout(rt.manager.h.deps.RunContext(), 10*time.Second)
	defer cancel()
	return rt.writeContext(ctx, message)
}

func (rt *acpLiveRuntime) writeContext(ctx context.Context, message any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case <-rt.done:
		return errors.New("ACP adapter closed")
	default:
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	var ignored map[string]any
	return rt.workspaceRemote().call(ctx, rt.writeMethod, map[string]any{"id": rt.processID, "base64": base64.StdEncoding.EncodeToString(raw)}, &ignored)
}

func (rt *acpLiveRuntime) applySessionState(response map[string]any) {
	if modes := parseACPModes(response["modes"]); modes != nil {
		rt.legacyModes = modes
		rt.state["modes"] = modes
	}
	parsed := parseACPSessionModelState(response)
	if parsed.models != nil {
		rt.state["models"] = parsed.models
	}
	if parsed.reasoning != nil {
		rt.state["reasoning"] = parsed.reasoning
	}
	if options, ok := response["configOptions"].([]any); ok {
		rt.applyConfigOptionsLocked(options)
	} else if options, ok := response["config_options"].([]any); ok {
		rt.applyConfigOptionsLocked(options)
	}
	if rt.state["modes"] == nil {
		rt.state["modes"] = map[string]any{"currentId": "default", "available": []any{}}
	}
	if rt.state["models"] == nil {
		rt.state["models"] = map[string]any{"currentId": nil, "available": []any{}}
	}
	if rt.state["config"] == nil {
		rt.state["config"] = map[string]any{}
	}
}

func (rt *acpLiveRuntime) applyConfigOptionsLocked(options []any) {
	rt.configRevision++
	config := map[string]any{}
	var modeOption map[string]any
	for _, raw := range options {
		option, _ := raw.(map[string]any)
		if option == nil {
			continue
		}
		id := strings.TrimSpace(acpText(option["id"]))
		if id != "" {
			current := option["currentValue"]
			if current == nil {
				current = option["current_value"]
			}
			config[id] = current
		}
		if modeOption == nil && acpText(option["category"]) == "mode" {
			if available := flattenACPOptions(option["options"]); len(available) > 0 {
				current := acpText(option["currentValue"])
				if current == "" {
					current = acpText(option["current_value"])
				}
				if current == "" {
					current = available[0].ID
				}
				modeOption = map[string]any{"currentId": current, "available": available, "configId": id}
			}
		}
	}
	rt.state["config"] = config
	rt.state["configOptions"] = options
	if speed := acpSpeedOption(options); speed != nil {
		rt.state["speed"] = speed
	} else {
		delete(rt.state, "speed")
	}
	parsed := parseACPConfigOptions(options)
	if parsed.models != nil {
		rt.state["models"] = parsed.models
	} else if old, _ := rt.state["models"].(map[string]any); old["configId"] != nil && old["configId"] != acpUnstableModelConfigID {
		rt.state["models"] = map[string]any{"currentId": nil, "available": []any{}}
	}
	if parsed.reasoning != nil {
		rt.state["reasoning"] = parsed.reasoning
	} else {
		delete(rt.state, "reasoning")
	}
	if modeOption != nil {
		rt.state["modes"] = modeOption
	} else if old, _ := rt.state["modes"].(map[string]any); old["configId"] != nil {
		if rt.legacyModes != nil {
			rt.state["modes"] = rt.legacyModes
		} else {
			rt.state["modes"] = map[string]any{"currentId": "default", "available": []any{}}
		}
	}
}

func sanitizeACPRuntimeSnapshot(state map[string]any) map[string]any {
	if state == nil {
		return nil
	}
	if state["state"] == "idle" || state["state"] == "active" {
		delete(state, "error")
	}
	// A terminal descriptor can contain credentials. Keep the invocation only
	// in the live process, including when persisting snapshots and events.
	if methods, ok := state["authMethods"].([]any); ok {
		public := make([]any, 0, len(methods))
		for _, item := range methods {
			method, _ := item.(map[string]any)
			id, _ := method["id"].(string)
			if id == "" || len(id) > 256 || method["type"] == "terminal" && state["terminalAuthSupported"] == false {
				continue
			}
			option := map[string]any{"id": id, "name": id}
			for _, key := range []string{"name", "description", "type"} {
				if text, ok := method[key].(string); ok && text != "" {
					option[key] = acpErrorText(text)
				}
			}
			public = append(public, option)
		}
		state["authMethods"] = public
	}
	return state
}

func acpSnapshotSelectedModel(state map[string]any) string {
	if state == nil {
		return ""
	}
	if models, _ := state["models"].(map[string]any); models != nil {
		if cur := strings.TrimSpace(acpText(models["currentId"])); cur != "" {
			return cur
		}
	}
	if cfg, _ := state["config"].(map[string]any); cfg != nil {
		if cur := strings.TrimSpace(acpText(cfg["model"])); cur != "" {
			return cur
		}
	}
	return ""
}

func acpSessionPreferredModel(sess Session) string {
	var origin map[string]any
	if len(sess.Origin) > 0 && json.Unmarshal(sess.Origin, &origin) == nil {
		if state, _ := origin["acpRuntimeState"].(map[string]any); state != nil {
			if selected := acpSnapshotSelectedModel(state); selected != "" {
				return selected
			}
		}
	}
	if sess.Model != nil {
		if trimmed := strings.TrimSpace(*sess.Model); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func acpModelOptions(raw any) []acpOption {
	if typed, ok := raw.([]acpOption); ok {
		return typed
	}
	return flattenACPOptions(raw)
}

func acpMatchAvailableModelID(preferred string, available []acpOption) string {
	want := strings.TrimSpace(preferred)
	if want == "" || len(available) == 0 {
		return ""
	}
	for _, item := range available {
		if item.ID == want {
			return item.ID
		}
	}
	wantStripped := acpNormalizeGatewayPreferredModel(acpCoreModelID(want), true, nil)
	for _, item := range available {
		if acpNormalizeGatewayPreferredModel(acpCoreModelID(item.ID), true, nil) == wantStripped {
			return item.ID
		}
	}
	return ""
}

var acpQwenRuntimeModelID = regexp.MustCompile(`^\$runtime\|[^|]+\|(.+)\([^()]*\)$`)

// acpCoreModelID strips adapter-specific qualifiers from a model id: Hermes
// reports "custom:<model>" and Qwen Code "$runtime|openai|<model>(openai)".
// Only known provider prefixes are removed so ids like "x:free" survive.
func acpCoreModelID(id string) string {
	id = strings.TrimSpace(id)
	if match := acpQwenRuntimeModelID.FindStringSubmatch(id); match != nil {
		return match[1]
	}
	if provider, model, ok := strings.Cut(id, ":"); ok && model != "" {
		switch provider {
		case "custom", "openai", "zakura", "gateway":
			return model
		}
	}
	return id
}

func (rt *acpLiveRuntime) snapshot() map[string]any {
	rt.mu.Lock()
	raw, _ := json.Marshal(rt.state)
	rt.mu.Unlock()
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return sanitizeACPRuntimeSnapshot(out)
}

func (rt *acpLiveRuntime) persistSnapshot(ctx context.Context) error {
	if rt.standby.Load() {
		return nil // no conversation to write to yet
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rt.snapshotMu.Lock()
	defer rt.snapshotMu.Unlock()
	state := rt.snapshot()
	_, err := rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "acp.runtime.updated", nil, state)
	if err != nil {
		return err
	}
	sess, err := rt.manager.h.store.GetSession(ctx, rt.tenantID, rt.agentID, rt.sid)
	if err != nil {
		return err
	}
	origin := map[string]any{}
	_ = json.Unmarshal(sess.Origin, &origin)
	origin["runtime"] = "acp"
	origin["acpProfileId"] = rt.profileID
	origin["acpRuntimeId"] = rt.processID
	origin["acpRuntimeState"] = state
	if state["acpSessionId"] != nil {
		delete(origin, "acpInitialOptions")
	}
	if sessionID, exists := state["acpSessionId"]; exists && !rt.projectSwitching.Load() {
		origin["acpSessionId"] = sessionID
	}
	if rt.computerID != "" {
		origin["acpComputerId"] = rt.computerID
	}
	raw, _ := json.Marshal(origin)
	updates := map[string]any{"origin_json": string(raw), "updated_at": runtimeTimeString(rt.manager.h.store.now())}
	if selectedModel := acpSnapshotSelectedModel(state); selectedModel != "" {
		updates["model"] = selectedModel
	}
	err = rt.manager.h.deps.Gorm.WithContext(ctx).Model(&models.CloudAgentSession{}).Where("tenant_id=? AND agent_id=? AND id=?", rt.tenantID, rt.agentID, rt.sid).Updates(updates).Error
	return err
}

func (rt *acpLiveRuntime) restorePreferredModel(ctx context.Context) {
	want := strings.TrimSpace(rt.preferredModel)
	if want == "" {
		return
	}
	rt.mu.Lock()
	models, _ := rt.state["models"].(map[string]any)
	sent, _ := rt.state["initialConfig"].(map[string]any)
	if sent["model"] != nil || sent[acpText(models["configId"])] != nil {
		rt.mu.Unlock()
		return
	}
	var current string
	var available []acpOption
	if models != nil {
		current = strings.TrimSpace(acpText(models["currentId"]))
		available = acpModelOptions(models["available"])
	}
	rt.mu.Unlock()
	target := acpMatchAvailableModelID(want, available)
	if target == current && target != "" {
		return
	}
	if target == "" {
		if rt.zakuraRouted && len(available) > 0 {
			rt.setRouteWarning(fmt.Sprintf("Zakura gateway model %q is not offered by this agent; it is using its own model %q", want, current))
		}
		return
	}
	if err := rt.applyPatchLocked(ctx, map[string]any{"modelId": target}); err != nil && rt.zakuraRouted {
		rt.setRouteWarning(fmt.Sprintf("could not select Zakura gateway model %q; the agent is using %q: %s", target, current, acpRedactSecrets(err.Error())))
	}
}

func (rt *acpLiveRuntime) patch(ctx context.Context, patch map[string]any) error {
	if !rt.beginOperation() {
		return errACPRuntimeBusy
	}
	defer rt.endOperation()
	if err := rt.applyPatchLocked(ctx, patch); err != nil {
		return err
	}
	return rt.persistSnapshot(context.WithoutCancel(ctx))
}

func (rt *acpLiveRuntime) applyPatchLocked(ctx context.Context, patch map[string]any) error {
	rt.mu.Lock()
	sessionID := rt.acpSessionID
	required := rt.state["authRequired"] == true
	rt.mu.Unlock()
	if sessionID == "" || required {
		return &acpRPCError{Code: -32000, Message: "Authentication required"}
	}
	if err := rt.checkApprovalModePatch(ctx, patch); err != nil {
		return err
	}
	params := map[string]any{"sessionId": sessionID}
	method := ""
	modelConfigID := ""
	preferModelConfigOption := false
	modeConfigID := ""
	rt.mu.Lock()
	if models, _ := rt.state["models"].(map[string]any); models != nil {
		if cid := acpText(models["configId"]); cid != "" && cid != acpUnstableModelConfigID {
			modelConfigID = cid
		}
	}
	options, declared := rt.state["configOptions"].([]any)
	revision := rt.configRevision
	if declared {
		for _, raw := range options {
			option, _ := raw.(map[string]any)
			if option == nil {
				continue
			}
			id := strings.TrimSpace(acpText(option["id"]))
			if id == "" {
				continue
			}
			category := acpText(option["category"])
			if (option["type"] == nil || option["type"] == "select") && acpIsModelOption(id, category, acpText(option["name"])) {
				if modelConfigID == "" {
					modelConfigID = id
				}
				if id == modelConfigID && (category == "model" || option["type"] == "select") {
					preferModelConfigOption = true
				}
			}
			if modeConfigID == "" && category == "mode" && (option["type"] == nil || option["type"] == "select") {
				modeConfigID = id
			}
		}
	}
	rt.mu.Unlock()
	if mode, ok := patch["modeId"].(string); ok && mode != "" {
		if modeConfigID != "" {
			method, params["configId"], params["value"] = "session/set_config_option", modeConfigID, mode
		} else {
			method, params["modeId"] = "session/set_mode", mode
		}
	}
	if model, ok := patch["modelId"].(string); ok && model != "" {
		if preferModelConfigOption && modelConfigID != "" {
			// Standard ACP adapters declaring category="model" (such as Codex)
			// handle session/set_config_option in-place and return fresh
			// configOptions (including model-specific reasoning_effort levels).
			method, params["configId"], params["value"] = "session/set_config_option", modelConfigID, model
		} else {
			method, params["modelId"] = "session/set_model", model
		}
	}
	if config, ok := patch["configId"].(string); ok && config != "" {
		method, params["configId"], params["value"] = "session/set_config_option", config, patch["value"]
		if _, ok := patch["value"].(bool); ok {
			params["type"] = "boolean"
		}
	}
	if method == "" {
		return errors.New("modeId, modelId, or configId required")
	}
	if method == "session/set_config_option" && declared {
		// Older adapters may omit types and only publish some of their settings.
		legacy, found := false, false
		for _, raw := range options {
			opt, _ := raw.(map[string]any)
			legacy = legacy || opt["type"] == nil
			if opt["id"] != params["configId"] {
				continue
			}
			found = true
			if opt["type"] != nil && !acpValidConfigValue(opt, params["value"]) {
				return errors.New("invalid value for ACP config option")
			}
			if opt["category"] == "mode" {
				if err := rt.checkApprovalModePatch(ctx, map[string]any{"modeId": params["value"]}); err != nil {
					return err
				}
			}
			break
		}
		if !found && !legacy {
			return errors.New("ACP config option no longer available")
		}
	}
	var result map[string]any
	if err := rt.call(ctx, method, params, &result); err != nil {
		if !acpMethodRejected(err) {
			return err
		}
		if model, ok := patch["modelId"].(string); ok && model != "" {
			result = map[string]any{}
			if method == "session/set_config_option" {
				if fallbackErr := rt.call(ctx, "session/set_model", map[string]any{"sessionId": sessionID, "modelId": model}, &result); fallbackErr != nil {
					return fallbackErr
				}
			} else if modelConfigID != "" {
				if fallbackErr := rt.call(ctx, "session/set_config_option", map[string]any{"sessionId": sessionID, "configId": modelConfigID, "value": model}, &result); fallbackErr != nil {
					return fallbackErr
				}
			} else {
				return err
			}
		} else if mode, ok := patch["modeId"].(string); ok && mode != "" && modeConfigID != "" {
			result = map[string]any{}
			if fallbackErr := rt.call(ctx, "session/set_mode", map[string]any{"sessionId": sessionID, "modeId": mode}, &result); fallbackErr != nil {
				return fallbackErr
			}
		} else {
			return err
		}
	}
	rt.mu.Lock()
	returned, complete := result["configOptions"].([]any)
	if !complete {
		returned, complete = result["config_options"].([]any)
	}
	if complete {
		rt.applyConfigOptionsLocked(returned)
	} else if revision == rt.configRevision {
		// Some older agents acknowledge a change with {}. Keep the full list
		// and shortcuts consistent, without overwriting an intervening update.
		if config, ok := params["configId"].(string); ok {
			for i, raw := range options {
				option, _ := raw.(map[string]any)
				if option["id"] == config {
					next := append([]any(nil), options...)
					changed := make(map[string]any, len(option))
					for k, v := range option {
						changed[k] = v
					}
					changed["currentValue"] = params["value"]
					next[i] = changed
					rt.applyConfigOptionsLocked(next)
					break
				}
			}
		}
		if mode, ok := patch["modeId"].(string); ok && mode != "" {
			modes, _ := rt.state["modes"].(map[string]any)
			if modes == nil {
				modes = map[string]any{"available": []any{}}
				rt.state["modes"] = modes
			}
			modes["currentId"] = mode
		}
		if model, ok := patch["modelId"].(string); ok && model != "" {
			models, _ := rt.state["models"].(map[string]any)
			if models == nil {
				models = map[string]any{"available": []any{}}
				rt.state["models"] = models
			}
			models["currentId"] = model
		}
		if config, ok := patch["configId"].(string); ok && config != "" {
			options, _ := rt.state["config"].(map[string]any)
			if options == nil {
				options = map[string]any{}
				rt.state["config"] = options
			}
			options[config] = patch["value"]
			if val, ok := patch["value"].(string); ok && val != "" {
				if reasoning, _ := rt.state["reasoning"].(map[string]any); reasoning != nil && acpText(reasoning["configId"]) == config {
					reasoning["current"] = val
				}
				if models, _ := rt.state["models"].(map[string]any); models != nil && acpText(models["configId"]) == config {
					models["currentId"] = val
				}
				if modes, _ := rt.state["modes"].(map[string]any); modes != nil && acpText(modes["configId"]) == config {
					modes["currentId"] = val
				}
			}
		}
	}
	if model, ok := patch["modelId"].(string); ok && strings.TrimSpace(model) != "" {
		rt.preferredModel = acpSnapshotSelectedModel(rt.state)
	}
	delete(rt.state, "error")
	if rt.state["state"] == "error" && rt.currentRunID == "" && rt.state["authRequired"] != true {
		rt.state["state"] = "idle"
	}
	rt.mu.Unlock()
	return nil
}

func (rt *acpLiveRuntime) resolveDecision(body map[string]any, permission bool) error {
	requestID, ok := body["requestId"].(string)
	if !ok || requestID == "" {
		return errors.New("requestId required")
	}
	rt.mu.Lock()
	key := ""
	var pending acpInbound
	for k, p := range rt.inbound {
		if p.interaction == requestID {
			key, pending = k, p
			break
		}
	}
	ok = key != ""
	if ok && pending.method == "session/request_permission" {
		rt.mu.Unlock()
		return errors.New("use the shared tool approval request")
	}
	if !ok {
		rt.mu.Unlock()
		return errors.New("no pending ACP request")
	}
	if permission != (pending.method == "session/request_permission") {
		rt.mu.Unlock()
		return errors.New("ACP request type mismatch")
	}
	var result any
	cancelled, _ := body["cancelled"].(bool)
	if permission {
		if cancelled {
			result = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
		} else {
			optionID, _ := body["optionId"].(string)
			if optionID == "" || pending.options[optionID] == "" {
				rt.mu.Unlock()
				return errors.New("invalid ACP permission optionId")
			}
			result = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optionID}}
		}
	} else {
		action, hasAction := body["action"].(string)
		if cancelled {
			action = "cancel"
		} else if !hasAction {
			if value, exists := body["cancelled"]; exists && value == false {
				action = "accept"
			}
		}
		if action == "accepted" {
			action = "accept"
		}
		if action != "accept" && action != "decline" && action != "cancel" {
			rt.mu.Unlock()
			return errors.New("invalid ACP elicitation action")
		}
		result = map[string]any{"action": action}
		if action == "accept" && pending.mode != "url" {
			if pending.schema != nil {
				values, valid := body["content"].(map[string]any)
				if !valid && body["content"] != nil {
					rt.mu.Unlock()
					return errors.New("form content must be an object")
				}
				if err := validateACPForm(pending.schema, values); err != nil {
					rt.mu.Unlock()
					return err
				}
			}
			result.(map[string]any)["content"] = body["content"]
		}
		if pending.mode == "url" {
			if action != "accept" {
				delete(rt.urlElicitations, pending.elicitation)
			} else {
				rt.urlElicitations[pending.elicitation] = acpURLCard{interaction: pending.interaction, run: pending.run, accepted: true}
			}
		}
	}
	turn := rt.turnDone
	if pending.child != "" {
		turn = nil
	}
	select {
	case <-turn:
		rt.mu.Unlock()
		return errors.New("ACP turn cancelled")
	default:
	}
	delete(rt.inbound, key)
	rt.leases++ // a concurrent stop must join the decision write as well
	rt.mu.Unlock()
	defer rt.releaseLease()
	return rt.respond(pending.id, result, nil)
}

func (rt *acpLiveRuntime) prompt(ctx context.Context, runID, content string) error {
	ctx, cancelPrompt := context.WithTimeout(ctx, acpTaskTimeout)
	defer cancelPrompt()
	ctx, finishTrace := traceACP(ctx, "prompt")
	defer finishTrace()
	if rt.remote != nil && rt.remote.workspace != nil {
		computer, err := rt.manager.h.serverComputerRecord(ctx, rt.tenantID, rt.spaceID)
		if err != nil {
			return err
		}
		exec, err := rt.manager.h.resolveWorkspaceExecution(ctx, computer, runID)
		if err != nil {
			return err
		}
		if exec.workspace == nil || *exec.workspace != *rt.remote.workspace {
			return errors.New("ACP run workspace changed")
		}
	}
	if !rt.beginOperation() {
		return errACPRuntimeBusy
	}
	finishOperation := sync.OnceFunc(rt.endOperation)
	defer finishOperation()
	rt.mu.Lock()
	if rt.acpSessionID == "" || rt.state["authRequired"] == true {
		rt.mu.Unlock()
		return &acpRPCError{Code: -32000, Message: "Authentication required"}
	}
	rt.mu.Unlock()
	if err := rt.constrainApprovalMode(ctx); err != nil {
		return err
	}
	if err := rt.checkApprovalCompatibility(ctx); err != nil {
		return err
	}
	rt.mu.Lock()
	select {
	case <-rt.done:
		rt.mu.Unlock()
		return errors.New("ACP adapter closed")
	default:
	}
	if rt.acpSessionID == "" || rt.state["authRequired"] == true {
		rt.mu.Unlock()
		return &acpRPCError{Code: -32000, Message: "Authentication required"}
	}
	if rt.currentRunID != "" {
		rt.mu.Unlock()
		return errors.New("ACP session is active")
	}
	sessionID := rt.acpSessionID
	rt.currentRunID = runID
	rt.prompted.Store(true)
	rt.turnDone = ctx.Done()
	rt.firstUpdate = acpPhase(ctx, "prompt.first_update")
	rt.assistant.Reset()
	rt.assistantID, rt.thoughtID = newEventID(), newEventID()
	rt.agentMessageID, rt.backgroundID, rt.promptEnded = "", "", false
	rt.state["state"] = "active"
	delete(rt.state, "error")
	warning, _ := rt.state["historyWarning"].(string)
	delete(rt.state, "historyWarning")
	rt.mu.Unlock()
	if warning != "" {
		// A platform notice is visible in the conversation, not part of the
		// model response and never included in the prompt sent to the adapter.
		_, err := rt.manager.h.store.AppendEvent(ctx, rt.tenantID, rt.agentID, rt.sid, "bot_message", &runID, map[string]any{
			"platform": "zakura", "botName": "Zakura · ACP", "notice": "history_lost", "content": warning,
		})
		if err != nil {
			rt.mu.Lock()
			rt.currentRunID, rt.turnDone, rt.firstUpdate = "", nil, nil
			rt.state["historyWarning"] = warning
			if !rt.isClosed() {
				rt.state["state"] = "idle"
			}
			rt.mu.Unlock()
			return err
		}
	}
	_ = rt.persistSnapshot(context.WithoutCancel(ctx))
	if rt.auditedClaudeACP() {
		// Recheck after publishing the active identity to cover a concurrent save.
		rt.enforceActiveApprovalPolicy()
		stopped, watcherDone := make(chan struct{}), make(chan struct{})
		ticker := time.NewTicker(time.Second)
		defer func() {
			ticker.Stop()
			close(stopped)
			<-watcherDone
		}()
		go func() {
			defer close(watcherDone)
			rt.watchApprovalPolicy(ctx, ticker.C, stopped)
		}()
	}
	var result map[string]any
	if strings.HasPrefix(rt.sid, acpTaskPrefix) {
		if err := rt.markACPDispatch(ctx, runID); err != nil {
			_ = rt.close(err)
			return err
		}
	}
	blocks := []any{map[string]any{"type": "text", "text": content}, map[string]any{"type": "text", "text": "Zakura host rendering capabilities (platform context, not a user request):\n" + generativeUIPrompt}}
	blocks = append(blocks, rt.attachmentBlocks(ctx)...)
	rt.mu.Lock()
	pendingSwitch := rt.pendingSwitch
	rt.mu.Unlock()
	if pendingSwitch != nil {
		// The first prompt after a project switch carries the earlier
		// conversation as a labeled block before the user's text.
		if excerpt := rt.manager.h.acpSwitchTranscript(ctx, rt.sid, *pendingSwitch); excerpt != "" {
			blocks = append([]any{map[string]any{"type": "text", "text": excerpt}}, blocks...)
		}
	}
	err := rt.call(ctx, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}, &result)
	if err == nil && pendingSwitch != nil {
		rt.mu.Lock()
		rt.pendingSwitch = nil
		rt.mu.Unlock()
		done := *pendingSwitch
		done.Pending = false
		_ = rt.manager.h.markACPProjectSwitch(context.WithoutCancel(ctx), rt.tenantID, rt.agentID, rt.sid, done)
	}
	// ACP updates carry a session ID but no turn ID. Once the result is
	// uncertain, retire this transport before accepting any subsequent turn.
	if err == nil {
		if stop, _ := result["stopReason"].(string); stop == "" {
			err = errors.New("ACP prompt returned no stop reason")
		}
	}
	if errors.Is(err, errACPStopConfirmed) {
		err = ctx.Err() // report Stop to the caller, not a completed response
	} else if err != nil && !acpTurnRejected(err) {
		rt.retiring.Store(true)
		rt.mu.Lock()
		rt.currentRunID, rt.turnDone, rt.firstUpdate = "", nil, nil
		rt.mu.Unlock()
		_ = rt.close(fmt.Errorf("ACP prompt interrupted, outcome unknown: %w", err))
		return err
	}
	if acpAuthRequired(err) {
		rt.refineAuthMethods(err)
	}
	rt.mu.Lock()
	text, messageID := rt.assistant.String(), rt.assistantID
	rt.currentRunID, rt.turnDone, rt.firstUpdate = "", nil, nil
	select {
	case <-rt.done: // close already recorded the terminal lifecycle state
	default:
		rt.state["state"] = "idle"
		delete(rt.state, "error")
		if acpAuthRequired(err) {
			rt.state["state"], rt.state["authRequired"], rt.state["error"] = "auth_required", true, err.Error()
		}
	}
	rt.mu.Unlock()
	_ = rt.persistSnapshot(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if result["stopReason"] == "cancelled" {
		finishOperation()
		return rt.manager.h.store.FinishRun(context.WithoutCancel(ctx), rt.tenantID, rt.agentID, rt.sid, runID, "cancelled", nil, nil)
	}
	if strings.HasPrefix(rt.sid, acpTaskPrefix) && result["stopReason"] != "end_turn" {
		return fmt.Errorf("ACP stopped: %v", result["stopReason"])
	}
	if result["stopReason"] == "max_tokens" || result["stopReason"] == "max_turn_requests" {
		msg := "已达到本轮输出长度限制"
		if result["stopReason"] == "max_turn_requests" {
			msg = "已达到本轮请求次数限制"
		}
		_, _ = rt.manager.h.store.AppendEvent(context.WithoutCancel(ctx), rt.tenantID, rt.agentID, rt.sid, "run_log", &runID, map[string]any{"level": "warn", "message": msg, "data": map[string]any{"source": "acp-notice", "severity": "warning"}})
	}
	if text != "" || strings.HasPrefix(rt.sid, acpTaskPrefix) {
		_, err = rt.manager.h.store.AppendEvent(context.WithoutCancel(ctx), rt.tenantID, rt.agentID, rt.sid, "assistant_message", &runID, map[string]any{"messageId": messageID, "content": text, "provider": "acp", "stopReason": result["stopReason"]})
	}
	if err == nil {
		// FinishRun exposes an idle session to new HTTP requests immediately.
		// Drop the adapter lease first so the next prompt cannot race teardown.
		finishOperation()
		err = rt.manager.h.store.FinishRun(context.WithoutCancel(ctx), rt.tenantID, rt.agentID, rt.sid, runID, "completed", nil, map[string]any{"runId": runID, "stopReason": result["stopReason"]})
	}
	return err
}

const acpContainerRemoveTimeout = 20 * time.Second

func (rt *acpLiveRuntime) close(reason error) error {
	return rt.closeWithLoginContext(nil, reason)
}

func (rt *acpLiveRuntime) closeWithLoginContext(login context.Context, reason error) error {
	rt.closeOne.Do(func() {
		rt.retiring.Store(true)
		cleanupCtx, finishTrace := traceACP(context.WithoutCancel(rt.manager.h.deps.RunContext()), "cleanup")
		defer finishTrace()
		if login != nil {
			// A superseded login gets a short grace period to stop its own
			// adapter. Background reconciliation handles a slow runner.
			var stop context.CancelFunc
			cleanupCtx, stop = context.WithCancel(cleanupCtx)
			defer stop()
			defer context.AfterFunc(login, func() { time.AfterFunc(2*time.Second, stop) })()
		}
		allowWarm := reason == nil && !rt.retired.Load()
		rt.revokeMCPGrant()
		if reason == nil {
			reason = errors.New("ACP adapter closed")
		}
		isServerShutdown := reason.Error() == "server shutting down"
		rt.mu.Lock()
		prevState, _ := rt.state["state"].(string)
		allowWarm = allowWarm && (prevState == "idle" || prevState == "auth_required") && rt.noWorkLocked()
		preserveResumableOnShutdown := isServerShutdown && (prevState == "idle" || prevState == "active") && rt.acpSessionID != ""
		rt.state["state"] = "closed"
		rt.state["error"] = reason.Error()
		if !isServerShutdown && reason.Error() != "tenant runtime stopped" && reason.Error() != "ACP adapter closed" {
			rt.state["state"] = "error"
			if class, coded := classifyACPStartError(reason); coded {
				setACPErrorState(rt.state, reason, class)
			}
		}
		if rt.idleTimer != nil {
			rt.idleTimer.Stop()
			rt.idleTimer = nil
		}
		close(rt.done)
		for key, pending := range rt.pending {
			delete(rt.pending, key)
			select {
			case pending <- acpRPCReply{err: reason}:
			default:
			}
		}
		abandoned := rt.inbound
		rt.inbound = map[string]acpInbound{}
		var disconnected []string
		for id := range rt.subagents {
			disconnected = append(disconnected, id)
		}
		terminals := rt.terminals
		rt.terminals = map[string]*acpTerminal{}
		rt.mu.Unlock()
		if rt.manager.h.store != nil {
			settle, cancel := context.WithTimeout(cleanupCtx, 3*time.Second)
			_ = rt.manager.h.store.cancelApprovals(settle, rt.tenantID, rt.agentID, rt.sid, "")
			for _, p := range abandoned {
				if p.method == "elicitation/create" {
					_, _ = rt.manager.h.store.AppendEvent(settle, rt.tenantID, rt.agentID, rt.sid, "elicitation_resolved", optionalString(p.run), map[string]any{"requestId": p.interaction, "action": "cancel", "cancelled": true})
				}
			}
			for _, id := range disconnected {
				_, _ = rt.manager.h.store.AppendEvent(settle, rt.tenantID, rt.agentID, rt.sid, "acp_subagent", nil, map[string]any{"childSessionId": id, "acpBackground": true, "canCancel": false, "disconnected": true})
			}
			cancel()
		}
		if rt.detach != nil {
			rt.detach()
		}
		ctx, cancel := context.WithTimeout(cleanupCtx, 3*time.Second)
		defer cancel()
		if !preserveResumableOnShutdown {
			// Persist terminal state before cleanup RPCs, which may fail or time out.
			_ = rt.persistSnapshot(ctx)
		}
		for _, terminal := range terminals {
			if terminal.detach != nil {
				terminal.detach()
			}
			terminal.once.Do(func() { close(terminal.done) })
			if rt.closeWorkspaceStream(ctx, terminal.closeMethod, terminal.id) != nil {
				rt.closeErr = errACPCleanupUnconfirmed
			}
		}
		if rt.closeWorkspaceStream(ctx, rt.closeMethod, rt.processID) != nil {
			rt.closeErr = errACPCleanupUnconfirmed
		}
		if rt.containerID != "" {
			parked := allowWarm && rt.shell != nil && rt.closeErr == nil && rt.manager.warm.park(ctx, rt.shell)
			// The runner removes one workspace container at a time (about 1.3 s
			// each with docker stop); parallel closes queue behind each other.
			removeCtx, removeCancel := context.WithTimeout(cleanupCtx, acpContainerRemoveTimeout)
			if !parked && cleanupWorkspaceContainer(removeCtx, rt.runner, rt.remote, rt.containerID) != nil {
				rt.closeErr = errACPCleanupUnconfirmed
			}
			removeCancel()
		}
		if rt.closeErr != nil {
			rt.mu.Lock()
			rt.state["state"], rt.state["error"] = "error", rt.closeErr.Error()
			rt.mu.Unlock()
		}
		rt.mu.Lock()
		rt.state["processClosed"] = rt.closeErr == nil
		rt.mu.Unlock()
		if !preserveResumableOnShutdown {
			persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer persistCancel()
			_ = rt.persistSnapshot(persistCtx)
		}
		// Keep the closed runtime snapshot in the manager until explicit ensure
		// recovery replaces it. GET must not silently restart failed adapters.
	})
	return rt.closeErr
}
