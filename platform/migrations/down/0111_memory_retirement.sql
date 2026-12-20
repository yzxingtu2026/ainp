-- Keep migrated Evaluation fences so a rollback cannot re-learn an old Run.
ALTER TABLE ai_memory_governance_decisions DROP CONSTRAINT ck_memory_current_decision;
CREATE INDEX IF NOT EXISTS idx_ai_memory_topic_heads_scope ON ai_memory_topic_heads(tenant_id,user_id,scope_key,path);
ALTER TABLE ai_memory_items ADD COLUMN prior_review_status varchar(24);
UPDATE ai_memory_items i SET prior_review_status=a.payload #>> '{}'
 FROM ai_memory_0111_archive a WHERE a.kind='status' AND a.tenant_id=i.tenant_id
 AND a.user_id=i.user_id AND a.id=i.id AND i.status='expired';
CREATE UNIQUE INDEX IF NOT EXISTS ux_tenant_accounts_tenant_id ON tenant_accounts(tenant_id,id);
-- Fresh Host databases may not have installed the historical 0029 index.
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_model_invocations_tenant_id ON ai_model_invocations(tenant_id,id);
CREATE TABLE ai_memory_consolidation_batches(
 id varchar(64) PRIMARY KEY,tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,status varchar(24) NOT NULL,
 watermark_at timestamptz,lease_owner varchar(128) NOT NULL DEFAULT '',lease_expires_at timestamptz,invocation_id varchar(64),
 plan_json jsonb NOT NULL DEFAULT '{}',attempts integer NOT NULL DEFAULT 0,error_category varchar(64) NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),UNIQUE(tenant_id,user_id),
 CHECK(status IN ('pending','running','completed','failed')),CHECK(attempts>=0),
 FOREIGN KEY(tenant_id,user_id) REFERENCES tenant_accounts(tenant_id,id) ON DELETE RESTRICT,
 FOREIGN KEY(tenant_id,invocation_id) REFERENCES ai_model_invocations(tenant_id,id) ON DELETE RESTRICT
);

INSERT INTO ai_memory_consolidation_batches
 SELECT (jsonb_populate_record(NULL::ai_memory_consolidation_batches,payload)).*
 FROM ai_memory_0111_archive WHERE kind='batch';
DROP TABLE ai_memory_0111_archive;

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
