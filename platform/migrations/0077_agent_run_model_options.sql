ALTER TABLE ai_agent_runs ADD COLUMN IF NOT EXISTS model_alias_override varchar(64) NOT NULL DEFAULT '';
ALTER TABLE ai_agent_runs ADD COLUMN IF NOT EXISTS reasoning_effort varchar(16) NOT NULL DEFAULT '';
ALTER TABLE ai_agent_runs ADD CONSTRAINT ck_ai_agent_runs_reasoning_effort
  CHECK (reasoning_effort IN ('', 'off', 'low', 'medium', 'high'));
