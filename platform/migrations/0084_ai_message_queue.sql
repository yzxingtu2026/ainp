ALTER TABLE ai_messages DROP CONSTRAINT ck_ai_messages_status,
    ADD CONSTRAINT ck_ai_messages_status CHECK (status IN ('queued','pending','committed','failed','cancelled'));

CREATE INDEX IF NOT EXISTS idx_ai_messages_conversation_status ON ai_messages (conversation_id, status);
