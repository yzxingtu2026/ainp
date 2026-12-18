DROP INDEX IF EXISTS idx_memory_read_fts;
DROP INDEX IF EXISTS idx_memory_read_vector;
DROP INDEX IF EXISTS idx_memory_read_active;
ALTER TABLE ai_agent_runs DROP COLUMN IF EXISTS memory_recall_refs;
