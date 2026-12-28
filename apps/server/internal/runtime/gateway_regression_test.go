// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

func TestGatewaySilentStreamingProvider(t *testing.T) {
	for _, stage := range []string{"headers", "heartbeat", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			var requests, retries atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				if stage == "headers" {
					<-r.Context().Done()
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if stage == "after-commit" {
					_, _ = io.WriteString(w, "data: result\n\n")
				}
				for {
					_, _ = io.WriteString(w, ": ok\n\ndata: { \"type\": \"ping\" }\n\ndata: \n\n")
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						return
					case <-time.After(5 * time.Millisecond):
					}
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			ctx = context.WithValue(ctx, gatewayRetryKey{}, func(int) { retries.Add(1) })
			g := NewGateway(NewStore(testDeps(t)))
			g.streamHeaderTimeout, g.streamIdleTimeout = 150*time.Millisecond, 100*time.Millisecond
			resp, err := g.doCandidate(ctx, "tenant", "chat", []byte(`{"stream":true}`), ModelRoute{Model: "m"}, Upstream{Protocol: "openai", Config: raw(map[string]any{"baseUrl": server.URL})})
			if stage == "after-commit" {
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				data, readErr := io.ReadAll(resp.Body)
				if !errors.Is(readErr, errGatewayNoProgress) || !bytes.HasPrefix(data, []byte("data: result")) {
					t.Fatalf("committed read %v", readErr)
				}
			} else if err == nil || !strings.Contains(err.Error(), "time") {
				t.Fatalf("unexpected timeout %v", err)
			}
			want := int32(1)
			if stage == "headers" {
				want = 2
			}
			if ctx.Err() != nil || requests.Load() != want || retries.Load() != want-1 {
				t.Fatalf("requests=%d retries=%d context=%v", requests.Load(), retries.Load(), ctx.Err())
			}
		})
	}
}

func TestGatewayStreamCommitFramingAndReplay(t *testing.T) {
	for _, prefix := range []string{": keep-alive\n\n", "event: ping\r\ndata: {}\r\n\r\n", "data: {\"type\":\"ping\"}\n\n"} {
		if _, err := commitStream(io.NopCloser(strings.NewReader(prefix + "event: error\ndata: failed\n\n"))); err == nil {
			t.Fatal("heartbeat masked upstream error")
		}
		if _, err := commitStream(io.NopCloser(strings.NewReader(prefix))); err == nil {
			t.Fatal("heartbeat committed an empty stream")
		}
	}
	for _, first := range []string{
		"data: first\n\n", "data: first\r\n\r\n",
		"data: " + strings.Repeat("x", 4096-6) + "\n\n",
		"data: " + strings.Repeat("x", (64<<10)-8) + "\n\n",
	} {
		reader := bufio.NewReader(strings.NewReader(first + "data: second\n\n"))
		prefix, err := readStreamCommit(reader)
		if err != nil || string(prefix) != first {
			t.Fatalf("first length=%d prefix length=%d err=%v", len(first), len(prefix), err)
		}
		replayed, err := io.ReadAll(io.MultiReader(bytes.NewReader(prefix), reader))
		if err != nil || string(replayed) != first+"data: second\n\n" {
			t.Fatalf("lost prefetched stream data: %v", err)
		}
	}
	for _, invalid := range []string{"data: partial\n", "data: " + strings.Repeat("x", 64<<10) + "\n\n"} {
		if _, err := readStreamCommit(bufio.NewReader(strings.NewReader(invalid))); err == nil {
			t.Fatalf("accepted incomplete/oversized event (%d bytes)", len(invalid))
		}
	}
}

