// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

const (
	acpCodePersonalLoginMissing = "acp_personal_login_missing"
	acpCodeSpaceLoginExists     = "acp_space_login_exists"
)

func (h *handler) registerACPSpaceAccount(r chi.Router) {
	r.Get("/spaces/{spaceId}/acp/agents/{profileId}/account", h.getACPSpaceAccount)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/account/adopt-mine", h.adoptMyACPLogin)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/account/logout", h.logoutACPSpaceAccount)
}

// acpHomeMode is the mode part of a home scope, as in lookupACPHome.
func (h *handler) acpHomeMode(setup acpSetup) string {
	mode := setup.SetupMode
	if setup.ModelProvider == "zakura" {
		mode = "zakura"
	}
	if mode != "oauth" && mode != "self" {
		mode += ":" + acpHomeMAC(h.deps.Secret, "projection", setup.Managed, setup.Env, setup.PinnedVersion)
	}
	return mode
}

type acpAccountTarget struct {
	space   Space
	setup   acpSetup
	runner  *runnerSession
	exec    *resolvedExecution
	profile string
}

func (h *handler) acpAccountTarget(r *http.Request) (acpAccountTarget, error) {
	p := principal(r)
	space, profile := chi.URLParam(r, "spaceId"), chi.URLParam(r, "profileId")
	if p.IsAgentBound() || httpx.AuthorizeResource(r.Context(), h.deps, p, space, "") != nil || !acpProfileIDPattern.MatchString(profile) {
		return acpAccountTarget{}, ErrNotFound
	}
	s, raw, err := h.acpSpace(r.Context(), p.TenantID, "", space)
	if err != nil {
		return acpAccountTarget{}, err
	}
	setup, ok := parseACPConfig(acpMap(raw)).Agents[profile]
	if !ok {
		return acpAccountTarget{}, ErrNotFound
	}
	runner, exec, err := h.acpSpaceRunner(r.Context(), p.TenantID, s.ID)
	if err != nil {
		return acpAccountTarget{space: s, setup: setup, profile: profile}, err
	}
	return acpAccountTarget{space: s, setup: setup, runner: runner, exec: exec, profile: profile}, nil
}

// acpPublishedHome reads a published home pointer for a scope from the
// database only (no runner calls): directory id and account label.
func (h *handler) acpPublishedHome(ctx context.Context, scope string) (id, label string, ok bool) {
	var r acpHomeRecord
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind("SELECT directory_id,credential_digest,expires_at,signature,COALESCE(account_label,'') FROM acp_active_homes WHERE scope_hash=?"), scope).Scan(&r.DirectoryID, &r.LegacyDigest, &r.ExpiresAt, &r.Signature, &label)
	if err != nil {
		return "", "", false
	}
	r.ScopeHash = scope
	sig := acpHomeMAC(h.deps.Secret, "active", r.ScopeHash, r.DirectoryID, r.LegacyDigest, r.ExpiresAt)
	if decoded, err := hex.DecodeString(r.DirectoryID); err != nil || len(decoded) != 24 || !hmac.Equal([]byte(sig), []byte(r.Signature)) {
		return "", "", false
	}
	if !acpLabelPattern.MatchString(label) {
		label = ""
	}
	return r.DirectoryID, label, true
}

// getACPSpaceAccount: GET /api/spaces/{spaceId}/acp/agents/{profileId}/account.
// Cheap (database and in-memory state only); any member may read it.
func (h *handler) getACPSpaceAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := principal(r)
	t, err := h.acpAccountTarget(r)
	if errors.Is(err, ErrNotFound) {
		statusErr(w, err)
		return
	}
	out := map[string]any{"state": "unknown", "canManage": canManageSpaceACP(p), "personalLoginAvailable": false}
	if err != nil || t.runner == nil {
		httpx.JSON(w, 200, out)
		return
	}
	mode := h.acpHomeMode(t.setup)
	spaceScope := h.acpHomeScope(t.runner, t.exec, acpSpaceHomeActor(t.space.ID), t.profile, mode)
	_, label, published := h.acpPublishedHome(r.Context(), spaceScope)
	if label != "" {
		out["accountLabel"] = label
	}
	if !published {
		out["state"] = "unauthenticated"
	}
	if h.acp != nil {
		if state := h.acp.liveAuthState(p.TenantID, t.space.ID, t.profile); state != "" {
			out["state"] = state
		}
	}
	if identity := acpHomeActor(r.Context(), Session{}); strings.HasPrefix(identity, "user:") || strings.HasPrefix(identity, "key:") {
		personal := h.acpHomeScope(t.runner, t.exec, identity, t.profile, mode)
		_, _, has := h.acpPublishedHome(r.Context(), personal)
		out["personalLoginAvailable"] = has
	}
	httpx.JSON(w, 200, out)
}

