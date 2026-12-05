-- Suggested temporary schema for Issue #6; not a production migration.
CREATE TABLE eino_poc_checkpoints (
    tenant_id text NOT NULL,
    run_id text NOT NULL,
    checkpoint_id text NOT NULL,
    payload bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, run_id, checkpoint_id)
);
CREATE INDEX eino_poc_checkpoints_updated_at_idx ON eino_poc_checkpoints (updated_at);
-- Production adoption should use a schema-version column and lifecycle cleanup
-- after the run reaches a terminal state or the checkpoint TTL expires.
