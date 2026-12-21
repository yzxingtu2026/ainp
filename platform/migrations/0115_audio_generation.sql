-- Older installations may lack either AI table or the CHECK from 0013.
DO $$
BEGIN
  IF to_regclass('ai_model_deployments') IS NOT NULL THEN
    ALTER TABLE ai_model_deployments
      DROP CONSTRAINT IF EXISTS ai_model_deployments_model_type_check,
      ADD CONSTRAINT ai_model_deployments_model_type_check
        CHECK (model_type IN ('chat','embedding','rerank','image','video','speech','audio','transcription'));
  END IF;
  IF to_regclass('ai_model_invocations') IS NOT NULL THEN
    ALTER TABLE ai_model_invocations
      DROP CONSTRAINT IF EXISTS ai_model_invocations_mode_check,
      ADD CONSTRAINT ai_model_invocations_mode_check
        CHECK (mode IN ('generate','stream','embedding','image','video','speech','audio')),
      ADD COLUMN IF NOT EXISTS audio_duration_ms bigint,
      ADD COLUMN IF NOT EXISTS input_characters bigint;
    ALTER TABLE ai_model_invocations
      DROP CONSTRAINT IF EXISTS ai_model_invocations_audio_duration_ms_check,
      DROP CONSTRAINT IF EXISTS ai_model_invocations_input_characters_check,
      ADD CONSTRAINT ai_model_invocations_audio_duration_ms_check CHECK (audio_duration_ms >= 0),
      ADD CONSTRAINT ai_model_invocations_input_characters_check CHECK (input_characters >= 0);
  END IF;
END $$;
