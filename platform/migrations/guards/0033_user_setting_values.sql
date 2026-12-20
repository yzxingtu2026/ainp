CREATE UNIQUE INDEX IF NOT EXISTS ux_users_tenant_id ON users (tenant_id, id);
