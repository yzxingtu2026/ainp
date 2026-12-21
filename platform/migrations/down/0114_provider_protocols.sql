-- Run in one transaction during a maintenance window. Never choose a lossy default.
BEGIN;
LOCK TABLE ai_providers, ai_model_deployments IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM ai_providers WHERE jsonb_array_length(protocols_json) <> 1)
     OR EXISTS (SELECT 1 FROM ai_model_deployments d JOIN ai_providers p
         ON (d.tenant_id, d.provider_id) = (p.tenant_id, p.id)
         WHERE d.protocol IS DISTINCT FROM (p.protocols_json ->> 0)) THEN
    RAISE EXCEPTION '0114 rollback requires one protocol per provider matching every deployment';
  END IF;
END $$;
ALTER TABLE ai_providers ADD COLUMN protocol varchar(64);
UPDATE ai_providers SET protocol = protocols_json ->> 0;
ALTER TABLE ai_providers ALTER COLUMN protocol SET NOT NULL, DROP COLUMN protocols_json, DROP COLUMN revision;
ALTER TABLE ai_model_deployments DROP COLUMN protocol, DROP COLUMN revision;
COMMIT;
