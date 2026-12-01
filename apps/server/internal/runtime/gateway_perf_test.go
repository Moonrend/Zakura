// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkGatewayFirstEvent(b *testing.B) {
	event := "data: " + strings.Repeat("x", 32<<10) + "\n\n"
	b.ReportAllocs()
	b.SetBytes(int64(len(event)))
	for b.Loop() {
		if _, err := commitStream(io.NopCloser(strings.NewReader(event))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGatewayStreamingDeltas(b *testing.B) {
	event := gwSSEEvent{Data: `{"choices":[{"delta":{"content":"sixteen bytes..."}}]}`}
	b.ReportAllocs()
	for b.Loop() {
		decoder := gwStreamDecoder{}
		for range 2048 {
			if _, err := decoder.consume("openai", event); err != nil {
				b.Fatal(err)
			}
		}
		if len(decoder.final().Text) != 2048*16 {
			b.Fatal("lost stream content")
		}
	}
}

func BenchmarkGatewayCandidatePayload(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "{}")
	}))
	defer upstream.Close()
	gateway := NewGateway(NewStore(testDepsTB(b)))
	defer gateway.providerHTTPClient().CloseIdleConnections()
	config := Upstream{Protocol: "openai", Config: raw(map[string]any{"baseUrl": upstream.URL})}
	route := ModelRoute{Model: "actual-model"}
	payload := []byte(`{"model":"alias","messages":[{"role":"user","content":"` + strings.Repeat("hello ", 10000) + `"}],"metadata":{"id":9007199254740993}}`)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		resp, err := gateway.doCandidate(context.Background(), "tenant", "chat", payload, route, config)
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func BenchmarkGatewayResolveCandidates(b *testing.B) {
	for _, count := range []int{1, 32, 128} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			deps := testDepsTB(b)
			seedTenant(b, deps, "tenant")
			store := NewStore(deps)
			for i := 0; i < count; i++ {
				up, err := store.CreateUpstream(context.Background(), "tenant", Upstream{Name: fmt.Sprint(i)})
				if err != nil {
					b.Fatal(err)
				}
				_, err = store.CreateRoute(context.Background(), "tenant", ModelRoute{Name: fmt.Sprint(i), Model: "m", UpstreamID: up.ID, IsDefault: true})
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				candidates, err := store.ResolveCandidates(context.Background(), "tenant", "chat", "m")
				if err != nil || len(candidates) != count {
					b.Fatalf("candidates=%d err=%v", len(candidates), err)
				}
			}
		})
	}
}
