-- Durable, tenant-owned background tasks. The kind is deliberately separate
-- from the executor key so future declarative tasks can use this table.
-- Fresh AutoMigrate schemas do not run the older composite-constraint migration.
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_conversations_tenant_id ON ai_conversations (tenant_id,id);
CREATE TABLE IF NOT EXISTS ai_background_tasks (
  id varchar(64) PRIMARY KEY,
  tenant_id varchar(64) NOT NULL,
  principal_id varchar(64) NOT NULL,
  principal_kind varchar(128) NOT NULL,
  client_surface varchar(128) NOT NULL DEFAULT '',
  audience varchar(255) NOT NULL DEFAULT '',
  session_id varchar(64) NOT NULL DEFAULT '',
  auth_version bigint NOT NULL,
  conversation_id varchar(64),
  run_id varchar(64),
  invocation_id varchar(64),
  tool_call_id varchar(128) NOT NULL DEFAULT '',
  kind varchar(24) NOT NULL,
  task_type varchar(128) NOT NULL,
  delivery_mode varchar(16) NOT NULL,
  status varchar(24) NOT NULL,
  progress integer NOT NULL DEFAULT 0,
  attempt integer NOT NULL DEFAULT 0,
  lease_owner varchar(64) NOT NULL DEFAULT '',
  lease_expires_at timestamptz,
  result_ref varchar(255) NOT NULL DEFAULT '',
  safe_summary varchar(255) NOT NULL DEFAULT '',
  error_category varchar(64) NOT NULL DEFAULT '',
  payload_json jsonb NOT NULL DEFAULT '{}'::jsonb,
  deadline_at timestamptz NOT NULL,
  started_at timestamptz,
  finished_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_ai_background_task_kind CHECK (kind IN ('executed')),
  CONSTRAINT ck_ai_background_task_delivery CHECK (delivery_mode IN ('wait','detached')),
  CONSTRAINT ck_ai_background_task_status CHECK (status IN ('queued','running','completed','failed','cancelled','timed_out')),
  CONSTRAINT ck_ai_background_task_progress CHECK (progress BETWEEN 0 AND 100),
  CONSTRAINT ck_ai_background_task_attempt CHECK (attempt BETWEEN 0 AND 3),
  CONSTRAINT ck_ai_background_task_wait CHECK (delivery_mode <> 'wait' OR (run_id IS NOT NULL AND invocation_id IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_background_tasks_tenant_id ON ai_background_tasks (tenant_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_ai_background_tasks_invocation ON ai_background_tasks (tenant_id,invocation_id) WHERE invocation_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_ai_background_tasks_owner ON ai_background_tasks (tenant_id,principal_id,status,created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_background_tasks_conversation ON ai_background_tasks (tenant_id,conversation_id,created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_background_tasks_lease ON ai_background_tasks (status,lease_expires_at);
ALTER TABLE ai_background_tasks
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_kind,
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_delivery,
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_status,
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_progress,
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_attempt,
  DROP CONSTRAINT IF EXISTS ck_ai_background_task_wait,
  DROP CONSTRAINT IF EXISTS fk_ai_background_tasks_conversation,
  DROP CONSTRAINT IF EXISTS fk_ai_background_tasks_run,
  DROP CONSTRAINT IF EXISTS fk_ai_background_tasks_invocation,
  ADD CONSTRAINT ck_ai_background_task_kind CHECK (kind IN ('executed')),
  ADD CONSTRAINT ck_ai_background_task_delivery CHECK (delivery_mode IN ('wait','detached')),
  ADD CONSTRAINT ck_ai_background_task_status CHECK (status IN ('queued','running','completed','failed','cancelled','timed_out')),
  ADD CONSTRAINT ck_ai_background_task_progress CHECK (progress BETWEEN 0 AND 100),
  ADD CONSTRAINT ck_ai_background_task_attempt CHECK (attempt BETWEEN 0 AND 3),
  ADD CONSTRAINT ck_ai_background_task_wait CHECK (delivery_mode <> 'wait' OR (run_id IS NOT NULL AND invocation_id IS NOT NULL)),
  ADD CONSTRAINT fk_ai_background_tasks_conversation FOREIGN KEY (tenant_id,conversation_id) REFERENCES ai_conversations (tenant_id,id) ON DELETE RESTRICT,
  ADD CONSTRAINT fk_ai_background_tasks_run FOREIGN KEY (tenant_id,run_id) REFERENCES ai_agent_runs (tenant_id,id) ON DELETE RESTRICT,
  ADD CONSTRAINT fk_ai_background_tasks_invocation FOREIGN KEY (tenant_id,invocation_id) REFERENCES ai_tool_invocations (tenant_id,id) ON DELETE RESTRICT;
