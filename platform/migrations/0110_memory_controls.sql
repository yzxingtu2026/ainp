UPDATE ai_memory_items SET prior_review_status='rejected',status='expired',revision=revision+1 WHERE status='rejected';
ALTER TABLE ai_memory_items DROP CONSTRAINT IF EXISTS ck_ai_memory_status;
ALTER TABLE ai_memory_items ADD CONSTRAINT ck_ai_memory_status CHECK (status IN ('observing','active','superseded','revoked','expired','deleted'));

-- Separate the cutoff for late writes from the visibility of existing facts.
ALTER TABLE tenant_accounts ADD COLUMN IF NOT EXISTS memory_write_cutoff timestamptz,
 ADD COLUMN IF NOT EXISTS memory_history_cutoff timestamptz,
 ADD COLUMN IF NOT EXISTS memory_access_cutoff timestamptz;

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
   UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_access_cutoff=clock_timestamp()
     WHERE tenant_id=coalesce(NEW.tenant_id,OLD.tenant_id) AND id=coalesce(NEW.account_id,OLD.account_id);
 END IF;
 RETURN NULL;
END $$;

CREATE TABLE IF NOT EXISTS ai_memory_forget_receipts (
 tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,run_id varchar(64) NOT NULL,
 deleted_count bigint NOT NULL CHECK(deleted_count>=0),created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id,run_id),
 FOREIGN KEY(tenant_id,user_id) REFERENCES tenant_accounts(tenant_id,id) ON DELETE CASCADE
);
CREATE OR REPLACE FUNCTION ai_memory_history_preference() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE was_on boolean := true; now_on boolean := true;
BEGIN
 IF coalesce(NEW.setting_key,OLD.setting_key) <> 'profile.runtime_preferences' THEN RETURN NULL; END IF;
 IF TG_OP <> 'INSERT' THEN was_on := coalesce((OLD.value_json->>'history_reference_enabled')::boolean,true); END IF;
 IF TG_OP <> 'DELETE' THEN now_on := coalesce((NEW.value_json->>'history_reference_enabled')::boolean,true); END IF;
 IF was_on IS DISTINCT FROM now_on THEN
  UPDATE tenant_accounts SET memory_history_cutoff=clock_timestamp(), memory_epoch=memory_epoch+1
   WHERE tenant_id=coalesce(NEW.tenant_id,OLD.tenant_id) AND id=coalesce(NEW.account_id,OLD.account_id);
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS memory_history_preference ON user_setting_values;
CREATE TRIGGER memory_history_preference AFTER INSERT OR UPDATE OR DELETE ON user_setting_values
 FOR EACH ROW EXECUTE FUNCTION ai_memory_history_preference();

-- A tenant restriction also fences queued work across disable/re-enable.
CREATE OR REPLACE FUNCTION ai_memory_tenant_preference() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE old_policy jsonb := '{}'; new_policy jsonb := '{}';
BEGIN
 IF coalesce(NEW.setting_key,OLD.setting_key)<>'ai.memory_policy' THEN RETURN NULL; END IF;
 IF TG_OP<>'INSERT' THEN old_policy:=OLD.value_json; END IF;
 IF TG_OP<>'DELETE' THEN new_policy:=NEW.value_json; END IF;
 IF old_policy IS DISTINCT FROM new_policy THEN
  UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_write_cutoff=clock_timestamp(),memory_history_cutoff=clock_timestamp()
   WHERE tenant_id=coalesce(NEW.tenant_id,OLD.tenant_id);
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS memory_tenant_preference ON tenant_setting_values;
CREATE TRIGGER memory_tenant_preference AFTER INSERT OR UPDATE OR DELETE ON tenant_setting_values
 FOR EACH ROW EXECUTE FUNCTION ai_memory_tenant_preference();

