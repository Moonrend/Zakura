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
ALTER TABLE tenant_domains DROP CONSTRAINT IF EXISTS tenant_domains_domain_key;
-- statement-breakpoint
CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_domains_tenant_domain ON tenant_domains(tenant_id, domain);
-- statement-breakpoint
CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_domains_verified_domain ON tenant_domains(domain) WHERE verified_at IS NOT NULL;
-- statement-breakpoint
ALTER TABLE channel_events DROP CONSTRAINT IF EXISTS channel_events_provider_external_id_key;
-- statement-breakpoint
CREATE UNIQUE INDEX IF NOT EXISTS idx_channel_events_tenant_provider_external ON channel_events(tenant_id, provider, external_id);
