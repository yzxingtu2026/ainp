CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_knowledge_documents_base_id ON ai_knowledge_documents (tenant_id, knowledge_base_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_knowledge_index_versions_tenant_id ON ai_knowledge_index_versions (tenant_id, id);
