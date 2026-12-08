ALTER TABLE ai_model_invocations DROP CONSTRAINT IF EXISTS ai_model_invocations_mode_check;
ALTER TABLE ai_model_invocations ADD CONSTRAINT ai_model_invocations_mode_check
  CHECK (mode IN ('generate', 'stream', 'embedding', 'image', 'video'));
ALTER TABLE ai_model_invocations ADD COLUMN IF NOT EXISTS video_seconds bigint;
ALTER TABLE ai_model_invocations ADD CONSTRAINT ai_model_invocations_video_seconds_check
  CHECK (video_seconds IS NULL OR video_seconds >= 0);
