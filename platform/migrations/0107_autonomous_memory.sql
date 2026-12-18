-- No rewrite of immutable published version JSON. The policy decoder consumes
-- legacy fields, and new versions omit them.
-- Tenant setting updates validate every stored key. Retire only the two
-- obsolete switches, retaining enabled, aliases, budgets and user overrides.
UPDATE tenant_setting_values SET value_json=value_json-'write_approval_mode'-'auto_save_low_sensitive',
 revision=revision+1,updated_at=now()
 WHERE setting_key='ai.memory_policy' AND (jsonb_exists(value_json,'write_approval_mode') OR jsonb_exists(value_json,'auto_save_low_sensitive'));
ALTER TABLE tenant_accounts ADD COLUMN IF NOT EXISTS memory_epoch bigint NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS memory_cutoff timestamptz;
ALTER TABLE ai_conversations ADD COLUMN IF NOT EXISTS temporary boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS memory_project_id varchar(128);
ALTER TABLE ai_memory_items ADD COLUMN IF NOT EXISTS project_id varchar(128),
 ADD COLUMN IF NOT EXISTS memory_class varchar(24) NOT NULL DEFAULT 'semantic',
 ADD COLUMN IF NOT EXISTS inferred boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS forgotten_at timestamptz,
 ADD COLUMN IF NOT EXISTS prior_review_status varchar(24);
UPDATE ai_memory_items SET memory_class=CASE WHEN type='event' THEN 'episodic' WHEN type='context' THEN 'session' ELSE 'semantic' END,
 inferred=NOT explicit_user_intent WHERE evaluation_id IS NOT NULL OR type IN ('context','event');
UPDATE ai_memory_items i SET project_id=n.project_id,inferred=true
 FROM ai_memory_topic_changes c JOIN ai_memory_namespaces n USING (tenant_id,user_id,scope_key)
 WHERE i.tenant_id=c.tenant_id AND i.user_id=c.user_id AND i.id=c.item_id AND c.idempotency_key NOT LIKE 'legacy:%' AND i.evaluation_id IS NULL;
UPDATE ai_memory_items SET prior_review_status=status,status='expired',revision=revision+1
 WHERE status IN ('candidate','pending_review');
ALTER TABLE ai_memory_items DROP CONSTRAINT IF EXISTS ck_ai_memory_status;
ALTER TABLE ai_memory_items ADD CONSTRAINT ck_ai_memory_status CHECK (status IN ('observing','active','superseded','revoked','expired','deleted','rejected'));
CREATE INDEX IF NOT EXISTS idx_ai_memory_attribute ON ai_memory_items(tenant_id,user_id,agent_id,project_id,attribute_key,status);
CREATE INDEX IF NOT EXISTS idx_ai_memory_source ON ai_memory_evidence(tenant_id,user_id,conversation_id,message_id);
UPDATE ai_memory_current_profiles SET status='stale' WHERE status='ready' AND (source_items_json='[]'::jsonb OR EXISTS (
 SELECT 1 FROM jsonb_array_elements(source_items_json) r JOIN ai_memory_items i ON i.id=r->>'id'
 WHERE i.tenant_id=ai_memory_current_profiles.tenant_id AND i.user_id=ai_memory_current_profiles.user_id AND (i.agent_id IS NOT NULL OR i.project_id IS NOT NULL)));
DROP INDEX IF EXISTS idx_ai_memory_governance_pending;
-- Serialize preference transitions with the short account lock taken by
-- writers. Both edges matter: work created while disabled must stay disabled.
CREATE OR REPLACE FUNCTION ai_memory_preference_epoch() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE was_enabled boolean := true; is_enabled boolean := true;
BEGIN
 IF coalesce(NEW.setting_key,OLD.setting_key) <> 'profile.runtime_preferences' THEN RETURN NULL; END IF;
 IF TG_OP <> 'INSERT' THEN
   was_enabled := coalesce((OLD.value_json->>'auto_memory_enabled')::boolean,true);
 END IF;
 IF TG_OP <> 'DELETE' THEN
   is_enabled := coalesce((NEW.value_json->>'auto_memory_enabled')::boolean,true);
 END IF;
 IF was_enabled IS DISTINCT FROM is_enabled THEN
   UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_cutoff=clock_timestamp()
     WHERE tenant_id=coalesce(NEW.tenant_id,OLD.tenant_id) AND id=coalesce(NEW.account_id,OLD.account_id);
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS ai_memory_preference_change ON user_setting_values;
CREATE TRIGGER ai_memory_preference_change AFTER INSERT OR UPDATE OR DELETE ON user_setting_values
 FOR EACH ROW EXECUTE FUNCTION ai_memory_preference_epoch();
