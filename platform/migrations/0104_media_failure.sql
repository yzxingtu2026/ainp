-- NULL for existing rows. Diagnostics contain only allowlisted metadata.
ALTER TABLE ai_model_invocations ADD COLUMN IF NOT EXISTS media_failure jsonb;
ALTER TABLE workflow_node_runs ADD COLUMN IF NOT EXISTS media_failure jsonb;
