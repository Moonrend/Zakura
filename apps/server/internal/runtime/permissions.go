// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// requirePermission answers 403 permission_denied when the caller lacks key.
// API keys and OAuth tokens carry their user's permissions (httpx.Principal).
func requirePermission(w http.ResponseWriter, r *http.Request, key string) bool {
	if principal(r).Can(key) {
		return true
	}
	httpx.PermissionDenied(w, key)
	return false
}

// requireInteractivePermission is requirePermission for operations that were
// never open to API keys, OAuth tokens or resource-bound callers, and stay so.
func requireInteractivePermission(w http.ResponseWriter, r *http.Request, key string) bool {
	p := principal(r)
	if p.APIKey || p.OAuth || p.IsResourceBound() {
		httpx.Error(w, http.StatusForbidden, "Interactive session required")
		return false
	}
	return requirePermission(w, r, key)
}

// interactiveCan is the boolean form of requireInteractivePermission.
func interactiveCan(p httpx.Principal, key string) bool {
	return !p.APIKey && !p.OAuth && !p.IsResourceBound() && p.Can(key)
}

// gated puts a route behind a permission (route-level form of requirePermission).
func gated(key string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if requirePermission(w, r, key) {
			next(w, r)
		}
	}
}

// actorWithPermissions loads a code-built run principal's permissions from its
// acting user, so tool runs act with that user's permissions.
func actorWithPermissions(ctx context.Context, deps *appdeps.Dependencies, p httpx.Principal) httpx.Principal {
	if deps == nil || deps.DB == nil {
		return p
	}
	return httpx.WithLoadedPermissions(ctx, deps, p)
}
