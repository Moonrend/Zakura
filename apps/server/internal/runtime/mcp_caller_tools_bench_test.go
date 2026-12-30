// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestMCPCallerToolsListCost measures tools/list through the ACP gateway:
// wall time and ORM statements per request. Run with -v to see the numbers.
func TestMCPCallerToolsListCost(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	_, auth := acpMCPDescriptor(t, rt)
	var statements atomic.Int64
	count := func(*gorm.DB) { statements.Add(1) }
	cb := h.deps.Gorm.Callback()
	_ = cb.Query().After("gorm:query").Register("count:query", count)
	_ = cb.Row().After("gorm:row").Register("count:row", count)
	_ = cb.Raw().After("gorm:raw").Register("count:raw", count)
	_ = cb.Update().After("gorm:update").Register("count:update", count)
	w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", "")
	session := w.Header().Get("Mcp-Session-Id")
	if w, _ := acpMCPInvoke(t, h, rt, auth, session, "tools/list", ""); w.Code != 200 {
		t.Fatalf("tools/list %d %s", w.Code, w.Body.String())
	}
	const n = 200
	durations := make([]time.Duration, 0, n)
	statements.Store(0)
	for i := 0; i < n; i++ {
		started := time.Now()
		w, _ := acpMCPInvoke(t, h, rt, auth, session, "tools/list", "")
		durations = append(durations, time.Since(started))
		if w.Code != 200 {
			t.Fatalf("tools/list %d", w.Code)
		}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	t.Logf("tools/list via ACP gateway: p50=%v p90=%v ORM statements/request=%.1f", durations[n/2], durations[n*9/10], float64(statements.Load())/n)
}
