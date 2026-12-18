ALTER TABLE ai_memory_items DROP CONSTRAINT IF EXISTS ck_ai_memory_status;
ALTER TABLE ai_memory_items ADD CONSTRAINT ck_ai_memory_status CHECK(status IN ('observing','active','superseded','revoked','expired','deleted','rejected'));
UPDATE ai_memory_items SET status='rejected',prior_review_status=NULL,revision=revision+1 WHERE status='expired' AND prior_review_status='rejected';
DROP TRIGGER IF EXISTS memory_history_preference ON user_setting_values;
DROP FUNCTION IF EXISTS ai_memory_history_preference();
DROP TRIGGER IF EXISTS memory_tenant_preference ON tenant_setting_values;
DROP FUNCTION IF EXISTS ai_memory_tenant_preference();
DROP TABLE IF EXISTS ai_memory_forget_receipts;
DROP FUNCTION IF EXISTS ai_memory_erase(text,text,text[]);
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

-- Retain the strongest replay barrier when returning to a single-cutoff reader.
UPDATE tenant_accounts SET memory_cutoff=greatest(memory_cutoff,memory_write_cutoff,memory_history_cutoff,memory_access_cutoff)
 WHERE memory_write_cutoff IS NOT NULL OR memory_history_cutoff IS NOT NULL OR memory_access_cutoff IS NOT NULL;
ALTER TABLE tenant_accounts DROP COLUMN IF EXISTS memory_access_cutoff, DROP COLUMN IF EXISTS memory_write_cutoff, DROP COLUMN IF EXISTS memory_history_cutoff;
