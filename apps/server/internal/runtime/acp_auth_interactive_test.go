// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

// A browser timeout or closed tab used to cancel the authenticate RPC, which
// was recorded as an unknown outcome and kept the protocol lock forever. Every
// later start then failed with "another profile authentication is active".
func TestACPProtocolAuthenticateSurvivesClientDisconnect(t *testing.T) {
	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	if _, err := manager.ensure(context.Background(), "tenant", agent.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	reqCtx, cancelReq := context.WithCancel(context.Background())
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "authenticate" {
			return false
		}
		// The client gives up while the adapter is still authenticating.
		cancelReq()
		go func() {
			time.Sleep(50 * time.Millisecond)
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{}})
		}()
		return true
	}
	w := httptest.NewRecorder()
	r := acpInfrastructureRequest(httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: agent.SpaceID, APIKeyScopes: `["*"]`, Permissions: perm.All}, agent.ID, session.ID, `{"methodId":"login"}`)
	h.acpAuthenticate(w, r.WithContext(mergeCancel(r.Context(), reqCtx)))
	if w.Code != http.StatusOK {
		t.Fatalf("client disconnect turned authenticate into %d %s", w.Code, w.Body.String())
	}
	assertACPInfrastructureClaims(t, h, agent.SpaceID, false)
}

// mergeCancel keeps parent's values but takes cancellation from done.
func mergeCancel(parent, done context.Context) context.Context {
	ctx, cancel := context.WithCancel(parent)
	go func() { <-done.Done(); cancel() }()
	return ctx
}

func TestACPProtocolAuthenticateBusyHasStableCode(t *testing.T) {
	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	if _, err := manager.ensure(context.Background(), "tenant", agent.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(context.Background(), "tenant", agent.SpaceID, "codex", "terminal", "existing", time.Minute); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.acpAuthenticate(w, acpInfrastructureRequest(httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: agent.SpaceID, APIKeyScopes: `["*"]`, Permissions: perm.All}, agent.ID, session.ID, `{"methodId":"login"}`))
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusConflict || body["code"] != acpAuthCodeBusy {
		t.Fatalf("busy response %d %s", w.Code, w.Body.String())
	}
}

func TestClassifyACPAuthError(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{errACPAuthBusy, http.StatusConflict, acpAuthCodeBusy},
		{errACPAuthReconcileRequired, http.StatusConflict, acpAuthCodeReconcile},
		{errACPProfileQuarantined, http.StatusConflict, acpAuthCodeCleanupPending},
		{errors.Join(errACPCleanupUnconfirmed, errors.New("secret detail")), http.StatusConflict, acpAuthCodeCleanupPending},
		{errACPTurnRunning, http.StatusConflict, acpAuthCodeTurnRunning},
		{errACPCredentialBusy, http.StatusConflict, acpAuthCodeBusy},
		{errCodexServerRegion, http.StatusConflict, codexServerRegionCode},
		{errors.New("runtime node agent is offline"), http.StatusServiceUnavailable, acpAuthCodeNodeOffline},
		{fmt.Errorf("resolve: %w", context.DeadlineExceeded), http.StatusGatewayTimeout, acpAuthCodeTimeout},
		{errors.New("secret internal detail"), http.StatusConflict, acpAuthCodeUnavailable},
	}
	for _, c := range cases {
		status, code, message := classifyACPAuthError(c.err, "fallback")
		if status != c.status || code != c.code {
			t.Fatalf("%v => %d %s", c.err, status, code)
		}
		if !acpUserText(message) || strings.Contains(message, "secret") || strings.Contains(message, "fallback") {
			t.Fatalf("not a fixed Chinese text: %q", message)
		}
	}
	if _, _, message := classifyACPAuthError(errACPTurnRunning, ""); message != "Agent 正在运行，结束后再登录。" {
		t.Fatal(message)
	}
	if _, _, message := classifyACPAuthError(errACPProfileQuarantined, ""); message != "正在清理上一次的 Agent 进程，请稍后重试。" {
		t.Fatal(message)
	}
}

