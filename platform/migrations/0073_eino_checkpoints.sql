CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_runs_tenant_id ON ai_agent_runs(tenant_id,id);

CREATE TABLE IF NOT EXISTS ai_eino_checkpoints (
    tenant_id varchar(64) NOT NULL,
    run_id varchar(64) NOT NULL,
    checkpoint_id varchar(128) NOT NULL,
    schema_version integer NOT NULL,
    payload bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id,run_id,checkpoint_id),
    FOREIGN KEY (tenant_id,run_id) REFERENCES ai_agent_runs(tenant_id,id) ON DELETE CASCADE,
    CHECK (schema_version = 1)
);
CREATE INDEX IF NOT EXISTS idx_ai_eino_checkpoints_expires_at ON ai_eino_checkpoints(expires_at);