-- Forget only the selected assertions and the superseded facts they replaced.
-- Keep owner, evidence identifiers, hashes and revisions for audit and replay.
CREATE OR REPLACE FUNCTION ai_memory_erase(t text, u text, roots text[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE ids text[];
BEGIN
 WITH RECURSIVE parents(child,parent) AS (
  SELECT id,supersedes_item_id FROM ai_memory_items WHERE tenant_id=t AND user_id=u AND supersedes_item_id IS NOT NULL
  UNION ALL
  SELECT from_item_id,to_item_id FROM ai_memory_relations WHERE tenant_id=t AND user_id=u AND kind='supersedes'
 ), lineage(id) AS (
  SELECT id FROM ai_memory_items WHERE tenant_id=t AND user_id=u AND id=ANY(roots)
  UNION
  SELECT p.parent FROM parents p JOIN lineage l ON l.id=p.child
   JOIN ai_memory_items i ON i.id=p.parent AND i.tenant_id=t AND i.user_id=u AND i.status='superseded'
 ) SELECT array_agg(id) INTO ids FROM lineage;
 UPDATE ai_memory_items SET summary='',content='',attribute_value='',attribute_key='',
  forgotten_at=coalesce(forgotten_at,clock_timestamp()),
  revision=revision+CASE WHEN status='superseded' THEN 1 ELSE 0 END,
  status=CASE WHEN status='superseded' THEN 'deleted' ELSE status END
  WHERE tenant_id=t AND user_id=u AND id=ANY(ids);
 DELETE FROM ai_memory_item_versions WHERE tenant_id=t AND user_id=u AND item_id=ANY(ids);
 UPDATE ai_memory_evidence SET revoked_at=coalesce(revoked_at,clock_timestamp()),citation=''
  WHERE tenant_id=t AND user_id=u AND item_id=ANY(ids);
 DELETE FROM ai_memory_projections WHERE tenant_id=t AND user_id=u AND item_id=ANY(ids);
 DELETE FROM ai_memory_coordination kv WHERE kv.tenant_id=t AND kv.user_id=u AND kv.owner IS NULL
  AND EXISTS (SELECT 1 FROM ai_memory_topic_changes ch WHERE ch.tenant_id=t AND ch.user_id=u AND ch.scope_key=kv.scope_key AND ch.item_id=ANY(ids));
 DELETE FROM ai_memory_topic_heads WHERE tenant_id=t AND user_id=u AND item_id=ANY(ids);
 -- Requeue surviving sources of mixed notes. Unrelated namespaces keep their cursors.
 DELETE FROM ai_memory_dream_cursors c USING ai_memory_dream_notes n
  WHERE n.tenant_id=t AND n.user_id=u AND c.tenant_id=t AND c.user_id=u
   AND EXISTS (SELECT 1 FROM jsonb_array_elements(n.sources) r WHERE r->>'id'=ANY(ids))
   AND EXISTS (SELECT 1 FROM jsonb_array_elements(n.sources) r WHERE r->>'id'=c.item_id);
 DELETE FROM ai_memory_dream_notes WHERE tenant_id=t AND user_id=u
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(sources) r WHERE r->>'id'=ANY(ids));
 DELETE FROM ai_memory_day_summaries WHERE tenant_id=t AND user_id=u
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(source_items_json) r WHERE r->>'id'=ANY(ids));
 DELETE FROM ai_memory_current_profiles WHERE tenant_id=t AND user_id=u
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(source_items_json) r WHERE r->>'id'=ANY(ids));
 DELETE FROM ai_assistant_personalization_snapshots WHERE tenant_id=t AND account_id=u;
 UPDATE ai_memory_consolidation_batches SET plan_json='{}' WHERE tenant_id=t AND user_id=u AND plan_json<>'{}'::jsonb;
 UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_write_cutoff=clock_timestamp(),
  memory_history_cutoff=clock_timestamp() WHERE tenant_id=t AND id=u;
END $$;

-- Old correction responses in the Action replay cache included the full item.
DO $$ BEGIN
 IF to_regclass('idempotency_records') IS NOT NULL THEN
  UPDATE idempotency_records SET response_json=jsonb_build_object('id',response_json->>'id','status',response_json->>'status')
   WHERE action_id='ai.memory_correct' AND response_json IS NOT NULL AND response_json ? 'content';
 END IF;
END $$;

-- Earlier versions kept the body of a revoked assertion. Scrub those tombstones.
SELECT ai_memory_erase(tenant_id,user_id,array_agg(id::text)) FROM ai_memory_items
 WHERE status IN ('revoked','deleted') AND (summary<>'' OR content<>'') GROUP BY tenant_id,user_id;
