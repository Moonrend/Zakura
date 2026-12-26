// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"
)

// Only fixed phase/RPC names and timings. Never record arguments, HOME,
// credentials, prompts, session tokens, or adapter output.
type acpTimingKey struct{}
type acpTimings struct {
	mu      sync.Mutex
	elapsed map[string]time.Duration
	counts  map[string]int
}

func traceACP(ctx context.Context, operation string) (context.Context, func()) {
	if parent, _ := ctx.Value(acpTimingKey{}).(*acpTimings); os.Getenv("ZAKURA_ACP_TIMINGS") != "1" || parent != nil {
		return ctx, func() {}
	}
	start := time.Now()
	tr := &acpTimings{elapsed: map[string]time.Duration{}, counts: map[string]int{}}
	return context.WithValue(ctx, acpTimingKey{}, tr), func() {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		slog.Info("ACP timing", "operation", operation, "total", time.Since(start), "phases", tr.elapsed, "counts", tr.counts)
	}
}
func acpPhase(ctx context.Context, name string) func() {
	tr, _ := ctx.Value(acpTimingKey{}).(*acpTimings)
	if tr == nil {
		return func() {}
	}
	start := time.Now()
	return func() {
		tr.record(name, time.Since(start))
	}
}

func (tr *acpTimings) record(name string, elapsed time.Duration) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.elapsed[name] += elapsed
	tr.counts[name]++
}
