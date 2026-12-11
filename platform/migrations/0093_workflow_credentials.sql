CREATE TABLE IF NOT EXISTS workflow_credentials (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    name varchar(128) NOT NULL,
    origin text NOT NULL,
    mode text NOT NULL CHECK (mode IN ('bearer','header','query')),
    key text NOT NULL DEFAULT '',
    ciphertext text NOT NULL,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, name)
);
