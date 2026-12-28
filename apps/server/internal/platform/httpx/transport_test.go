package httpx

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSocketOriginBeforeTicketConsumption(t *testing.T) {
	const allowed = "https://app.example"
	const proxy = "/api/agents/a/terminal-proxy?token=secret-marker"
	var logs bytes.Buffer
	h := RequestLog(slog.New(slog.NewTextHandler(&logs, nil)))(TransportBoundary(allowed)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	for _, tc := range []struct {
		path, origin string
		upgrade      bool
		status       int
	}{
		{proxy, "", true, 403}, {proxy, "null", true, 403}, {proxy, "https://evil.example", true, 403},
		{proxy, allowed, true, 204}, {proxy + "&token=two", allowed, true, 400},
		{proxy + "&extra=two", allowed, true, 400}, {proxy + "&token=%xx", allowed, true, 400},
		{"/api/spaces/s/workspace-terminal-proxy?token=", allowed, true, 400},
		{"/api/socket.io?transport=polling", "", false, 204},
		{"/api/socket.io/?transport=polling", "https://evil.example", false, 403},
		{"/api/socket.io?transport=websocket", "", true, 403},
		{"/api/socket.io?transport=websocket", allowed, true, 204},
		{"/api/socket.io?transport=polling&token=secret-marker", allowed, false, 400},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		r.Header.Set("X-Forwarded-Host", "app.example")
		r.Header.Set("X-Forwarded-Proto", "https")
		if tc.upgrade {
			r.Header.Set("Upgrade", "websocket")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("origin %q: got %d expected %d", tc.origin, w.Code, tc.status)
		}
	}
	if strings.Contains(logs.String(), "secret-marker") {
		t.Fatal("logged a socket credential")
	}
}
