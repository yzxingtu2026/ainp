package tests

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"gorm.io/gorm"
)

func newMigrationRunnerDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_migrations_" + uuid.NewString()[:8]
	if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := audit.NewGormRecorder(db).AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMigrationRunnerAppliesCurrentSchemaOnce(t *testing.T) {
	db := newMigrationRunnerDB(t)
	if db.Migrator().HasIndex("ai_messages", "ux_ai_message_stream") {
		t.Fatal("fresh schema retained the retired message stream index")
	}
	if err := db.Exec(`INSERT INTO tenants (id,name,status) VALUES ('tenant-a','A','enabled')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision)
		VALUES ('conversation-a','tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1)`).Error; err != nil {
		t.Fatal(err)
	}
	insertMessages := func() {
		t.Helper()
		if err := db.Exec(`INSERT INTO ai_messages (id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key)
			VALUES ('m1','tenant-a','conversation-a','user','committed',1,'[]','m1'),
			       ('m2','tenant-a','conversation-a','assistant','committed',2,'[]','m2')`).Error; err != nil {
			t.Fatalf("same tenant must accept two messages: %v", err)
		}
	}
	insertMessages()

	first, err := migrations.Baseline(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Pending) != 0 || len(first.Applied) == 0 {
		t.Fatalf("unexpected first migration status: %#v", first)
	}
	repeatedBaseline, err := migrations.Baseline(db)
	if err != nil || len(repeatedBaseline.Pending) != 0 || len(repeatedBaseline.Applied) != len(first.Applied) {
		t.Fatalf("baseline retry was not idempotent: %#v %v", repeatedBaseline, err)
	}
	second, err := migrations.Up(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Pending) != 0 || len(second.Applied) != len(first.Applied) {
		t.Fatalf("migration rerun was not idempotent: %#v", second)
	}
	if db.Migrator().HasTable("ai_assistant_streams") || db.Migrator().HasTable("ai_assistant_stream_deltas") {
		t.Fatal("fresh install recreated retired assistant stream tables")
	}
	// Simulate tables left by the old schema and verify that the shared reset SQL
	// removes them and the retired setting on every invocation.
	if err := db.Exec("CREATE TABLE ai_assistant_streams (id varchar(64) PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE ai_assistant_stream_deltas (id varchar(64) PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_setting_values (id, tenant_id, setting_key, schema_version, value_json, revision, updated_by)
		VALUES ('retired-budget', 'test-tenant', 'ai.agent_runtime_budget', 1, '{}'::jsonb, 1, 'test')`).Error; err != nil {
		t.Fatal(err)
	}
	// 0111 retired and dropped the batch table. The historical 0074 reset
	// expects the schema of its own cutover, so restore that legacy table
	// before replaying the shared reset a second time.
	if err := db.Exec(`CREATE TABLE ai_memory_consolidation_batches (
		id varchar(64) PRIMARY KEY,
		tenant_id varchar(64) NOT NULL,
		user_id varchar(64) NOT NULL,
		plan_json jsonb NOT NULL DEFAULT '{}'::jsonb)`).Error; err != nil {
		t.Fatal(err)
	}
	reset, err := migrations.Find(74)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := db.Exec(reset.SQL).Error; err != nil {
			t.Fatalf("reset attempt %d: %v", attempt+1, err)
		}
	}
	if db.Migrator().HasTable("ai_assistant_streams") || db.Migrator().HasTable("ai_assistant_stream_deltas") {
		t.Fatal("reset left retired assistant stream tables")
	}
	var retiredSettings int64
	if err := db.Table("tenant_setting_values").Where("setting_key = ?", "ai.agent_runtime_budget").Count(&retiredSettings).Error; err != nil {
		t.Fatal(err)
	}
	if retiredSettings != 0 {
		t.Fatal("reset left the retired runtime budget setting")
	}
	if err := db.Exec(`CREATE UNIQUE INDEX ux_ai_message_stream ON ai_messages (tenant_id)`).Error; err != nil {
		t.Fatal(err)
	}
	indexRepair, err := migrations.Find(75)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := db.Exec(indexRepair.SQL).Error; err != nil {
			t.Fatalf("message index repair attempt %d: %v", attempt+1, err)
		}
	}
	if err := db.Exec(`CREATE UNIQUE INDEX ux_ai_message_stream ON ai_messages (tenant_id)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate must repair a baselined schema: %v", err)
	}
	if db.Migrator().HasIndex("ai_messages", "ux_ai_message_stream") {
		t.Fatal("retired message stream index survived repair")
	}
	insertMessages()
	if err := db.Exec("UPDATE schema_migrations SET checksum = 'tampered' WHERE version = (SELECT MIN(version) FROM schema_migrations)").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Inspect(db); err == nil {
		t.Fatal("tampered migration history must fail closed")
	}
}

