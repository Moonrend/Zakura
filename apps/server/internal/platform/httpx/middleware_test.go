package httpx

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRecovererPreservesHTTPAbort(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(Recoverer(log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})))
	defer server.Close()
	resp, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if string(body) != "partial" || err == nil {
		t.Fatalf("aborted response was corrupted or completed: body=%q err=%v", body, err)
	}
	response := httptest.NewRecorder()
	Recoverer(log)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("ordinary panic") })).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("ordinary panic status=%d", response.Code)
	}
}

func TestSafeLogPathRedactsBearerURLs(t *testing.T) {
	cases := map[string]string{
		"/api/files/shared/high-entropy-token": "/api/files/shared/[redacted]",
		"/api/invites/invite-secret":           "/api/invites/[redacted]",
		"/api/invites/invite-secret/accept":    "/api/invites/[redacted]/accept",
		"/api/agents/agent-id":                 "/api/agents/agent-id",
	}
	for input, want := range cases {
		if got := safeLogPath(input); got != want {
			t.Errorf("safeLogPath(%q)=%q want %q", input, got, want)
		}
	}
}

func TestCORSAllowsConfiguredSplitDomainOrigins(t *testing.T) {
	handler := CORS("https://app.moonrend.com/", "https://preview.moonrend.com")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/api/me", nil)
	req.Header.Set("Origin", "https://app.moonrend.com")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("preflight status=%d", res.Code)
	}
	if got := res.Header().Get("Access-Control-Allow-Origin"); got != "https://app.moonrend.com" {
		t.Fatalf("allow-origin=%q", got)
	}
	if got := res.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("allow-credentials=%q", got)
	}

	untrusted := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	untrusted.Header.Set("Origin", "https://evil.example.com")
	resUntrusted := httptest.NewRecorder()
	handler.ServeHTTP(resUntrusted, untrusted)
	if got := resUntrusted.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("untrusted origin allowed: %q", got)
	}
}
