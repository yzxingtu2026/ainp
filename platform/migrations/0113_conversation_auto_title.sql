-- Existing titles have unknown provenance and must be preserved.
ALTER TABLE ai_conversations ADD COLUMN IF NOT EXISTS auto_title_state varchar(16) NOT NULL DEFAULT '';
ALTER TABLE ai_conversations ADD COLUMN IF NOT EXISTS auto_title_claimed_at timestamptz NULL;
ALTER TABLE ai_conversations DROP CONSTRAINT IF EXISTS ck_ai_conversations_auto_title;
ALTER TABLE ai_conversations ADD CONSTRAINT ck_ai_conversations_auto_title CHECK (auto_title_state IN ('', 'pending', 'generating'));
