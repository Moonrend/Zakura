// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Interactive (browser-driven) authentication must fail clearly instead of
// queueing behind another writer for minutes. The shared lock helper may wait
// up to two minutes for an in-flight runtime start; a user clicking "sign in"
// gets a bounded wait and an explicit "busy" answer they can retry.
const acpInteractiveAuthLockWait = 30 * time.Second

// Protocol authentication outlives the browser request on purpose: aborting
// the HTTP call must not cancel the authenticate RPC, because a cancelled RPC
// is an unknown credential write and permanently retains the profile lock.
const acpProtocolAuthTimeout = 2 * time.Minute

// Device polls may redeem a one-use grant and write credentials. A browser
// navigating away mid-poll must not strand the attempt in "polling".
const acpDevicePollTimeout = 75 * time.Second

func (h *handler) acquireInteractiveACPAuthLock(ctx context.Context, tenant, space, profile, kind, token string, ttl time.Duration, targets ...*resolvedExecution) error {
	waitCtx, cancel := context.WithTimeout(ctx, acpInteractiveAuthLockWait)
	defer cancel()
	err := h.acquireACPTransientAuthLock(waitCtx, tenant, space, profile, kind, token, ttl, targets...)
	if err == nil {
		return nil
	}
	if ctx.Err() == nil && errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		// The deadline can fire around commit. Release by our own token so an
		// ambiguous insert never holds the profile until its TTL.
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer releaseCancel()
		_ = h.releaseACPAuthLock(releaseCtx, tenant, space, profile, token)
		return errACPAuthBusy
	}
	return err
}

// Stable machine-readable reasons the web client maps to user-facing text.
// Every login, logout and device response carries one with Chinese text.
const (
	acpAuthCodeBusy           = "auth_busy"
	acpAuthCodeNodeOffline    = "node_offline"
	acpAuthCodeTimeout        = "auth_timeout"
	acpAuthCodeUnknown        = "auth_outcome_unknown"
	acpAuthCodeUnavailable    = "auth_unavailable"
	acpAuthCodeTurnRunning    = "acp_turn_running"
	acpAuthCodeCleanupPending = "acp_cleanup_pending"
	acpAuthCodeReconcile      = "auth_reconcile_required"
	acpAuthCodeHomeConflict   = "auth_home_conflict"
	acpAuthCodeDeviceRequired = "acp_device_login_required"
	acpAuthCodeInterrupted    = "auth_interrupted"
)

var errACPDeviceLoginRequired = errors.New("Codex container authentication requires device code login")

// User-facing texts for the codes above.
const (
	acpTextTurnRunningLogin  = "Agent 正在运行，结束后再登录。"
	acpTextTurnRunningLogout = "Agent 正在运行，结束后再退出登录。"
	acpTextCleanupPending    = "正在清理上一次的 Agent 进程，请稍后重试。"
	acpTextAuthBusy          = "另一个登录或启动正在进行，请稍后重试。"
	acpTextReconcile         = "上一次登录的结果还没有确认，请在 Agent 设置中处理后再登录。"
	acpTextHomeConflict      = "登录目录状态有冲突，请重试；仍然失败请联系管理员。"
	acpTextNodeOffline       = "运行节点离线，请确认 Runner 在线后重试。"
	acpTextAuthTimeout       = "登录超时，请重试。"
	acpTextAuthUnavailable   = "暂时无法完成，请稍后重试。"
	acpTextRegion            = "OpenAI 不支持从这台服务器所在的地区进行设备登录。"
	acpTextAuthUnknown       = "上一次登录的结果未知，请在 Agent 设置中处理后再登录。"
	acpTextDeviceRequired    = "这个 Agent 需要用设备码登录，请在 Agent 设置中登录。"
	acpTextInterrupted       = "登录被中断，请重新连接后检查账号再重试。"
)

func acpAuthNodeOffline(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "runtime node agent is offline") ||
		strings.Contains(message, "Space infrastructure is not available")
}

