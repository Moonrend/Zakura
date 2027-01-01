// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

const (
	acpLoginPending = "pending"
	acpLoginSuccess = "success"
	acpLoginError   = "error"
	acpLoginUnknown = "unknown"

	acpLoginHandshake = 60 * time.Second
	acpLoginURLWait   = 20 * time.Second
	acpLoginLifetime  = 15 * time.Minute // shorter than the shared workspace lease
)

func (h *handler) registerACPLogin(r chi.Router) {
	const base = "/agents/{id}/sessions/{sid}/acp"
	r.Post(base+"/login/start", h.startACPLoginSession)
	r.Post(base+"/login/poll", h.pollACPLoginSession)
	r.Post(base+"/login/open", h.openACPLoginChallenge)
	r.Post(base+"/login/cancel", h.cancelACPLoginSession)
	r.Post(base+"/account", h.checkACPAccount)
}

// A login belongs to a particular user and conversation, not just the shared
// HOME. The public attempt id is never the token that releases a writer lock.
type acpLoginScope struct{ tenant, user, space, agent, sid string }

type acpLoginRegistry struct {
	sync.Mutex
	items  map[acpLoginScope]*acpLoginSession
	owners map[acpProfileKey]*acpLoginOwner
	polls  sync.Map // device attempt ID -> context.CancelFunc for the active exchange
}

type acpLoginSession struct {
	method   string
	deadline time.Time
	cancel   context.CancelFunc
	revoked  <-chan struct{}
	done     chan struct{}
	urlReady chan struct{}
	accepted chan struct{}   // only while an elicitation is awaiting user consent
	view     acpDevicePublic // guarded by the registry mutex
}

func (h *handler) loginScope(r *http.Request) (acpLoginScope, error) {
	p := principal(r)
	key := acpLoginScope{tenant: p.TenantID, user: p.UserID, agent: chi.URLParam(r, "id"), sid: chi.URLParam(r, "sid")}
	// Browser sign-ins change the shared Space credentials. Never coalesce API
	// keys under their common pseudo-user, or elevate an Agent-bound grant.
	if p.APIKey || p.IsAgentBound() || p.UserID == "" || httpx.AuthorizeResource(r.Context(), h.deps, p, "", key.agent) != nil {
		return key, ErrNotFound
	}
	a, err := h.store.GetAgent(r.Context(), key.tenant, key.agent)
	if err != nil || httpx.AuthorizeResource(r.Context(), h.deps, p, a.SpaceID, "") != nil {
		return key, ErrNotFound
	}
	key.space = a.SpaceID
	session, err := h.store.GetSession(r.Context(), key.tenant, key.agent, key.sid)
	if err != nil || session.Kind != "acp" {
		return key, ErrNotFound
	}
	return key, nil
}

