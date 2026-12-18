-- Atomic, per-Run recall receipt. Only controlled item/evidence references.
ALTER TABLE ai_agent_runs ADD COLUMN IF NOT EXISTS memory_recall_refs jsonb NOT NULL DEFAULT '[]';
CREATE INDEX IF NOT EXISTS idx_memory_read_active
 ON ai_memory_items (tenant_id,user_id,project_id,agent_id,attribute_key,recorded_at DESC)
 WHERE status='active' AND sensitivity='normal' AND forgotten_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_memory_read_vector
 ON ai_memory_projections (tenant_id,user_id,model_alias,updated_at DESC,item_id,item_revision)
 WHERE kind='vector' AND status='ready' AND vector_json IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_memory_read_fts
 ON ai_memory_projections USING gin(to_tsvector('simple',search_text))
 WHERE kind='fts' AND status='ready';
