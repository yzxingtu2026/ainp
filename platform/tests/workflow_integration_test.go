package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/demo"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

func TestWorkflowMigrationAndActionLifecycle(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "workflow_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec("DROP SCHEMA " + schema + " CASCADE").Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}

	// A clean installation and a pre-0090 installation use the same forward DDL.
	migration, err := migrations.Find(90)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(migration.SQL).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP TABLE workflow_node_runs, workflow_runs, workflow_versions, workflows").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE tenant_accounts (id text PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE sandbox_jobs (tenant_id text, run_id text NOT NULL, invocation_id text NOT NULL, conversation_id text NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := audit.NewGormRecorder(db).AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE ai_agent_runs (tenant_id text, conversation_id text NOT NULL, trigger_message_id text NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO ai_agent_runs VALUES ('tenant-a','existing-conversation','existing-message')").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.BaselineThrough(db, 89); err != nil {
		t.Fatal(err)
	}
	if status, err := migrations.Up(db); err != nil || !status.Initialized || len(status.Pending) != 0 {
		t.Fatalf("upgrade: %+v %v", status, err)
	}
	recorder := audit.NewGormRecorder(db)
	if err := recorder.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, recorder, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	if err := demo.Register(a); err != nil {
		t.Fatal(err)
	}
	owner, other := workflowActor("tenant-a", "*"), workflowActor("tenant-b", "*")
	invoke := func(ctx context.Context, id, body string) any {
		t.Helper()
		result, err := a.Actions.Invoke(ctx, "workflow."+id, json.RawMessage(body))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return result
	}
	rejected := func(ctx context.Context, id, body string, code int) {
		t.Helper()
		_, err := a.Actions.Invoke(ctx, "workflow."+id, json.RawMessage(body))
		appErr, ok := errs.AsAppError(err)
		if !ok || appErr.Code != code {
			t.Fatalf("%s: expected error %d, got %v", id, code, err)
		}
	}
	const code = `{"code":"orders"}`
	const create = `{"code":"orders","name":"订单流程"}`
	created := invoke(owner, "create", create).(studio.Detail)
	if created.Revision != 1 || created.Version.Status != studio.Draft {
		t.Fatalf("initial draft: %+v", created)
	}
	rejected(owner, "create", create, errs.CodeConflict)
	rejected(other, "get", code, errs.CodeNotFound)
	rejected(other, "update", `{"code":"orders","revision":1,"name":"其他"}`, errs.CodeNotFound)
	if got := invoke(other, "list", "{}").(pagination.Result[studio.Workflow]); got.Total != 0 {
		t.Fatalf("tenant leaked: %+v", got)
	}
	invoke(other, "create", create)
	if got := invoke(owner, "list", `{"sort_by":"name","sort_dir":"desc"}`).(pagination.Result[studio.Workflow]); got.Total != 1 {
		t.Fatalf("sorted workflow list: %+v", got)
	}
	rejected(owner, "list", `{"sort_by":"name;drop table workflows"}`, errs.CodeValidation)
	annotated := strings.Replace(workflowV1, `"id":"hello"`, `"id":"hello","name":"问候","description":"向客户问好"`, 1)
	invoke(owner, "update", `{"code":"orders","revision":1,"name":"订单处理","graph_json":`+annotated+`}`)
	rejected(owner, "publish", `{"code":"orders","revision":1}`, errs.CodeRevisionConflict)
	invoke(owner, "publish", `{"code":"orders","revision":2}`)
	published := invoke(owner, "get", code).(studio.Detail)
	if published.PublishedVersionID == nil || *published.PublishedVersionID != created.Version.ID || published.Version.Status != studio.Published {
		t.Fatalf("publish: %+v", published)
	}
	if node := published.Version.GraphJSON.Nodes[1]; node.Name != "问候" || node.Description != "向客户问好" {
		t.Fatalf("published graph lost node metadata: %+v", node)
	}
	if err := db.Exec("UPDATE workflow_versions SET graph_json='{}' WHERE id=?", published.Version.ID).Error; err == nil {
		t.Fatal("published version accepted SQL update")
	}
	invoke(owner, "update", `{"code":"orders","revision":3,"graph_json":{"schema_version":1,"nodes":[],"edges":[]}}`)
	versions := invoke(owner, "version_list", code).(pagination.Result[studio.WorkflowVersion])
	if versions.Total != 2 || len(versions.Items) != 2 || versions.Items[0].Number != 2 || versions.Items[0].Status != studio.Draft || versions.Items[1].Status != studio.Published || len(versions.Items[1].GraphJSON.Nodes) != 2 {
		t.Fatalf("immutable history: %+v", versions)
	}
	ascending := invoke(owner, "version_list", `{"code":"orders","sort_by":"number","sort_dir":"asc"}`).(pagination.Result[studio.WorkflowVersion])
	if len(ascending.Items) != 2 || ascending.Items[0].Number != 1 || ascending.Items[1].Number != 2 {
		t.Fatalf("sorted version history: %+v", ascending)
	}
	// Simulate the execution module writing a trusted run for the published version.
	tdb, err := tenant.TenantDB(owner, db)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := tenant.NewTenantRepository[studio.WorkflowRun](tdb)
	if err != nil {
		t.Fatal(err)
	}
	run := studio.WorkflowRun{ID: "run", WorkflowID: created.ID, VersionID: created.Version.ID, TriggerSource: "manual", TriggeredBy: "tester", RunSnapshot: studio.RunSnapshot{Status: "succeeded", StartedAt: time.Now()}}
	if err := runs.Create(&run); err != nil {
		t.Fatal(err)
	}
	nodeRuns, err := tenant.NewTenantRepository[studio.WorkflowNodeRun](tdb)
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeRuns.Create(&studio.WorkflowNodeRun{ID: "node-run", RunID: run.ID, NodeID: "hello", RunSnapshot: run.RunSnapshot}); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenant.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	insert := "INSERT INTO ai_agent_runs(tenant_id,conversation_id,trigger_message_id,workflow_run_id,workflow_node_run_id) VALUES(?,?,?,?,?)"
	for _, tc := range []struct {
		name, tenant                          string
		conversation, message, workflow, node any
		sqlstate                              string
	}{
		{"partial conversation", "tenant-a", "conversation", nil, nil, nil, "23514"},
		{"mixed sources", "tenant-a", "conversation", "trigger", "run", "node-run", "23514"},
		{"foreign tenant", "tenant-b", nil, nil, "run", "node-run", "23503"},
		{"wrong workflow", "tenant-a", nil, nil, "other", "node-run", "23503"},
		{"workflow", "tenant-a", nil, nil, "run", "node-run", ""},
		{"duplicate node", "tenant-a", nil, nil, "run", "node-run", "23505"},
	} {
		err := fixture.Session(&gorm.Session{NewDB: true}).Exec(insert, tc.tenant, tc.conversation, tc.message, tc.workflow, tc.node).Error
		var pgErr *pgconn.PgError
		if tc.sqlstate == "" && err != nil || tc.sqlstate != "" && (!errors.As(err, &pgErr) || pgErr.Code != tc.sqlstate) {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	if got := invoke(owner, "run_list", code).(pagination.Result[studio.WorkflowRun]); got.Total != 1 {
		t.Fatalf("run history: %+v", got)
	}
	if got := invoke(owner, "run_list", `{"code":"orders","sort_by":"started_at","sort_dir":"desc"}`).(pagination.Result[studio.WorkflowRun]); got.Total != 1 {
		t.Fatalf("sorted run history: %+v", got)
	}
	if got := invoke(other, "run_list", code).(pagination.Result[studio.WorkflowRun]); got.Total != 0 {
		t.Fatal("run history leaked")
	}
	for _, tc := range []struct {
		ctx  context.Context
		want int64
	}{{owner, 1}, {other, 0}} {
		if got := invoke(tc.ctx, "node_run_list", `{"run_id":"run"}`).(pagination.Result[studio.WorkflowNodeRun]); got.Total != tc.want {
			t.Fatalf("node runs: %+v", got)
		}
		if got := invoke(tc.ctx, "node_run_list", `{"run_id":"run","sort_by":"started_at","sort_dir":"asc"}`).(pagination.Result[studio.WorkflowNodeRun]); got.Total != tc.want {
			t.Fatalf("sorted node runs: %+v", got)
		}
	}
	rejected(owner, "delete", `{"code":"orders","revision":4}`, errs.CodeConflict)
	if got := invoke(owner, "get", code).(studio.Detail); got.Revision != 4 {
		t.Fatal("failed delete advanced revision")
	}
	rejected(other, "publish", `{"code":"orders","revision":1}`, errs.CodeValidation)
	invoke(other, "delete", `{"code":"orders","revision":1}`)
	rejected(other, "get", code, errs.CodeNotFound)
	var count int64
	if err := db.Model(&audit.Record{}).Where("tenant_id = ? AND actor_id = ? AND action_id = ? AND result = ?", "tenant-a", "tester", "workflow.publish", "success").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("publish audit count %d: %v", count, err)
	}
	foreignDB, err := tenant.TenantDB(other, db)
	if err != nil {
		t.Fatal(err)
	}
	foreignRuns, err := tenant.NewTenantRepository[studio.WorkflowRun](foreignDB)
	if err != nil {
		t.Fatal(err)
	}
	run.ID = "foreign"
	run.TenantID = ""
	if err := foreignRuns.Create(&run); err == nil {
		t.Fatalf("accepted foreign workflow/version %s", run.VersionID)
	}
}
