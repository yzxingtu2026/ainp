-- #306: complete task tool trajectories become Dream evidence. Cursors
-- acknowledge one immutable run trace snapshot; the trajectory body itself
-- stays in canonical messages and tool invocations, never copied here.
CREATE TABLE IF NOT EXISTS ai_memory_dream_run_cursors (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 run_id varchar(64) NOT NULL, mode varchar(16) NOT NULL CHECK(mode IN ('incremental','deep')),
 run_revision bigint NOT NULL, trace_hash varchar(64) NOT NULL, processed_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id,run_id,mode),
 FOREIGN KEY(tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key),
 FOREIGN KEY(tenant_id,run_id) REFERENCES ai_agent_runs(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_memory_dream_run_scope ON ai_memory_dream_run_cursors(tenant_id,user_id,scope_key,processed_at DESC);

-- A task trace is selectable only while the same live fences that guard a
-- user statement still hold: enabled account and agent, committed personal
-- trigger after the forget watermark, non-temporary workspace conversation,
-- memory-enabled frozen version, valid project grant and no forget receipt.
CREATE OR REPLACE VIEW ai_memory_dream_run_sources AS
SELECT r.tenant_id,r.user_id,r.id AS run_id,r.conversation_id,r.agent_version_id,
 c.agent_id,c.memory_project_id AS project_id,v.memory_policy AS policy_json,
 r.trigger_message_id,m.committed_at AS triggered_at
FROM ai_agent_runs r
JOIN tenant_accounts account ON account.tenant_id=r.tenant_id AND account.id=r.user_id AND account.status='enabled'
JOIN ai_conversations c ON c.tenant_id=r.tenant_id AND c.id=r.conversation_id AND c.owner_user_id=r.user_id
 AND c.status='active' AND c.purpose='workspace' AND NOT c.temporary AND c.agent_version_id=r.agent_version_id
JOIN ai_agents a ON a.tenant_id=c.tenant_id AND a.id=c.agent_id AND a.status='enabled'
 AND (a.visibility='tenant' OR a.owner_user_id=r.user_id)
JOIN ai_agent_versions v ON v.tenant_id=a.tenant_id AND v.agent_id=a.id AND v.id=r.agent_version_id
 AND v.memory_policy->>'enabled'='true'
JOIN ai_messages m ON m.tenant_id=r.tenant_id AND m.id=r.trigger_message_id AND m.conversation_id=r.conversation_id
 AND m.role='user' AND m.status='committed' AND (m.author_user_id IS NULL OR m.author_user_id=r.user_id)
 AND (account.memory_cutoff IS NULL OR m.committed_at>account.memory_cutoff)
WHERE r.status='completed' AND r.workflow_run_id IS NULL AND r.auth_version=account.auth_version
 AND (c.memory_project_id IS NULL OR EXISTS (
  SELECT 1 FROM ai_memory_project_grants g WHERE g.tenant_id=r.tenant_id AND g.user_id=r.user_id
  AND g.project_id=c.memory_project_id AND g.revoked_at IS NULL))
 AND EXISTS (
  SELECT 1 FROM ai_tool_invocations i WHERE i.tenant_id=r.tenant_id AND i.agent_run_id=r.id AND i.principal_id=r.user_id)
 AND NOT EXISTS (
  SELECT 1 FROM ai_memory_forget_receipts f WHERE f.tenant_id=r.tenant_id AND f.user_id=r.user_id AND f.run_id=r.id);

-- Topic notes may now mix fact refs and task trace refs. Every referenced
-- snapshot must still be acknowledged under its own live source fence.
CREATE OR REPLACE VIEW ai_memory_dream_topics AS
SELECT DISTINCT ON(n.tenant_id,n.user_id,n.scope_key,i.id)
 n.tenant_id,n.user_id,n.scope_key,'dream/'||i.type||'-'||md5(i.id)||'.md' AS path,
 i.id AS item_id,i.revision,encode(sha256(convert_to(i.content,'UTF8')),'hex') AS content_hash,
 n.created_at AS updated_at
FROM ai_memory_dream_notes n CROSS JOIN LATERAL jsonb_array_elements(n.sources) ref
JOIN ai_memory_items i ON i.id=ref->>'id' AND NOT coalesce((ref->>'trace')::boolean,false)
WHERE i.tenant_id=n.tenant_id AND i.user_id=n.user_id AND n.kind='topic'
 AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(n.sources) r WHERE
  CASE WHEN coalesce((r->>'trace')::boolean,false) THEN
   NOT EXISTS (
    SELECT 1 FROM ai_memory_dream_run_sources s JOIN ai_memory_dream_run_cursors c USING(tenant_id,user_id,run_id)
    WHERE s.tenant_id=n.tenant_id AND s.user_id=n.user_id AND s.run_id=r->>'id'
    AND c.scope_key=n.scope_key AND c.trace_hash=r->>'hash' AND c.run_revision=(r->>'revision')::bigint
    AND EXISTS (SELECT 1 FROM ai_agent_runs current_run WHERE current_run.tenant_id=s.tenant_id
     AND current_run.id=s.run_id AND current_run.status='completed' AND current_run.conversation_revision=c.run_revision))
  ELSE
   NOT EXISTS (
    SELECT 1 FROM ai_memory_dream_sources s JOIN ai_memory_dream_cursors c USING(tenant_id,user_id,item_id)
    WHERE s.tenant_id=n.tenant_id AND s.user_id=n.user_id AND s.item_id=r->>'id'
    AND c.scope_key=n.scope_key AND c.source_hash=r->>'hash' AND c.item_revision=(r->>'revision')::bigint
    AND EXISTS (SELECT 1 FROM ai_memory_items current_item WHERE current_item.tenant_id=s.tenant_id
     AND current_item.user_id=s.user_id AND current_item.id=s.item_id AND current_item.revision=c.item_revision))
  END)
ORDER BY n.tenant_id,n.user_id,n.scope_key,i.id,n.created_at DESC;
