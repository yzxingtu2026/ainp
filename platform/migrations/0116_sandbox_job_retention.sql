-- NULL distinguishes pre-upgrade jobs from fully retained empty output.
ALTER TABLE sandbox_jobs
 ADD COLUMN IF NOT EXISTS command_full bytea,
 ADD COLUMN IF NOT EXISTS stdout_full bytea,
 ADD COLUMN IF NOT EXISTS stderr_full bytea;
