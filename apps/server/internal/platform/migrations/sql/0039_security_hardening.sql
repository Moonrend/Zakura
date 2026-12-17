CREATE TABLE IF NOT EXISTS mcp_upstream_oauth_states (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    instance_id TEXT NOT NULL DEFAULT '',
    mcp_url TEXT NOT NULL,
    token_endpoint TEXT NOT NULL,
    client_id TEXT NOT NULL,
    secret_enc TEXT NOT NULL DEFAULT '',
    redirect_uri TEXT NOT NULL,
    code_verifier TEXT NOT NULL,
    nonce_hash TEXT NOT NULL DEFAULT '',
    expires_at BIGINT NOT NULL,
    consumed_at TEXT,
    created_at TEXT NOT NULL
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS mcp_upstream_oauth_states_expires_idx ON mcp_upstream_oauth_states(expires_at);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS saml_assertion_replays (
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    assertion_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY(tenant_id, assertion_id)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS saml_assertion_replays_expires_idx ON saml_assertion_replays(expires_at);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS oauth_jwt_replays (
    client_id TEXT NOT NULL,
    jti TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY(client_id, jti)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS oauth_jwt_replays_expires_idx ON oauth_jwt_replays(expires_at);
-- statement-breakpoint
CREATE TABLE tenant_domains_new (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    domain TEXT NOT NULL,
    join_mode TEXT NOT NULL DEFAULT 'invite_only',
    verification_token TEXT NOT NULL,
    verified_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(tenant_id, domain)
);
-- statement-breakpoint
INSERT INTO tenant_domains_new (id, tenant_id, domain, join_mode, verification_token, verified_at, created_at, updated_at)
SELECT id, tenant_id, domain, join_mode, verification_token, verified_at, created_at, updated_at FROM tenant_domains;
-- statement-breakpoint
DROP TABLE tenant_domains;
-- statement-breakpoint
ALTER TABLE tenant_domains_new RENAME TO tenant_domains;
-- statement-breakpoint
CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_domains_verified_domain ON tenant_domains(domain) WHERE verified_at IS NOT NULL;
-- statement-breakpoint
CREATE TABLE channel_events_new (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    delivery_status TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    created_at TEXT NOT NULL,
    processed_at TEXT,
    UNIQUE(tenant_id, provider, external_id)
);
-- statement-breakpoint
INSERT INTO channel_events_new (id, tenant_id, provider, external_id, payload_json, delivery_status, attempts, last_error, created_at, processed_at)
SELECT id, tenant_id, provider, external_id, payload_json, delivery_status, attempts, last_error, created_at, processed_at FROM channel_events;
-- statement-breakpoint
DROP TABLE channel_events;
-- statement-breakpoint
ALTER TABLE channel_events_new RENAME TO channel_events;
