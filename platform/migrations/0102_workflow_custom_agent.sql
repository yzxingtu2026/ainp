-- A custom Run is versioned by its workflow node (published graph or debug
-- snapshot). Conversation Runs and referenced agents retain their version FK.
ALTER TABLE ai_agent_runs ALTER COLUMN agent_version_id DROP NOT NULL;
ALTER TABLE ai_tool_scopes ADD COLUMN IF NOT EXISTS workflow_actions_json jsonb;

-- Fresh installations baseline 0098 after AutoMigrate. Converge its invariants
-- here as well, without rewriting historical version or workflow references.
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_versions_tenant_id
    ON ai_agent_versions(tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_run_workflow_node
    ON ai_agent_runs(tenant_id, workflow_node_run_id);
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='ai_agent_runs'::regclass AND conname='fk_ai_runs_version_tenant') THEN
        ALTER TABLE ai_agent_runs ADD CONSTRAINT fk_ai_runs_version_tenant
            FOREIGN KEY (tenant_id, agent_version_id) REFERENCES ai_agent_versions(tenant_id, id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='ai_agent_runs'::regclass AND conname='fk_ai_agent_run_workflow_node') THEN
        ALTER TABLE ai_agent_runs ADD CONSTRAINT fk_ai_agent_run_workflow_node
            FOREIGN KEY (tenant_id, workflow_run_id, workflow_node_run_id)
            REFERENCES workflow_node_runs(tenant_id, run_id, id);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='ai_agent_runs'::regclass AND conname='ck_ai_agent_run_version_source') THEN
        ALTER TABLE ai_agent_runs ADD CONSTRAINT ck_ai_agent_run_version_source CHECK (
            (agent_version_id IS NOT NULL AND workflow_run_id IS NULL AND workflow_node_run_id IS NULL
             AND conversation_id IS NOT NULL AND trigger_message_id IS NOT NULL)
            OR (workflow_run_id IS NOT NULL AND workflow_node_run_id IS NOT NULL
                AND conversation_id IS NULL AND trigger_message_id IS NULL
                AND (agent_version_id IS NOT NULL OR model_alias_override <> ''))
        );
    END IF;
END $$;