func TestMigrationRunnerRepairsMissing0028KeysPostgres(t *testing.T) {
	db := newMigrationRunnerDB(t)
	// Restore tables needed by 0063 and the 0074 cutover. Remove later
	// objects installed by today's models, including FKs depending on 0028.
	applyTestMigration(t, db, "0010_notifications.sql")
	restorePre0074AssistantStreamSchema(t, db)
	if err := db.Exec(`CREATE TABLE ai_memory_consolidation_batches (
		id varchar(64) PRIMARY KEY, tenant_id varchar(64) NOT NULL,
		user_id varchar(64) NOT NULL, plan_json jsonb NOT NULL DEFAULT '{}');
		DROP INDEX ux_auth_identities_tenant_account_provider;
		DROP TABLE auth_websocket_handshake_grants, ai_page_capture_requests,
			ai_eino_checkpoints, ai_background_tasks;
		DROP INDEX ux_ai_agent_runs_tenant_id, ux_ai_agent_steps_tenant_id,
			ux_ai_tool_scopes_tenant_id, ux_ai_tool_invocations_tenant_id,
			ux_ai_conversations_tenant_id`).Error; err != nil {
		t.Fatal(err)
	}

	// The first file is 0002. An applied count of 56 ends at version 0057.
	before, err := migrations.BaselineThrough(db, 57)
	if err != nil || len(before.Applied) != 56 || before.Applied[26].Version != 28 {
		t.Fatalf("baseline: applied=%d err=%v", len(before.Applied), err)
	}
	// A same-name invalid index must not be dropped or silently accepted.
	// PostgreSQL must roll back the entire batch, including earlier guards.
	if err := db.Exec("CREATE INDEX ux_ai_tool_scopes_tenant_id ON ai_tool_scopes(tenant_id)").Error; err != nil {
		t.Fatal(err)
	}
	_, err = migrations.Up(db)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42830" || !strings.Contains(err.Error(), "0070_page_capture_requests.sql") {
		t.Fatalf("expected 0070 to reject the invalid parent key, got %v", err)
	}
	rolledBack, err := migrations.Inspect(db)
	if err != nil || !reflect.DeepEqual(before.Applied, rolledBack.Applied) ||
		db.Migrator().HasTable("ai_page_capture_requests") || db.Migrator().HasIndex("ai_agent_runs", "ux_ai_agent_runs_tenant_id") {
		t.Fatalf("failed batch left schema or ledger changes: %v", err)
	}
	if err := db.Exec("DROP INDEX ux_ai_tool_scopes_tenant_id").Error; err != nil {
		t.Fatal(err)
	}

	status, err := migrations.Up(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Pending) != 0 || len(status.Applied) < 81 || status.Applied[79].Version != 81 ||
		!reflect.DeepEqual(before.Applied, status.Applied[:56]) {
		t.Fatalf("upgrade through 0081: applied=%d pending=%d", len(status.Applied), len(status.Pending))
	}
	if db.Migrator().HasTable("ai_assistant_streams") || !db.Migrator().HasColumn("attachments", "preview_status") {
		t.Fatal("0074 reset or 0081 attachment migration did not run")
	}
	// conindid identifies the referenced unique index. Check both consumers
	// and all five repaired parents, not just the presence of the child tables.
	var count int64
	if err := db.Raw(`SELECT count(DISTINCT c.conname) FROM pg_constraint c
		JOIN pg_class i ON i.oid = c.conindid
		JOIN pg_class p ON p.oid = c.confrelid
		WHERE c.connamespace = current_schema()::regnamespace AND c.contype = 'f'
		AND c.convalidated AND i.relname = 'ux_' || p.relname || '_tenant_id'
		AND c.conname IN ('fk_ai_page_capture_requests_run_tenant','fk_ai_page_capture_requests_step_tenant',
			'fk_ai_page_capture_requests_scope_tenant','fk_ai_page_capture_requests_invocation_tenant',
			'fk_ai_background_tasks_conversation','fk_ai_background_tasks_run','fk_ai_background_tasks_invocation')`).Scan(&count).Error; err != nil || count != 7 {
		t.Fatalf("validated composite FKs = %d, want 7: %v", count, err)
	}
	again, err := migrations.Up(db)
	if err != nil || len(again.Pending) != 0 || !reflect.DeepEqual(status.Applied, again.Applied) {
		t.Fatalf("repeated up changed the ledger: %v", err)
	}
}
