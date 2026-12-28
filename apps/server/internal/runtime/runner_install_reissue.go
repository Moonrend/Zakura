// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// A revision authorizes no operation on its own. It binds the explicit confirmation
// to the exact offline identity inspected by this user, including across replicas.
type runnerInstallSnapshot struct {
	ID, TenantID, Kind, Status, Incarnation, UpdatedAt string
	TokenHash, InstallNonce, DeviceCertificate         string
	ConnectionGeneration, InstallExpires               int64
	IsShared                                           bool
	LastSeenAt                                         *string
}

func (s runnerInstallSnapshot) mayHaveManualInstall() bool {
	return s.DeviceCertificate == "" && (s.ConnectionGeneration > 0 || s.LastSeenAt != nil)
}

func (h *handler) installRevision(p httpx.Principal, s runnerInstallSnapshot) string {
	mac := hmac.New(sha256.New, h.deps.Secret)
	_ = json.NewEncoder(mac).Encode([]any{"runner-install-reissue-v1", p.UserID, p.SessionID, s})
	return hex.EncodeToString(mac.Sum(nil))
}

func installFailure(w http.ResponseWriter, status int, code, message string) {
	httpx.JSON(w, status, map[string]string{"code": code, "error": message})
}

func installChanged(w http.ResponseWriter) {
	installFailure(w, http.StatusConflict, "runner_install_changed", "device or installation changed; reload installation information")
}

// Never treat a missing, disabled or revoked identity as an expired install grant.
// Compose owns its own enrollment lifecycle, including revoked installations.
func (h *handler) installSnapshot(w http.ResponseWriter, r *http.Request) (runnerInstallSnapshot, bool) {
	var s runnerInstallSnapshot
	p, id := principal(r), chi.URLParam(r, "id")
	if err := h.authorizeRuntimeNodeInstall(r.Context(), p, id); err != nil {
		if errors.Is(err, errRuntimeNodeInstallForbidden) {
			httpx.Error(w, http.StatusForbidden, err.Error())
		} else {
			statusErr(w, err)
		}
		return s, false
	}
	var managed bool
	err := h.deps.DB.QueryRowContext(r.Context(), h.deps.Rebind(`SELECT id,tenant_id,kind,status,incarnation,updated_at,
		COALESCE(token_hash,''),install_nonce,device_certificate,connection_generation,install_expires,is_shared,last_seen_at,
		EXISTS (SELECT 1 FROM node_installations WHERE node_id=runtime_nodes.id)
		FROM runtime_nodes WHERE tenant_id=? AND id=? AND kind<>'local'`), p.TenantID, id).Scan(
		&s.ID, &s.TenantID, &s.Kind, &s.Status, &s.Incarnation, &s.UpdatedAt, &s.TokenHash, &s.InstallNonce, &s.DeviceCertificate,
		&s.ConnectionGeneration, &s.InstallExpires, &s.IsShared, &s.LastSeenAt, &managed)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "device not found")
		return s, false
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "cannot check device")
		return s, false
	}
	if s.IsShared && !p.IsPlatformAdmin {
		httpx.Error(w, http.StatusForbidden, errRuntimeNodeInstallForbidden.Error())
		return s, false
	}
	if managed {
		installFailure(w, http.StatusForbidden, "runner_install_managed", "device managed by Compose")
		return s, false
	}
	// Pre-enrollment manual certificates have no recorded serial. Fail closed if
	// the operator has a revocation list and we cannot rule out a revoked device.
	hash, err := hex.DecodeString(s.TokenHash)
	if err != nil || len(hash) != sha256.Size || (s.Kind != "computer" && s.Kind != "server" && s.Kind != "runner") ||
		(s.Status != "offline" && s.Status != "online") ||
		(s.DeviceCertificate != "" && runnerCertificateRevoked(s.DeviceCertificate)) ||
		(s.mayHaveManualInstall() && strings.TrimSpace(os.Getenv("ZAKURA_RUNNER_REVOKED_SERIALS")) != "") {
		installFailure(w, http.StatusForbidden, "runner_install_disabled", "device installation disabled or revoked")
		return s, false
	}
	if s.Status != "offline" || h.hub.current(id, s.ConnectionGeneration) != nil || (s.InstallNonce != "" && s.InstallExpires > h.store.now().Unix()) {
		installChanged(w)
		return s, false
	}
	if _, _, ok := h.runnerInstallURLs(); !ok || h.deps.DeviceIssuer == nil {
		installFailure(w, http.StatusServiceUnavailable, "runner_install_unconfigured", "secure device installation is unavailable")
		return s, false
	}
	return s, true
}

func (h *handler) runnerInstallExpired(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s, ok := h.installSnapshot(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusConflict, map[string]any{
		"code": "runner_install_expired", "error": "installation credential unavailable",
		"revision": h.installRevision(principal(r), s), "mayHaveManualInstall": s.mayHaveManualInstall(),
	})
}

func (h *handler) reissueRuntimeNodeInstall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		Confirm  bool   `json:"confirm"`
		Revision string `json:"revision"`
	}
	if r.URL.RawQuery != "" || httpx.DecodeJSON(r, &body) != nil || !body.Confirm || len(body.Revision) != 64 {
		httpx.Error(w, http.StatusBadRequest, "confirm the current installation revision")
		return
	}
	s, ok := h.installSnapshot(w, r)
	if !ok {
		return
	}
	if !hmac.Equal([]byte(body.Revision), []byte(h.installRevision(principal(r), s))) {
		installChanged(w)
		return
	}
	// Invalidate the old device token without revealing a new runtime credential.
	// The normal one-time grant exchange issues that credential and the certificate.
	_, hash, err := newRunnerToken()
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "cannot prepare device installation")
		return
	}
	now := h.store.now()
	nonce := rand.Text()
	result := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").
		Where("id=? AND tenant_id=? AND kind=? AND is_shared=? AND status='offline'", s.ID, s.TenantID, s.Kind, s.IsShared).
		Where("token_hash=? AND connection_generation=? AND incarnation=? AND updated_at=?", s.TokenHash, s.ConnectionGeneration, s.Incarnation, s.UpdatedAt).
		Where("install_nonce=? AND install_expires=? AND device_certificate=?", s.InstallNonce, s.InstallExpires, s.DeviceCertificate).
		Where(map[string]any{"last_seen_at": s.LastSeenAt}).Where(unmanagedDevice).
		UpdateColumns(map[string]any{
			"token_hash": hash, "install_nonce": nonce, "install_expires": now.Add(15 * time.Minute).Unix(),
			"device_certificate": "", "updated_at": runtimeTimeString(now),
		})
	if result.Error != nil {
		httpx.Error(w, http.StatusInternalServerError, "cannot prepare device installation")
		return
	}
	if result.RowsAffected != 1 {
		installChanged(w)
		return
	}
	grant, err := h.pendingGrant(r.Context(), s.ID)
	if err != nil || grant.Nonce != nonce || grant.Tenant != s.TenantID || grant.Shared != s.IsShared || grant.Kind != s.Kind {
		installChanged(w)
		return
	}
	node, err := h.getRuntimeNodeMap(r)
	if err != nil || h.authorizeRuntimeNodeInstall(r.Context(), principal(r), s.ID) != nil {
		installChanged(w)
		return
	}
	h.writeRunnerInstallInfo(w, r, node, h.grantToken(grant))
}
