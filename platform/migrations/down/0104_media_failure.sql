-- Roll back both binaries first. Keep the columns if diagnostics are needed.
BEGIN;
ALTER TABLE workflow_node_runs DROP COLUMN IF EXISTS media_failure;
ALTER TABLE ai_model_invocations DROP COLUMN IF EXISTS media_failure;
COMMIT;
