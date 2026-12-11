CREATE TABLE IF NOT EXISTS workflow_triggers (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    workflow_id text NOT NULL,
    kind text NOT NULL,
    action_id text NOT NULL,
    config jsonb NOT NULL,
    enabled boolean NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, workflow_id) REFERENCES workflows (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ix_workflow_trigger_match ON workflow_triggers (tenant_id, kind, action_id) WHERE enabled;
CREATE INDEX IF NOT EXISTS ix_workflow_trigger_list ON workflow_triggers (tenant_id, workflow_id, id);

-- Keep provenance after an operator removes a binding.
ALTER TABLE workflow_runs
    ADD COLUMN IF NOT EXISTS source_event_id text,
    ADD COLUMN IF NOT EXISTS trigger_id text;
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'workflow_runs'::regclass AND conname = 'ux_workflow_run_trigger_delivery') THEN
        ALTER TABLE workflow_runs ADD CONSTRAINT ux_workflow_run_trigger_delivery UNIQUE (tenant_id, source_event_id, trigger_id);
    END IF;
END $$;
