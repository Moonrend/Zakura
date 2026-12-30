package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/config"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	_ "github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// The identity route /api/agents/{id}/permissions must win over the runtime
// /api mount in the composed router.
func TestRouterServesAgentPermissions(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	db, e := sql.Open("sqlite3", "file:"+t.Name()+"?mode=memory&cache=shared")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrations.Apply(context.Background(), db, "sqlite", appdeps.IdentityRebind); e != nil {
		t.Fatal(e)
	}
	gdb, e := gorm.Open(sqlite.New(sqlite.Config{Conn: db}), &gorm.Config{NamingStrategy: schema.NamingStrategy{NoLowerCase: true}})
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &appdeps.Dependencies{Context: ctx, DB: db, Gorm: gdb, Dialect: "sqlite", Rebind: appdeps.IdentityRebind, Clock: time.Now, NewID: func() string { return "id-" + time.Now().Format("150405.000000000") }, Secret: bytes.Repeat([]byte("k"), 32), PublicURL: "http://local.test"}
	now := time.Now().Format(time.RFC3339Nano)
	for _, q := range []string{
		`INSERT INTO tenants(id,slug,name,created_at,updated_at) VALUES('t','t','T','` + now + `','` + now + `')`,
		`INSERT INTO spaces(id,tenant_id,name,slug,created_at,updated_at) VALUES('s','t','S','s','` + now + `','` + now + `')`,
		`INSERT INTO agents(id,tenant_id,space_id,name,slug,description,config_json,created_at,updated_at) VALUES('a','t','s','A','a','','{}','` + now + `','` + now + `')`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	token := "zk_router_agent"
	sum := sha256.Sum256([]byte(token))
	if _, e = db.Exec(`INSERT INTO api_keys(id,tenant_id,agent_id,space_id,name,key_prefix,key_hash,created_at) VALUES('k','t','a','s','k','zk_router',?,?)`, hex.EncodeToString(sum[:]), now); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(Router(config.Config{WebURL: "http://local.test"}, d, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/agents/a/permissions", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, e := server.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	var out struct {
		Permissions map[string]bool   `json:"permissions"`
		Overrides   map[string]string `json:"overrides"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != 200 || out.Permissions["apikeys.manage"] || !out.Permissions["agents.manage"] || out.Overrides == nil {
		t.Fatalf("GET /api/agents/a/permissions: %d %+v", res.StatusCode, out)
	}
}
