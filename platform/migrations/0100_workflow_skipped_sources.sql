ALTER TABLE workflow_node_runs ADD COLUMN IF NOT EXISTS skipped_sources jsonb;
