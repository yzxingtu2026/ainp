-- Never discard billing evidence. Roll back the application with the additive
-- columns left in place if any task has already been admitted.
BEGIN;
LOCK TABLE workflow_node_runs IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM workflow_node_runs WHERE video_task IS NOT NULL) THEN
        RAISE EXCEPTION 'workflow video task records exist; retain schema and reconcile before rollback';
    END IF;
END $$;
ALTER TABLE workflow_node_runs DROP COLUMN video_task, DROP COLUMN revision;
COMMIT;
