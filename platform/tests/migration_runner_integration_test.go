package tests

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
)

func TestMigrationRunnerAppliesCurrentSchemaOnce(t *testing.T) {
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
