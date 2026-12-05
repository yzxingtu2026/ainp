package tests

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"gorm.io/gorm"
)

func TestTenantCompositeConstraintMigrationContract(t *testing.T) {
	body, err := os.ReadFile("../migrations/0028_tenant_composite_constraints.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(body)
	for _, expected := range []string{
		"ux_users_tenant_id",
		"ux_ai_agents_tenant_id",
		"fk_user_roles_user_tenant",
		"fk_auth_sessions_user_tenant",
		"fk_ai_agent_versions_agent_tenant",
		"fk_ai_conversations_version_tenant",
		"fk_ai_messages_conversation_tenant",
		"fk_ai_stream_deltas_stream_tenant",
		"fk_ai_tool_confirmations_scope_tenant",
		"fk_ai_runs_trigger_tenant",
		"fk_ai_steps_run_tenant",
		"fk_ai_run_events_step_tenant",
	} {
		if !strings.Contains(sql, expected) {
			t.Fatalf("tenant composite migration is missing %s", expected)
		}
	}
	if strings.Contains(sql, "REFERENCES ai_agents (id)") || strings.Contains(sql, "REFERENCES ai_conversations (id)") {
		t.Fatal("tenant composite migration must not introduce single-column tenant-owned references")
	}
}

func TestTenantCompositeConstraintMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_tenant_constraints_" + uuid.NewString()[:8]
	if err = admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err = system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err = outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err = job.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err = ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	// Historical migrations must run against the schema names that existed at
	// their version, then 0054 advances the fixture to the current schema.
	restorePre0054AccountSchema(t, db)
	restorePre0074AssistantStreamSchema(t, db)
	applyTestMigration(t, db, "0028_tenant_composite_constraints.sql")
	applyTestMigration(t, db, "0054_tenant_accounts.sql")

	var count int64
	if err = db.Raw(`SELECT COUNT(*) FROM pg_constraint
WHERE connamespace = current_schema()::regnamespace
  AND conname IN ('fk_ai_agent_versions_agent_tenant','fk_ai_conversations_version_tenant','fk_ai_streams_conversation_tenant','fk_ai_stream_deltas_stream_tenant','fk_ai_runs_trigger_tenant','fk_tenant_account_roles_account_tenant')`).Scan(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 6 {
		t.Fatalf("tenant composite constraints installed = %d, want 6", count)
	}

	if err = db.Exec(`INSERT INTO tenants (id,name,status) VALUES ('tenant-a','A','enabled'),('tenant-b','B','enabled')`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO tenant_accounts (id,tenant_id,username,password_hash,status,auth_version) VALUES ('user-a','tenant-a','a','x','enabled',1)`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO ai_agents (id,tenant_id,code,name,description,source,visibility,status,current_version,revision) VALUES ('agent-b','tenant-b','b','B','','tenant','tenant','draft',0,1)`).Error; err != nil {
		t.Fatal(err)
	}
	err = db.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,content_hash,model_alias,tenant_instructions,generation_config,tool_policy,created_by)
VALUES ('version-cross','tenant-a','agent-b',1,'release','','default','','{}','{}','user-a')`).Error
	if err == nil {
		t.Fatal("composite foreign key accepted a cross-tenant agent version")
	}
	if !strings.Contains(err.Error(), "fk_ai_agent_versions_agent_tenant") {
		t.Fatalf("cross-tenant version failed for the wrong reason: %v", err)
	}
}

// Current AutoMigrate omits the retired stream tables. The 0028 regression
// fixture needs their pre-0074 shape so it can exercise the historical FKs.
func restorePre0074AssistantStreamSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, statement := range []string{
		`CREATE TABLE ai_assistant_streams (
			id varchar(64) PRIMARY KEY, tenant_id varchar(64) NOT NULL, conversation_id varchar(64) NOT NULL,
			idempotency_key varchar(191) NOT NULL, status varchar(16) NOT NULL, message_id varchar(64),
			created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), completed_at timestamptz,
			UNIQUE (tenant_id, conversation_id, idempotency_key),
			CONSTRAINT ck_ai_stream_status CHECK (status IN ('streaming','committed','failed','cancelled')),
			FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE RESTRICT
		)`,
		`CREATE TABLE ai_assistant_stream_deltas (
			id varchar(64) PRIMARY KEY, tenant_id varchar(64) NOT NULL, stream_id varchar(64) NOT NULL,
			cursor bigint NOT NULL, type varchar(64) NOT NULL, data bytea NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
			UNIQUE (tenant_id, stream_id, cursor),
			FOREIGN KEY (stream_id) REFERENCES ai_assistant_streams(id) ON DELETE RESTRICT
		)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("restore pre-0074 assistant stream schema: %v", err)
		}
	}
}