// classifyACPAuthError never echoes internal errors: each known reason has a
// code and a fixed Chinese text with one action; anything else is logged and
// answered with auth_unavailable. fallback only names the operation in logs.
func classifyACPAuthError(err error, fallback string) (int, string, string) {
	switch {
	case errors.Is(err, errCodexServerRegion):
		return http.StatusConflict, codexServerRegionCode, acpTextRegion
	case errors.Is(err, errACPDeviceLoginRequired):
		return http.StatusConflict, acpAuthCodeDeviceRequired, acpTextDeviceRequired
	case errors.Is(err, errACPTurnRunning):
		return http.StatusConflict, acpAuthCodeTurnRunning, acpTextTurnRunningLogin
	case errors.Is(err, errACPCleanupUnconfirmed):
		return http.StatusConflict, acpAuthCodeCleanupPending, acpTextCleanupPending
	case errors.Is(err, errACPManagedConflict), errors.Is(err, errACPHomeRead), errors.Is(err, errACPOAuthEnvConflict), errors.Is(err, errACPPrivateCreateRequired):
		// The fixed conflict texts name the file and the action.
		return http.StatusConflict, acpAuthCodeHomeConflict, acpLoginStartMessage(err, acpTextHomeConflict)
	case errors.Is(err, errACPAuthReconcileRequired):
		return http.StatusConflict, acpAuthCodeReconcile, acpTextReconcile
	case errors.Is(err, errACPAuthBusy), errors.Is(err, errACPAuthLockLost), errors.Is(err, errACPRuntimeBusy), errors.Is(err, errACPDeviceConflict):
		return http.StatusConflict, acpAuthCodeBusy, acpTextAuthBusy
	case acpAuthNodeOffline(err):
		return http.StatusServiceUnavailable, acpAuthCodeNodeOffline, acpTextNodeOffline
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, acpAuthCodeTimeout, acpTextAuthTimeout
	default:
		if err != nil {
			slog.Warn("ACP authentication failed", "operation", fallback, "error", acpRedactSecrets(err.Error()))
		}
		return http.StatusConflict, acpAuthCodeUnavailable, acpTextAuthUnavailable
	}
}

// writeACPLogoutError is writeACPAuthError with the logout wording.
func writeACPLogoutError(w http.ResponseWriter, err error) {
	status, code, message := classifyACPAuthError(err, "logout")
	if code == acpAuthCodeTurnRunning {
		message = acpTextTurnRunningLogout
	}
	httpx.JSON(w, status, map[string]any{"error": message, "code": code})
}

// acpAuthErrorFrame is the terminal-websocket form of writeACPAuthError. The
// code goes in errorCode: "code" is the exit code of an exit frame.
func acpAuthErrorFrame(err error, operation string) []byte {
	_, code, message := classifyACPAuthError(err, operation)
	raw, _ := json.Marshal(map[string]any{"type": "error", "message": message, "errorCode": code})
	return raw
}

func writeACPAuthError(w http.ResponseWriter, err error, fallback string) {
	status, code, message := classifyACPAuthError(err, fallback)
	httpx.JSON(w, status, map[string]any{"error": message, "code": code})
}

// cancelACPTerminalAuthTicket releases a ticket that was issued but never
// attached (dialog closed, reconnect, socket failure before upgrade). Only the
// issuing principal can cancel, and an attached ticket is left to its bridge.
func (h *handler) cancelACPTerminalAuthTicket(ctx context.Context, p httpx.Principal, token, agent, sid string) (bool, error) {
	invalid := errors.New("invalid terminal authentication ticket")
	if token == "" || len(token) > 8192 {
		return false, invalid
	}
	body, signature, ok := strings.Cut(token, ".")
	if !ok {
		return false, invalid
	}
	given, err := base64.RawURLEncoding.DecodeString(signature)
	mac := hmac.New(sha256.New, h.deps.Secret)
	_, _ = mac.Write([]byte("acp-terminal-auth:" + body))
	if err != nil || !hmac.Equal(given, mac.Sum(nil)) {
		return false, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	var ticket acpTerminalAuthTicket
	if err != nil || json.Unmarshal(raw, &ticket) != nil || ticket.Agent != agent || ticket.Session != sid || ticket.Tenant != p.TenantID {
		return false, invalid
	}
	owner := "user:" + p.UserID
	if p.APIKey {
		owner = "key:" + p.APIKeyID
	}
	if ticket.Principal != owner {
		return false, invalid
	}
	acpTerminalAuthPending.Lock()
	attempt := acpTerminalAuthPending.items[ticket.Nonce]
	if attempt == nil || attempt.ticket != ticket {
		acpTerminalAuthPending.Unlock()
		// Already attached, expired or cancelled: nothing pending to release.
		return false, nil
	}
	delete(acpTerminalAuthPending.items, ticket.Nonce)
	acpTerminalAuthPending.Unlock()
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = h.deps.DB.ExecContext(releaseCtx, h.deps.Rebind(`UPDATE runtime_connection_tickets SET used_at=? WHERE token_hash=? AND used_at IS NULL`), h.store.now().UnixMilli(), acpLoginDigest([]byte(token)))
	if err := h.releaseACPAuthLock(releaseCtx, ticket.Tenant, ticket.Space, ticket.Profile, ticket.Nonce); err != nil {
		return false, err
	}
	return true, nil
}

func (h *handler) acpTerminalAuthTicketCancel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := principal(r)
	agent, sid := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	var body struct {
		Ticket string `json:"ticket"`
	}
	if httpx.DecodeJSON(r, &body) != nil || body.Ticket == "" {
		httpx.Error(w, 400, "ticket required")
		return
	}
	if httpx.AuthorizeResource(r.Context(), h.deps, p, "", agent) != nil {
		httpx.Error(w, 404, "resource not found")
		return
	}
	released, err := h.cancelACPTerminalAuthTicket(r.Context(), p, body.Ticket, agent, sid)
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"released": released})
}
