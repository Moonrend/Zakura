package httpx

import (
	"net/http"
	"net/url"
	"strings"
)

// Browser upgrades do not enforce CORS. Check before consuming any ticket or
// looking up a polling session. Same-origin polling GETs can omit Origin.
func TransportBoundary(origins ...string) func(http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, raw := range origins {
		if u, err := url.Parse(raw); err == nil && u.Host != "" && u.User == nil {
			allowed[u.Scheme+"://"+u.Host] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			// Client identities exist only on the dedicated TLS listener. Reject
			// requests on the wrong port before touching the token or database.
			hub := path == "/api/runtime-nodes/installation/enroll" || path == "/api/runtime-nodes/hub" || path == "/api/runtime-nodes/register" || (strings.HasPrefix(path, "/api/runtime-nodes/") && (strings.HasSuffix(path, "/heartbeat") || strings.HasSuffix(path, "/certificate/renew")))
			if r.TLS != nil && hub != (len(r.TLS.VerifiedChains) > 0) {
				http.NotFound(w, r)
				return
			}
			io := strings.TrimSuffix(path, "/") == "/api/socket.io"
			ticket := strings.HasSuffix(path, "terminal-proxy") || strings.HasSuffix(path, "desktop-proxy")
			if io || ticket || path == "/api/zakurabot/ws" {
				values := r.Header.Values("Origin")
				if len(values) > 1 || len(values) == 1 && !allowed[values[0]] || len(values) == 0 && (ticket || io && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")) {
					Error(w, http.StatusForbidden, "untrusted origin")
					return
				}
				query, err := url.ParseQuery(r.URL.RawQuery)
				badTicket := ticket && (len(query) != 1 || len(query["token"]) != 1 || query.Get("token") == "")
				if err != nil || badTicket || io && query.Has("token") {
					Error(w, http.StatusBadRequest, "invalid socket credentials")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
