-- Historical runs have no evidence of the workflow revision they tested.
ALTER TABLE workflow_runs ADD COLUMN IF NOT EXISTS draft_revision bigint;
