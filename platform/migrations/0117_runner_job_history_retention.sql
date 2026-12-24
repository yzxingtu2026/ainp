-- Runner IDs remain in retained job history after a runner is deleted.
ALTER TABLE sandbox_jobs
    DROP CONSTRAINT IF EXISTS sandbox_jobs_tenant_id_runner_id_fkey;
