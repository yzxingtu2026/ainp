ALTER TABLE attachments
    ADD COLUMN IF NOT EXISTS video_duration_ms bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS video_width integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS video_height integer NOT NULL DEFAULT 0;
