-- +goose Up
CREATE TABLE mcp_oauth_clients (
    client_id      TEXT PRIMARY KEY,
    client_name    TEXT NOT NULL,
    redirect_uris  JSONB NOT NULL,
    grant_types    TEXT[] NOT NULL,
    registered_scopes TEXT[] NOT NULL DEFAULT '{}',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE mcp_oauth_flows (
    state_hash          TEXT PRIMARY KEY,
    client_id           TEXT NOT NULL REFERENCES mcp_oauth_clients(client_id) ON DELETE CASCADE,
    redirect_uri        TEXT NOT NULL,
    client_state        TEXT NOT NULL,
    code_challenge      TEXT NOT NULL,
    scopes              TEXT[] NOT NULL,
    resource            TEXT NOT NULL,
    google_nonce        TEXT NOT NULL,
    consent_hash        TEXT,
    csrf_hash           TEXT,
    user_id             UUID REFERENCES users(id) ON DELETE CASCADE,
    expires_at          TIMESTAMPTZ NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE mcp_oauth_codes (
    code_hash       TEXT PRIMARY KEY,
    client_id       TEXT NOT NULL REFERENCES mcp_oauth_clients(client_id) ON DELETE CASCADE,
    redirect_uri    TEXT NOT NULL,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_challenge  TEXT NOT NULL,
    scopes          TEXT[] NOT NULL,
    resource        TEXT NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    consumed_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE mcp_token_families (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id   TEXT NOT NULL REFERENCES mcp_oauth_clients(client_id) ON DELETE CASCADE,
    scopes      TEXT[] NOT NULL,
    resource    TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at  TIMESTAMPTZ
);

CREATE TABLE mcp_refresh_tokens (
    token_hash  TEXT PRIMARY KEY,
    family_id   UUID NOT NULL REFERENCES mcp_token_families(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE mcp_revoked_access_tokens (
    jti         TEXT PRIMARY KEY,
    family_id   UUID NOT NULL REFERENCES mcp_token_families(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX mcp_oauth_flows_expiry_idx ON mcp_oauth_flows (expires_at);
CREATE INDEX mcp_oauth_codes_expiry_idx ON mcp_oauth_codes (expires_at);
CREATE INDEX mcp_refresh_family_idx ON mcp_refresh_tokens (family_id);
CREATE INDEX mcp_revoked_family_idx ON mcp_revoked_access_tokens (family_id);

-- +goose Down
DROP TABLE mcp_revoked_access_tokens;
DROP TABLE mcp_refresh_tokens;
DROP TABLE mcp_token_families;
DROP TABLE mcp_oauth_codes;
DROP TABLE mcp_oauth_flows;
DROP TABLE mcp_oauth_clients;
