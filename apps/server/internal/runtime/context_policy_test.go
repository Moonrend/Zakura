// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestContextCatalogLastSegmentAndDeploymentLimits(t *testing.T) {
	s, _, _ := loopHarness(t, func(http.ResponseWriter, *http.Request) {})
	ctx := context.Background()
	db := s.store.deps.Gorm
	const name = "proxy/codex/gpt-6-luna"
	if err := db.Table("model_routes").Where("tenant_id=?", "tenant").Update("model", name).Error; err != nil {
		t.Fatal(err)
	}
	policy, err := s.contextPolicy(ctx, "tenant", name)
	if err != nil || policy.Window != 0 || policy.Trigger != 0 {
		t.Fatalf("unknown window %+v %v", policy, err)
	}
	for _, source := range []string{"models.dev", "llm-metadata"} {
		if err := db.Exec(`INSERT INTO model_catalog_entries(id,tenant_id,source,provider_id,provider_name,model_id,name,meta_json,created_at,updated_at) VALUES(?,'tenant',?,'openai','OpenAI','gpt-6-luna','Luna',?,'now','now')`, source, source, `{"contextLimit":1050000,"raw":{"limit":{"input":922000,"context":1050000,"output":128000}},"outputLimit":128000}`).Error; err != nil {
			t.Fatal(err)
		}
	}
	policy, err = s.contextPolicy(ctx, "tenant", name)
	if err != nil || policy.Window != 922000 || policy.Trigger != 783700 {
		t.Fatalf("catalog fallback %+v %v", policy, err)
	}
	if err := db.Table("model_routes").Where("tenant_id=?", "tenant").Update("options_json", `{"limit":{"context":272000,"input":260000,"output":12000}}`).Error; err != nil {
		t.Fatal(err)
	}
	policy, err = s.contextPolicy(ctx, "tenant", name)
	if err != nil || policy.Window != 260000 || policy.Output != 12000 || policy.Trigger != 221000 {
		t.Fatalf("local limits %+v %v", policy, err)
	}
	if compactThreshold(32000) != 16000 || compactThreshold(16000) != 13600 || nextCompactAt(922000, 400000) != 450000 {
		t.Fatal("reserve or rearm mismatch")
	}
}

func TestContextUnknownOnlyRecoversAfterOverflow(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "overflow"}[overflow], func(t *testing.T) {
			var answers, summaries atomic.Int32
			s, agent, session := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["stream"] == false {
					summaries.Add(1)
				} else if answers.Add(1) == 1 && overflow {
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":{"message":"maximum context length exceeded"}}`)
					return
				}
				_, _ = io.WriteString(w, textCompletion("ok"))
			})
			ctx := context.Background()
			if _, err := s.store.AppendEvent(ctx, "tenant", agent.ID, session.ID, "user_message", nil, map[string]any{"content": strings.Repeat("x", 90000)}); err != nil {
				t.Fatal(err)
			}
			run, _, err := s.StartTurn(ctx, "tenant", agent.ID, session.ID, "now", nil, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			waitForAgentRun(t, s.store, agent.ID, session.ID, run.ID)
			want := int32(0)
			if overflow {
				want = 1
			}
			if summaries.Load() != want || answers.Load() != want+1 {
				t.Fatalf("overflow=%t summaries=%d answers=%d", overflow, summaries.Load(), answers.Load())
			}
		})
	}
}

