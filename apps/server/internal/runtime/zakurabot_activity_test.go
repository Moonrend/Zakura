package runtime

import (
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"testing"
)

func TestZakuraBotParallelActivity(t *testing.T) {
	tracker := botActivityTracker{}
	for i, step := range []struct{ kind, payload, want string }{
		{"tool_call_start", `{"toolCallId":"a","name":"web_search"}`, "searching"},
		{"tool_call_start", `{"toolCallId":"b","name":"re_fs_write"}`, "writing"},
		{"tool_call_result", `{"toolCallId":"b"}`, "searching"},
		{"tool_call_result", `{"toolCallId":"b"}`, "searching"},
		{"tool_call_result", `{"toolCallId":"a"}`, ""},
	} {
		tracker.apply(models.CloudAgentEvent{Seq: int32(i + 1), Type: step.kind, PayloadJSON: step.payload})
		got := ""
		if n := len(tracker.calls); n > 0 {
			got = tracker.calls[n-1].mood
		}
		if got != step.want {
			t.Fatalf("step %d: got %q, want %q", i, got, step.want)
		}
	}
}
