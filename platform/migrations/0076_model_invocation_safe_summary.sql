ALTER TABLE ai_model_invocations
    ADD COLUMN IF NOT EXISTS safe_summary VARCHAR(255) NOT NULL DEFAULT '';
