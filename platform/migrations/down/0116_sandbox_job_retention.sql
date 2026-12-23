-- Stop API/workers and export retained content before a schema rollback.
-- Refuse to discard retained records. A binary-only rollback can keep columns.
BEGIN;
LOCK TABLE sandbox_jobs IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
 IF EXISTS (SELECT FROM sandbox_jobs WHERE command_full IS NOT NULL
            OR stdout_full IS NOT NULL OR stderr_full IS NOT NULL) THEN
  RAISE EXCEPTION '0116 rollback would discard retained job records; export and explicitly clear retention columns first';
 END IF;
END $$;
ALTER TABLE sandbox_jobs DROP COLUMN command_full, DROP COLUMN stdout_full, DROP COLUMN stderr_full;
COMMIT;
