ALTER TABLE sandbox_jobs
    ADD COLUMN IF NOT EXISTS owner_type text NOT NULL DEFAULT 'agent',
    ADD COLUMN IF NOT EXISTS workflow_run_id text,
    ADD COLUMN IF NOT EXISTS node_run_id text,
    ADD COLUMN IF NOT EXISTS action_scope jsonb NOT NULL DEFAULT '[]',
    ALTER COLUMN run_id DROP NOT NULL,
    ALTER COLUMN invocation_id DROP NOT NULL,
    ALTER COLUMN conversation_id DROP NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_node_run_binding ON workflow_node_runs(tenant_id,run_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_sandbox_node_job ON sandbox_jobs(tenant_id,node_run_id);
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='sandbox_jobs'::regclass AND conname='ck_sandbox_owner') THEN
        ALTER TABLE sandbox_jobs ADD CONSTRAINT ck_sandbox_owner CHECK (
            (owner_type='agent' AND run_id IS NOT NULL AND invocation_id IS NOT NULL AND conversation_id IS NOT NULL AND workflow_run_id IS NULL AND node_run_id IS NULL) OR
            (owner_type='workflow' AND run_id IS NULL AND invocation_id IS NULL AND conversation_id IS NULL AND workflow_run_id IS NOT NULL AND node_run_id IS NOT NULL)
        );
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='sandbox_jobs'::regclass AND conname='fk_sandbox_workflow_node') THEN
        ALTER TABLE sandbox_jobs ADD CONSTRAINT fk_sandbox_workflow_node FOREIGN KEY (tenant_id,workflow_run_id,node_run_id)
            REFERENCES workflow_node_runs(tenant_id,run_id,id);
    END IF;
END $$;

ALTER TABLE workflow_runs ADD COLUMN IF NOT EXISTS owner_auth_version bigint NOT NULL DEFAULT 0;
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS on_behalf_of varchar(64), ADD COLUMN IF NOT EXISTS workflow_run_id varchar(64);
