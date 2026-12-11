-- Archive workflow jobs and their events before rollback. SET NOT NULL
-- rejects remaining workflow jobs and the transaction preserves their history.
BEGIN;
ALTER TABLE sandbox_jobs ALTER COLUMN run_id SET NOT NULL, ALTER COLUMN invocation_id SET NOT NULL, ALTER COLUMN conversation_id SET NOT NULL,
    DROP CONSTRAINT IF EXISTS ck_sandbox_owner, DROP CONSTRAINT IF EXISTS fk_sandbox_workflow_node,
    DROP COLUMN IF EXISTS owner_type, DROP COLUMN IF EXISTS workflow_run_id, DROP COLUMN IF EXISTS node_run_id, DROP COLUMN IF EXISTS action_scope;
DROP INDEX IF EXISTS ux_workflow_node_run_binding;
ALTER TABLE workflow_runs DROP COLUMN IF EXISTS owner_auth_version;
ALTER TABLE audit_logs DROP COLUMN IF EXISTS on_behalf_of, DROP COLUMN IF EXISTS workflow_run_id;
COMMIT;
