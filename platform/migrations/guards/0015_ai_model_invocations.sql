CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_providers_tenant_id ON ai_providers (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_deployments_tenant_id ON ai_model_deployments (tenant_id, id);