// liveAuthState is what a running adapter of this profile reports, if any.
func (m *acpRuntimeManager) liveAuthState(tenant, space, profile string) string {
	m.mu.Lock()
	runtimes := make([]*acpLiveRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.Unlock()
	runtimes = append(runtimes, m.standbys().runtimes()...)
	state := ""
	for _, rt := range runtimes {
		if rt.tenantID != tenant || rt.spaceID != space || rt.profileID != profile || rt.isClosed() || strings.HasPrefix(rt.sid, acpTaskPrefix) {
			continue
		}
		rt.mu.Lock()
		status, _ := rt.state["authStatus"].(map[string]any)
		required := rt.state["authRequired"] == true
		rt.mu.Unlock()
		switch {
		case required:
			return "unauthenticated"
		case status != nil && acpText(status["state"]) != "unknown":
			state = acpText(status["state"])
		}
	}
	return state
}

// adoptMyACPLogin: POST /api/spaces/{spaceId}/acp/agents/{profileId}/account/adopt-mine
// {replace?: bool} moves the caller's signed-in personal home for this
// profile to the Space scope. Other personal homes are left untouched.
func (h *handler) adoptMyACPLogin(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	var body struct {
		Replace bool `json:"replace"`
	}
	if r.ContentLength != 0 && httpx.DecodeJSON(r, &body) != nil {
		writeACPBadRequest(w, errors.New("invalid JSON"))
		return
	}
	t, err := h.acpAccountTarget(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	identity := acpHomeActor(r.Context(), Session{})
	if !strings.HasPrefix(identity, "user:") && !strings.HasPrefix(identity, "key:") {
		statusErr(w, ErrNotFound)
		return
	}
	err = h.adoptPersonalACPHome(r.Context(), t, identity, body.Replace)
	switch {
	case errors.Is(err, errACPPersonalLoginMissing):
		httpx.JSON(w, http.StatusNotFound, map[string]any{"error": "没有可以迁移的个人登录。", "code": acpCodePersonalLoginMissing})
	case errors.Is(err, errACPSpaceLoginExists):
		httpx.JSON(w, http.StatusConflict, map[string]any{"error": "这个空间已经有登录。确认替换后再迁移你的个人登录。", "code": acpCodeSpaceLoginExists})
	case errors.Is(err, errACPCredentialBusy), errors.Is(err, errACPRuntimeBusy):
		httpx.JSON(w, http.StatusConflict, map[string]any{"error": "Agent 正在运行或登录中，请稍后再试。", "code": acpCodeBusy})
	case err != nil:
		writeACPAuthError(w, err, "ACP login move failed")
	default:
		if h.acp != nil {
			h.acp.standbys().loginChanged(t.space.TenantID, t.space.ID, t.profile)
		}
		httpx.JSON(w, 200, map[string]any{"ok": true, "state": "authenticated"})
	}
}

var (
	errACPPersonalLoginMissing = errors.New("no personal ACP login to move")
	errACPSpaceLoginExists     = errors.New("the Space already has an ACP login")
)

func (h *handler) adoptPersonalACPHome(ctx context.Context, t acpAccountTarget, identity string, replace bool) error {
	personal, err := h.lookupACPHomeScoped(ctx, t.runner, t.exec, t.setup, identity, identity, false)
	if err != nil {
		return err
	}
	if personal.candidate {
		return errACPPersonalLoginMissing
	}
	space, err := h.lookupACPHome(ctx, t.runner, t.exec, t.setup, identity, false)
	if err != nil {
		return err
	}
	if !space.candidate && space.record.DirectoryID == personal.record.DirectoryID {
		return nil
	}
	if space.previous != "" && !replace {
		return errACPSpaceLoginExists
	}
	// Running adapters of this profile use the Space home: stop them first.
	unblock, err := h.acp.drainProfile(ctx, t.space.TenantID, t.space.ID, t.profile, nil)
	if err != nil {
		return err
	}
	defer unblock()
	token := h.store.id()
	if err := h.acquireACPTransientAuthLock(ctx, t.space.TenantID, t.space.ID, t.profile, "protocol", token, 2*time.Minute, t.exec); err != nil {
		return err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = h.releaseACPAuthLock(release, t.space.TenantID, t.space.ID, t.profile, token)
	}()
	// The ownership receipt is signed per scope: re-sign it for the Space.
	record := acpManagedRecord{Version: 1, Files: map[string][]string{}}
	raw, exists, err := personal.fs.read(ctx, acpManagedManifest)
	if err != nil {
		return err
	}
	if exists {
		if json.Unmarshal(raw, &record) != nil || record.Version != 1 || record.Files == nil || !hmac.Equal([]byte(record.MAC), []byte(personal.fs.sign(record))) {
			return personal.fs.conflict(acpManagedManifest, "清单签名或格式无效")
		}
	}
	space.candidate = true
	space.selectID(personal.record.DirectoryID)
	space.record.ExpiresAt, space.record.LegacyDigest = personal.record.ExpiresAt, personal.record.LegacyDigest
	if err := space.fs.save(ctx, record); err != nil {
		return err
	}
	_, label, _ := h.acpPublishedHome(ctx, personal.record.ScopeHash)
	return h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := space.publish(tx, token, h.store.now()); err != nil {
			return err
		}
		if label != "" {
			if err := tx.Exec(`UPDATE acp_active_homes SET account_label=? WHERE scope_hash=?`, label, space.record.ScopeHash).Error; err != nil {
				return err
			}
		}
		// The directory now belongs to the Space; the personal pointer is gone.
		return tx.Exec(`DELETE FROM acp_active_homes WHERE scope_hash=? AND directory_id=?`, personal.record.ScopeHash, personal.record.DirectoryID).Error
	})
}

