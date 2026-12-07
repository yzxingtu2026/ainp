-- Expand the original invocation mode constraint for both Embedding and Image runtimes.
ALTER TABLE ai_model_invocations DROP CONSTRAINT IF EXISTS ai_model_invocations_mode_check;
ALTER TABLE ai_model_invocations ADD CONSTRAINT ai_model_invocations_mode_check
  CHECK (mode IN ('generate', 'stream', 'embedding', 'image'));
