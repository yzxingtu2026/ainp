CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_namespaces_pkey ON ai_memory_namespaces (tenant_id, user_id, scope_key);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_memory_native_item ON ai_memory_items (tenant_id, user_id, id);
