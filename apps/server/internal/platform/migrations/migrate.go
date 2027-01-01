package migrations

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
)

//go:embed sql/0001_platform.sql
var platformSQL string

//go:embed sql/0002_runtime.sql
var runtimeSQL string

//go:embed sql/0003_compatibility.sql
var compatibilitySQL string

//go:embed sql/0004_space_mcp.sql
var spaceMCPSQL string

//go:embed sql/0005_computers.sql
var computersSQL string

//go:embed sql/0006_computer_roots.sql
var computerRootsSQL string

//go:embed sql/0007_computer_tokens.sql
var computerTokensSQL string

//go:embed sql/0008_computer_manifest.sql
var computerManifestSQL string

//go:embed sql/0009_space_server_computers.sql
var spaceServerComputersSQL string

//go:embed sql/0010_computer_cleanup.sql
var computerCleanupSQL string

//go:embed sql/0010_computer_cleanup.postgres.sql
var computerCleanupPostgresSQL string

//go:embed sql/0011_workspace_recovery.sql
var workspaceRecoverySQL string

//go:embed sql/0012_space_skills.sql
var spaceSkillsSQL string

//go:embed sql/0013_runtime_connection_tickets.sql
var runtimeConnectionTicketsSQL string

//go:embed sql/0014_space_integrations.sql
var spaceIntegrationsSQL string

//go:embed sql/0016_acp_device_auth.sql
var acpDeviceAuthSQL string

//go:embed sql/0017_owner_cleanup.sql
var ownerCleanupSQL string

//go:embed sql/0018_acp_auth_recovery.sql
var acpAuthRecoverySQL string

//go:embed sql/0019_tool_approvals.sql
var toolApprovalsSQL string

//go:embed sql/0020_workspace_create_operations.sql
var workspaceCreateOperationsSQL string

//go:embed sql/0021_workspace_connections.sql
var workspaceConnectionsSQL string

//go:embed sql/0022_computer_terminal_connections.sql
var computerTerminalConnectionsSQL string

//go:embed sql/0023_gateway_conversations.sql
var gatewayConversationsSQL string

//go:embed sql/0024_automation_approvals.sql
var automationApprovalsSQL string

//go:embed sql/0025_context_history_indexes.sql
var contextHistoryIndexesSQL string

//go:embed sql/0026_workspace_storage.sql
var workspaceStorageSQL string

//go:embed sql/0027_node_installations.sql
var nodeInstallationsSQL string

//go:embed sql/0028_workspace_auth_targets.sql
var workspaceAuthTargetsSQL string

//go:embed sql/0029_workspace_node_removal.sql
var workspaceNodeRemovalSQL string

//go:embed sql/0030_connector_oauth_states.sql
var connectorOAuthStatesSQL string

//go:embed sql/0031_node_container_inventory.sql
var nodeContainerInventorySQL string

// postgres replaces sql on PostgreSQL when the dialects need different
// statements rather than the textual type substitutions of postgresSchema.
//
//go:embed sql/0032_history_search.postgres.sql
var historySearchPostgresSQL string

//go:embed sql/0034_retire_embedded_runner.sql
var retireEmbeddedRunnerSQL string

//go:embed sql/0037_workspace_shared_leases.sql
var workspaceSharedLeasesSQL string

//go:embed sql/0038_unified_scoped_plugins.sql
var unifiedScopedPluginsSQL string

//go:embed sql/0039_security_hardening.sql
var securityHardeningSQL string

//go:embed sql/0039_security_hardening.postgres.sql
var securityHardeningPostgresSQL string

//go:embed sql/0040_decentralized_bot_groups.sql
var decentralizedBotGroupsSQL string

//go:embed sql/0040_decentralized_bot_groups.postgres.sql
var decentralizedBotGroupsPostgresSQL string

//go:embed sql/0041_group_room_continuity.sql
var groupRoomContinuitySQL string

//go:embed sql/0041_group_room_continuity.postgres.sql
var groupRoomContinuityPostgresSQL string

//go:embed sql/0042_peer_bot_messaging.postgres.sql
var peerBotMessagingPostgresSQL string

//go:embed sql/0043_bot_work.sql
var botWorkSQL string

//go:embed sql/0044_acp_tasks.sql
var acpTasksSQL string

//go:embed sql/0055_direct_computer_access.sql
var directComputerAccessSQL string

//go:embed sql/0056_runner_auto_update.sql
var runnerAutoUpdateSQL string

type migration struct {
	version             int
	name, sql, postgres string
}

