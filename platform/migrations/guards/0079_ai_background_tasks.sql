CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_runs_tenant_id ON ai_agent_runs (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_tool_invocations_tenant_id ON ai_tool_invocations (tenant_id, id);
