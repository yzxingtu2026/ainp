-- Preserve run history: reverting the old uniqueness rule requires an empty
-- child history. Restore the pre-upgrade backup if iteration runs already exist.
BEGIN;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM workflow_node_runs WHERE parent_run_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Iteration node run history exists; restore the pre-upgrade backup';
    END IF;
END $$;
DROP INDEX ux_workflow_node_run_item;
DROP INDEX ux_workflow_node_run_node;
ALTER TABLE workflow_node_runs DROP COLUMN item_index, DROP COLUMN parent_run_id;
CREATE UNIQUE INDEX ux_workflow_node_run_node ON workflow_node_runs (tenant_id, run_id, node_id);
COMMIT;