// The upstream waits for the downstream to receive its first event. This proves
// token delivery while the connection is open, without depending on sleep timing.
func TestGatewayHTTPStreamFlushesBeforeUpstreamFinishes(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\r\n\r\ndata: prefetched\r\n\r\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, "data: last\r\n\r\n")
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	space, spaceErr := NewStore(d).CreateSpace(context.Background(), "tenant", Space{Name: "Gateway", WorkspaceKind: "local"})
	if spaceErr != nil {
		t.Fatal(spaceErr)
	}
	store := NewStore(d)
	u, err := store.CreateUpstream(context.Background(), "tenant", Upstream{Name: "stream", Config: raw(map[string]any{"baseUrl": upstream.URL})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateRoute(context.Background(), "tenant", ModelRoute{Name: "route", Model: "m", UpstreamID: u.ID}); err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store, service: NewService(store)}
	defer h.service.gateway.providerHTTPClient().CloseIdleConnections()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(httpx.WithPrincipal(r.Context(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: space.ID, APIKeyScopes: `["gateway"]`}))
		h.gateway("chat", "chat")(w, r)
	}))
	defer proxy.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Post(proxy.URL, "application/json", strings.NewReader(`{"model":"m","stream":true,"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected response: %v", resp)
	}
	reader := bufio.NewReader(resp.Body)
	for _, want := range []string{"data: first\r\n", "\r\n", "data: prefetched\r\n", "\r\n"} {
		line, err := reader.ReadString('\n')
		if err != nil || line != want {
			t.Fatalf("got %q want %q err=%v", line, want, err)
		}
	}
	release <- struct{}{}
	rest, err := io.ReadAll(reader)
	if err != nil || string(rest) != "data: last\r\n\r\n" {
		t.Fatalf("tail=%q err=%v", rest, err)
	}
}

type gatewayCountingWriter struct{ size int64 }

func (w *gatewayCountingWriter) Header() http.Header { return make(http.Header) }
func (w *gatewayCountingWriter) WriteHeader(int)     {}
func (w *gatewayCountingWriter) Write(p []byte) (int, error) {
	w.size += int64(len(p))
	return len(p), nil
}
func (w *gatewayCountingWriter) Flush() {}

func TestGatewayStreamHasNoLifetimeResponseLimit(t *testing.T) {
	const size = maxProviderResponse + 4096
	writer := &gatewayCountingWriter{}
	reader := io.LimitReader(&gatewayRepeatingReader{}, size)
	if err := copyProviderResponse(writer, &ProviderResponse{Status: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(reader), Stream: true, Operation: "chat"}); err != nil {
		t.Fatal(err)
	}
	if writer.size != size {
		t.Fatalf("stream truncated to %d bytes", writer.size)
	}
}

type gatewayRepeatingReader struct{}

func (*gatewayRepeatingReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestGatewayPayloadPreservesNumbersAndNormalizesProtocols(t *testing.T) {
	original := []byte(`{"model":"alias","stream":true,"messages":[{"role":"user","content":"hi"}],"metadata":{"id":9007199254740993},"max_completion_tokens":9007199254740993,"odd\u0000key":"value"}`)
	for _, options := range []json.RawMessage{nil, raw(map[string]any{"temperature": 0.25, "maxTokens": 99})} {
		payload, streaming, err := prepareGatewayPayload(context.Background(), "openai", "chat", ModelRoute{Model: "real", Options: options}, original)
		if err != nil || !streaming || !json.Valid(payload) {
			t.Fatalf("stream=%v err=%v payload=%s", streaming, err, payload)
		}
		var body map[string]json.RawMessage
		_ = json.Unmarshal(payload, &body)
		if string(body["model"]) != `"real"` || string(body["max_completion_tokens"]) != "9007199254740993" || !bytes.Contains(body["metadata"], []byte("9007199254740993")) || string(body["odd\x00key"]) != `"value"` {
			t.Fatalf("corrupted payload: %s", payload)
		}
		if options != nil && (string(body["temperature"]) != "0.25" || body["max_tokens"] != nil) {
			t.Fatalf("route defaults replaced explicit limits: %s", payload)
		}
	}
	if !bytes.Contains(original, []byte(`"model":"alias"`)) {
		t.Fatal("mutated input")
	}
	// The new bridge owns conversion, including its larger default token limit.
	payload, _, err := prepareGatewayPayload(withContextCache(context.Background(), "tenant", "session"), "anthropic", "chat", ModelRoute{Model: "real"}, []byte(`{"messages":[{"role":"system","content":"rules"},{"role":"user","content":"hi"}]}`))
	if err != nil || !bytes.Contains(payload, []byte(`"cache_control"`)) || !bytes.Contains(payload, []byte(`"max_tokens":4096`)) {
		t.Fatalf("cache/bridge lost: %s %v", payload, err)
	}
	for _, invalid := range []string{"null", "[]", "{} {}", "{", "1"} {
		for _, protocol := range []string{"openai", "anthropic"} {
			if _, _, err := prepareGatewayPayload(context.Background(), protocol, "chat", ModelRoute{Model: "m"}, []byte(invalid)); err == nil {
				t.Fatalf("accepted %s", invalid)
			}
		}
	}
}

type gatewayRoundTripFunc func(*http.Request) (*http.Response, error)

func (f gatewayRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGatewayTransportRetryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	called := make(chan struct{})
	gateway := &Gateway{store: NewStore(testDeps(t)), providerClient: &http.Client{Transport: gatewayRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(called)
		return nil, errors.New("dial failed")
	})}}
	done := make(chan error, 1)
	go func() {
		_, err := gateway.doCandidate(ctx, "tenant", "chat", []byte(`{}`), ModelRoute{Model: "m"}, Upstream{Config: raw(map[string]any{"baseUrl": "https://example.test"})})
		done <- err
	}()
	<-called
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
			t.Fatalf("calls=%d err=%v", calls.Load(), err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not interrupt retry")
	}
}

func TestGatewayFailedResponseDoesNotWaitForBody(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.(http.Flusher).Flush()
		<-r.Context().Done() // Never produce a body or finish independently.
	}))
	defer bad.Close()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	u, err := store.CreateUpstream(context.Background(), "tenant", Upstream{Name: "bad", Config: raw(map[string]any{"baseUrl": bad.URL})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateRoute(context.Background(), "tenant", ModelRoute{Name: "route", Model: "m", UpstreamID: u.ID}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	gateway := NewGateway(store)
	defer gateway.providerHTTPClient().CloseIdleConnections()
	_, err = gateway.Do(ctx, "tenant", "chat", "chat", "m", []byte(`{}`))
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("blocked reading error body: %v", err)
	}
}

func TestGatewayCandidateQueriesIsolationAndUpdates(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	seedTenant(t, d, "other")
	store := NewStore(d)
	ctx := context.Background()
	for i := 0; i < 32; i++ {
		u, err := store.CreateUpstream(ctx, "tenant", Upstream{Name: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.CreateRoute(ctx, "tenant", ModelRoute{Name: fmt.Sprint(i), Model: "m", UpstreamID: u.ID, Priority: 100 + i}); err != nil {
			t.Fatal(err)
		}
	}
	foreign, err := store.CreateUpstream(ctx, "other", Upstream{Name: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	// Even a malformed route pointing across tenants must not leak credentials.
	if _, err = store.CreateRoute(ctx, "tenant", ModelRoute{Name: "foreign", Model: "m", UpstreamID: foreign.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross tenant route accepted: %v", err)
	}
	var queries atomic.Int32
	if err = d.Gorm.Callback().Query().After("gorm:query").Register("gateway_count_queries", func(*gorm.DB) { queries.Add(1) }); err != nil {
		t.Fatal(err)
	}
	if err = d.Gorm.Callback().Row().After("gorm:row").Register("gateway_count_rows", func(*gorm.DB) { queries.Add(1) }); err != nil {
		t.Fatal(err)
	}
	candidates, err := store.ResolveCandidates(ctx, "tenant", "chat", "m")
	if err != nil || len(candidates) != 32 || queries.Load() != 2 {
		t.Fatalf("candidates=%d queries=%d err=%v", len(candidates), queries.Load(), err)
	}
	for i, candidate := range candidates {
		if candidate.Route.Priority != 100+i || candidate.Upstream.Name != fmt.Sprint(i) {
			t.Fatalf("unexpected ordering %+v", candidate)
		}
	}
	if _, err = d.DB.Exec(`UPDATE model_upstreams SET status='disabled' WHERE id=?`, candidates[0].Upstream.ID); err != nil {
		t.Fatal(err)
	}
	queries.Store(0)
	candidates, err = store.ResolveCandidates(ctx, "tenant", "chat", "m")
	if err != nil || len(candidates) != 31 || candidates[0].Route.Priority != 101 || queries.Load() != 2 {
		t.Fatalf("stale candidates=%d queries=%d err=%v", len(candidates), queries.Load(), err)
	}
	if _, err = store.ResolveCandidates(ctx, "other", "chat", "m"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("tenant isolation failed: %v", err)
	}
	if _, err = d.DB.Exec(`UPDATE model_routes SET upstream_id=? WHERE id=?`, foreign.ID, candidates[0].Route.ID); err != nil {
		t.Fatal(err)
	}
	candidates, err = store.ResolveCandidates(ctx, "tenant", "chat", "m")
	if err != nil || len(candidates) != 30 {
		t.Fatalf("malformed cross-tenant reference: candidates=%d err=%v", len(candidates), err)
	}
}

type gatewayErrorReader struct{}

func (gatewayErrorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestGatewayHTTPResponseReadFailures(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			d := testDeps(t)
			seedTenant(t, d, "tenant")
			space, spaceErr := NewStore(d).CreateSpace(context.Background(), "tenant", Space{Name: "Gateway", WorkspaceKind: "local"})
			if spaceErr != nil {
				t.Fatal(spaceErr)
			}
			store := NewStore(d)
			u, err := store.CreateUpstream(context.Background(), "tenant", Upstream{Name: "broken", Config: raw(map[string]any{"baseUrl": "https://example.test"})})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.CreateRoute(context.Background(), "tenant", ModelRoute{Name: "route", Model: "m", UpstreamID: u.ID}); err != nil {
				t.Fatal(err)
			}
			h := &handler{deps: d, store: store, service: NewService(store)}
			var calls atomic.Int32
			h.service.gateway.providerClient = &http.Client{Transport: gatewayRoundTripFunc(func(*http.Request) (*http.Response, error) {
				calls.Add(1)
				contentType, prefix := "application/json", `{"partial":`
				if stream {
					contentType, prefix = "text/event-stream", "data: first\n\n"
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(io.MultiReader(strings.NewReader(prefix), gatewayErrorReader{}))}, nil
			})}
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r = r.WithContext(httpx.WithPrincipal(r.Context(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: space.ID, APIKeyScopes: `["gateway"]`}))
				h.gateway("chat", "chat")(w, r)
			}))
			defer proxy.Close()
			client := &http.Client{Timeout: 3 * time.Second}
			resp, err := client.Post(proxy.URL, "application/json", strings.NewReader(fmt.Sprintf(`{"model":"m","stream":%t}`, stream)))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, readErr := io.ReadAll(resp.Body)
			if stream {
				if resp.StatusCode != 200 || string(body) != "data: first\n\n" || readErr == nil {
					t.Fatalf("partial stream looked successful: status=%d body=%q err=%v", resp.StatusCode, body, readErr)
				}
			} else if resp.StatusCode != 502 || readErr != nil {
				t.Fatalf("failed non-stream read: status=%d err=%v", resp.StatusCode, readErr)
			}
			if calls.Load() != 1 {
				t.Fatalf("retried after commit: calls=%d", calls.Load())
			}
		})
	}
}

func TestGatewayLargeCatalogAndSharedUpstreams(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	for i := 0; i < 501; i++ {
		u, err := store.CreateUpstream(ctx, "tenant", Upstream{Name: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.CreateRoute(ctx, "tenant", ModelRoute{Name: fmt.Sprint(i), Model: "m", UpstreamID: u.ID}); err != nil {
			t.Fatal(err)
		}
	}
	candidates, err := store.ResolveCandidates(ctx, "tenant", "chat", "m")
	if err != nil || len(candidates) != 501 {
		t.Fatalf("large catalog: candidates=%d err=%v", len(candidates), err)
	}
	if _, err = store.CreateRoute(ctx, "tenant", ModelRoute{Name: "shared", Model: "m", UpstreamID: candidates[0].Upstream.ID}); err != nil {
		t.Fatal(err)
	}
	candidates, err = store.ResolveCandidates(ctx, "tenant", "chat", "m")
	if err != nil || len(candidates) != 502 {
		t.Fatalf("shared upstream route lost: candidates=%d err=%v", len(candidates), err)
	}
}

func TestGatewayTranslatedReaderHasNoLifetimeLimit(t *testing.T) {
	event := "data: " + strings.Repeat("x", 4096) + "\n\n"
	// Reuse a fixed event without constructing a >64 MiB input string.
	r := gwNewSSEReader(io.LimitReader(&gatewayEventRepeater{event: []byte(event)}, maxProviderResponse+int64(len(event))))
	var total int64
	for total <= maxProviderResponse {
		ev, err := r.Next()
		if err != nil || len(ev.Data) != 4096 {
			t.Fatalf("at %d bytes: event=%+v err=%v", total, ev, err)
		}
		total += int64(len(event))
	}
}

type gatewayEventRepeater struct {
	event  []byte
	offset int
}

func (r *gatewayEventRepeater) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = r.event[r.offset]
		r.offset = (r.offset + 1) % len(r.event)
	}
	return len(p), nil
}
