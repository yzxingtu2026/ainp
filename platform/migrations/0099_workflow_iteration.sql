ALTER TABLE workflow_node_runs
    ADD COLUMN IF NOT EXISTS parent_run_id text,
    ADD COLUMN IF NOT EXISTS item_index integer;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'workflow_node_runs'::regclass AND conname = 'ck_workflow_node_item') THEN
        ALTER TABLE workflow_node_runs ADD CONSTRAINT ck_workflow_node_item CHECK (
            (parent_run_id IS NULL AND item_index IS NULL) OR
            (parent_run_id IS NOT NULL AND item_index IS NOT NULL AND item_index >= 0)
        );
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'workflow_node_runs'::regclass AND conname = 'fk_workflow_node_parent') THEN
        ALTER TABLE workflow_node_runs ADD CONSTRAINT fk_workflow_node_parent FOREIGN KEY (tenant_id, run_id, parent_run_id)
            REFERENCES workflow_node_runs (tenant_id, run_id, id);
    END IF;
END $$;

DROP INDEX IF EXISTS ux_workflow_node_run_node;
CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_node_run_node ON workflow_node_runs (tenant_id, run_id, node_id)
    WHERE parent_run_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_node_run_item ON workflow_node_runs (tenant_id, run_id, parent_run_id, item_index, node_id)
    WHERE parent_run_id IS NOT NULL;
