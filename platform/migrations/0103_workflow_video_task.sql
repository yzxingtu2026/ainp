-- One submission per existing (tenant, run, node, parent, item) identity.
-- NULL preserves historical nodes, including interrupted pre-upgrade runs.
ALTER TABLE workflow_node_runs
    ADD COLUMN IF NOT EXISTS video_task jsonb,
    ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 0;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='workflow_node_runs'::regclass AND conname='ck_workflow_video_task') THEN
        ALTER TABLE workflow_node_runs ADD CONSTRAINT ck_workflow_video_task CHECK (
            video_task IS NULL OR (
                jsonb_typeof(video_task) = 'object'
                AND (video_task->>'task_id' = id) IS TRUE
                AND (video_task->>'stage' IN ('submitting','submitted','queued','generating','downloading','saving',
                                             'completed','failed','cancelled','expired','unknown')) IS TRUE
            )
        );
    END IF;
END $$;
CREATE INDEX IF NOT EXISTS ix_workflow_video_invocation
    ON workflow_node_runs (tenant_id, (video_task->>'invocation_id')) WHERE video_task IS NOT NULL;
CREATE INDEX IF NOT EXISTS ix_workflow_video_run
    ON workflow_node_runs (tenant_id, run_id, started_at, id) WHERE video_task IS NOT NULL;
