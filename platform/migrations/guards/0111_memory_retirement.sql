CREATE UNIQUE INDEX IF NOT EXISTS ux_tenant_accounts_tenant_id ON tenant_accounts (tenant_id, id);
