-- Development reset after the Eino session/stream and memory cutover.
-- Keep the set explicit: unrelated agent definitions, knowledge and tenant data survive.
TRUNCATE TABLE
  ai_memory_evidence,
  ai_memory_item_versions,
  ai_memory_projections,
  ai_memory_governance_decisions,
  ai_memory_relations,
  ai_memory_consolidation_batches,
  ai_memory_day_summaries,
  ai_memory_current_profiles,
  ai_memory_items,
  ai_memory_evaluations,
  ai_agent_run_events,
  ai_agent_steps,
  ai_page_capture_requests,
  ai_eino_checkpoints,
  ai_agent_runs,
  ai_context_snapshots,
  ai_messages,
  ai_conversation_tool_working_set,
  ai_conversations
CASCADE;

-- Historical migrations remain immutable; remove their retired schema here.
ALTER TABLE ai_messages DROP COLUMN IF EXISTS stream_id;
DROP TABLE IF EXISTS ai_assistant_stream_deltas;
DROP TABLE IF EXISTS ai_assistant_streams;
DELETE FROM tenant_setting_values WHERE setting_key = 'ai.agent_runtime_budget';
