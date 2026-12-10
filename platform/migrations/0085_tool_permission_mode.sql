ALTER TABLE ai_agent_runs ADD COLUMN IF NOT EXISTS tool_permission_mode varchar(16) NOT NULL DEFAULT 'ask'
    CONSTRAINT ck_ai_agent_runs_tool_permission_mode CHECK (tool_permission_mode IN ('ask', 'auto', 'full'));

ALTER TABLE ai_messages ADD COLUMN IF NOT EXISTS tool_permission_mode varchar(16) NOT NULL DEFAULT 'ask'
    CONSTRAINT ck_ai_messages_tool_permission_mode CHECK (tool_permission_mode IN ('ask', 'auto', 'full'));

ALTER TABLE ai_tool_invocations ADD COLUMN IF NOT EXISTS tool_permission_mode varchar(16) NOT NULL DEFAULT 'ask'
    CONSTRAINT ck_ai_tool_invocations_tool_permission_mode CHECK (tool_permission_mode IN ('ask', 'auto', 'full')),
    ADD COLUMN IF NOT EXISTS auto_approved boolean NOT NULL DEFAULT false;
