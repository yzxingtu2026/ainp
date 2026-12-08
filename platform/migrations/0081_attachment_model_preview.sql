-- Independent model-input preview derivative; original and thumb stay available on failure.
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_status VARCHAR(32);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_object_key VARCHAR(512);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_content_type VARCHAR(128);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_size BIGINT NOT NULL DEFAULT 0;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_source_sha256 VARCHAR(64);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_error VARCHAR(512);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_error_category VARCHAR(64);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_retryable BOOLEAN;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS preview_updated_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_attachments_preview_retry ON attachments (tenant_id, preview_status, preview_retryable);
ALTER TABLE attachments DROP CONSTRAINT IF EXISTS ck_attachments_preview_status;
ALTER TABLE attachments ADD CONSTRAINT ck_attachments_preview_status CHECK (preview_status IS NULL OR preview_status IN ('pending','ready','failed','skipped'));
