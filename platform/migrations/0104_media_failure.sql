-- NULL for existing rows. Diagnostics contain only allowlisted metadata.
ALTER TABLE IF EXISTS ai_model_invocations ADD COLUMN IF NOT EXISTS media_failure jsonb;
ALTER TABLE IF EXISTS workflow_node_runs ADD COLUMN IF NOT EXISTS media_failure jsonb;
