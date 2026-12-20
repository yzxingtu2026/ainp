CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agents_tenant_id ON ai_agents (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_users_tenant_id ON users (tenant_id, id);
