ALTER TABLE workflow_runs ADD COLUMN IF NOT EXISTS node_debug_snapshot jsonb;
CREATE INDEX IF NOT EXISTS idx_workflow_node_runs_latest
    ON workflow_node_runs (tenant_id, node_id, started_at DESC, id DESC);