func (h *handler) startACPLoginSession(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	key, err := h.loginScope(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct {
		MethodID string `json:"methodId"`
	}
	if httpx.DecodeJSON(r, &body) != nil || strings.TrimSpace(body.MethodID) == "" || len(body.MethodID) > 256 {
		httpx.Error(w, 400, "methodId required")
		return
	}
	h.beginACPLoginSession(w, r, key, body.MethodID)
}

func (h *handler) beginACPLoginSession(w http.ResponseWriter, r *http.Request, key acpLoginScope, methodID string) {
	reg := &h.logins
	lifetime := acpLoginTTLFor(methodID)
	ctx, cancel := context.WithTimeout(httpx.WithPrincipal(h.deps.RunContext(), principal(r)), lifetime)
	ctx, finish, err := h.startSessionLogin(ctx, key.tenant, key.space, key.agent, key.sid)
	if err != nil {
		cancel()
		writeACPAuthError(w, err, "login")
		return
	}
	reg.Lock()
	if ctx.Err() != nil {
		reg.Unlock()
		finish()
		cancel()
		writeACPAuthError(w, ctx.Err(), "login")
		return
	}
	if reg.items == nil {
		reg.items = make(map[acpLoginScope]*acpLoginSession)
	}
	id := h.store.id()
	s := &acpLoginSession{method: methodID, cancel: cancel, revoked: ctx.Done(), done: make(chan struct{}), urlReady: make(chan struct{}),
		view: acpDevicePublic{AttemptID: id, Status: acpLoginPending, Interval: 2, ExpiresAt: runtimeTimeString(h.store.now().Add(lifetime))}}
	s.deadline, _ = ctx.Deadline()
	reg.items[key] = s
	reg.Unlock()
	go func() {
		defer cancel()
		defer finish()
		result := h.runACPLogin(ctx, key, s)
		// Grok settles its own timeout after joining the dedicated writer. Don't
		// turn a confirmed stop back into an unknown credential mutation.
		if s.method != grokAccountMethod && errors.Is(ctx.Err(), context.DeadlineExceeded) && result.Status != acpLoginSuccess {
			result = acpDevicePublic{Status: acpLoginUnknown, Code: acpAuthCodeTimeout}
		}
		// Only publish a terminal result after cleanup, so immediate retries
		// cannot race the preceding login's lock release.
		reg.Lock()
		result.AttemptID, result.ExpiresAt = id, s.view.ExpiresAt
		s.view = result
		close(s.done)
		reg.Unlock()
		// Keep a short replay window for lost poll responses, not credentials.
		time.AfterFunc(time.Minute, func() {
			reg.Lock()
			defer reg.Unlock()
			if reg.items[key] == s {
				delete(reg.items, key)
			}
		})
	}()
	// Fast adapters return a URL or a definite result immediately. Slow ones
	// publish the URL on poll; no HTTP request waits for user confirmation.
	select {
	case <-s.urlReady:
	case <-s.done:
	case <-time.After(750 * time.Millisecond):
	case <-r.Context().Done():
		return
	}
	httpx.JSON(w, 200, reg.lookup(key, id, false))
}

func (reg *acpLoginRegistry) lookup(key acpLoginScope, id string, cancel bool) acpDevicePublic {
	reg.Lock()
	defer reg.Unlock()
	s := reg.items[key]
	if s == nil || s.view.AttemptID != id {
		return acpDevicePublic{AttemptID: id, Status: acpLoginUnknown}
	}
	if cancel && s.view.Status == acpLoginPending {
		s.cancel() // the worker, not this request, owns the cleanup
		s.view.UserCode, s.view.VerificationURI, s.view.ChallengeID = "", "", ""
	}
	return s.public()
}

// Under the registry lock. An expired challenge is no longer actionable, even
// if remote cleanup is still running. Keep the internal admission gate intact.
func (s *acpLoginSession) public() acpDevicePublic {
	if s.view.Status == acpLoginPending && !s.deadline.IsZero() && time.Until(s.deadline) <= 0 {
		if s.method == grokAccountMethod {
			// Do not publish a final result until the device writer has stopped.
			return acpDevicePublic{AttemptID: s.view.AttemptID, ExpiresAt: s.view.ExpiresAt, Status: acpLoginPending, Interval: s.view.Interval}
		}
		return acpDevicePublic{AttemptID: s.view.AttemptID, ExpiresAt: s.view.ExpiresAt, Status: acpLoginUnknown, Code: acpAuthCodeTimeout}
	}
	if s.view.Status == acpLoginPending {
		select {
		case <-s.revoked:
			// A login from another session can revoke this one's links before
			// its runner has finished stopping. No more consent is possible.
			return acpDevicePublic{AttemptID: s.view.AttemptID, ExpiresAt: s.view.ExpiresAt, Status: acpLoginPending, Interval: s.view.Interval}
		default:
		}
	}
	return s.view
}

func (h *handler) pollACPLoginSession(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	h.readACPLoginSession(w, r, false)
}

func (h *handler) cancelACPLoginSession(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	h.readACPLoginSession(w, r, true)
}

func (h *handler) readACPLoginSession(w http.ResponseWriter, r *http.Request, cancel bool) {
	w.Header().Set("Cache-Control", "no-store")
	key, err := h.loginScope(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct {
		AttemptID string `json:"attemptId"`
	}
	if httpx.DecodeJSON(r, &body) != nil || body.AttemptID == "" || len(body.AttemptID) > 256 {
		httpx.Error(w, 400, "attemptId required")
		return
	}
	httpx.JSON(w, 200, h.logins.lookup(key, body.AttemptID, cancel))
}

func acpLoginFailure(err error) acpDevicePublic {
	_, code, message := classifyACPAuthError(err, "ACP sign-in unavailable")
	return acpDevicePublic{Status: acpLoginError, Code: code, Error: message}
}

func (h *handler) runACPLogin(ctx context.Context, key acpLoginScope, s *acpLoginSession) (result acpDevicePublic) {
	deadline := time.Now().Add(acpLoginHandshake)
	initCtx, cancel := context.WithDeadline(ctx, deadline)
	live, err := h.acp.ensure(initCtx, key.tenant, key.agent, key.sid)
	cancel()
	if err != nil {
		return acpLoginFailure(err)
	}
	if live.spaceID != key.space || acpAdapterID(live.profileID) == "codex" && live.adapterImage != "" {
		return acpLoginFailure(ErrNotFound)
	}
	live, reused, err := h.protocolLoginTarget(ctx, live, s.method)
	if err != nil {
		return acpLoginFailure(err)
	}
	if reused {
		return acpDevicePublic{Status: acpLoginSuccess}
	}
	// Reject terminal, unsupported or busy methods before taking a writer
	// claim. The runtime validates again under exclusive operation admission.
	if err := live.checkAuthMethod(s.method); err != nil {
		if errors.Is(err, errACPRuntimeBusy) {
			return acpLoginFailure(err)
		}
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: "这个 Agent 不支持这种登录方式。"}
	}
	// Acquisition and the RPC must share the same pinned workspace and owner
	// scope. Only acquisition shares the remaining 60 s startup budget.
	authCtx := live.workspaceContext(ctx)
	startup, stop := context.WithDeadline(authCtx, deadline)
	defer stop()
	lease, err := h.acquireSpaceInfrastructure(startup, key.tenant, key.space)
	if err != nil {
		return acpLoginFailure(err)
	}
	defer lease.release()
	exec, err := resolveACPHost(startup, h, key.tenant, key.agent, key.sid)
	if err != nil || exec.spaceID != key.space || exec.computer.ID != live.computerID || exec.nodeID != live.runner.nodeID {
		return acpLoginFailure(err)
	}
	if live.isClosed() || live.retiring.Load() || live.retired.Load() {
		if s.method == grokAccountMethod {
			return acpLoginFailure(errACPRuntimeBusy) // no credential request was sent
		}
		return acpDevicePublic{Status: acpLoginUnknown}
	}
	token := h.store.id()
	if err = h.acquireACPAuthLock(startup, key.tenant, key.space, live.profileID, "login", token, acpLoginTTLFor(s.method)+time.Minute, exec); err != nil {
		return acpLoginFailure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.releaseACPAuthLock(cleanup, key.tenant, key.space, live.profileID, token); err != nil {
			result = acpLoginFailure(err)
		}
	}()
	if err = lease.bindSharedProfile(startup, live.profileID); err != nil {
		return acpLoginFailure(err)
	}
	if err = lease.check(startup); err != nil {
		return acpLoginFailure(err)
	}
	if err = startup.Err(); err != nil {
		return acpLoginFailure(err)
	}
	stop()
	if s.method == grokAccountMethod {
		return h.runGrokLogin(authCtx, key, s, live, lease, token)
	}
	// Pin this worker's exact owner. A replacement's heartbeat must not
	// authorize an RPC from an earlier login attempt.
	authCtx, detach, err := h.watchACPAuthOwner(authCtx, live.profileKey(), token)
	if err != nil {
		return acpLoginFailure(err)
	}
	defer detach()
	// authenticate owns Supervisor admission and drains stale sibling processes.
	err = live.authenticateSession(authCtx, s.method, s)
	cause := context.Cause(authCtx)
	if cause != nil && (err == nil || acpAuthStep(err) == "session/new") {
		live.closeAfterLogin(authCtx, cause)
		return acpLoginFailure(cause)
	}
	if err == nil {
		if err = h.publishProtocolHome(authCtx, live, token); err != nil {
			live.retired.Store(true)
			live.closeAfterLogin(authCtx, err)
			return acpLoginFailure(err)
		}
		h.acp.retireProfileProcesses(key.tenant, key.space, live.profileID, errors.New("ACP signed in"), live)
		return acpDevicePublic{Status: acpLoginSuccess}
	}
	switch acpAuthStep(err) {
	case "auth/status":
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: acpErrorText(err.Error())}
	case "session/new":
		// authenticate already replied. Even a malformed or missing session
		// response cannot turn that acknowledgement into an unknown writer.
		h.acp.retireProfileProcesses(key.tenant, key.space, live.profileID, errors.New("ACP signed in"), live)
		logACPAuthFailure(live, "login", s.method, exec.nodeID, err, true)
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: "登录已完成，但会话没能重新打开。请重新连接后检查账号。"}
	case "":
		// Admission failed before the RPC, or the final local snapshot could
		// not be persisted after a reply. Neither is an unconfirmed writer.
		// Never expose a database error or close an unrelated active turn.
		if errors.Is(err, errACPManagedConflict) || errors.Is(err, errACPHomeRead) || errors.Is(err, errACPRuntimeBusy) || errors.Is(err, errACPAuthLockLost) || cause != nil {
			return acpLoginFailure(err)
		}
		return acpDevicePublic{Status: acpLoginUnknown}
	}
	if live.authOutcomeDefinite(authCtx, err) {
		logACPAuthFailure(live, "login", s.method, exec.nodeID, err, true)
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: acpErrorText(err.Error())}
	}
	live.closeAfterLogin(authCtx, errors.New("ACP sign-in interrupted"))
	if errors.Is(cause, context.Canceled) {
		return acpLoginFailure(cause)
	}
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return acpDevicePublic{Status: acpLoginUnknown, Code: acpAuthCodeTimeout}
	}
	return acpDevicePublic{Status: acpLoginUnknown}
}