var ordered = []migration{
	{1, "platform", platformSQL, ""},
	{2, "runtime", runtimeSQL, ""},
	{3, "compatibility", compatibilitySQL, ""},
	{4, "space_mcp", spaceMCPSQL, ""},
	{5, "computers", computersSQL, ""},
	{6, "computer_roots", computerRootsSQL, ""},
	{7, "computer_tokens", computerTokensSQL, ""},
	{8, "computer_manifest", computerManifestSQL, ""},
	{9, "space_server_computers", spaceServerComputersSQL, ""},
	{10, "computer_cleanup", computerCleanupSQL, computerCleanupPostgresSQL},
	{11, "workspace_recovery", workspaceRecoverySQL, ""},
	{12, "space_skills", spaceSkillsSQL, ""},
	{13, "runtime_connection_tickets", runtimeConnectionTicketsSQL, ""},
	{14, "space_integrations", spaceIntegrationsSQL, ""},
	{15, "channel_reply_routing", "", ""},
	{16, "acp_device_auth", acpDeviceAuthSQL, ""},
	{17, "owner_cleanup", ownerCleanupSQL, ""},
	{18, "acp_auth_recovery", acpAuthRecoverySQL, ""},
	{19, "tool_approvals", toolApprovalsSQL, ""},
	{20, "workspace_create_operations", workspaceCreateOperationsSQL, ""},
	{21, "workspace_connections", workspaceConnectionsSQL, ""},
	{22, "computer_terminal_connections", computerTerminalConnectionsSQL, ""},
	{23, "gateway_conversations", gatewayConversationsSQL, ""},
	{24, "automation_approvals", automationApprovalsSQL, "ALTER TABLE agent_schedules ADD COLUMN bypass_tool_approval BOOLEAN NOT NULL DEFAULT FALSE;"},
	{25, "context_history_indexes", contextHistoryIndexesSQL, ""},
	{26, "workspace_storage", workspaceStorageSQL, ""},
	{27, "node_installations", nodeInstallationsSQL, ""},
	{28, "workspace_auth_targets", workspaceAuthTargetsSQL, ""},
	{29, "workspace_node_removal", workspaceNodeRemovalSQL, ""},
	{30, "connector_oauth_states", connectorOAuthStatesSQL, ""},
	{31, "node_container_inventory", nodeContainerInventorySQL, ""},
	{32, "history_search", "", historySearchPostgresSQL},
	{33, "gateway_response_turns", "ALTER TABLE gateway_response_links ADD COLUMN turn_json TEXT;", ""},
	{34, "retire_embedded_runner", retireEmbeddedRunnerSQL, ""},
	{35, "bot_file_contents", `CREATE TABLE zakurabot_file_contents (file_id TEXT PRIMARY KEY REFERENCES zakurabot_files(id) ON DELETE CASCADE, data BLOB NOT NULL); UPDATE cloud_agent_sessions SET kind='system' WHERE kind='chat' AND id IN (SELECT session_id FROM agent_channel_threads WHERE external_thread_key LIKE 'zakurabot:%');`, ""},
	{36, "space_skills_enabled", "ALTER TABLE space_skills ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;", "ALTER TABLE space_skills ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT TRUE;"},
	{37, "workspace_shared_leases", workspaceSharedLeasesSQL, ""},
	{38, "unified_scoped_plugins", unifiedScopedPluginsSQL, ""},
	{39, "security_hardening", securityHardeningSQL, securityHardeningPostgresSQL},
	{40, "decentralized_bot_groups", decentralizedBotGroupsSQL, decentralizedBotGroupsPostgresSQL},
	{41, "group_room_continuity", groupRoomContinuitySQL, groupRoomContinuityPostgresSQL},
	{42, "peer_bot_messaging", "", peerBotMessagingPostgresSQL},
	{43, "bot_work", botWorkSQL, ""},
	{44, "acp_tasks", acpTasksSQL, ""},
	{45, "runner_connection_generation", "ALTER TABLE runtime_nodes ADD COLUMN connection_generation BIGINT NOT NULL DEFAULT 0;", ""},
	{46, "runner_device_identity", `ALTER TABLE runtime_nodes ADD COLUMN install_nonce TEXT NOT NULL DEFAULT '';
-- statement-breakpoint
ALTER TABLE runtime_nodes ADD COLUMN install_expires BIGINT NOT NULL DEFAULT 0;
-- statement-breakpoint
ALTER TABLE runtime_nodes ADD COLUMN device_certificate TEXT NOT NULL DEFAULT '';`, ""},
	{47, "acp_active_homes", `CREATE TABLE acp_active_homes (
 scope_hash TEXT PRIMARY KEY,
 directory_id TEXT NOT NULL,
 credential_digest TEXT NOT NULL,
 expires_at BIGINT NOT NULL,
 signature TEXT NOT NULL
 );
-- statement-breakpoint
ALTER TABLE acp_device_auth_attempts ADD COLUMN isolated_save INTEGER NOT NULL DEFAULT 0;`, ""},
	{48, "acp_account_labels", `ALTER TABLE acp_active_homes ADD COLUMN account_label TEXT NOT NULL DEFAULT '';`, ""},
	{49, "space_model_defaults", `CREATE INDEX IF NOT EXISTS model_catalog_by_model ON model_catalog_entries(tenant_id, model_id)`, ""},
	{50, "recovery_codes_single_store", "", ""},
	{51, "totp_replay_guard", "ALTER TABLE users ADD COLUMN totp_last_step BIGINT NOT NULL DEFAULT 0;", ""},
	// Last good upstream tools/list per MCP instance (runtime/mcp_tools_cache.go).
	// Rows written earlier into store_catalog_entries are dropped: they are a
	// cache and were keyed by plain credential hashes.
	{52, "mcp_tool_list_cache", `CREATE TABLE IF NOT EXISTS mcp_tool_list_cache (
 tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 instance_id TEXT NOT NULL REFERENCES component_instances(id) ON DELETE CASCADE,
 cache_key TEXT NOT NULL,
 tools_json TEXT NOT NULL,
 ttl_ms BIGINT NOT NULL DEFAULT 0,
 fetched_at TEXT NOT NULL,
 PRIMARY KEY (tenant_id, instance_id)
 );
-- statement-breakpoint
DELETE FROM store_catalog_entries WHERE kind = 'mcp_tools_cache';`, ""},
	// Tenant permissions (internal/platform/perm): member defaults live on the
	// tenant and per-member overrides on the membership, so the session lookup
	// that already joins both loads them with no extra query. Statements are
	// built in Apply so a re-run skips columns that already exist.
	{53, "tenant_permissions", "", ""},
	// Agent permission group: team Agent defaults, per-Agent overrides, and the
	// Agent whose group an API key acts in (kept when an Agent key mints a key).
	{54, "agent_permissions", "", ""},
	{55, "direct_computer_access", directComputerAccessSQL, ""},
	{56, "runner_auto_update", runnerAutoUpdateSQL, ""},
}