func TestContextMeasuredGrowthAndFailedSummaryAcrossTurns(t *testing.T) {
	var summaries atomic.Int32
	s, agent, session := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == false {
			summaries.Add(1)
			_, _ = io.WriteString(w, textCompletion(""))
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17000,"completion_tokens":1}}`)
	})
	ctx := context.Background()
	if err := s.store.deps.Gorm.Table("model_routes").Where("tenant_id=?", "tenant").Update("options_json", `{"contextLimit":32000}`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.updateAgentConfig(ctx, "tenant", agent.ID, nil, func(config map[string]any) error {
		config["cloud"] = map[string]any{"autoTitle": false, "autoMemory": false}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i, input := range []string{strings.Repeat("a", 24000), "continue", "again"} {
		run, _, err := s.StartTurn(ctx, "tenant", agent.ID, session.ID, input, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		waitForAgentRun(t, s.store, agent.ID, session.ID, run.ID)
		if summaries.Load() != int32(min(i, 1)) {
			t.Fatalf("turn %d: %d summaries", i+1, summaries.Load())
		}
	}
}

func TestContextBackgroundSummaryAndRouteFallback(t *testing.T) {
	var calls atomic.Int32
	s, a, sess := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		n := calls.Add(1)
		if n == 1 && (body["model"] != "compact" || body["tools"] != nil || gwInt(body["max_tokens"]) > 900) {
			t.Errorf("bad dedicated model or options")
		}
		if n == 2 && body["model"] != "m" {
			t.Errorf("stale route did not fall back")
		}
		_, _ = io.WriteString(w, textCompletion("Goal: test background summary"))
	})
	ctx := context.Background()
	routes, _ := s.store.ListRoutes(ctx, "tenant", "chat")
	route, err := s.store.CreateRoute(ctx, "tenant", ModelRoute{Name: "summary", Capability: "chat", UpstreamID: routes[0].UpstreamID, Model: "compact", Options: json.RawMessage(`{"outputLimit":900}`)})
	if err != nil {
		t.Fatal(err)
	}
	b := contextBudget{Window: 64000, Trigger: 48000, Target: 36000, Output: 4096, SummaryModel: route.ID}
	ctx = withContextCache(ctx, "tenant", sess.ID)
	rememberContextRoute(ctx, routes[0].ID)
	defer b.discardSummary()
	messages := []chatMessage{{Role: "user", Content: strings.Repeat("old ", 22000)}, {Role: "user", UserMessageID: "u", Content: "preserve"}}
	payload := map[string]any{"model": "m", "messages": renderMessages("stable", messages, nil, "openai"), "tools": []any{"chat only"}}
	s.prepareSummary(ctx, "tenant", &b, messages, payload, 12000, 10000)
	if b.Held != nil {
		t.Fatal("prepared too early")
	}
	s.prepareSummary(ctx, "tenant", &b, messages, payload, 30000, 10000)
	if b.Held == nil {
		t.Fatal("missing speculative summary")
	}
	<-b.Held.done
	if ctx.Value(contextCacheKey{}).(*contextCache).route != routes[0].ID {
		t.Fatal("summary changed the chat route")
	}
	if b.Held.result.err != nil {
		t.Fatal(b.Held.result.err)
	}
	run, err := s.store.StartRunWith(ctx, "tenant", a.ID, sess.ID, runStartSpec{MessageID: "u", Content: "preserve"})
	if err != nil {
		t.Fatal(err)
	}
	messages = append(messages, chatMessage{Role: "assistant", Content: "after snapshot"})
	payload["messages"] = renderMessages("stable", messages, nil, "openai")
	out, report, err := s.compactWorkingContext(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: sess.ID, MessageID: "u"}, run.ID, run.ID, messages, payload, b, "auto", true, 0)
	if err != nil || !report.Compacted || calls.Load() != 1 || out[len(out)-1].Content != "after snapshot" {
		t.Fatalf("reuse %+v %v", report, err)
	}
	b.SummaryModel = "deleted-route"
	result := s.writeSummary(ctx, "tenant", b, payload, messages, 1, false)
	if result.err != nil || result.model != "m" || calls.Load() != 2 {
		t.Fatalf("fallback %+v", result)
	}
}

func TestContextSmallerSummaryWindowBudgetsMerges(t *testing.T) {
	var calls atomic.Int32
	s, _, _ := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if estimatePayloadTokens(body)+gwInt(body["max_tokens"]) > 8000 {
			t.Error("summary exceeds its own window")
		}
		_, _ = io.WriteString(w, textCompletion("summary"))
	})
	ctx := context.Background()
	routes, _ := s.store.ListRoutes(ctx, "tenant", "chat")
	_, err := s.store.CreateRoute(ctx, "tenant", ModelRoute{Name: "tiny", Model: "tiny", UpstreamID: routes[0].UpstreamID, Options: raw(map[string]any{"contextLimit": 8000})})
	if err != nil {
		t.Fatal(err)
	}
	messages := []chatMessage{{Role: "user", Content: strings.Repeat("a", 144000)}}
	result := s.writeSummary(ctx, "tenant", contextBudget{Window: 128000, SummaryModel: "tiny"}, map[string]any{"model": "m"}, messages, 1, false)
	if result.err != nil || result.text != "summary" || calls.Load() != 15 {
		t.Fatalf("calls %d result %+v", calls.Load(), result)
	}
}

func TestContextToolCleanupRetainsLatestThreeAndOriginal(t *testing.T) {
	big := strings.Repeat("abc", 4000) + "/workspace/.zakura/outputs/read-1234.txt" + strings.Repeat("tail", 1500)
	var messages []chatMessage
	for _, id := range []string{"a", "b", "c", "d"} {
		messages = append(messages, chatMessage{Role: "assistant", ToolCalls: []modelToolCall{{ID: id}}}, chatMessage{Role: "tool", ToolCallID: id, Content: big})
	}
	out, n := trimToolHistory(messages)
	if n != 1 || len(out) != len(messages) || messages[1].Content != big || len(out[1].Content) > 1024 || !strings.Contains(out[1].Content, "read-1234.txt") {
		t.Fatal("tool preview lost its file or changed original")
	}
	for i := 1; i < len(out); i += 2 {
		if out[i-1].ToolCalls[0].ID != out[i].ToolCallID || i > 1 && out[i].Content != big {
			t.Fatal("recent result or tool pairing changed")
		}
	}
}

func TestContextSampleRejectsEditedBranches(t *testing.T) {
	messages := []chatMessage{{Role: "user", Content: "question"}}
	sample := contextSample{Model: "m", Count: 1, Window: 32000, Prefix: contextPrefix(messages), Actual: 15500, Estimate: 18500, RetryAt: 18500}
	events := []histEvent{{Type: "context.messages", Payload: map[string]any{"sample": sample}}}
	if previousSample(events, messages, "m", 32000) != sample || previousSample(events, messages, "other", 32000).Actual != 0 {
		t.Fatal("calibration model mismatch")
	}
	messages[0].Content = "edited"
	if previousSample(events, messages, "m", 32000).Actual != 0 {
		t.Fatal("calibration leaked to edited branch")
	}
}
