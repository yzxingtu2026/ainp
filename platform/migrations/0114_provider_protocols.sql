-- A fresh installation already has the current columns via AutoMigrate.
-- Legacy databases that never created the AI catalog tables skip this migration.
DO $$
BEGIN
  IF to_regclass('ai_providers') IS NULL OR to_regclass('ai_model_deployments') IS NULL THEN
    RETURN;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'ai_providers'::regclass
             AND attname = 'protocol' AND NOT attisdropped) THEN
    ALTER TABLE ai_providers ADD COLUMN protocols_json jsonb;
    ALTER TABLE ai_model_deployments ADD COLUMN protocol varchar(64);
    UPDATE ai_model_deployments d SET protocol = p.protocol
      FROM ai_providers p WHERE (d.tenant_id, d.provider_id) = (p.tenant_id, p.id);
    UPDATE ai_providers SET protocols_json = jsonb_build_array(protocol);
    ALTER TABLE ai_model_deployments ALTER COLUMN protocol SET NOT NULL;
    ALTER TABLE ai_providers ALTER COLUMN protocols_json SET NOT NULL, DROP COLUMN protocol;
  END IF;

  ALTER TABLE ai_providers ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
  ALTER TABLE ai_model_deployments ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
  CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_providers_tenant_id ON ai_providers(tenant_id, id);

  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'ai_providers'::regclass
                 AND conname = 'ck_ai_provider_protocols') THEN
    ALTER TABLE ai_providers ADD CONSTRAINT ck_ai_provider_protocols CHECK (
      jsonb_typeof(protocols_json) = 'array' AND jsonb_array_length(protocols_json) > 0
      AND NOT jsonb_path_exists(protocols_json, '$[*] ? (@.type() != "string" || @ == "")')
    );
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'ai_model_deployments'::regclass
                 AND conname = 'fk_ai_deployment_provider_tenant') THEN
    ALTER TABLE ai_model_deployments ADD CONSTRAINT fk_ai_deployment_provider_tenant
      FOREIGN KEY (tenant_id, provider_id) REFERENCES ai_providers(tenant_id, id) ON DELETE RESTRICT;
  END IF;
END $$;
