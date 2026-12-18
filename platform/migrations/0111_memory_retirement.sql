-- Preserve the 0106 completion fence even if its worker stopped before
-- recording Evaluation. Never replace a completed evaluation or replay work.
INSERT INTO ai_memory_evaluations
 (id,tenant_id,user_id,conversation_id,run_id,agent_version_id,sequence_from,sequence_to,
  status,attempts,candidate_count,arguments_hash,error_category,created_at,updated_at,completed_at)
SELECT gen_random_uuid()::text,r.tenant_id,r.user_id,r.conversation_id,r.id,r.agent_version_id,
 0,0,'completed',1,0,'','native_memory',now(),now(),now()
FROM ai_agent_runs r
WHERE EXISTS (
 SELECT 1 FROM ai_memory_coordination k
 WHERE k.tenant_id=r.tenant_id AND k.user_id=r.user_id AND k.key='kv:native-run:'||r.id
 AND k.owner IS NULL AND k.value=convert_to('completed','UTF8')
 AND (k.expires_at IS NULL OR k.expires_at>now()))
ON CONFLICT (tenant_id,run_id) DO UPDATE SET status='completed',completed_at=now(),
 updated_at=now(),error_category='native_memory'
 WHERE ai_memory_evaluations.status<>'completed';

DELETE FROM ai_memory_coordination k USING ai_memory_evaluations v
 WHERE k.tenant_id=v.tenant_id AND k.user_id=v.user_id AND k.key='kv:native-run:'||v.run_id
 AND k.owner IS NULL AND k.value=convert_to('completed','UTF8') AND v.status='completed';

-- This archive has no application reader. Preserve prior statuses only for
-- older down migrations. Never copy the actual memory item or message body.
CREATE TABLE IF NOT EXISTS ai_memory_0111_archive (
 tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,
 kind text NOT NULL CHECK(kind IN ('batch','status')),id varchar(64) NOT NULL,
 payload jsonb NOT NULL, PRIMARY KEY(tenant_id,user_id,kind,id),
 FOREIGN KEY(tenant_id,user_id) REFERENCES tenant_accounts(tenant_id,id) ON DELETE RESTRICT
);
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema()
  AND table_name='ai_memory_items' AND column_name='prior_review_status') THEN
  INSERT INTO ai_memory_0111_archive
   SELECT tenant_id,user_id,'status',id,to_jsonb(prior_review_status)
   FROM ai_memory_items WHERE prior_review_status IS NOT NULL;
  ALTER TABLE ai_memory_items DROP COLUMN prior_review_status;
 END IF;
 IF to_regclass(format('%I.ai_memory_consolidation_batches',current_schema())) IS NOT NULL THEN
  INSERT INTO ai_memory_0111_archive SELECT tenant_id,user_id,'batch',id,to_jsonb(b)
   FROM ai_memory_consolidation_batches b;
  DROP TABLE ai_memory_consolidation_batches;
 END IF;
END $$;
-- Keep historic audit decisions intact but reject retired actions on new rows.
ALTER TABLE ai_memory_governance_decisions DROP CONSTRAINT IF EXISTS ck_memory_current_decision;
ALTER TABLE ai_memory_governance_decisions ADD CONSTRAINT ck_memory_current_decision
 CHECK (action IN ('supersede','revoke')) NOT VALID;
-- The topic head primary key already serves this exact lookup.
DROP INDEX IF EXISTS idx_ai_memory_topic_heads_scope;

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
 UPDATE ai_memory_0111_archive SET payload=jsonb_set(payload,'{plan_json}','{}'::jsonb)
  WHERE tenant_id=t AND user_id=u AND kind='batch' AND payload->'plan_json'<>'{}'::jsonb;
 UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_write_cutoff=clock_timestamp(),
  memory_history_cutoff=clock_timestamp() WHERE tenant_id=t AND id=u;
END $$;
