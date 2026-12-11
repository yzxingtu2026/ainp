CREATE TABLE workflow_triggers (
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
CREATE INDEX ix_workflow_trigger_match ON workflow_triggers (tenant_id, kind, action_id) WHERE enabled;
CREATE INDEX ix_workflow_trigger_list ON workflow_triggers (tenant_id, workflow_id, id);

-- Keep provenance after an operator removes a binding.
ALTER TABLE workflow_runs ADD COLUMN source_event_id text, ADD COLUMN trigger_id text,
    ADD CONSTRAINT ux_workflow_run_trigger_delivery UNIQUE (tenant_id, source_event_id, trigger_id);
