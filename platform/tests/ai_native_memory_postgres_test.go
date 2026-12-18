package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
)

func TestNativeMemoryPostgresFactsIsolationAndCoordination(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := "ainp_native_" + uuid.NewString()[:8]
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schemaName)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schemaName)).Error })
	db, err := database.Open(dsn + " search_path=" + schemaName)
	if err != nil {
		t.Fatal(err)
	}
	base := `CREATE TABLE tenant_setting_values(tenant_id text,setting_key text,value_json jsonb);
 CREATE TABLE user_setting_values(tenant_id text,account_id text,setting_key text,value_json jsonb);
CREATE TABLE tenant_accounts(memory_epoch bigint DEFAULT 0,memory_cutoff timestamptz,memory_access_cutoff timestamptz,memory_write_cutoff timestamptz,memory_history_cutoff timestamptz,status text DEFAULT 'enabled',auth_version bigint DEFAULT 1,tenant_id varchar(64) NOT NULL,id varchar(64) NOT NULL,PRIMARY KEY(tenant_id,id));
CREATE TABLE ai_agents(tenant_id varchar(64) NOT NULL,id varchar(64) NOT NULL,owner_user_id varchar(64),visibility varchar(16) NOT NULL,status varchar(16) NOT NULL,PRIMARY KEY(tenant_id,id));
CREATE TABLE ai_memory_items(project_id text,inferred boolean DEFAULT false,expires_at timestamptz,id varchar(64) PRIMARY KEY,tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,agent_id varchar(64),type varchar(24) NOT NULL,status varchar(24) NOT NULL,summary varchar(512) NOT NULL,content text NOT NULL,confidence double precision NOT NULL,sensitivity varchar(16) NOT NULL,importance int NOT NULL,revision bigint NOT NULL,date_precision varchar(16) NOT NULL,observed_at timestamptz NOT NULL,recorded_at timestamptz NOT NULL,valid_from timestamptz,valid_to timestamptz,occurred_timezone varchar(64) NOT NULL DEFAULT '',explicit_user_intent boolean NOT NULL DEFAULT false,attribute_key varchar(64) NOT NULL DEFAULT '',attribute_value varchar(512) NOT NULL DEFAULT '',created_at timestamptz NOT NULL,updated_at timestamptz NOT NULL,supersedes_item_id varchar(64),UNIQUE(tenant_id,user_id,id));
CREATE TABLE ai_memory_item_versions(id varchar(64) PRIMARY KEY,tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,item_id varchar(64) NOT NULL,revision bigint NOT NULL,summary varchar(512) NOT NULL,content text NOT NULL,content_hash varchar(64) NOT NULL,created_at timestamptz NOT NULL);
CREATE TABLE ai_memory_evidence(id varchar(64) PRIMARY KEY,tenant_id varchar(64) NOT NULL,user_id varchar(64) NOT NULL,item_id varchar(64) NOT NULL,source_kind varchar(24) NOT NULL,run_id varchar(64),agent_id varchar(64),actor_user_id varchar(64),content_hash varchar(64) NOT NULL,source_revision bigint NOT NULL,created_at timestamptz NOT NULL);`
	if err := db.Exec(base).Error; err != nil {
		t.Fatal(err)
	}
	up, err := os.ReadFile("../migrations/0106_native_memory.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(up)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_accounts(tenant_id,id) VALUES ('t1','u1'),('t1','u2'),('t2','u1'); INSERT INTO ai_agents(tenant_id,id,owner_user_id,visibility,status) VALUES ('t1','a1','u1','private','enabled'),('t1','a2',NULL,'tenant','enabled')`).Error; err != nil {
		t.Fatal(err)
	}
	authz := memory.TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(db)}
	b, err := memory.NewNativeBackend(db, authz)
	if err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: "t1", PrincipalID: "u1", Realm: auth.RealmTenant, Authenticated: true})
	agent := "a1"
	n, err := authz.Resolve(ctx, &agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	write := aimemory.TopicWriteRequest{Path: "topics/preference.md", Name: "Preference", Content: "First", IdempotencyKey: "write-1"}
	f, ch, err := b.Write(ctx, n, write)
	if err != nil {
		t.Fatal(err)
	}
	if f.Revision != 1 || ch.Revision != 1 || f.ContentHash != aimemory.ContentHash("First") {
		t.Fatalf("first write %#v %#v", f, ch)
	}
	if _, _, err := b.Write(ctx, n, write); err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if _, _, err := b.Write(ctx, n, aimemory.TopicWriteRequest{Path: write.Path, Name: "Preference", Content: "stale", ExpectedRevision: 0, IdempotencyKey: "write-2"}); !errors.Is(err, aimemory.ErrRevisionConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	edited, _, err := b.Edit(ctx, n, aimemory.EditRequest{Path: write.Path, OldString: "First", NewString: "Second", ExpectedRevision: 1, IdempotencyKey: "edit-1"})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Revision != 2 || edited.Content != "Second" {
		t.Fatalf("edit %#v", edited)
	}
	files, err := b.List(ctx, n, "")
	if err != nil || len(files) != 1 {
		t.Fatalf("files %v %v", files, err)
	}
	index, err := b.Read(ctx, n, "MEMORY.md")
	if err != nil || !index.Index || index.Content == "" {
		t.Fatalf("index %#v %v", index, err)
	}
	var active int64
	if err := db.Table("ai_memory_items").Where("tenant_id='t1' AND user_id='u1' AND status='active'").Count(&active).Error; err != nil || active != 1 {
		t.Fatalf("active facts %d %v", active, err)
	}
	other := auth.WithContext(context.Background(), &auth.Context{TenantID: "t1", PrincipalID: "u2", Realm: auth.RealmTenant, Authenticated: true})
	if _, err := b.Read(other, n, write.Path); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("cross-user read: %v", err)
	}
	if err := db.Exec(`UPDATE ai_agents SET status='disabled' WHERE tenant_id='t1' AND id='a1'`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(ctx, n, write.Path); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("revoked agent read: %v", err)
	}
	if err := db.Exec(`UPDATE ai_agents SET status='enabled' WHERE tenant_id='t1' AND id='a1'`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM ai_memory_topic_heads`).Error; err != nil {
		t.Fatal(err)
	}
	if err := b.RebuildTopicHeads(ctx, n); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Read(ctx, n, write.Path); err != nil || got.Content != "Second" {
		t.Fatalf("rebuild %#v %v", got, err)
	}
	reopened, err := memory.NewNativeBackend(db, authz)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Read(ctx, n, write.Path); err != nil || got.Content != "Second" || got.Revision != edited.Revision {
		t.Fatalf("restart recovery %#v %v", got, err)
	}
	project := "project-1"
	if _, err := authz.Resolve(ctx, &agent, &project); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("ungranted project: %v", err)
	}
	if err := db.Exec(`INSERT INTO ai_memory_project_grants(tenant_id,project_id,user_id) VALUES ('t1','project-1','u1')`).Error; err != nil {
		t.Fatal(err)
	}
	projectNS, err := authz.Resolve(ctx, &agent, &project)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Write(ctx, projectNS, aimemory.TopicWriteRequest{Path: "project/plan.md", Name: "Plan", Content: "Only project", IdempotencyKey: "project-1"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE ai_memory_project_grants SET revoked_at=now() WHERE tenant_id='t1' AND project_id='project-1' AND user_id='u1'`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(ctx, projectNS, "project/plan.md"); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("revoked project read: %v", err)
	}
	agentScope, err := authz.Resolve(ctx, &agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	agentFiles, err := b.List(ctx, agentScope, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range agentFiles {
		if f.Content == "Only project" {
			t.Fatalf("revoked project memory leaked into agent scope: %s", f.Path)
		}
	}
	coord := memory.NewNativeCoordination(b)
	unlock, ok, err := coord.AcquireLock(ctx, n, "extract", time.Minute)
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if _, ok, err := memory.NewNativeCoordination(b).AcquireLock(ctx, n, "extract", time.Minute); err != nil || ok {
		t.Fatalf("duplicate lock: %v %v", ok, err)
	}
	if err := unlock(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := coord.AcquireLock(ctx, n, "extract", time.Minute); err != nil || !ok {
		t.Fatalf("reacquire: %v %v", ok, err)
	}
	if err := coord.Set(ctx, n, "cursor", []byte("2"), 0); err != nil {
		t.Fatal(err)
	}
	if raw, ok, err := coord.GetAndDelete(ctx, n, "cursor"); err != nil || !ok || string(raw) != "2" {
		t.Fatalf("pop %q %v %v", raw, ok, err)
	}
	if err := coord.RecordSessionTouch(ctx, n, "session-1", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{"session-2", "session-3", "session-4", "session-5"} {
		if err := coord.RecordSessionTouch(ctx, n, session, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if sessions, err := coord.ListSessionsTouchedSince(ctx, n, time.Now().Add(-time.Hour)); err != nil || len(sessions) != 5 {
		t.Fatalf("touches %v %v", sessions, err)
	}
	cur, err := coord.LoadCursor(ctx, n, "run")
	if err != nil {
		t.Fatal(err)
	}
	next, err := coord.AdvanceCursor(ctx, n, cur, 12)
	if err != nil || next.Position != 12 {
		t.Fatalf("cursor %v %v", next, err)
	}
	if _, err := coord.AdvanceCursor(ctx, n, cur, 13); !errors.Is(err, aimemory.ErrRevisionConflict) {
		t.Fatalf("stale cursor %v", err)
	}
	lease, ok, err := coord.Acquire(ctx, n, "consolidate", "worker-a", time.Minute)
	if err != nil || !ok {
		t.Fatalf("lease %v %v", ok, err)
	}
	if _, ok, err := coord.Acquire(ctx, n, "consolidate", "worker-b", time.Minute); err != nil || ok {
		t.Fatalf("competing lease %v %v", ok, err)
	}
	if err := coord.Release(ctx, n, aimemory.Lease{Key: lease.Key, Owner: "worker-b"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := coord.Acquire(ctx, n, "consolidate", "worker-b", time.Minute); err != nil || ok {
		t.Fatalf("stale release stole lease %v %v", ok, err)
	}
	if err := coord.Release(ctx, n, lease); err != nil {
		t.Fatal(err)
	}
	cfg := einoadapter.NativeMemoryConfig{Backend: b, Store: coord, Namespace: n, SessionID: "session-1"}
	if err := einoadapter.ExtractNativeMemoryFixture(ctx, cfg); err != nil {
		t.Fatalf("native extraction: %v", err)
	}
	if got, err := b.Read(ctx, n, "native.md"); err != nil || got.Content != "native fact" {
		t.Fatalf("native write %#v %v", got, err)
	}
	guarded := cfg
	guarded.RunID = "run-native-1"
	if err := einoadapter.ExtractNativeMemoryFixture(ctx, guarded); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("untrusted run accepted: %v", err)
	}
	trustedCtx := runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "t1", PrincipalID: "u1", AgentID: agent, RunID: "run-native-1"})
	if err := einoadapter.ExtractNativeMemoryFixture(trustedCtx, guarded); err != nil {
		t.Fatalf("trusted run extraction: %v", err)
	}
	if err := coord.Set(ctx, n, "native-run:run-native-1", []byte("completed"), 0); err != nil {
		t.Fatal(err)
	}
	if err := einoadapter.ExtractNativeMemoryFixture(trustedCtx, guarded); err != nil {
		t.Fatalf("run replay: %v", err)
	}
	if marker, ok, err := coord.Get(ctx, n, "native-run:run-native-1"); err != nil || !ok || string(marker) != "completed" {
		t.Fatalf("native run marker %q %v %v", marker, ok, err)
	}
	if err := einoadapter.RunNativeDreamFixture(ctx, cfg); err != nil {
		t.Fatalf("native dream: %v", err)
	}
	if got, err := b.Read(ctx, n, "dream.md"); err != nil || got.Content != "native fact" {
		t.Fatalf("dream write %#v %v", got, err)
	}
	if ran, err := einoadapter.RunScheduledNativeDreamFixture(ctx, cfg); err != nil || !ran {
		t.Fatalf("scheduled dream %v %v", ran, err)
	}
	if ran, err := einoadapter.RunScheduledNativeDreamFixture(ctx, cfg); err != nil || ran {
		t.Fatalf("dream interval %v %v", ran, err)
	}
	down, err := os.ReadFile("../migrations/down/0106_native_memory.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(down)).Error; err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable("ai_memory_topic_heads") {
		t.Fatal("rollback retained topic projection")
	}
	if !db.Migrator().HasTable("ai_memory_items") {
		t.Fatal("rollback removed memory facts")
	}
}
