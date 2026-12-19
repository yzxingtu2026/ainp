-- Rollback keeps facts, notes and fact cursors. Trace refs inside mixed
-- notes lose their live fence, so the restored 0109 view drops them from
-- the native topic index until a forward upgrade revalidates them.
CREATE OR REPLACE VIEW ai_memory_dream_topics AS
SELECT DISTINCT ON(n.tenant_id,n.user_id,n.scope_key,i.id)
 n.tenant_id,n.user_id,n.scope_key,'dream/'||i.type||'-'||md5(i.id)||'.md' AS path,
 i.id AS item_id,i.revision,encode(sha256(convert_to(i.content,'UTF8')),'hex') AS content_hash,
 n.created_at AS updated_at
FROM ai_memory_dream_notes n CROSS JOIN LATERAL jsonb_array_elements(n.sources) ref
JOIN ai_memory_items i ON i.id=ref->>'id'
WHERE i.tenant_id=n.tenant_id AND i.user_id=n.user_id AND n.kind='topic'
 AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(n.sources) r WHERE NOT EXISTS (
 SELECT 1 FROM ai_memory_dream_sources s JOIN ai_memory_dream_cursors c USING(tenant_id,user_id,item_id)
 WHERE s.tenant_id=n.tenant_id AND s.user_id=n.user_id AND s.item_id=r->>'id'
 AND c.scope_key=n.scope_key AND c.source_hash=r->>'hash' AND c.item_revision=(r->>'revision')::bigint
 AND EXISTS (SELECT 1 FROM ai_memory_items current_item WHERE current_item.tenant_id=s.tenant_id
 AND current_item.user_id=s.user_id AND current_item.id=s.item_id AND current_item.revision=c.item_revision)))
ORDER BY n.tenant_id,n.user_id,n.scope_key,i.id,n.created_at DESC;
DROP VIEW IF EXISTS ai_memory_dream_run_sources;
DROP INDEX IF EXISTS idx_memory_dream_run_scope;
DROP TABLE IF EXISTS ai_memory_dream_run_cursors;
