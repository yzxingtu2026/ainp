CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_namespaces_pkey ON ai_memory_namespaces (tenant_id, user_id, scope_key);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_agent_runs_tenant_id ON ai_agent_runs (tenant_id, id);
