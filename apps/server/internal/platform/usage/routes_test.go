package usage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	platformdb "github.com/Moonrend/Zakura/apps/server/internal/platform/db"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
)

func TestTenantUsageNeedsUsageView(t *testing.T) {
	c, err := platformdb.Open(context.Background(), "file:"+filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DB.Close() })
	if err := migrations.Apply(context.Background(), c.DB, c.Dialect, c.Rebind); err != nil {
		t.Fatal(err)
	}
	gdb, err := c.Gorm()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	s := &store{d: &appdeps.Dependencies{DB: c.DB, Gorm: gdb, Dialect: c.Dialect, Rebind: c.Rebind, Clock: func() time.Time { return now }}}
	call := func(p httpx.Principal) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/usage/users", nil).WithContext(httpx.WithPrincipal(context.Background(), p))
		s.tenantUsage(w, r)
		return w
	}
	member := httpx.Principal{TenantID: "t1", UserID: "u1", Role: "member", Permissions: perm.CatalogDefaults()}
	w := call(member)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != http.StatusForbidden || out["code"] != "permission_denied" || out["permission"] != perm.UsageView {
		t.Fatalf("default member reached team usage: %d %s", w.Code, w.Body.String())
	}
	member.Permissions = perm.Effective("member", false, `{"usage.view":true}`, "")
	if w := call(member); w.Code != http.StatusOK {
		t.Fatalf("member granted usage.view: %d %s", w.Code, w.Body.String())
	}
	if w := call(httpx.Principal{TenantID: "t1", UserID: "o", Role: "owner"}); w.Code != http.StatusOK {
		t.Fatalf("owner: %d %s", w.Code, w.Body.String())
	}
}
