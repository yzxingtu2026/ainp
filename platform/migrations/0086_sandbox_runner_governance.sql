CREATE TABLE IF NOT EXISTS sandbox_runner_tokens (
    id varchar(64) PRIMARY KEY,
    tenant_id varchar(64) NOT NULL REFERENCES tenants(id),
    name varchar(128) NOT NULL,
    created_by varchar(64) NOT NULL,
    token_hash char(64) UNIQUE,
    prefix varchar(16) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz,
    UNIQUE (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_sandbox_tokens_tenant_created ON sandbox_runner_tokens(tenant_id, created_at DESC, id);

CREATE TABLE IF NOT EXISTS sandbox_runners (
    id varchar(64) PRIMARY KEY,
    tenant_id varchar(64) NOT NULL,
    token_id varchar(64) NOT NULL,
    name varchar(128) NOT NULL,
    protocol_version integer NOT NULL,
    capacity integer NOT NULL CHECK (capacity > 0),
    labels jsonb NOT NULL DEFAULT '[]',
    status varchar(8) NOT NULL CHECK (status IN ('online','offline')),
    created_at timestamptz NOT NULL,
    last_heartbeat_at timestamptz NOT NULL,
    revoked_at timestamptz,
    UNIQUE (tenant_id,id),
    UNIQUE (tenant_id,token_id),
    FOREIGN KEY (tenant_id,token_id) REFERENCES sandbox_runner_tokens(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS idx_sandbox_runners_tenant_created ON sandbox_runners(tenant_id, created_at DESC, id);
CREATE INDEX IF NOT EXISTS idx_sandbox_runners_expiry ON sandbox_runners(last_heartbeat_at) WHERE status = 'online';
