CREATE UNIQUE INDEX IF NOT EXISTS ux_users_tenant_id ON users (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agents_tenant_id ON ai_agents (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_versions_tenant_id ON ai_agent_versions (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_conversations_tenant_id ON ai_conversations (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_messages_tenant_id ON ai_messages (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_runs_tenant_id ON ai_agent_runs (tenant_id, id);
