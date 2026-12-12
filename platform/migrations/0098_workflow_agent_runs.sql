ALTER TABLE ai_agent_runs
    ALTER COLUMN conversation_id DROP NOT NULL,
    ALTER COLUMN trigger_message_id DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS workflow_run_id varchar(64),
    ADD COLUMN IF NOT EXISTS workflow_node_run_id varchar(64),
    ADD CONSTRAINT ck_ai_agent_run_source CHECK (
        (conversation_id IS NOT NULL AND trigger_message_id IS NOT NULL
         AND workflow_run_id IS NULL AND workflow_node_run_id IS NULL)
        OR (conversation_id IS NULL AND trigger_message_id IS NULL
            AND workflow_run_id IS NOT NULL AND workflow_node_run_id IS NOT NULL)
    ),
    ADD CONSTRAINT fk_ai_agent_run_workflow_node FOREIGN KEY (tenant_id, workflow_run_id, workflow_node_run_id)
        REFERENCES workflow_node_runs (tenant_id, run_id, id),
    ADD CONSTRAINT ux_ai_agent_run_workflow_node UNIQUE (tenant_id, workflow_node_run_id);
