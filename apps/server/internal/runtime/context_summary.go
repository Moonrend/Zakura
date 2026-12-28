// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// A speculative summary belongs to one append-only turn. Only the chat loop
// can publish a checkpoint, after checking how much new history has arrived.
type pendingSummary struct {
	through int
	prefix  string
	cancel  context.CancelFunc
	done    chan struct{}
	result  summaryResponse
}

// Persist the calibration with the same projection used to replay the run.
// Regeneration, a new checkpoint or a model switch invalidates the sample.
type contextSample struct {
	Model, Prefix                            string
	Window, Count, Estimate, Actual, RetryAt int
}

func contextPrefix(messages []chatMessage) string {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	for _, m := range messages {
		// Image paths are part of the frozen projection. Avoid encoding large
		// inline attachments again just to identify this conversation branch.
		m.InlineImages = nil
		_ = encoder.Encode(m)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func previousSample(events []histEvent, messages []chatMessage, model string, window int) contextSample {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.Type != "context.messages" || ev.Payload["sample"] == nil {
			continue
		}
		var sample contextSample
		if json.Unmarshal(raw(ev.Payload["sample"]), &sample) == nil && sample.Model == model && sample.Window == window && sample.Count > 0 && sample.Count <= len(messages) && contextPrefix(messages[:sample.Count]) == sample.Prefix {
			return sample
		}
		break
	}
	return contextSample{}
}

type summaryResponse struct {
	model, text string
	usage       *modelUsage
	err         error
}

func (b *contextBudget) discardSummary() {
	if b.Held != nil {
		b.Held.cancel()
		b.Held = nil
	}
}

func (b contextBudget) summaryLimit() int {
	limit := 4096
	if b.Target > 0 {
		limit = min(limit, max(512, b.Target/5))
	}
	if b.Output > 0 {
		limit = min(limit, b.Output)
	}
	return limit
}

func (s *Service) prepareSummary(ctx context.Context, tenant string, b *contextBudget, messages []chatMessage, payload map[string]any, used, start int) {
	if b.Held != nil || b.Trigger == 0 || used >= b.Trigger || used < b.Trigger-min(60000, (b.Trigger-start)/2) {
		return
	}
	// Snapshot the slice and top-level payload. Rendered messages are immutable.
	snapshot := append([]chatMessage(nil), messages...)
	request := clonePayload(payload)
	policy := *b
	worker, cancel := context.WithCancel(ctx)
	held := &pendingSummary{through: len(messages), prefix: contextPrefix(snapshot), cancel: cancel, done: make(chan struct{})}
	b.Held = held
	go func() {
		defer close(held.done)
		defer cancel()
		held.result = s.writeSummary(worker, tenant, policy, request, snapshot, len(snapshot), false)
	}()
}

func (s *Service) writeSummary(ctx context.Context, tenant string, policy contextBudget, payload map[string]any, messages []chatMessage, split int, overflow bool) summaryResponse {
	model, _ := payload["model"].(string)
	limit := policy.summaryLimit()
	window := policy.Window
	separate := false
	if selector := policy.SummaryModel; selector != "" && selector != model {
		if other, err := s.contextPolicy(ctx, tenant, selector); err == nil {
			model, window, separate = selector, other.Window, true
			limit = min(limit, other.Output)
			// A summary must never change the ongoing chat's provider affinity.
			ctx = context.WithValue(ctx, contextCacheKey{}, (*contextCache)(nil))
		}
	}
	result := summaryResponse{model: model}
	// Use the original prefix for cache hits. A different deployment only gets
	// the transcript it must summarize, without tools or model-specific options.
	if !separate && !overflow && (window == 0 || estimatePayloadTokens(payload)+limit+256 < window) {
		request := clonePayload(payload)
		request["stream"], request["max_tokens"] = false, limit
		delete(request, "stream_options")
		wire, _ := payload["messages"].([]map[string]any)
		request["messages"] = append(wire[:len(wire):len(wire)], map[string]any{"role": "user", "content": continuationSummaryPrompt + fmt.Sprintf("\n%d messages at the end will also be retained. Avoid duplicating raw tool results.", len(messages)-split)})
		result.text, result.usage, result.err = s.contextSummaryResult(ctx, tenant, model, raw(request))
		if !contextOverflow(result.err) {
			return result
		}
	}
	fragments := append([]chatMessage(nil), messages[:split]...)
	for i := range fragments {
		fragments[i].InlineImages = nil
	}
	input, _ := json.Marshal(fragments)
	// A long-context chat can use a much smaller summary model. Budget the
	// planned binary splits and merges separately from unexpected overflows.
	budget := 12
	if available := window - limit - 256; available > 0 {
		leaves := 1
		for tokens := estimateTextTokens(string(input)); tokens > available && leaves < 256; tokens = (tokens + 1) / 2 {
			leaves *= 2
		}
		budget += 2 * (leaves - 1)
	}
	attempt := summaryAttempt{remaining: budget, output: limit, window: window}
	result.text, result.err = s.summarizeFragment(ctx, tenant, model, string(input), 0, &attempt)
	result.usage = addContextUsage(result.usage, attempt.usage)
	return result
}

// Alma's re-arm margin prevents an ineffective compaction from running on
// each small tool result. A real provider overflow can still recover at once.
func nextCompactAt(window, used int) int {
	growth := max(1, min(50000, window/10))
	return used + growth
}