// Releasing on cancel lets the next attempt start at once instead of waiting
// out the pending ticket TTL.
func TestACPInteractiveLockWaitIsBounded(t *testing.T) {
	h, _, agent, sess, _ := terminalAuthHarness(t)
	attempt, err := h.resolveACPTerminalAuth(context.Background(), "tenant", agent.ID, sess.ID, "tty")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = h.acquireInteractiveACPAuthLock(ctx, "tenant", attempt.ticket.Space, attempt.ticket.Profile, "terminal-pending", "nonce", acpLoginTTL, attempt.target.exec)
	if err == nil {
		t.Fatal("cancelled caller acquired the lock")
	}
	var held int
	_ = h.deps.DB.QueryRow(`SELECT COUNT(*) FROM acp_profile_auth_locks WHERE token='nonce'`).Scan(&held)
	if held != 0 {
		t.Fatal("cancelled acquisition left a lock behind")
	}
}

func terminalCancelRequest(p httpx.Principal, agent, sid, ticket string) *http.Request {
	raw, _ := json.Marshal(map[string]string{"ticket": ticket})
	r := httptest.NewRequest(http.MethodPost, "/acp/terminal-ticket/cancel", strings.NewReader(string(raw)))
	c := chi.NewRouteContext()
	c.URLParams.Add("id", agent)
	c.URLParams.Add("sid", sid)
	return r.WithContext(httpx.WithPrincipal(context.WithValue(r.Context(), chi.RouteCtxKey, c), p))
}

func TestACPTerminalAuthTicketCancelReleasesLockImmediately(t *testing.T) {
	h, _, agent, sess, _ := terminalAuthHarness(t)
	issue := func() (*acpTerminalAuthAttempt, string) {
		t.Helper()
		attempt, err := h.resolveACPTerminalAuth(context.Background(), "tenant", agent.ID, sess.ID, "tty")
		if err != nil {
			t.Fatal(err)
		}
		token, err := h.issueACPTerminalAuth(context.Background(), attempt, acpLoginPrincipal())
		if err != nil {
			t.Fatal(err)
		}
		return attempt, token
	}
	first, token := issue()
	// While the unattached ticket is pending, another attempt is busy.
	again, err := h.resolveACPTerminalAuth(context.Background(), "tenant", agent.ID, sess.ID, "tty")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.issueACPTerminalAuth(context.Background(), again, acpLoginPrincipal()); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("second ticket err=%v, want busy", err)
	}

	// Another principal cannot release someone else's ticket.
	other := httpx.Principal{TenantID: "tenant", UserID: "intruder"}
	if released, err := h.cancelACPTerminalAuthTicket(context.Background(), other, token, agent.ID, sess.ID); err == nil || released {
		t.Fatalf("foreign cancel released=%v err=%v", released, err)
	}
	w := httptest.NewRecorder()
	h.acpTerminalAuthTicketCancel(w, terminalCancelRequest(acpLoginPrincipal(), agent.ID, sess.ID, token))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"released":true`) {
		t.Fatalf("cancel %d %s", w.Code, w.Body.String())
	}
	if _, err = h.consumeACPTerminalAuth(context.Background(), token, agent.ID, sess.ID); err == nil {
		t.Fatal("cancelled ticket still attaches")
	}
	second, token2 := issue()
	if second.ticket.Nonce == first.ticket.Nonce {
		t.Fatal("ticket reused")
	}
	// Once attached, cancel is a no-op and leaves the bridge's lock alone.
	if _, err = h.consumeACPTerminalAuth(context.Background(), token2, agent.ID, sess.ID); err != nil {
		t.Fatal(err)
	}
	if released, err := h.cancelACPTerminalAuthTicket(context.Background(), acpLoginPrincipal(), token2, agent.ID, sess.ID); err != nil || released {
		t.Fatalf("attached cancel released=%v err=%v", released, err)
	}
	var kind string
	if err = h.deps.DB.QueryRow(`SELECT kind FROM acp_profile_auth_locks WHERE token=?`, second.ticket.Nonce).Scan(&kind); err != nil || kind != "terminal" {
		t.Fatalf("attached lock kind=%q err=%v", kind, err)
	}
	_ = h.releaseACPAuthLock(context.Background(), second.ticket.Tenant, second.ticket.Space, second.ticket.Profile, second.ticket.Nonce)
}