// clearSpaceACPLogin is the shared end of every logout: it unpublishes the
// Space home so every member's next start is signed out. removeFiles also
// deletes the server-reserved directory (no adapter is using it). The caller
// has drained the profile and holds its auth lock.
func (h *handler) clearSpaceACPLogin(ctx context.Context, b *acpHomeBinding, removeFiles bool) error {
	if b == nil || b.record.ScopeHash == "" || b.record.DirectoryID == "" {
		return nil
	}
	if err := h.deps.Gorm.WithContext(ctx).Exec(`DELETE FROM acp_active_homes WHERE scope_hash=? AND directory_id=?`, b.record.ScopeHash, b.record.DirectoryID).Error; err != nil {
		return err
	}
	if removeFiles && strings.HasPrefix(b.fs.home, "/workspace/.zakura/acp/") {
		params := b.fs.params(b.fs.home)
		params["recursive"] = true
		if err := b.fs.call(ctx, "host.fs.remove", params, nil); err != nil {
			slog.Warn("ACP signed-out home not removed", "space", b.space, "profile", b.profile, "error", err)
		}
	}
	return nil
}

// logoutACPSpaceAccount: POST /api/spaces/{spaceId}/acp/agents/{profileId}/account/logout.
// The settings page signs the Space out without a conversation.
func (h *handler) logoutACPSpaceAccount(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	t, err := h.acpAccountTarget(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	b, err := h.lookupACPHome(ctx, t.runner, t.exec, t.setup, acpHomeActor(ctx, Session{}), false)
	if err != nil {
		writeACPLogoutError(w, err)
		return
	}
	if !b.candidate {
		lease, err := h.acquireSpaceInfrastructure(ctx, t.space.TenantID, t.space.ID)
		if err != nil {
			writeACPLogoutError(w, err)
			return
		}
		defer lease.release()
		unblock, err := h.acp.drainProfile(ctx, t.space.TenantID, t.space.ID, t.profile, nil)
		if err != nil {
			writeACPLogoutError(w, err)
			return
		}
		defer unblock()
		token := h.store.id()
		if err := h.acquireACPTransientAuthLock(ctx, t.space.TenantID, t.space.ID, t.profile, "protocol", token, time.Minute, t.exec); err != nil {
			writeACPLogoutError(w, err)
			return
		}
		defer func() {
			release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = h.releaseACPAuthLock(release, t.space.TenantID, t.space.ID, t.profile, token)
		}()
		if err := h.clearSpaceACPLogin(ctx, b, true); err != nil {
			writeACPLogoutError(w, err)
			return
		}
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "state": "unauthenticated"})
}
