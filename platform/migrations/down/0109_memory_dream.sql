DROP VIEW IF EXISTS ai_memory_dream_topics;
DROP VIEW IF EXISTS ai_memory_dream_sources;
DROP TRIGGER IF EXISTS memory_dream_evidence_changed ON ai_memory_evidence;
DROP FUNCTION IF EXISTS ai_memory_dream_evidence_changed();
DROP INDEX IF EXISTS idx_memory_dream_expiry;
DROP INDEX IF EXISTS idx_memory_dream_evidence;
DROP TABLE IF EXISTS ai_memory_dream_notes;
DROP TABLE IF EXISTS ai_memory_dream_cursors;
