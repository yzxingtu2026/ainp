-- Export ai_memory_topic_changes and ai_memory_items before applying this
-- rollback in a production environment. The item facts are intentionally kept.
DROP TABLE IF EXISTS ai_memory_dream_touches;
DROP TABLE IF EXISTS ai_memory_coordination;
DROP TABLE IF EXISTS ai_memory_topic_changes;
DROP TABLE IF EXISTS ai_memory_topic_heads;
DROP TABLE IF EXISTS ai_memory_namespaces;
DROP TABLE IF EXISTS ai_memory_project_grants;
DROP INDEX IF EXISTS ux_ai_memory_native_item;
DROP INDEX IF EXISTS ux_ai_memory_native_agent;
DROP INDEX IF EXISTS ux_ai_memory_native_user;
