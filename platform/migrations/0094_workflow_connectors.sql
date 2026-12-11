CREATE TABLE IF NOT EXISTS workflow_connectors (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    code varchar(128) NOT NULL,
    name varchar(200) NOT NULL,
    kind text NOT NULL CHECK (kind IN ('mcp', 'openapi')),
    endpoint text NOT NULL,
    spec_url text NOT NULL DEFAULT '',
    credential_name text NOT NULL DEFAULT '',
    enabled boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    snapshot_version bigint NOT NULL CHECK (snapshot_version > 0),
    snapshot jsonb NOT NULL,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, code)
);
