CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_node_run_binding ON workflow_node_runs (tenant_id, run_id, id);
