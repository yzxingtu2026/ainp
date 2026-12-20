CREATE UNIQUE INDEX IF NOT EXISTS ux_users_tenant_id ON users (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_model_invocations_tenant_id ON ai_model_invocations (tenant_id, id);
