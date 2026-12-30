// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
)

// ACP subscription logins belong to the Space (one per Space and profile).
// Signing in, signing out or replacing one needs agents.manage; members hold
// it by default. API keys also need the acp:manage scope.
func canManageSpaceACP(p httpx.Principal) bool {
	if p.IsAgentBound() || p.TenantID == "" {
		return false
	}
	if p.APIKey && !APIKeyScopeAllows(p, "acp:manage") {
		return false
	}
	return p.Can(perm.AgentsManage)
}

func (h *handler) requireACPLoginManage(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	p := principal(r)
	if p.IsAgentBound() {
		httpx.Error(w, http.StatusNotFound, "resource not found")
		return false
	}
	if canManageSpaceACP(p) {
		return true
	}
	if p.APIKey && !APIKeyScopeAllows(p, "acp:manage") {
		// Keys without the manage scope keep the earlier "not found" answer.
		httpx.Error(w, http.StatusNotFound, "resource not found")
		return false
	}
	httpx.PermissionDenied(w, perm.AgentsManage)
	return false
}
