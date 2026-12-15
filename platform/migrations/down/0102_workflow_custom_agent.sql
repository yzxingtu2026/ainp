-- Never fabricate a release for a custom Run or delete its history.
BEGIN;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM ai_agent_runs WHERE agent_version_id IS NULL) THEN
        RAISE EXCEPTION 'Custom workflow agent history exists; restore the pre-upgrade backup';
    END IF;
END $$;
ALTER TABLE ai_agent_runs ALTER COLUMN agent_version_id SET NOT NULL,
    DROP CONSTRAINT IF EXISTS ck_ai_agent_run_version_source;
ALTER TABLE ai_tool_scopes DROP COLUMN IF EXISTS workflow_actions_json;
-- Retain the workflow node FK and uniqueness required by 0098.
COMMIT;
