package runtime

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Stream only coarse activity for the viewer's own Bot conversations. A short
// stream lifetime refreshes authorization and roster membership on reconnect.
func (h *handler) streamBotInboxActivity(w http.ResponseWriter, r *http.Request) {
	_, bindings, err := h.zakuraRoster(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	viewer := h.zakuraActor(r)
	spaceFilter := strings.TrimSpace(r.URL.Query().Get("spaceId"))
	groups, _ := h.store.ListBotGroups(r.Context(), viewer.TenantID, spaceFilter)
	authorizedGroups := make([]string, 0, len(groups))
	for _, g := range groups {
		if httpx.AuthorizeResource(r.Context(), h.deps, viewer, g.SpaceID, "") == nil {
			authorizedGroups = append(authorizedGroups, g.ID)
		}
	}
	keys := make([]string, 0, len(bindings))
	for agent, binding := range bindings {
		keys = append(keys, "zakurabot:"+viewer.TenantID+":"+viewer.UserID+":"+binding+":"+agent)
	}
	zakuraNoStore(w)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no")
	db := h.deps.Gorm.WithContext(r.Context())
	trackers := map[string]*botActivityTracker{}
	var prev map[string]string
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for {
		moods := map[string]string{}
		var runs []struct {
			AgentID     string `gorm:"column:agent_id"`
			SessionID   string `gorm:"column:session_id"`
			ActiveRunID string `gorm:"column:active_run_id"`
		}
		if len(keys) > 0 {
			err = db.Table("agent_channel_threads t").Select("s.agent_id,t.session_id,s.active_run_id").Joins("JOIN cloud_agent_sessions s ON s.id=t.session_id AND s.tenant_id=t.tenant_id").Where("t.tenant_id=? AND t.external_thread_key IN ? AND s.active_run_id IS NOT NULL", viewer.TenantID, keys).Scan(&runs).Error
			if err != nil {
				return
			}
		}
		for _, run := range runs {
			tracker := trackers[run.AgentID]
			if tracker == nil || tracker.run != run.ActiveRunID {
				tracker = &botActivityTracker{run: run.ActiveRunID}
				trackers[run.AgentID] = tracker
			}
			var events []models.CloudAgentEvent
			if db.Select("seq,type,payload_json").Where("session_id=? AND run_id=? AND seq>? AND type IN ?", run.SessionID, run.ActiveRunID, tracker.seq, []string{"tool_call_start", "tool_call_result"}).Order("seq ASC").Find(&events).Error != nil {
				return
			}
			for _, ev := range events {
				tracker.apply(ev)
			}
			moods[run.AgentID] = "thinking"
			if n := len(tracker.calls); n > 0 {
				moods[run.AgentID] = tracker.calls[n-1].mood
			}
		}
		for _, gid := range authorizedGroups {
			if active := groupCoordinator.listActive(gid); len(active) > 0 {
				m := active[0].Mood
				if m == "" {
					m = "thinking"
				}
				moods[gid] = m
			}
		}
		if prev == nil || !maps.Equal(prev, moods) {
			if json.NewEncoder(w).Encode(moods) != nil || http.NewResponseController(w).Flush() != nil {
				return
			}
			prev = moods
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
		}
	}
}
