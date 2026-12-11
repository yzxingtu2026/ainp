ALTER TABLE workflows ADD COLUMN IF NOT EXISTS owner_id text;
-- Only pre-release development fixtures can lack a creator.
DELETE FROM workflow_node_runs WHERE run_id IN
    (SELECT r.id FROM workflow_runs r JOIN workflows w ON w.id = r.workflow_id WHERE w.owner_id IS NULL);
DELETE FROM workflow_runs WHERE workflow_id IN (SELECT id FROM workflows WHERE owner_id IS NULL);
DELETE FROM workflows WHERE owner_id IS NULL;
ALTER TABLE workflows ALTER COLUMN owner_id SET NOT NULL;

ALTER TABLE workflow_runs
    ADD COLUMN IF NOT EXISTS session_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS auth_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS client_surface text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS audience text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS agent_run_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS tool_invocation_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS depth integer NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS worker_job_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS worker_attempt integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS checkpoint bytea;
CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_node_run_node ON workflow_node_runs (tenant_id,run_id,node_id);
