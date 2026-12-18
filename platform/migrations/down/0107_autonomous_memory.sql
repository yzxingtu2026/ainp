UPDATE tenant_setting_values SET value_json=jsonb_build_object('write_approval_mode','always','auto_save_low_sensitive',false)||value_json,
 revision=revision+1,updated_at=now() WHERE setting_key='ai.memory_policy';
DROP TRIGGER IF EXISTS ai_memory_preference_change ON user_setting_values;
DROP FUNCTION IF EXISTS ai_memory_preference_epoch();
DROP INDEX IF EXISTS idx_ai_memory_attribute;
DROP INDEX IF EXISTS idx_ai_memory_source;
ALTER TABLE ai_memory_items DROP CONSTRAINT IF EXISTS ck_ai_memory_status;
UPDATE ai_memory_items SET status=prior_review_status,revision=revision+1 WHERE prior_review_status IS NOT NULL AND status='expired';
-- Older binaries cannot enforce these boundaries. Never expose scoped data.
UPDATE ai_memory_items SET status='expired',revision=revision+1 WHERE status='observing' OR (project_id IS NOT NULL AND status='active');
ALTER TABLE ai_memory_items ADD CONSTRAINT ck_ai_memory_status CHECK (status IN ('candidate','pending_review','active','superseded','revoked','expired','deleted','rejected'));
CREATE INDEX IF NOT EXISTS idx_ai_memory_governance_pending ON ai_memory_items(tenant_id,user_id,status,recorded_at) WHERE status IN ('candidate','pending_review');
UPDATE ai_memory_current_profiles SET status='stale' WHERE status='ready';
-- Retain cutoff, temporary and project metadata for safe re-upgrade.
