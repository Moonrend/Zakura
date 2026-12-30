package migrations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	platformdb "github.com/Moonrend/Zakura/apps/server/internal/platform/db"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
)

func TestMigration0050ReconcilesRecoveryCodesIntoTable(t *testing.T) {
	ctx := context.Background()
	conn, err := platformdb.Open(ctx, "file:"+filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.DB.Close()
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("initial Apply: %v", err)
	}
	if _, err := conn.DB.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 50`); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.DB.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	hashes := func(prefix string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s%02d", prefix, i)
		}
		return out
	}
	addUser := func(id string, jsonHashes []string, pending bool) {
		raw, _ := json.Marshal(jsonHashes)
		if jsonHashes == nil {
			raw = []byte("[]")
		}
		var secret any
		if pending {
			secret = "pending-secret"
		}
		exec(`INSERT INTO users(id,email,recovery_codes_json,totp_pending_secret,created_at,updated_at) VALUES(?,?,?,?,'2026-01-01','2026-01-01')`, id, id+"@example.com", string(raw), secret)
	}
	addCodes := func(user string, codes []string, used map[string]bool) {
		for _, c := range codes {
			var usedAt any
			if used[c] {
				usedAt = "2026-01-02"
			}
			exec(`INSERT INTO user_recovery_codes(id,user_id,code_hash,used_at,created_at) VALUES(?,?,?,?,'2026-01-01')`, user+"-"+c, user, c, usedAt)
		}
	}

	// Go user who used 3 codes through the JSON copy.
	partial := hashes("p", 10)
	addUser("partial", partial[3:], true)
	addCodes("partial", partial, nil)
	// Go user who used every code through the JSON copy.
	exhausted := hashes("e", 10)
	addUser("exhausted", nil, false)
	addCodes("exhausted", exhausted, nil)
	// Legacy Node user: 8 codes in the table only, one already used.
	legacy := hashes("l", 8)
	addUser("legacy", nil, false)
	addCodes("legacy", legacy, map[string]bool{legacy[0]: true})
	// Go user whose table insert failed after rotation.
	lost := hashes("x", 10)
	addUser("lost", lost, false)

	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("Apply 0050: %v", err)
	}
	unused := func(user string) map[string]bool {
		t.Helper()
		rows, err := conn.DB.QueryContext(ctx, `SELECT code_hash FROM user_recovery_codes WHERE user_id=? AND used_at IS NULL`, user)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var h string
			if err := rows.Scan(&h); err != nil {
				t.Fatal(err)
			}
			out[h] = true
		}
		return out
	}
	expect := func(user string, want []string) {
		t.Helper()
		got := unused(user)
		if len(got) != len(want) {
			t.Fatalf("%s: unused=%v want %v", user, got, want)
		}
		for _, h := range want {
			if !got[h] {
				t.Fatalf("%s: %s should remain usable (unused=%v)", user, h, got)
			}
		}
	}
	expect("partial", partial[3:])
	expect("exhausted", nil)
	expect("legacy", legacy[1:])
	expect("lost", lost)

	var leftover int
	if err := conn.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE recovery_codes_json <> '[]' OR totp_pending_secret IS NOT NULL`).Scan(&leftover); err != nil || leftover != 0 {
		t.Fatalf("users still carry JSON codes or pending secrets: %d err=%v", leftover, err)
	}
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	expect("legacy", legacy[1:])
}

func TestMigration0051AddsTOTPLastStepIdempotently(t *testing.T) {
	ctx := context.Background()
	conn, err := platformdb.Open(ctx, "file:"+filepath.Join(t.TempDir(), "totp-step.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.DB.Close()
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("initial Apply: %v", err)
	}
	if _, err := conn.DB.ExecContext(ctx, `INSERT INTO users(id,email,created_at,updated_at) VALUES('u1','u1@example.com','2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.DB.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 51`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("re-Apply 0051 with the column present: %v", err)
	}
	var step int64
	if err := conn.DB.QueryRowContext(ctx, `SELECT totp_last_step FROM users WHERE id='u1'`).Scan(&step); err != nil || step != 0 {
		t.Fatalf("existing row totp_last_step=%d err=%v, want 0", step, err)
	}
}

func TestMigrations0053And0054PermissionColumnsIdempotent(t *testing.T) {
	ctx := context.Background()
	conn, err := platformdb.Open(ctx, "file:"+filepath.Join(t.TempDir(), "perms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.DB.Close()
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("initial Apply: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO tenants(id,slug,name,created_at,updated_at) VALUES('t1','t1','T','2026-01-01','2026-01-01')`,
		`INSERT INTO users(id,email,created_at,updated_at) VALUES('u1','u1@example.com','2026-01-01','2026-01-01')`,
		`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('m1','t1','u1','member','active','2026-01-01','2026-01-01')`,
		`INSERT INTO spaces(id,tenant_id,name,slug,created_at,updated_at) VALUES('s1','t1','S','s1','2026-01-01','2026-01-01')`,
		`INSERT INTO agents(id,tenant_id,space_id,name,slug,description,config_json,created_at,updated_at) VALUES('a1','t1','s1','A','a1','','{}','2026-01-01','2026-01-01')`,
		`DELETE FROM schema_migrations WHERE version IN (53, 54)`,
	} {
		if _, err := conn.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
		t.Fatalf("re-Apply 0053 with the columns present: %v", err)
	}
	var defaults, overrides string
	if err := conn.DB.QueryRowContext(ctx, `SELECT t.member_permissions_json,m.permission_overrides_json FROM tenants t JOIN tenant_memberships m ON m.tenant_id=t.id WHERE m.id='m1'`).Scan(&defaults, &overrides); err != nil || defaults != "{}" || overrides != "{}" {
		t.Fatalf("existing rows: defaults=%q overrides=%q err=%v", defaults, overrides, err)
	}
	var agentDefaults, agentOverrides string
	if err := conn.DB.QueryRowContext(ctx, `SELECT t.agent_permissions_json,a.permission_overrides_json FROM tenants t JOIN agents a ON a.tenant_id=t.id WHERE a.id='a1'`).Scan(&agentDefaults, &agentOverrides); err != nil || agentDefaults != "{}" || agentOverrides != "{}" {
		t.Fatalf("0054 existing rows: %q %q %v", agentDefaults, agentOverrides, err)
	}
	if _, err := conn.DB.ExecContext(ctx, `SELECT permission_agent_id FROM api_keys`); err != nil {
		t.Fatalf("api_keys.permission_agent_id missing: %v", err)
	}
}
