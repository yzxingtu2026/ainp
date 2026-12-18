-- Topic heads are rebuildable pointers into ai_memory_items; item content is
-- the only durable memory fact. Namespace rows serialize writes across workers.
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_memory_native_user ON tenant_accounts(tenant_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_memory_native_agent ON ai_agents(tenant_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_memory_native_item ON ai_memory_items(tenant_id,user_id,id);
CREATE TABLE IF NOT EXISTS ai_memory_namespaces (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 agent_id varchar(64), project_id varchar(128), organization_id varchar(128),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,user_id,scope_key),
 FOREIGN KEY (tenant_id,user_id) REFERENCES tenant_accounts(tenant_id,id) ON DELETE RESTRICT,
 FOREIGN KEY (tenant_id,agent_id) REFERENCES ai_agents(tenant_id,id) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS ai_memory_project_grants (
 tenant_id varchar(64) NOT NULL, project_id varchar(128) NOT NULL, user_id varchar(64) NOT NULL,
 revoked_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,project_id,user_id),
 FOREIGN KEY (tenant_id,user_id) REFERENCES tenant_accounts(tenant_id,id) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS ai_memory_topic_heads (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 path varchar(512) NOT NULL, item_id varchar(64) NOT NULL, revision bigint NOT NULL CHECK (revision > 0),
 content_hash varchar(64) NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,user_id,scope_key,path),
 FOREIGN KEY (tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key) ON DELETE RESTRICT,
 FOREIGN KEY (tenant_id,user_id,item_id) REFERENCES ai_memory_items(tenant_id,user_id,id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS idx_ai_memory_topic_heads_scope ON ai_memory_topic_heads(tenant_id,user_id,scope_key,path);
CREATE TABLE IF NOT EXISTS ai_memory_topic_changes (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 idempotency_key varchar(191) NOT NULL, path varchar(512) NOT NULL,
 revision bigint NOT NULL CHECK (revision > 0), item_id varchar(64) NOT NULL,
 previous_hash varchar(64) NOT NULL DEFAULT '', content_hash varchar(64) NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,user_id,scope_key,idempotency_key),
 UNIQUE (tenant_id,user_id,scope_key,path,revision),
 FOREIGN KEY (tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key) ON DELETE RESTRICT,
 FOREIGN KEY (tenant_id,user_id,item_id) REFERENCES ai_memory_items(tenant_id,user_id,id) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS ai_memory_coordination (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 key varchar(512) NOT NULL, value bytea, owner varchar(128), expires_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,user_id,scope_key,key),
 FOREIGN KEY (tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS ai_memory_dream_touches (
 tenant_id varchar(64) NOT NULL, user_id varchar(64) NOT NULL, scope_key varchar(64) NOT NULL,
 session_id varchar(128) NOT NULL, touched_at timestamptz NOT NULL,
 PRIMARY KEY (tenant_id,user_id,scope_key,session_id),
 FOREIGN KEY (tenant_id,user_id,scope_key) REFERENCES ai_memory_namespaces(tenant_id,user_id,scope_key) ON DELETE RESTRICT
);