// Grok exposes the device URL via a second RPC while authenticate is blocked.
// Do not surface arbitrary links, localhost callbacks or external-provider URLs.
func grokLoginURL(raw string) (string, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(raw) > 4096 {
		return "", "", false
	}
	switch strings.ToLower(u.Hostname()) {
	case "grok.com", "accounts.grok.com", "accounts.x.ai", "auth.x.ai", "x.ai":
		return u.String(), u.Query().Get("user_code"), true
	}
	return "", "", false
}

func (h *handler) awaitGrokLoginURL(ctx context.Context, finish context.CancelCauseFunc, live *acpLiveRuntime, s *acpLoginSession) {
	probe, cancel := context.WithTimeout(ctx, acpLoginURLWait)
	defer cancel()
	for {
		var reply struct {
			URL      string `json:"auth_url"`
			Code     string `json:"short_code"`
			External bool   `json:"external_provider"`
			Mode     string `json:"mode"`
		}
		if err := live.call(probe, "_x.ai/auth/get_url", map[string]any{"methodId": s.method}, &reply); err != nil {
			finish(err)
			return
		}
		if reply.URL != "" {
			uri, code, ok := grokLoginURL(reply.URL)
			if !ok || reply.Mode != "device" || reply.External {
				finish(errors.New("Grok did not offer device login"))
				return
			}
			if code == "" && len(reply.Code) <= 64 {
				code = reply.Code
			}
			h.logins.offerLoginLink(ctx, s, uri, code, "", nil)
			return
		}
		select {
		case <-probe.Done():
			finish(probe.Err())
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
