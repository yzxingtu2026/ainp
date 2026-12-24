-- Restoring the reference for existing historical jobs would either fail after a
-- runner deletion or require deleting retained history. NOT VALID preserves the
-- historical rows while enforcing the relationship for all subsequent writes.
CREATE UNIQUE INDEX IF NOT EXISTS sandbox_runners_tenant_id_id_key ON sandbox_runners (tenant_id, id);
ALTER TABLE sandbox_jobs
    ADD CONSTRAINT sandbox_jobs_tenant_id_runner_id_fkey
    FOREIGN KEY (tenant_id, runner_id) REFERENCES sandbox_runners(tenant_id, id)
    NOT VALID;
