-- stream_id was removed in 0074. The remaining GORM tag briefly created a
-- tenant-only unique index on fresh schemas; remove it on existing databases.
DROP INDEX IF EXISTS ux_ai_message_stream;
