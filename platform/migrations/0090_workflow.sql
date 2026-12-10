CREATE TABLE IF NOT EXISTS workflows (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    code varchar(128) NOT NULL,
    name varchar(200) NOT NULL,
    description text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT false,
    published_version_id text,
    revision bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, code)
);

CREATE TABLE IF NOT EXISTS workflow_versions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    workflow_id text NOT NULL,
    number bigint NOT NULL CHECK (number > 0),
    status text NOT NULL CHECK (status IN ('draft','published')),
    graph_json jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, workflow_id, id),
    UNIQUE (tenant_id, workflow_id, number),
    FOREIGN KEY (tenant_id, workflow_id) REFERENCES workflows (tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_workflow_single_draft
    ON workflow_versions (tenant_id, workflow_id) WHERE status = 'draft';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'workflows'::regclass AND conname = 'fk_workflow_published_version') THEN
        ALTER TABLE workflows ADD CONSTRAINT fk_workflow_published_version
            FOREIGN KEY (tenant_id, id, published_version_id)
            REFERENCES workflow_versions (tenant_id, workflow_id, id);
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS workflow_runs (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    workflow_id text NOT NULL,
    version_id text NOT NULL,
    status text NOT NULL,
    input_json jsonb, output_json jsonb, error text,
    trigger_source text NOT NULL, triggered_by text NOT NULL,
    started_at timestamptz NOT NULL, finished_at timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, workflow_id, version_id)
        REFERENCES workflow_versions (tenant_id, workflow_id, id)
);
CREATE INDEX IF NOT EXISTS ix_workflow_runs_history ON workflow_runs (tenant_id, workflow_id, started_at DESC, id);

CREATE TABLE IF NOT EXISTS workflow_node_runs (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    run_id text NOT NULL,
    node_id text NOT NULL,
    status text NOT NULL,
    input_json jsonb, output_json jsonb, error text,
    started_at timestamptz NOT NULL, finished_at timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, run_id) REFERENCES workflow_runs (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS ix_workflow_node_runs_history ON workflow_node_runs (tenant_id, run_id, started_at, id);

CREATE OR REPLACE FUNCTION guard_published_workflow_version() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status = 'published' THEN
        RAISE EXCEPTION '已发布的工作流版本不可修改' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE TRIGGER guard_published_workflow_version
BEFORE UPDATE ON workflow_versions FOR EACH ROW
EXECUTE FUNCTION guard_published_workflow_version();
