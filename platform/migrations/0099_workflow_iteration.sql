ALTER TABLE workflow_node_runs
    ADD COLUMN parent_run_id text,
    ADD COLUMN item_index integer,
    ADD CONSTRAINT ck_workflow_node_item CHECK (
        (parent_run_id IS NULL AND item_index IS NULL) OR
        (parent_run_id IS NOT NULL AND item_index IS NOT NULL AND item_index >= 0)
    ),
    ADD CONSTRAINT fk_workflow_node_parent FOREIGN KEY (tenant_id, run_id, parent_run_id)
        REFERENCES workflow_node_runs (tenant_id, run_id, id);

DROP INDEX ux_workflow_node_run_node;
CREATE UNIQUE INDEX ux_workflow_node_run_node ON workflow_node_runs (tenant_id, run_id, node_id)
    WHERE parent_run_id IS NULL;
CREATE UNIQUE INDEX ux_workflow_node_run_item ON workflow_node_runs (tenant_id, run_id, parent_run_id, item_index, node_id)
    WHERE parent_run_id IS NOT NULL;
