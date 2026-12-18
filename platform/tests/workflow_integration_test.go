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
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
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
	if err := db.Exec(`CREATE TABLE tenant_accounts (id text PRIMARY KEY, tenant_id text NOT NULL DEFAULT '');
CREATE TABLE ai_agents (tenant_id text NOT NULL, id text NOT NULL, PRIMARY KEY(tenant_id,id));
CREATE TABLE ai_memory_items (tenant_id text NOT NULL, user_id text NOT NULL, id text NOT NULL, PRIMARY KEY(tenant_id,user_id,id))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE sandbox_jobs (tenant_id text, run_id text NOT NULL, invocation_id text NOT NULL, conversation_id text NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := audit.NewGormRecorder(db).AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE ai_agent_versions (tenant_id text NOT NULL,id text NOT NULL); INSERT INTO ai_agent_versions VALUES ('tenant-a','existing-release'),('tenant-b','existing-release')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE ai_tool_scopes (tenant_id text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE ai_agent_runs (tenant_id text, conversation_id text NOT NULL, trigger_message_id text NOT NULL, agent_version_id text NOT NULL DEFAULT 'existing-release', model_alias_override text NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO ai_agent_runs(tenant_id,conversation_id,trigger_message_id) VALUES ('tenant-a','existing-conversation','existing-message')").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.BaselineThrough(db, 89); err != nil {
		t.Fatal(err)
	}
	if status, err := migrations.Up(db); err != nil || !status.Initialized || len(status.Pending) != 0 {
		t.Fatalf("upgrade: %+v %v", status, err)
	}
	videoDown, err := os.ReadFile("../migrations/down/0103_workflow_video_task.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(videoDown)).Error; err != nil {
		t.Fatal(err)
	}
	videoUp, err := migrations.Find(103)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(videoUp.SQL).Error; err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../migrations/down/0102_workflow_custom_agent.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(string(down)).Error; err != nil {
		t.Fatal(err)
	}
	migration, err = migrations.Find(102)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(migration.SQL).Error; err != nil {
		t.Fatal(err)
	}
	var old int64
	if err = db.Raw("SELECT count(*) FROM ai_agent_runs WHERE agent_version_id='existing-release' AND conversation_id='existing-conversation'").Scan(&old).Error; err != nil || old != 1 {
		t.Fatal("升级及回退破坏已有会话版本", err)
	}
	if err = db.Exec("INSERT INTO ai_agent_runs(tenant_id,conversation_id,trigger_message_id,agent_version_id) VALUES ('tenant-a','c','m',NULL)").Error; err == nil {
		t.Fatal("会话运行必须固定版本")
	}
	recorder := audit.NewGormRecorder(db)
	if err := recorder.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, recorder, nil)
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	a.Outbox, err = outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{Enabled: true, Transport: &fakeJobTransport{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Jobs.Close() })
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
	const create = `{"code":"orders","name":"订单流程","enabled":true}`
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
	annotated := strings.Replace(workflowV1, `"amount":9007199254740993`, `"name":"AINP"`, 1)
	annotated = strings.Replace(annotated, `"id":"hello"`, `"id":"hello","name":"问候","description":"向客户问好"`, 1)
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
	rejected(owner, "delete", `{"code":"orders","revision":3}`, errs.CodeRevisionConflict)
	const binding = `{"code":"orders","revision":4,"kind":"action_event","enabled":true,"config":{"action_id":"workflow.update"}}`
	trigger := invoke(owner, "trigger_create", binding).(studio.TriggerResult)
	const deletion = `{"code":"orders","revision":5}`
	for _, status := range []string{studio.Failed, studio.Queued, studio.Running} {
		history := run
		history.ID, history.Status = status, status
		if err := runs.Create(&history); err != nil {
			t.Fatal(err)
		}
		if status == studio.Failed {
			continue
		}
		_, err := a.Actions.Invoke(owner, "workflow.delete", json.RawMessage(deletion))
		if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeConflict || e.Key() != "workflow.has_active_runs" || e.Message != "工作流存在在途运行，请先取消后再删除" {
			t.Fatalf("delete with %s run: %v", status, err)
		}
		if got := invoke(owner, "get", code).(studio.Detail); got.Revision != 5 || !got.Enabled {
			t.Fatal("failed delete changed the workflow")
		}
		if got := invoke(owner, "run_cancel", `{"run_id":"`+history.ID+`"}`).(studio.WorkflowRun); got.Status != studio.Cancelled {
			t.Fatalf("cancel %s: %+v", status, got)
		}
	}
	if got := invoke(owner, "delete", deletion).(studio.RevisionResult); got.Revision != 6 {
		t.Fatalf("delete revision: %+v", got)
	}
	query := func() *gorm.DB { return tenant.GuardedDB(db).WithContext(owner) }
	var deleted studio.Workflow
	if err := query().Unscoped().First(&deleted, "id = ?", created.ID).Error; err != nil || !deleted.DeletedAt.Valid || deleted.Enabled || deleted.Revision != 6 {
		t.Fatalf("soft-deleted parent: %+v err=%v", deleted, err)
	}
	var retained studio.WorkflowTrigger
	if err := query().First(&retained, "id = ?", trigger.TriggerID).Error; err != nil || retained.Enabled || retained.WorkflowID != created.ID {
		t.Fatalf("retained binding: %+v err=%v", retained, err)
	}
	if got := invoke(owner, "list", "{}").(pagination.Result[studio.Workflow]); got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("deleted workflow listed: %+v", got)
	}
	for _, verb := range []string{"get", "run", "run_list", "version_list", "trigger_list"} {
		rejected(owner, verb, code, errs.CodeNotFound)
	}
	rejected(owner, "draft_run", deletion, errs.CodeNotFound)
	rejected(owner, "delete", deletion, errs.CodeNotFound)
	rejected(owner, "trigger_create", binding, errs.CodeNotFound)
	rejected(owner, "trigger_get", `{"code":"orders","trigger_id":"`+trigger.TriggerID+`"}`, errs.CodeNotFound)
	change := `{"code":"orders","revision":5,"trigger_id":"` + trigger.TriggerID + `"`
	rejected(owner, "trigger_update", change+`,"config":{"action_id":"workflow.update"}}`, errs.CodeNotFound)
	rejected(owner, "trigger_set_enabled", change+`,"enabled":true}`, errs.CodeNotFound)
	rejected(owner, "trigger_delete", change+`}`, errs.CodeNotFound)

	provider := aitool.ActionProvider{Actions: a.Actions}
	executor := aitool.ActionExecutor{Actions: a.Actions}
	for verb, body := range map[string]string{"get": code, "list": "{}"} {
		def, err := provider.Get(owner, "action:workflow."+verb)
		if err != nil {
			t.Fatal(err)
		}
		result, err := executor.Execute(owner, aitool.LoadedTool{Definition: *def}, json.RawMessage(body))
		if verb == "get" {
			if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeNotFound {
				t.Fatalf("assistant get: %v", err)
			}
		} else if err != nil || result.Data.(pagination.Result[studio.Workflow]).Total != 0 {
			t.Fatalf("assistant list: %+v err=%v", result, err)
		}
	}

	replacement := invoke(owner, "create", create).(studio.Detail)
	if replacement.ID == created.ID || invoke(owner, "get", code).(studio.Detail).ID != replacement.ID ||
		invoke(owner, "run_list", code).(pagination.Result[studio.WorkflowRun]).Total != 0 ||
		invoke(owner, "trigger_list", code).(pagination.Result[studio.WorkflowTrigger]).Total != 0 {
		t.Fatal("reused code exposed the deleted workflow or its history")
	}
	rejected(owner, "create", create, errs.CodeConflict)
	handler, ok := a.Outbox.Handlers.Get("workflow.match_action_event")
	if !ok {
		t.Fatal("missing action event handler")
	}
	for _, race := range []bool{false, true} {
		if race {
			// Simulate an in-flight match that still sees an enabled binding.
			res := query().Model(&studio.WorkflowTrigger{}).Where("id = ?", retained.ID).Update("enabled", true)
			if res.Error != nil || res.RowsAffected != 1 {
				t.Fatalf("enable stale binding: %v", res.Error)
			}
		}
		e := outbox.Envelope{ID: uuid.NewString(), Realm: auth.RealmTenant, TenantID: "tenant-a", EventType: "action.completed", AggregateID: retained.ActionID, OccurredAt: time.Now().UTC().Add(time.Second), Payload: json.RawMessage(`{"input":{"code":"orders"}}`)}
		if err := handler.Handle(owner, e); err != nil {
			t.Fatalf("event for deleted workflow (race=%v): %v", race, err)
		}
	}
	for _, tc := range []struct {
		model     any
		field, id string
		want      int64
	}{
		{&studio.WorkflowVersion{}, "workflow_id", created.ID, 2},
		{&studio.WorkflowRun{}, "workflow_id", created.ID, 4},
		{&studio.WorkflowNodeRun{}, "run_id", run.ID, 1},
		{&studio.WorkflowRun{}, "workflow_id", replacement.ID, 0},
	} {
		var got int64
		if err := query().Model(tc.model).Where(tc.field+" = ?", tc.id).Count(&got).Error; err != nil || got != tc.want {
			t.Fatalf("%T history: %d, want %d: %v", tc.model, got, tc.want, err)
		}
	}
	rejected(other, "publish", `{"code":"orders","revision":1}`, errs.CodeValidation)
	invoke(other, "delete", `{"code":"orders","revision":1}`)
	rejected(other, "get", code, errs.CodeNotFound)
	var count int64
	if err := db.Model(&audit.Record{}).Where("tenant_id = ? AND action_id = ? AND result = ? AND resource_type = ? AND resource_id = ?", "tenant-a", "workflow.delete", "success", "workflow", created.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("delete audit count %d: %v", count, err)
	}
	if err := db.Model(&audit.Record{}).Where("tenant_id = ? AND actor_id = ? AND action_id = ? AND result = ?", "tenant-a", "tester", "workflow.publish", "success").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("publish audit count %d: %v", count, err)
	}
	if err := fixture.Session(&gorm.Session{NewDB: true}).Exec("UPDATE ai_agent_runs SET agent_version_id=NULL WHERE workflow_node_run_id='node-run'").Error; err == nil {
		t.Fatal("无版本的自定义运行必须有模型别名")
	}
	if err := fixture.Session(&gorm.Session{NewDB: true}).Exec("UPDATE ai_agent_runs SET agent_version_id=NULL,model_alias_override='chat' WHERE workflow_node_run_id='node-run'").Error; err != nil {
		t.Fatal(err)
	}
	// Run the guard in an isolated transaction so a rollback refusal cannot poison the pool.
	_, rollback, _ := strings.Cut(string(down), "BEGIN;")
	refusal, _, _ := strings.Cut(rollback, "COMMIT;")
	if err := db.Transaction(func(tx *gorm.DB) error { return tx.Exec(refusal).Error }); err == nil || !strings.Contains(err.Error(), "Custom workflow agent history") {
		t.Fatal("回退必须保护自定义运行历史", err)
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

// Exercise the tenant repository with the production callbacks even without a PostgreSQL fixture.
func TestWorkflowSoftDeleteRepository(t *testing.T) {
	db := tenantDryDB(t, tenant.DefaultRegistry)
	var readSQL, deleteSQL string
	if err := db.Callback().Query().After("gorm:query").Register("test:workflow_read", func(tx *gorm.DB) {
		readSQL = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Delete().After("gorm:delete").Register("test:workflow_delete", func(tx *gorm.DB) {
		deleteSQL = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatal(err)
	}
	tdb, err := tenant.TenantDB(workflowActor("tenant-a", "*"), db)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := tenant.NewTenantRepository[studio.Workflow](tdb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.First("code = ?", "orders"); err != nil {
		t.Fatal(err)
	}
	if err := ws.Delete(&studio.Workflow{ID: "orders-id"}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{readSQL, deleteSQL} {
		if !strings.Contains(sql, `"workflows"."tenant_id" =`) || !strings.Contains(sql, `"workflows"."deleted_at" IS NULL`) {
			t.Fatalf("missing tenant or soft-delete scope: %s", sql)
		}
	}
	if !strings.HasPrefix(deleteSQL, `UPDATE "workflows" SET "deleted_at"=`) || !strings.Contains(deleteSQL, `"workflows"."id" =`) {
		t.Fatalf("expected soft delete by ID: %s", deleteSQL)
	}
}