// columnMigrations add TEXT columns whose statements are built in Apply, so a
// re-run skips columns that already exist.
var columnMigrations = map[string][]columnSpec{
	"tenant_permissions": {
		{"tenants", "member_permissions_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"tenant_memberships", "permission_overrides_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
	},
	"agent_permissions": {
		{"tenants", "agent_permissions_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"agents", "permission_overrides_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"api_keys", "permission_agent_id", "TEXT", "TEXT"},
	},
}

func Apply(ctx context.Context, db *sql.DB, dialect string, rebind func(string) string) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	// A database created by the TypeScript/Drizzle backend already contains
	// most table names, but a small number of columns have different names or
	// representations. Add the compatibility columns before CREATE TABLE IF NOT
	// EXISTS and index statements run, then repeat after the native schema has
	// been created for a brand-new database.
	if err := ensureAdditiveCompatibility(ctx, db, dialect, rebind); err != nil {
		return err
	}
	for _, m := range ordered {
		var count int
		if err := db.QueryRowContext(ctx, rebind(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`), m.version).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			continue
		}
		if m.name == "channel_reply_routing" {
			if err := migrateChannelRouting(ctx, db, dialect, rebind, m); err != nil {
				return err
			}
			continue
		}
		if m.name == "group_room_continuity" {
			if err := migrateGroupRoomContinuity(ctx, db, dialect, rebind, m); err != nil {
				return err
			}
			continue
		}
		if m.name == "retire_embedded_runner" {
			// Only databases upgraded from the legacy backend bind components directly to nodes.
			hasBinding, err := columnExists(ctx, db, dialect, rebind, "component_instances", "runtime_node_id")
			if err != nil {
				return err
			}
			if hasBinding {
				m.sql = strings.Replace(m.sql, "/* legacy component bindings */", `AND NOT EXISTS (SELECT 1 FROM component_instances c WHERE c.runtime_node_id=n.id)`, 1)
			}
		}
		if columns, ok := columnMigrations[m.name]; ok {
			var statements []string
			for _, column := range columns {
				exists, err := columnExists(ctx, db, dialect, rebind, column.table, column.name)
				if err != nil {
					return err
				}
				if !exists {
					definition := column.sqlite
					if dialect == "postgres" {
						definition = column.postgres
					}
					statements = append(statements, "ALTER TABLE "+column.table+" ADD COLUMN "+column.name+" "+definition+";")
				}
			}
			m.sql, m.postgres = strings.Join(statements, "\n-- statement-breakpoint\n"), ""
		}
		if m.name == "totp_replay_guard" {
			exists, err := columnExists(ctx, db, dialect, rebind, "users", "totp_last_step")
			if err != nil {
				return err
			}
			if exists {
				m.sql = ""
			}
		}
		if err := appdeps.InTx(ctx, db, func(tx *sql.Tx) error {
			migrationSQL := m.sql
			if dialect == "postgres" {
				if m.postgres != "" {
					migrationSQL = m.postgres
				}
				migrationSQL = postgresSchema(migrationSQL)
			}
			for _, statement := range strings.Split(migrationSQL, "-- statement-breakpoint") {
				statement = strings.TrimSpace(statement)
				if statement == "" {
					continue
				}
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return fmt.Errorf("migration %04d %s: %w", m.version, m.name, err)
				}
			}
			if m.name == "space_model_defaults" {
				if err := migrateSpaceModels(ctx, tx, rebind); err != nil {
					return err
				}
			}
			if m.name == "recovery_codes_single_store" {
				if err := migrateRecoveryCodes(ctx, tx, rebind); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, rebind(`INSERT INTO schema_migrations(version,name,applied_at) VALUES(?,?,?)`), m.version, m.name, time.Now().UTC().Format(time.RFC3339Nano))
			return err
		}); err != nil {
			return err
		}
	}
	return ensureAdditiveCompatibility(ctx, db, dialect, rebind)
}

type columnSpec struct{ table, name, sqlite, postgres string }

func ensureAdditiveCompatibility(ctx context.Context, db *sql.DB, dialect string, rebind func(string) string) error {
	if dialect == "postgres" {
		ensurePostgresTrigram(ctx, db)
	}
	specs := []columnSpec{
		{"platform_meta", "singleton", "INTEGER", "INTEGER"}, {"platform_meta", "settings_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"users", "status", "TEXT NOT NULL DEFAULT 'active'", "TEXT NOT NULL DEFAULT 'active'"}, {"users", "avatar_mime", "TEXT", "TEXT"}, {"users", "avatar_data", "BLOB", "BYTEA"}, {"users", "email_version", "INTEGER NOT NULL DEFAULT 1", "INTEGER NOT NULL DEFAULT 1"}, {"users", "totp_secret", "TEXT", "TEXT"}, {"users", "totp_pending_secret", "TEXT", "TEXT"}, {"users", "recovery_codes_json", "TEXT NOT NULL DEFAULT '[]'", "TEXT NOT NULL DEFAULT '[]'"}, {"users", "mfa_enabled", "INTEGER NOT NULL DEFAULT 0", "BOOLEAN NOT NULL DEFAULT FALSE"}, {"users", "email_mfa_enabled_at", "TIMESTAMP", "TIMESTAMPTZ"}, {"users", "suspended_reason", "TEXT", "TEXT"}, {"users", "suspended_by_user_id", "TEXT", "TEXT"},
		{"tenants", "status", "TEXT NOT NULL DEFAULT 'active'", "TEXT NOT NULL DEFAULT 'active'"}, {"tenants", "mfa_policy", "TEXT NOT NULL DEFAULT 'optional'", "TEXT NOT NULL DEFAULT 'optional'"}, {"tenants", "audit_retention_days", "INTEGER NOT NULL DEFAULT 365", "INTEGER NOT NULL DEFAULT 365"}, {"tenants", "settings_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"tenants", "suspended_reason", "TEXT", "TEXT"}, {"tenants", "suspended_by_user_id", "TEXT", "TEXT"},
		{"user_sessions", "token_hash", "TEXT", "TEXT"}, {"user_sessions", "last_seen_at", "TEXT", "TEXT"},
		{"agents", "avatar_color", "TEXT", "TEXT"}, {"agents", "avatar_shape", "TEXT", "TEXT"}, {"agents", "avatar_url", "TEXT", "TEXT"},
		{"oauth_clients", "updated_at", "TEXT", "TEXT"}, {"oauth_refresh_tokens", "family_id", "TEXT", "TEXT"}, {"oauth_refresh_tokens", "agent_id", "TEXT", "TEXT"}, {"oauth_refresh_tokens", "resource", "TEXT", "TEXT"}, {"oauth_refresh_tokens", "consumed_at", "TEXT", "TEXT"}, {"oauth_refresh_tokens", "replaced_by", "TEXT", "TEXT"},
		{"tenant_sso_configs", "config_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"tenant_sso_configs", "secret_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"api_keys", "user_id", "TEXT", "TEXT"}, {"api_keys", "revoked_at", "TEXT", "TEXT"},
		{"memory_providers", "secret_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"memory_providers", "enabled", "INTEGER NOT NULL DEFAULT 1", "BOOLEAN NOT NULL DEFAULT TRUE"},
		{"component_instances", "agent_id", "TEXT", "TEXT"}, {"component_instances", "component_type", "TEXT NOT NULL DEFAULT 'mcp'", "TEXT NOT NULL DEFAULT 'mcp'"}, {"component_instances", "component_ref", "TEXT NOT NULL DEFAULT ''", "TEXT NOT NULL DEFAULT ''"}, {"component_instances", "config_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"component_instances", "secret_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"integration_components", "manifest_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"mcp_policies", "agent_id", "TEXT", "TEXT"}, {"mcp_policies", "space_id", "TEXT", "TEXT"}, {"mcp_policies", "name", "TEXT NOT NULL DEFAULT 'Default'", "TEXT NOT NULL DEFAULT 'Default'"}, {"mcp_policies", "policy_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"},
		{"provider_catalog", "kind", "TEXT NOT NULL DEFAULT ''", "TEXT NOT NULL DEFAULT ''"}, {"provider_catalog", "manifest_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"provider_catalog", "enabled", "INTEGER NOT NULL DEFAULT 1", "BOOLEAN NOT NULL DEFAULT TRUE"},
		{"tenant_domains", "verification_token", "TEXT", "TEXT"}, {"tenant_invites", "invited_by", "TEXT", "TEXT"},
		{"user_usage_events", "detail_json", "TEXT NOT NULL DEFAULT '{}'", "TEXT NOT NULL DEFAULT '{}'"}, {"user_usage_events", "occurred_at", "TEXT", "TIMESTAMPTZ"}, {"user_usage_events", "units", "INTEGER NOT NULL DEFAULT 1", "INTEGER NOT NULL DEFAULT 1"},
		{"user_usage_events", "actor_kind", "TEXT NOT NULL DEFAULT 'user'", "TEXT NOT NULL DEFAULT 'user'"}, {"user_usage_events", "action", "TEXT NOT NULL DEFAULT 'tool_called'", "TEXT NOT NULL DEFAULT 'tool_called'"}, {"user_usage_events", "status", "TEXT NOT NULL DEFAULT 'ok'", "TEXT NOT NULL DEFAULT 'ok'"}, {"user_usage_events", "duration_ms", "INTEGER NOT NULL DEFAULT 0", "INTEGER NOT NULL DEFAULT 0"}, {"user_usage_events", "agent_id", "TEXT", "TEXT"}, {"user_usage_events", "session_id", "TEXT", "TEXT"}, {"user_usage_events", "resource_kind", "TEXT", "TEXT"}, {"user_usage_events", "resource_id", "TEXT", "TEXT"}, {"user_usage_events", "summary", "TEXT NOT NULL DEFAULT ''", "TEXT NOT NULL DEFAULT ''"}, {"user_usage_events", "created_at", "TEXT", "TIMESTAMPTZ"},
	}
	for _, spec := range specs {
		tablePresent, err := tableExists(ctx, db, dialect, rebind, spec.table)
		if err != nil {
			return err
		}
		if !tablePresent {
			continue
		}
		exists, err := columnExists(ctx, db, dialect, rebind, spec.table, spec.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		definition := spec.sqlite
		if dialect == "postgres" {
			definition = spec.postgres
		}
		if _, err = db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, spec.table, spec.name, definition)); err != nil {
			return fmt.Errorf("add compatibility column %s.%s: %w", spec.table, spec.name, err)
		}
	}
	if legacyComponents, _ := columnExists(ctx, db, dialect, rebind, "component_instances", "provider_id"); legacyComponents {
		if dialect == "postgres" {
			for _, column := range []string{"provider_id", "slug", "config_enc"} {
				if _, err := db.ExecContext(ctx, `ALTER TABLE component_instances ALTER COLUMN `+column+` DROP NOT NULL`); err != nil {
					return fmt.Errorf("relax legacy component_instances.%s: %w", column, err)
				}
			}
		} else if err := relaxSQLiteLegacyComponents(ctx, db); err != nil {
			return err
		}
	}
	statements := []string{}
	if ok, _ := tableExists(ctx, db, dialect, rebind, "platform_meta"); ok {
		statements = append(statements, `UPDATE platform_meta SET singleton=1 WHERE singleton IS NULL`, `CREATE UNIQUE INDEX IF NOT EXISTS platform_meta_singleton_idx ON platform_meta(singleton)`)
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "component_instances", "provider_id"); ok {
		statements = append(statements, `UPDATE component_instances SET component_ref=provider_id WHERE component_ref='' AND provider_id IS NOT NULL`)
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "integration_components", "config_json"); ok {
		statements = append(statements, `UPDATE integration_components SET manifest_json=config_json WHERE manifest_json='{}' AND config_json IS NOT NULL`)
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "provider_catalog", "category"); ok {
		statements = append(statements, `UPDATE provider_catalog SET kind=category WHERE kind='' AND category IS NOT NULL`)
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "tenant_domains", "txt_token"); ok {
		statements = append(statements, `UPDATE tenant_domains SET verification_token=txt_token WHERE verification_token IS NULL`)
		if dialect == "postgres" {
			// The pinned Drizzle schema called this column txt_token and made it
			// mandatory. Native Go writes verification_token; retain the legacy
			// value for reads while allowing new rows to use the canonical column.
			statements = append(statements, `ALTER TABLE tenant_domains ALTER COLUMN txt_token DROP NOT NULL`)
		}
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "tenant_invites", "invited_by_user_id"); ok {
		statements = append(statements, `UPDATE tenant_invites SET invited_by=invited_by_user_id WHERE invited_by IS NULL`)
	}
	if ok, _ := columnExists(ctx, db, dialect, rebind, "user_usage_events", "created_at"); ok {
		if dialect == "postgres" {
			// A fresh native schema stores occurred_at as portable TEXT, while
			// the additive compatibility column is TIMESTAMPTZ. A pinned
			// Drizzle schema can have both as TIMESTAMPTZ. Cast to the actual
			// target type because PostgreSQL does not implicitly coerce these
			// types during UPDATE assignment.
			occurredType, err := postgresColumnType(ctx, db, rebind, "user_usage_events", "occurred_at")
			if err != nil {
				return err
			}
			createdType, err := postgresColumnType(ctx, db, rebind, "user_usage_events", "created_at")
			if err != nil {
				return err
			}
			toOccurred := "created_at"
			if occurredType == "text" {
				toOccurred = "CAST(created_at AS TEXT)"
			} else if strings.Contains(occurredType, "timestamp") {
				toOccurred = "CAST(created_at AS TIMESTAMPTZ)"
			}
			toCreated := "occurred_at"
			if createdType == "text" {
				toCreated = "CAST(occurred_at AS TEXT)"
			} else if strings.Contains(createdType, "timestamp") {
				toCreated = "CAST(occurred_at AS TIMESTAMPTZ)"
			}
			statements = append(statements,
				`UPDATE user_usage_events SET occurred_at=`+toOccurred+` WHERE occurred_at IS NULL`,
				`UPDATE user_usage_events SET created_at=`+toCreated+` WHERE created_at IS NULL`,
			)
		} else {
			statements = append(statements, `UPDATE user_usage_events SET occurred_at=created_at WHERE occurred_at IS NULL`, `UPDATE user_usage_events SET created_at=occurred_at WHERE created_at IS NULL`)
		}
	}
	if ok, _ := tableExists(ctx, db, dialect, rebind, "user_sessions"); ok {
		statements = append(statements, `CREATE UNIQUE INDEX IF NOT EXISTS user_sessions_token_hash_idx ON user_sessions(token_hash)`)
	}
	if ok, _ := tableExists(ctx, db, dialect, rebind, "users"); ok {
		statements = append(statements, `UPDATE users SET status='suspended' WHERE suspended_at IS NOT NULL`)
	}
	if ok, _ := tableExists(ctx, db, dialect, rebind, "tenants"); ok {
		statements = append(statements, `UPDATE tenants SET status='suspended' WHERE suspended_at IS NOT NULL`)
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func ensurePostgresTrigram(ctx context.Context, db *sql.DB) {
	_, _ = db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm`)
}

func postgresColumnType(ctx context.Context, db *sql.DB, rebind func(string) string, table, column string) (string, error) {
	var dataType string
	err := db.QueryRowContext(ctx, rebind(`SELECT data_type FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?`), table, column).Scan(&dataType)
	return strings.ToLower(dataType), err
}

func relaxSQLiteLegacyComponents(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(component_instances)`)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	rebuild := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var def any
		if err = rows.Scan(&cid, &name, &typ, &notNull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
		if (name == "provider_id" || name == "slug" || name == "config_enc") && notNull != 0 {
			rebuild = true
		}
	}
	rows.Close()
	if !rebuild {
		return nil
	}
	targetColumns := []string{"id", "tenant_id", "provider_id", "name", "slug", "status", "config_enc", "endpoint_url", "health_status", "last_error", "last_health_check_at", "next_health_check_at", "health_failure_count", "health_claim_until", "runtime_node_id", "agent_id", "component_type", "component_ref", "config_json", "secret_json", "created_at", "updated_at"}
	copyColumns := []string{}
	for _, name := range targetColumns {
		if existing[name] {
			copyColumns = append(copyColumns, name)
		}
	}
	return appdeps.InTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE component_instances RENAME TO component_instances_legacy_go`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE component_instances (
id TEXT PRIMARY KEY,
tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
provider_id TEXT,
name TEXT NOT NULL,
slug TEXT,
status TEXT NOT NULL DEFAULT 'stopped',
config_enc TEXT,
endpoint_url TEXT,
health_status TEXT NOT NULL DEFAULT 'unknown',
last_error TEXT,
last_health_check_at TEXT,
next_health_check_at TEXT,
health_failure_count INTEGER NOT NULL DEFAULT 0,
health_claim_until TEXT,
runtime_node_id TEXT,
agent_id TEXT,
component_type TEXT NOT NULL DEFAULT 'mcp',
component_ref TEXT NOT NULL DEFAULT '',
config_json TEXT NOT NULL DEFAULT '{}',
secret_json TEXT NOT NULL DEFAULT '{}',
created_at TEXT NOT NULL,
updated_at TEXT NOT NULL
)`); err != nil {
			return err
		}
		joined := strings.Join(copyColumns, ",")
		if _, err := tx.ExecContext(ctx, `INSERT INTO component_instances(`+joined+`) SELECT `+joined+` FROM component_instances_legacy_go`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE component_instances_legacy_go`); err != nil {
			return err
		}
		_, _ = tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS component_instances_tenant_slug ON component_instances(tenant_id,slug)`)
		_, _ = tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS component_instances_tenant ON component_instances(tenant_id)`)
		return nil
	})
}

