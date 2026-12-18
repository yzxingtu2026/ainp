-- Cursors acknowledge individual source snapshots, never a wall-clock range.
CREATE TABLE IF NOT EXISTS ai_memory_dream_cursors (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 item_id varchar(64) NOT NULL, mode varchar(16) NOT NULL CHECK(mode IN ('incremental','deep')),
 item_revision bigint NOT NULL, source_hash varchar(64) NOT NULL, processed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id,item_id,mode),
 FOREIGN KEY(tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key),
 FOREIGN KEY(tenant_id,user_id,item_id) REFERENCES ai_memory_items(tenant_id,user_id,id)
);
CREATE TABLE IF NOT EXISTS ai_memory_dream_notes (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 id varchar(64) NOT NULL, kind varchar(24) NOT NULL, title varchar(128) NOT NULL, summary text NOT NULL,
 sources jsonb NOT NULL CHECK(jsonb_typeof(sources)='array' AND jsonb_array_length(sources)>0),
 confidence varchar(16) NOT NULL CHECK(confidence IN ('observed','confirmed','derived')),
 policy_version varchar(64) NOT NULL, invocation_id varchar(64), content_hash varchar(64) NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz,
 PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key)
);
CREATE INDEX IF NOT EXISTS idx_memory_dream_scope ON ai_memory_dream_notes(tenant_id,user_id,scope_key,created_at DESC);
CREATE INDEX IF NOT EXISTS idx_memory_dream_evidence ON ai_memory_evidence(tenant_id,user_id,item_id,id);
CREATE INDEX IF NOT EXISTS idx_memory_dream_expiry ON ai_memory_items(tenant_id,user_id,expires_at,valid_to) WHERE status IN ('active','observing');
-- An extra independent quote can reinforce a fact without changing its
-- revision. Invalidate both streams transactionally, even on late delivery.
CREATE OR REPLACE FUNCTION ai_memory_dream_evidence_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP <> 'INSERT' THEN
  DELETE FROM ai_memory_dream_cursors WHERE tenant_id=OLD.tenant_id AND user_id=OLD.user_id AND item_id=OLD.item_id;
 END IF;
 IF TG_OP <> 'DELETE' THEN
  DELETE FROM ai_memory_dream_cursors WHERE tenant_id=NEW.tenant_id AND user_id=NEW.user_id AND item_id=NEW.item_id;
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS memory_dream_evidence_changed ON ai_memory_evidence;
CREATE TRIGGER memory_dream_evidence_changed AFTER INSERT OR UPDATE OR DELETE ON ai_memory_evidence
 FOR EACH ROW EXECUTE FUNCTION ai_memory_dream_evidence_changed();

-- Derived readers and publishers resolve evidence under the same live scope.
CREATE OR REPLACE VIEW ai_memory_dream_sources AS
SELECT i.tenant_id,i.user_id,i.id AS item_id,src.evidence_json,src.latest
FROM ai_memory_items i JOIN tenant_accounts account ON account.tenant_id=i.tenant_id AND account.id=i.user_id
JOIN LATERAL (
 SELECT jsonb_agg(jsonb_build_object('id',e.id,'revision',e.source_revision,'hash',e.content_hash,'conversation',coalesce(e.conversation_id,'')) ORDER BY e.id) evidence_json, max(e.created_at) latest
 FROM ai_memory_evidence e
 LEFT JOIN ai_agent_runs r ON r.tenant_id=e.tenant_id AND r.id=e.run_id AND r.user_id=e.user_id AND r.status='completed'
 AND r.conversation_id=e.conversation_id AND r.trigger_message_id=e.message_id AND r.agent_version_id=e.agent_version_id AND r.auth_version=account.auth_version
 LEFT JOIN ai_conversations c ON c.tenant_id=r.tenant_id AND c.id=r.conversation_id AND c.owner_user_id=r.user_id
 AND c.status='active' AND c.purpose='workspace' AND NOT c.temporary AND c.agent_id=e.agent_id AND c.agent_version_id=r.agent_version_id
 AND c.memory_project_id IS NOT DISTINCT FROM i.project_id
 LEFT JOIN ai_agents a ON a.tenant_id=c.tenant_id AND a.id=c.agent_id AND a.status='enabled'
 AND (a.visibility='tenant' OR a.owner_user_id=e.user_id) AND (i.agent_id IS NULL OR i.agent_id=a.id)
 LEFT JOIN ai_agent_versions v ON v.tenant_id=a.tenant_id AND v.agent_id=a.id AND v.id=e.agent_version_id AND v.memory_policy->>'enabled'='true'
 LEFT JOIN ai_messages m ON m.tenant_id=c.tenant_id AND m.id=e.message_id AND m.conversation_id=c.id
 AND m.role='user' AND m.status='committed' AND (m.author_user_id IS NULL OR m.author_user_id=e.user_id)
 AND (account.memory_cutoff IS NULL OR m.committed_at>account.memory_cutoff)
 WHERE e.tenant_id=i.tenant_id AND e.user_id=i.user_id AND e.item_id=i.id
 HAVING count(*)>0 AND bool_and(coalesce(e.revoked_at IS NULL AND e.source_kind='user_statement'
 AND (e.actor_user_id=i.user_id OR (e.actor_user_id IS NULL AND m.author_user_id=i.user_id)) AND e.source_revision>0 AND e.content_hash<>''
 AND ((m.id IS NOT NULL AND v.id IS NOT NULL) OR
 (e.run_id IS NULL AND e.message_id IS NULL AND e.conversation_id IS NULL AND (i.policy_json IS NULL OR EXISTS (
 SELECT 1 FROM ai_memory_governance_decisions d WHERE d.tenant_id=i.tenant_id AND d.user_id=i.user_id AND d.item_id=i.id AND d.reason='user_correction')))), false))
) src ON true
WHERE account.status='enabled' AND (account.memory_cutoff IS NULL OR i.observed_at>account.memory_cutoff)
 AND i.status='active' AND i.sensitivity='normal' AND i.forgotten_at IS NULL
 AND (i.valid_from IS NULL OR i.valid_from<=statement_timestamp()) AND (i.valid_to IS NULL OR i.valid_to>statement_timestamp())
 AND (i.expires_at IS NULL OR i.expires_at>statement_timestamp())
 AND (i.project_id IS NULL OR EXISTS (SELECT 1 FROM ai_memory_project_grants g WHERE g.tenant_id=i.tenant_id AND g.user_id=i.user_id AND g.project_id=i.project_id AND g.revoked_at IS NULL))
 AND (i.agent_id IS NULL OR EXISTS (SELECT 1 FROM ai_agents a WHERE a.tenant_id=i.tenant_id AND a.id=i.agent_id AND a.status='enabled' AND (a.visibility='tenant' OR a.owner_user_id=i.user_id)))
;

-- Only original facts are selectable. A note loses its entire index entry
-- when any supporting version or evidence set changes, even before a job runs.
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
