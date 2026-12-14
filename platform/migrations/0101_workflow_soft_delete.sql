ALTER TABLE workflows ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
CREATE INDEX IF NOT EXISTS idx_workflows_deleted_at ON workflows (deleted_at);

ALTER TABLE workflows DROP CONSTRAINT IF EXISTS workflows_tenant_id_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS ux_workflows_active_code
    ON workflows (tenant_id, code) WHERE deleted_at IS NULL;
