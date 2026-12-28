package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/pgtest"
)

func TestAdminRunnerPresenceBeforePagination(t *testing.T) {
	checkRunnerPagination(t, infraTestRoutes(t))
}

func TestPostgresAdminRunnerPresenceBeforePagination(t *testing.T) {
	checkRunnerPagination(t, infraTestRoutesWithDB(t, pgtest.FreshURL(t, "", "runner_admin")))
}

func checkRunnerPagination(t *testing.T, a *routes) {
	if _, err := a.d.DB.Exec(`INSERT INTO tenants(id,slug,name,created_at,updated_at) VALUES('tenant','tenant','Tenant','now','now')`); err != nil {
		t.Fatal(err)
	}
	for id, status := range map[string]string{"old": "online", "live": "offline", "maintenance": "draining"} {
		if err := a.d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,connection_generation,last_seen_at,created_at,updated_at) VALUES(?,'tenant',?,?,'server',?,'/data',2,'2026-01-01','now','now')`, id, id, id, status).Error; err != nil {
			t.Fatal(err)
		}
	}
	a.d.LiveRunners = func() []appdeps.RunnerPresence {
		return []appdeps.RunnerPresence{
			{ID: "old", Generation: 1, LastSeenAt: "2026-12-01"},
			{ID: "live", Generation: 2, LastSeenAt: "2026-10-01"},
			{ID: "maintenance", Generation: 2, LastSeenAt: "2026-09-01"},
		}
	}
	list := func(query string, total int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/admin/runners?pageSize=1&"+query, nil)
		w := httptest.NewRecorder()
		a.runners(w, r)
		data := infraDecode(t, w)
		rows := data["items"].([]any)
		if len(rows) != 1 || data["total"] != float64(total) {
			t.Fatal(data)
		}
		return rows[0].(map[string]any)
	}
	if row := list("sort=lastSeenAt", 3); row["id"] != "live" || row["lastSeenAt"] != "2026-10-01" {
		t.Fatal(row)
	}
	if row := list("status=offline", 1); row["id"] != "old" || row["lastSeenAt"] != "2026-01-01" {
		t.Fatal(row)
	}
	if row := list("status=online", 1); row["id"] != "live" {
		t.Fatal(row)
	}
	if row := list("status=draining", 1); row["id"] != "maintenance" {
		t.Fatal(row)
	}
	stats := func() float64 {
		w := httptest.NewRecorder()
		a.stats(w, httptest.NewRequest(http.MethodGet, "/api/admin/stats", nil))
		return infraDecode(t, w)["runners"].(map[string]any)["online"].(float64)
	}
	if stats() != 1 {
		t.Fatal("wrong live count")
	}
	a.d.LiveRunners = nil
	if stats() != 0 {
		t.Fatal("stale online checkpoint counted after restart")
	}
	if row := list("status=offline", 2); row["status"] != "offline" {
		t.Fatal(row)
	}
}