func tableExists(ctx context.Context, db *sql.DB, dialect string, rebind func(string) string, table string) (bool, error) {
	if dialect == "postgres" {
		var n int
		err := db.QueryRowContext(ctx, rebind(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=?`), table).Scan(&n)
		return n > 0, err
	}
	var name string
	err := db.QueryRowContext(ctx, rebind(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`), table).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func postgresSchema(sqlText string) string {
	sqlText = strings.ReplaceAll(sqlText, " BLOB", " BYTEA")
	bools := []string{"setup_completed", "is_platform_admin", "can_use_local_runner", "mfa_enabled", "is_default", "onboarding_completed", "enable_computer", "enable_memory", "cancel_requested", "enabled", "allow_multiple", "secret", "always_allow", "partial", "auto_update", "is_shared", "source_retained", "is_error", "builtin", "has_workspace", "jit_enabled", "enforce_sso", "exposure_enabled", "allow_desktop_exposure", "allow_public_exposure", "allow_tcp_exposure", "agents_can_expose", "require_user_approval", "require_tailscale_for_remote_runners"}
	for _, name := range bools {
		sqlText = strings.ReplaceAll(sqlText, name+" INTEGER NOT NULL DEFAULT 0", name+" BOOLEAN NOT NULL DEFAULT FALSE")
		sqlText = strings.ReplaceAll(sqlText, name+" INTEGER NOT NULL DEFAULT 1", name+" BOOLEAN NOT NULL DEFAULT TRUE")
	}
	sqlText = strings.ReplaceAll(sqlText, "last_test_ok INTEGER", "last_test_ok BOOLEAN")
	return sqlText
}
func columnExists(ctx context.Context, db *sql.DB, dialect string, rebind func(string) string, table, column string) (bool, error) {
	if dialect == "postgres" {
		var n int
		err := db.QueryRowContext(ctx, rebind(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?`), table, column).Scan(&n)
		return n > 0, err
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var def any
		if err = rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func migrateGroupRoomContinuity(ctx context.Context, db *sql.DB, dialect string, rebind func(string) string, m migration) error {
	return appdeps.InTx(ctx, db, func(tx *sql.Tx) error {
		migrationSQL := m.sql
		if dialect == "postgres" {
			if m.postgres != "" {
				migrationSQL = m.postgres
			}
			migrationSQL = postgresSchema(migrationSQL)
		}
		for _, statement := range strings.Split(migrationSQL, "-- statement-breakpoint") {
			statement = strings.TrimSpace(statement)
			if statement == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				if strings.HasPrefix(strings.ToUpper(statement), "ALTER TABLE ") && strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
					continue
				}
				return fmt.Errorf("migration %04d %s: %w", m.version, m.name, err)
			}
		}

		// Convert any legacy fake group-agent rows in `agents` (Description="Bot group" or config_json containing "botGroupMembers")
		// into first-class `bot_groups` + `bot_group_members`, migrate legacy frames, and remove them from `agents`.
		type legacyGroupRow struct {
			id, tenantID, spaceID, name, description, configJSON, createdAt, updatedAt string
			avatarColor, avatarShape, avatarURL                                        sql.NullString
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, tenant_id, space_id, name, description, config_json, avatar_color, avatar_shape, avatar_url, created_at, updated_at FROM agents WHERE description = 'Bot group' OR config_json LIKE '%"botGroupMembers"%'`)
		if err != nil {
			return err
		}
		var legacy []legacyGroupRow
		for rows.Next() {
			var r legacyGroupRow
			if err := rows.Scan(&r.id, &r.tenantID, &r.spaceID, &r.name, &r.description, &r.configJSON, &r.avatarColor, &r.avatarShape, &r.avatarURL, &r.createdAt, &r.updatedAt); err != nil {
				rows.Close()
				return err
			}
			legacy = append(legacy, r)
		}
		if err := rows.Close(); err != nil {
			return err
		}

		legacyIDs := map[string]bool{}
		for _, r := range legacy {
			legacyIDs[r.id] = true
		}

		for _, r := range legacy {
			var cfg struct {
				Members []string `json:"botGroupMembers"`
			}
			_ = json.Unmarshal([]byte(r.configJSON), &cfg)
			seen := map[string]bool{}
			var validMembers []string
			for _, mid := range cfg.Members {
				mid = strings.TrimSpace(mid)
				if mid == "" || mid == r.id || legacyIDs[mid] || seen[mid] {
					continue
				}
				var exists int
				if tx.QueryRowContext(ctx, rebind(`SELECT 1 FROM agents WHERE tenant_id = ? AND space_id = ? AND id = ?`), r.tenantID, r.spaceID, mid).Scan(&exists) == nil {
					seen[mid] = true
					validMembers = append(validMembers, mid)
				}
			}
			if len(validMembers) >= 2 {
				groupID := r.id
				if !strings.HasPrefix(groupID, "grp_") {
					groupID = "grp_" + groupID
				}
				desc := strings.TrimSpace(r.description)
				if desc == "Bot group" {
					desc = ""
				}
				if _, err := tx.ExecContext(ctx, rebind(`INSERT INTO bot_groups(id, tenant_id, space_id, name, description, avatar_color, avatar_shape, avatar_url, last_seq, context_summary, summary_seq, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,0,'',0,?,?) ON CONFLICT(id) DO NOTHING`),
					groupID, r.tenantID, r.spaceID, r.name, desc, r.avatarColor, r.avatarShape, r.avatarURL, r.createdAt, r.updatedAt); err != nil {
					return err
				}
				for pos, mid := range validMembers {
					if _, err := tx.ExecContext(ctx, rebind(`INSERT INTO bot_group_members(group_id, tenant_id, agent_id, position, created_at) VALUES(?,?,?,?,?) ON CONFLICT(group_id, agent_id) DO NOTHING`),
						groupID, r.tenantID, mid, pos, r.createdAt); err != nil {
						return err
					}
				}
				// Migrate any historical zakurabot_messages frames from the legacy group-agent into bot_group_events.
				msgRows, msgErr := tx.QueryContext(ctx, rebind(`SELECT id, frame_json, created_at FROM zakurabot_messages WHERE tenant_id = ? AND agent_id = ? ORDER BY seq ASC`), r.tenantID, r.id)
				if msgErr == nil {
					var seq int64
					type migratedEvent struct {
						id, evType, senderKind, senderID, senderName, msgID, payloadJSON, createdAt string
					}
					var migrated []migratedEvent
					for msgRows.Next() {
						var mid, frameStr, created string
						if msgRows.Scan(&mid, &frameStr, &created) != nil {
							continue
						}
						var frame struct {
							Message struct {
								ID       string `json:"id"`
								Role     string `json:"role"`
								Text     string `json:"text"`
								SenderID string `json:"senderAgentId"`
								Sender   string `json:"senderName"`
							} `json:"message"`
						}
						if json.Unmarshal([]byte(frameStr), &frame) != nil || strings.TrimSpace(frame.Message.Text) == "" {
							continue
						}
						seq++
						evType := "bot_message"
						senderKind := "bot"
						senderID := frame.Message.SenderID
						senderName := frame.Message.Sender
						if frame.Message.Role == "user" {
							evType = "user_message"
							senderKind = "user"
							if senderName == "" {
								senderName = "User"
							}
						} else if senderID == "" {
							senderID = validMembers[0]
							if senderName == "" {
								senderName = "Bot"
							}
						}
						mID := frame.Message.ID
						if mID == "" {
							mID = mid
						}
						pBytes, _ := json.Marshal(map[string]any{
							"messageId":    mID,
							"content":      frame.Message.Text,
							"senderKind":   senderKind,
							"senderId":     senderID,
							"senderName":   senderName,
							"userName":     senderName,
							"agentId":      senderID,
							"agentName":    senderName,
							"migratedFrom": r.id,
						})
						migrated = append(migrated, migratedEvent{
							id:          "mig_" + mid,
							evType:      evType,
							senderKind:  senderKind,
							senderID:    senderID,
							senderName:  senderName,
							msgID:       mID,
							payloadJSON: string(pBytes),
							createdAt:   created,
						})
					}
					_ = msgRows.Close()
					for i, ev := range migrated {
						_, _ = tx.ExecContext(ctx, rebind(`INSERT INTO bot_group_events(id, group_id, tenant_id, seq, type, sender_kind, sender_id, sender_name, message_id, payload_json, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(group_id, seq) DO NOTHING`),
							ev.id, groupID, r.tenantID, int64(i+1), ev.evType, ev.senderKind, ev.senderID, ev.senderName, ev.msgID, ev.payloadJSON, ev.createdAt)
					}
					if seq > 0 {
						_, _ = tx.ExecContext(ctx, rebind(`UPDATE bot_groups SET last_seq = ? WHERE id = ?`), int64(len(migrated)), groupID)
					}
				}
			}
			// Delete the fake group-agent row from `agents`!
			if _, err := tx.ExecContext(ctx, rebind(`DELETE FROM agents WHERE tenant_id = ? AND id = ?`), r.tenantID, r.id); err != nil {
				return err
			}
		}

		_, err = tx.ExecContext(ctx, rebind(`INSERT INTO schema_migrations(version,name,applied_at) VALUES(?,?,?)`), m.version, m.name, time.Now().UTC().Format(time.RFC3339Nano))
		return err
	})
}
