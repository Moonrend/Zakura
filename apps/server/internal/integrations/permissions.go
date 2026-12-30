// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// gated puts a route behind a tenant permission (internal/platform/perm).
func gated(key string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !principal(r).Can(key) {
			httpx.PermissionDenied(w, key)
			return
		}
		next(w, r)
	}
}
