-- Maintenance window only. Keep the fix for existing video deployments.
BEGIN;
DO $$
BEGIN
  IF to_regclass('ai_providers') IS NOT NULL THEN
    LOCK TABLE ai_providers IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM ai_providers WHERE protocols_json ?| ARRAY['ark_audio','bailian_tts']) THEN
      RAISE EXCEPTION '0115 rollback requires removing audio provider protocols first';
    END IF;
  END IF;
  IF to_regclass('ai_model_deployments') IS NOT NULL THEN
    ALTER TABLE ai_model_deployments
      DROP CONSTRAINT IF EXISTS ai_model_deployments_model_type_check,
      ADD CONSTRAINT ai_model_deployments_model_type_check
        CHECK (model_type IN ('chat','embedding','rerank','image','video','speech','transcription'));
  END IF;
  IF to_regclass('ai_model_invocations') IS NOT NULL THEN
    LOCK TABLE ai_model_invocations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM ai_model_invocations WHERE mode IN ('speech','audio')
               OR audio_duration_ms IS NOT NULL OR input_characters IS NOT NULL) THEN
      RAISE EXCEPTION '0115 rollback would discard audio invocation history';
    END IF;
    ALTER TABLE ai_model_invocations
      DROP CONSTRAINT IF EXISTS ai_model_invocations_mode_check,
      ADD CONSTRAINT ai_model_invocations_mode_check
        CHECK (mode IN ('generate','stream','embedding','image','video')),
      DROP COLUMN audio_duration_ms, DROP COLUMN input_characters;
  END IF;
END $$;
COMMIT;
