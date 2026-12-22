package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/yzxingtu2026/ainp/platform/examples/workflowdemo"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/asynqadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/credential"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/demo/showcase"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

type workflowAuthorization struct{}

func (w workflowAuthorization) CurrentAccountAuthorization(ctx context.Context, owner string) (*auth.AuthorizationSnapshot, error) {
	if owner == "panic-owner" {
		panic("test event consumer failure")
	}
	return w.LoadAuthorization(ctx, auth.AuthorizationRequest{TenantID: auth.MustFromContext(ctx).TenantID, PrincipalID: owner, Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: owner}, AuthVersion: 1})
}
func (workflowAuthorization) Kind() auth.PrincipalKind { return auth.PrincipalKindAccount }
func (workflowAuthorization) CurrentAccountPermissions(_ context.Context, owner string) ([]string, error) {
	if owner == "creator" || owner == "tester" {
		return []string{"demo.step"}, nil
	}
	return nil, auth.ErrAuthorizationInvalid
}
func (workflowAuthorization) LoadAuthorization(_ context.Context, r auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	perms := []string{"workflow.run"}
	if r.PrincipalID != "restricted" {
		perms = append(perms, "demo.step", "demo.doc_create", "demo.discard", "demo.echo_text", access.ActionAccountList, access.ActionAccountGet)
	}
	return &auth.AuthorizationSnapshot{TenantID: r.TenantID, PrincipalID: r.PrincipalID, Principal: r.Principal, AuthVersion: r.AuthVersion, Permissions: perms}, nil
}

// Give this test its own Asynq queue without consuming jobs from another schema.
type workflowTransport struct {
	*asynqadapter.ClientTransport
	queue string
}

func (t workflowTransport) Enqueue(ctx context.Context, e job.Envelope, _ string, o job.EnqueueTransportOpts) error {
	return t.ClientTransport.Enqueue(ctx, e, t.queue, o)
}

func workflowRuntimeFixture(t *testing.T, db *gorm.DB, queue string) *app.App {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := app.New(nil, db, audit.NewGormRecorder(db), nil)
	a.Authorization = workflowAuthorization{}
	check(a.Principals.Register(workflowAuthorization{}))
	var err error
	a.CredentialCipher, err = credential.NewAESGCMCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	check(err)
	a.Outbox, err = outbox.NewRuntime(db, config.OutboxConfig{})
	check(err)
	opt := asynqadapter.RedisOpt{Addr: os.Getenv("AINP_TEST_REDIS_ADDR")}
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{Enabled: true, Transport: workflowTransport{asynqadapter.NewClientTransport(opt), queue}})
	check(err)
	t.Cleanup(func() { a.Jobs.Close() })
	check(settings.RegisterExampleSettings(a))
	a.SettingValues = settings.NewSettingService(db, a.Settings).Provider()
	check(module.Register(a))
	registerWebReaderWorkflowFixture(t, a)
	check(a.RegisterCapability(capability.Capability{ID: "system", Module: "system"}))
	check(access.RegisterAccountActions(a, access.NewAccountService(db, nil)))
	check((workflowdemo.Module{}).Register(a))
	check(a.WorkflowNodes.RegisterExtension("fixture", workflow.NodeType{ID: "fixture.step", Title: "测试扩展", ConfigSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`)}, workflow.Extension{ActionID: "demo.step", Execute: func(_ context.Context, _ workflow.Node, input json.RawMessage, invoke workflow.InvokeAction) (json.RawMessage, error) {
		return invoke(input)
	}}))
	meta := action.ExcludeFromAI(action.AIExcludePendingSafetyReview)
	meta.Risk = "low"
	meta.SideEffect = "read"
	type input struct {
		Value string `json:"value"`
	}
	var retryCalls atomic.Int32
	check(a.RegisterAction(action.Action{ID: "demo.step", Meta: action.Metadata{Capability: "demo", Name: "测试节点", AI: meta}, Handler: action.JSON(func(ctx context.Context, in input) (any, error) {
		if in.Value == "wait-for-write-disable" {
			tick := time.NewTicker(50 * time.Millisecond)
			defer tick.Stop()
			for {
				policy, err := workflow.ReadExecutionPolicy(ctx, a.SettingValues)
				if err != nil {
					return nil, err
				}
				if !policy.AllowWrite {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-tick.C:
				}
			}
		}
		if in.Value == "fail" || (in.Value == "retry" && retryCalls.Add(1) == 1) {
			return nil, fmt.Errorf("test failure")
		}
		if in.Value == "timeout" || in.Value == "cancel" || (in.Value == "pause" && os.Getenv("WORKFLOW_TEST_FIRST") == "yes") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return map[string]string{"value": in.Value}, nil
	})}))
	check(showcase.RegisterRevisionDocActions(a, showcase.NewRevisionDocService(db)))
	for _, risk := range []string{"high", "critical", "medium"} {
		m := *meta
		m.Risk = risk
		m.RequiresConfirmation = true
		check(a.RegisterAction(action.Action{ID: "demo." + risk, Meta: action.Metadata{Capability: "demo", Name: risk, AI: &m}, Handler: func(context.Context, json.RawMessage) (any, error) { return nil, nil }}))
	}
	discard := *meta
	discard.Risk, discard.SideEffect, discard.RequiresConfirmation = "medium", "destructive", true
	check(a.RegisterAction(action.Action{ID: "demo.discard", Meta: action.Metadata{Capability: "demo", Name: "删除测试数据", AI: &discard}, Handler: func(context.Context, json.RawMessage) (any, error) { return map[string]bool{"discarded": true}, nil }}))
	return a
}

func TestWorkflowAsynqWorkerProcess(t *testing.T) {
	schema := os.Getenv("WORKFLOW_TEST_SCHEMA")
	if schema == "" {
		t.Skip("worker subprocess")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	a := workflowRuntimeFixture(t, db, schema)
	if os.Getenv("WORKFLOW_TEST_FIRST") == "events" {
		a.Outbox.Start(context.Background())
		defer a.Outbox.Stop()
	}
	server := asynq.NewServer(asynq.RedisClientOpt{Addr: os.Getenv("AINP_TEST_REDIS_ADDR")}, asynq.Config{Concurrency: 2, Queues: map[string]int{schema: 1}, TaskCheckInterval: 100 * time.Millisecond, DelayedTaskCheckInterval: time.Second, RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Second }})
	if err := server.Run(asynqadapter.NewMux(db, a.Jobs.Registry, a.Jobs.Store)); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowWorkerRecoveryAndPolicies(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := workflowActor("tenant-a", "*")
	actor := auth.MustFromContext(ctx)
	actor.PrincipalID = "creator"
	actor.AuthVersion = 1
	call := func(c context.Context, verb string, arg any) (any, error) {
		raw, e := json.Marshal(arg)
		if e != nil {
			return nil, e
		}
		return a.Actions.Invoke(c, "workflow."+verb, raw)
	}
	invoke := func(verb string, arg any) any { t.Helper(); v, e := call(ctx, verb, arg); check(e); return v }
	node := func(id, typ string, cfg map[string]any) any {
		return map[string]any{"id": id, "type": typ, "config": cfg, "position": map[string]int{"x": 0, "y": 0}}
	}
	edge := func(from, to, handle string) any {
		return map[string]string{"source": from, "target": to, "source_handle": handle}
	}
	step := func(id, v string) any {
		return node(id, "action", map[string]any{"action_id": "demo.step", "arguments": map[string]string{"value": v}})
	}
	trigger := node("start", "trigger.manual", map[string]any{})
	create := func(code string, nodes, edges []any) studio.Detail {
		t.Helper()
		return invoke("create", map[string]any{"code": code, "name": code, "enabled": true, "graph_json": map[string]any{"schema_version": 1, "nodes": nodes, "edges": edges}}).(studio.Detail)
	}
	publish := func(code string) { t.Helper(); invoke("publish", map[string]any{"code": code, "revision": 1}) }
	run := func(code, value string) studio.WorkflowRun {
		t.Helper()
		r := invoke("run", map[string]any{"code": code, "input": map[string]any{"route": true, "value": value}}).(studio.WorkflowRun)
		check(a.Outbox.Dispatcher.Tick(ctx))
		return r
	}
	get := func(id string) studio.WorkflowRun {
		return invoke("run_get", studio.RunRequest{RunID: id}).(studio.WorkflowRun)
	}
	nodesFor := func(id string) map[string]studio.WorkflowNodeRun {
		page := invoke("node_run_list", map[string]string{"run_id": id}).(pagination.Result[studio.WorkflowNodeRun])
		out := map[string]studio.WorkflowNodeRun{}
		for _, n := range page.Items {
			out[n.NodeID] = n
		}
		return out
	}
	wait := func(max time.Duration, predicate func() bool) {
		t.Helper()
		until := time.Now().Add(max)
		for time.Now().Before(until) {
			if predicate() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("workflow condition timed out")
	}

	// The owner differs from the publisher. Even a fully privileged publisher
	// cannot publish an action the creator is unable to execute.
	for _, tc := range []struct {
		code, risk string
		waived     bool
	}{
		{"high", "high", true}, {"critical", "critical", true}, {"missing", "medium", false}, {"owner-denied", "medium", true},
	} {
		create(tc.code, []any{trigger, node("act", "action", map[string]any{"action_id": "demo." + tc.risk, "waive_confirmation": tc.waived})}, []any{edge("start", "act", "")})
		actor.PrincipalID = "publisher"
		_, e := call(ctx, "publish", map[string]any{"code": tc.code, "revision": 1})
		if e == nil {
			t.Fatalf("unsafe publish allowed: %s", tc.code)
		}
		actor.PrincipalID = "creator"
	}
	// The creator has permission for both graphs. Their legacy waiver values are irrelevant.
	publish("missing")
	publish("owner-denied")
	w := create("graph", []any{trigger, step("once", "first"), node("choose", "branch", map[string]any{"condition": "$input/route"}), step("selected", "pause"), step("skipped", "fail"), step("parallel", "other"), node("join", "action", map[string]any{"action_id": "demo.step", "mapping": map[string]string{"value": "$nodes/once/value"}})},
		[]any{edge("start", "once", ""), edge("once", "choose", ""), edge("once", "parallel", ""), edge("choose", "selected", "true"), edge("choose", "skipped", "false"), edge("selected", "join", ""), edge("skipped", "join", ""), edge("parallel", "join", "")})
	if w.OwnerID != "creator" {
		t.Fatalf("owner %q", w.OwnerID)
	}
	var createdAudit int64
	check(db.Model(&audit.Record{}).Where("resource_id=? AND actor_id=? AND action_id=?", w.ID, "creator", "workflow.create").Count(&createdAudit).Error)
	if createdAudit != 1 {
		t.Fatal("missing creator audit resource")
	}
	actor.PrincipalID = "publisher"
	publish("graph")
	if _, err := call(workflowActor("tenant-a", "workflow.get"), "run", map[string]string{"code": "graph"}); err == nil {
		t.Fatal("trigger accepted without permission")
	}
	first := startWorkflowWorker(t, schema, "yes")
	r := run("graph", "")
	wait(25*time.Second, func() bool { return nodesFor(r.ID)["selected"].Status == studio.Running })
	var bytes int
	check(db.Raw("SELECT octet_length(checkpoint) FROM workflow_runs WHERE id=?", r.ID).Scan(&bytes).Error)
	if bytes == 0 {
		t.Fatal("worker entered next action without a durable checkpoint")
	}
	check(first.Process.Kill())
	if err := first.Wait(); err == nil {
		t.Fatal("worker exited without interruption")
	}
	startWorkflowWorker(t, schema, "no")
	// Asynq's crash detector waits for lease expiry plus clock skew tolerance.
	wait(4*time.Minute, func() bool { return get(r.ID).FinishedAt != nil })
	done := get(r.ID)
	rows := nodesFor(r.ID)
	if done.Status != studio.Succeeded || len(rows) != 6 || rows["skipped"].ID != "" || rows["join"].Status != studio.Succeeded || !strings.Contains(string(rows["join"].OutputJSON), "first") {
		t.Fatalf("resume: %+v nodes=%+v", done, rows)
	}
	var count int64
	check(db.Model(&audit.Record{}).Where("trace_id=? AND action_id=? AND actor_id=? AND client=? AND result=?", r.ID, "demo.step", "publisher", "workflow", "success").Count(&count).Error)
	if count != 4 {
		t.Fatalf("expected each selected action exactly once, audit count=%d", count)
	}

	// A policy change after publication applies to the worker process on its next node.
	actor.PrincipalID = "creator"
	writeNode := node("write", "action", map[string]any{"action_id": "demo.doc_create", "arguments": map[string]string{"title": "手动工作流产物"}})
	readNode := node("read", "action", map[string]any{"action_id": "demo.step", "mapping": map[string]string{"value": "$input/value"}})
	writeGraph := []any{trigger, readNode, writeNode}
	writeEdges := []any{edge("start", "read", ""), edge("read", "write", "")}
	create("write-policy", writeGraph, writeEdges)
	publish("write-policy")
	blocked := run("write-policy", "wait-for-write-disable")
	wait(15*time.Second, func() bool { return nodesFor(blocked.ID)["read"].Status == studio.Running })
	updatePolicy := settings.NewSettingService(db, a.Settings)
	_, err := updatePolicy.Update(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":0,"values":{"allow_write":false,"allow_destructive":true}}`))
	check(err)
	create("publish-disabled", writeGraph, writeEdges)
	if _, err := call(ctx, "publish", map[string]any{"code": "publish-disabled", "revision": 1}); err != nil {
		if ae, ok := errs.AsAppError(err); !ok || ae.Key() != "workflow.write_disabled" {
			t.Fatalf("disabled write publication: %v", err)
		}
	} else {
		t.Fatal("published a disabled write")
	}
	wait(15*time.Second, func() bool { return get(blocked.ID).FinishedAt != nil })
	snapshots := nodesFor(blocked.ID)
	if snapshots["read"].Status != studio.Succeeded || snapshots["write"].Status != studio.Failed || !strings.Contains(snapshots["write"].Error, "允许工作流执行写入/更新动作") {
		t.Fatalf("disabled write dispatch: %+v", snapshots)
	}
	_, err = updatePolicy.Reset(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":1}`))
	check(err)
	allowed := run("write-policy", "")
	wait(15*time.Second, func() bool { return get(allowed.ID).FinishedAt != nil })
	if got := nodesFor(allowed.ID)["write"]; got.Status != studio.Succeeded || !strings.Contains(string(got.OutputJSON), "手动工作流产物") {
		t.Fatalf("write after reset: %+v", got)
	}

	deleteNode := node("discard", "action", map[string]any{"action_id": "demo.discard"})
	create("delete-policy", []any{trigger, deleteNode}, []any{edge("start", "discard", "")})
	if _, err := call(ctx, "publish", map[string]any{"code": "delete-policy", "revision": 1}); err == nil || !strings.Contains(err.Error(), "允许工作流执行删除类动作") {
		t.Fatalf("default deletion policy: %v", err)
	}
	_, err = updatePolicy.Update(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":0,"values":{"allow_write":true,"allow_destructive":true}}`))
	check(err)
	publish("delete-policy")
	enabled := run("delete-policy", "")
	wait(15*time.Second, func() bool { return get(enabled.ID).FinishedAt != nil })
	if got := nodesFor(enabled.ID)["discard"]; got.Status != studio.Succeeded || !strings.Contains(string(got.OutputJSON), "discarded") {
		t.Fatalf("enabled deletion: %+v", got)
	}

	create("linear", []any{trigger, node("act", "action", map[string]any{"action_id": "demo.step", "timeout_seconds": 1, "retries": 1, "mapping": map[string]string{"value": "$input/value"}})}, []any{edge("start", "act", "")})
	publish("linear")
	for _, tc := range []struct{ value, principal, status, summary string }{{"ok", "publisher", studio.Succeeded, ""}, {"retry", "publisher", studio.Succeeded, ""}, {"fail", "publisher", studio.Failed, "失败"}, {"timeout", "publisher", studio.Failed, "超时"}, {"denied", "restricted", studio.Failed, "无权"}, {"cancel", "publisher", studio.Cancelled, "取消"}} {
		actor.PrincipalID = tc.principal
		r := run("linear", tc.value)
		if tc.value == "cancel" {
			wait(10*time.Second, func() bool { return nodesFor(r.ID)["act"].Status == studio.Running })
			invoke("run_cancel", studio.RunRequest{RunID: r.ID})
		}
		wait(15*time.Second, func() bool { return get(r.ID).FinishedAt != nil })
		got := get(r.ID)
		n := nodesFor(r.ID)["act"]
		if got.Status != tc.status || n.Status != tc.status || !strings.Contains(got.Error, tc.summary) {
			t.Fatalf("%s: run=%+v node=%+v", tc.value, got, n)
		}
	}
}

func newWorkflowWorkerFixture(t *testing.T) (*app.App, *gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	addr := os.Getenv("AINP_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("PostgreSQL and Redis fixtures required")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := database.Open(dsn)
	check(err)
	schema := "workflow_job_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	check(admin.Exec("CREATE SCHEMA " + schema).Error)
	t.Cleanup(func() { admin.Exec("DROP SCHEMA " + schema + " CASCADE"); pool, _ := admin.DB(); pool.Close() })
	db, err := database.Open(dsn + " search_path=" + schema)
	check(err)
	t.Cleanup(func() { pool, _ := db.DB(); pool.Close() })
	for _, n := range []int{90, 91, 92, 93, 94, 96, 97} {
		m, e := migrations.Find(n)
		check(e)
		check(db.Exec(m.SQL).Error)
	}
	check(db.Exec("ALTER TABLE workflow_runs ADD COLUMN owner_auth_version bigint NOT NULL DEFAULT 0").Error)
	// Other sandbox tables from 0095 are outside the worker fixture.
	check(db.Exec("CREATE UNIQUE INDEX ux_workflow_node_run_binding ON workflow_node_runs (tenant_id, run_id, id)").Error)
	for _, version := range []int{99, 100, 101, 103, 104, 105} {
		m, e := migrations.Find(version)
		check(e)
		check(db.Exec(m.SQL).Error)
	}
	check(db.AutoMigrate(&model.TenantSettingValue{}))
	check(outbox.AutoMigrate(db))
	check(job.AutoMigrate(db))
	check(idempotency.AutoMigrate(db))
	check(audit.NewGormRecorder(db).AutoMigrate())
	a := workflowRuntimeFixture(t, db, schema)
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr})
	t.Cleanup(func() { inspector.DeleteQueue(schema, true); inspector.Close() })
	return a, db, schema
}

func startWorkflowWorker(t *testing.T, schema, first string) *exec.Cmd {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	logPath := filepath.Join(t.TempDir(), "worker.log")

	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorkflowAsynqWorkerProcess$")
	cmd.Env = append(os.Environ(), "WORKFLOW_TEST_SCHEMA="+schema, "WORKFLOW_TEST_FIRST="+first)
	log, e := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	check(e)
	cmd.Stdout = log
	cmd.Stderr = log
	check(cmd.Start())
	log.Close()
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if t.Failed() {
			b, _ := os.ReadFile(logPath)
			t.Log(string(b))
		}
	})
	return cmd
}

func TestWorkflowActionEventWorker(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).PrincipalID = "creator"
	call := func(id string, body any) any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		result, err := a.Actions.Invoke(ctx, id, raw)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return result
	}
	beforePublish := time.Now().UTC().Add(-time.Second)
	canvasGraph := func(filter string, triggerType string) json.RawMessage {
		t.Helper()
		if triggerType == "trigger.manual" {
			return json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"write","type":"action","config":{"action_id":"demo.doc_create","arguments":{"title":"同步测试"}},"position":{"x":10,"y":0}}],"edges":[{"source":"start","target":"write"}]}`)
		}
		return json.RawMessage(fmt.Sprintf(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.action_event","config":{"action_id":"demo.doc_create","filters":{"$input/input/title":%q},"mapping":{"forward":"$input/input/title"}},"position":{"x":0,"y":0}},{"id":"write","type":"action","config":{"action_id":"demo.doc_create","arguments":{"title":"同步测试"}},"position":{"x":10,"y":0}}],"edges":[{"source":"start","target":"write"}]}`, filter))
	}
	call("workflow.create", map[string]any{"code": "canvas-sync", "name": "画布同步", "enabled": true, "graph_json": canvasGraph("first", "trigger.action_event")})
	call("workflow.publish", map[string]any{"code": "canvas-sync", "revision": 1})
	triggerQuery := func() *gorm.DB { return tenant.GuardedDB(db).WithContext(ctx) }
	var synced studio.WorkflowTrigger
	if err := triggerQuery().Where("workflow_id = ?", call("workflow.get", map[string]string{"code": "canvas-sync"}).(studio.Detail).ID).First(&synced).Error; err != nil {
		t.Fatal("publish did not materialize canvas trigger:", err)
	}
	if synced.ActionID != "demo.doc_create" || !synced.Enabled || synced.Config.Filters["$input/input/title"] == nil || string(synced.Config.Filters["$input/input/title"]) != `"first"` || synced.Config.Mapping["forward"] != "$input/input/title" {
		t.Fatalf("published binding does not match canvas: %+v", synced)
	}
	var prePublishMatches int64
	if err := triggerQuery().Model(&studio.WorkflowTrigger{}).Where("id = ? AND updated_at <= ?", synced.ID, beforePublish).Count(&prePublishMatches).Error; err != nil || prePublishMatches != 0 {
		t.Fatalf("event predating publication should not match its binding: count=%d err=%v", prePublishMatches, err)
	}
	firstUpdated := synced.UpdatedAt
	call("workflow.update", map[string]any{"code": "canvas-sync", "revision": 2, "graph_json": canvasGraph("second", "trigger.action_event")})
	if err := triggerQuery().First(&synced, "id = ?", synced.ID).Error; err != nil || string(synced.Config.Filters["$input/input/title"]) != `"first"` {
		t.Fatalf("draft update changed active binding: %+v %v", synced, err)
	}
	call("workflow.publish", map[string]any{"code": "canvas-sync", "revision": 3})
	if err := triggerQuery().First(&synced, "id = ?", synced.ID).Error; err != nil || string(synced.Config.Filters["$input/input/title"]) != `"second"` || !synced.UpdatedAt.After(firstUpdated) {
		t.Fatalf("republish did not update and reactivate binding: %+v %v", synced, err)
	}
	call("workflow.update", map[string]any{"code": "canvas-sync", "revision": 4, "graph_json": canvasGraph("", "trigger.manual")})
	call("workflow.publish", map[string]any{"code": "canvas-sync", "revision": 5})
	if err := triggerQuery().First(&synced, "id = ?", synced.ID).Error; err == nil {
		t.Fatal("manual workflow publication retained an action-event binding")
	}
	call("workflow.create", map[string]any{"code": "canvas-delete", "name": "删除保留绑定", "enabled": true, "graph_json": canvasGraph("delete", "trigger.action_event")})
	call("workflow.publish", map[string]any{"code": "canvas-delete", "revision": 1})
	deleteDetail := call("workflow.get", map[string]string{"code": "canvas-delete"}).(studio.Detail)
	call("workflow.delete", map[string]any{"code": "canvas-delete", "revision": deleteDetail.Revision})
	var retained studio.WorkflowTrigger
	if err := triggerQuery().First(&retained, "workflow_id = ?", deleteDetail.ID).Error; err != nil || retained.Enabled {
		t.Fatalf("deleted workflow must retain its disabled binding: %+v err=%v", retained, err)
	}
	ctxRestricted := workflowActor("tenant-a", "workflow.run", "workflow.publish", "workflow.create")
	auth.MustFromContext(ctxRestricted).PrincipalID = "restricted"
	createRestricted, _ := json.Marshal(map[string]any{"code": "canvas-forbidden", "name": "无权来源", "enabled": true, "graph_json": canvasGraph("first", "trigger.action_event")})
	if _, err := a.Actions.Invoke(ctxRestricted, "workflow.create", createRestricted); err != nil {
		t.Fatal("create workflow for restricted owner:", err)
	}
	_, err := a.Actions.Invoke(ctxRestricted, "workflow.publish", json.RawMessage(`{"code":"canvas-forbidden","revision":1}`))
	if appErr, ok := errs.AsAppError(err); !ok || appErr.Code != errs.CodeValidation || len(appErr.Fields) == 0 || appErr.Fields[0].Field != "graph_json" {
		t.Fatalf("owner without source-action permission should get graph field validation: %v", err)
	}
	if got := call("workflow.get", map[string]string{"code": "canvas-forbidden"}).(studio.Detail); got.Revision != 1 || got.PublishedVersionID != nil {
		t.Fatalf("failed publication was not rolled back: %+v", got)
	}
	// Exercise legacy multi-binding APIs independently of canvas publication.
	graph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"write","type":"action","config":{"action_id":"demo.doc_create","arguments":{"title":"事件工作流产物"}},"position":{"x":10,"y":0}}],"edges":[{"source":"start","target":"write"}]}`)
	call("workflow.create", map[string]any{"code": "loop", "name": "循环", "enabled": true, "graph_json": graph})
	call("workflow.publish", map[string]any{"code": "loop", "revision": 1})
	bind := func(revision int, match string, enabled, allow bool) string {
		t.Helper()
		cfg := map[string]any{"action_id": "demo.doc_create", "filters": map[string]string{"$input/input/title": match}, "mapping": map[string]string{"forward": "$input/input/title", "source_doc": "$input/output/id"}, "allow_workflow": allow}
		return call("workflow.trigger_create", map[string]any{"code": "loop", "revision": revision, "kind": "action_event", "config": cfg, "enabled": enabled}).(studio.TriggerResult).TriggerID
	}
	recursive := bind(2, "match", true, true)
	externalOnly := bind(3, "external", true, false)
	bind(4, "miss", true, false)
	disabled := bind(5, "match", true, true)
	call("workflow.trigger_set_enabled", map[string]any{"code": "loop", "revision": 6, "trigger_id": disabled, "enabled": false})
	if got := call("workflow.trigger_get", map[string]string{"code": "loop", "trigger_id": disabled}).(studio.WorkflowTrigger); got.Enabled {
		t.Fatal("binding still enabled")
	}
	if got := call("workflow.trigger_list", map[string]string{"code": "loop"}).(pagination.Result[studio.WorkflowTrigger]); got.Total != 4 {
		t.Fatalf("bindings: %+v", got)
	}

	source := workflowActor("tenant-a", "demo.doc_create")
	parentGraph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"hello","type":"action","config":{"action_id":"demo.step"},"position":{"x":10,"y":0}}],"edges":[{"source":"start","target":"hello"}]}`)
	call("workflow.create", map[string]any{"code": "parent", "name": "父运行", "enabled": true, "graph_json": parentGraph})
	call("workflow.publish", map[string]any{"code": "parent", "revision": 1})
	for _, val := range []string{"match", "external", "ignored"} {
		raw, _ := json.Marshal(map[string]string{"title": val})
		if _, err := a.Actions.Invoke(source, "demo.doc_create", raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Actions.Invoke(workflowActor("tenant-b", "demo.doc_create"), "demo.doc_create", json.RawMessage(`{"title":"match"}`)); err != nil {
		t.Fatal(err)
	}
	for depth := 1; depth <= studio.MaxTriggerDepth; depth++ {
		parentRun := call("workflow.run", map[string]any{"code": "parent", "input": map[string]any{}}).(studio.WorkflowRun)
		parent := *auth.MustFromContext(source)
		parent.WorkflowRunID, parent.WorkflowDepth = parentRun.ID, depth
		for _, value := range []string{"match", "external"} {
			raw, _ := json.Marshal(map[string]string{"title": value})
			if _, err := a.Actions.Invoke(auth.WithContext(source, &parent), "demo.doc_create", raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	startWorkflowWorker(t, schema, "events")
	var runs []studio.WorkflowRun
	until := time.Now().Add(45 * time.Second)
	for time.Now().Before(until) {
		runs = call("workflow.run_list", map[string]string{"code": "loop"}).(pagination.Result[studio.WorkflowRun]).Items
		// This also waits for the default-excluded nested event to be handled.
		var pending int64
		if err := db.Model(&outbox.Event{}).Where("status <> ?", "published").Count(&pending).Error; err != nil {
			t.Fatal(err)
		}
		allFinished := len(runs) == 5
		for _, r := range runs {
			allFinished = allFinished && r.FinishedAt != nil
		}
		if allFinished && pending == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(runs) != 5 {
		t.Fatalf("expected 3 completed + 1 rejected recursive run and one external-only run: %+v", runs)
	}
	seen := map[int]bool{}
	var original outbox.Event
	for _, r := range runs {
		if r.TriggeredBy != "creator" || r.TriggerSource != "action_event" || r.SourceEventID == nil || r.TriggerID == nil || r.FinishedAt == nil {
			t.Fatalf("run provenance/status: %+v", r)
		}
		switch *r.TriggerID {
		case recursive:
			seen[r.Depth] = true
			if r.Depth == 1 {
				if err := db.First(&original, "id = ?", *r.SourceEventID).Error; err != nil {
					t.Fatal(err)
				}
				var summary action.Completion
				if err := json.Unmarshal(original.PayloadJSON, &summary); err != nil {
					t.Fatal(err)
				}
				var input struct {
					SourceDoc string `json:"source_doc"`
				}
				if err := json.Unmarshal(r.InputJSON, &input); err != nil || input.SourceDoc == "" || string(summary.Output["id"]) != strconv.Quote(input.SourceDoc) {
					t.Fatalf("output reference was not mapped: %s", r.InputJSON)
				}
				if original.ActorID != "tester" {
					t.Fatalf("source actor: %s", original.ActorID)
				}
			}
			if !strings.Contains(string(r.InputJSON), "match") {
				t.Fatalf("mapped input: %s", r.InputJSON)
			}
		case externalOnly:
			if r.Depth != 1 || !strings.Contains(string(r.InputJSON), "external") {
				t.Fatalf("default exclusion: %+v", r)
			}
		default:
			t.Fatalf("disabled or unmatched trigger fired: %+v", r)
		}
		if r.Depth == studio.MaxTriggerDepth+1 {
			if r.Status != studio.Failed || !strings.Contains(r.Error, "深度") || r.WorkerJobID != "" {
				t.Fatalf("depth rejection: %+v", r)
			}
		} else if r.Status != studio.Succeeded || len(r.OutputJSON) == 0 {
			t.Fatalf("worker did not finish: %+v", r)
		}
	}
	written := 0
	for _, doc := range call("demo.doc_list", struct{}{}).(map[string]any)["items"].([]showcase.RevisionDoc) {
		if doc.Title == "事件工作流产物" && doc.CreatedBy == "creator" {
			written++
		}
	}
	if written != 4 {
		t.Fatalf("expected four documents created by the event workflow owner, got %d", written)
	}
	for i := 1; i <= studio.MaxTriggerDepth+1; i++ {
		if !seen[i] {
			t.Fatalf("missing depth %d", i)
		}
	}
	h, ok := a.Outbox.Handlers.Get("workflow.match_action_event")
	if !ok {
		t.Fatal("missing subscriber")
	}
	event := outbox.Envelope{ID: original.ID, Realm: auth.RealmTenant, TenantID: original.TenantID, EventType: original.EventType, AggregateID: original.AggregateID, OccurredAt: original.OccurredAt, Payload: original.PayloadJSON}
	if err := h.Handle(source, event); err != nil {
		t.Fatal(err)
	}
	if got := call("workflow.run_list", map[string]string{"code": "loop"}).(pagination.Result[studio.WorkflowRun]); got.Total != 5 {
		t.Fatal("duplicate delivery started another run")
	}

	// The binding matches the title, but its mapped output/id is absent.
	event.ID = uuid.NewString()
	event.Payload = json.RawMessage(`{"input":{"title":"match"},"output":{}}`)
	for range 2 {
		if err := h.Handle(source, event); err == nil || !strings.Contains(err.Error(), "$input/output/id") {
			t.Fatalf("expected missing mapping error on delivery, got %v", err)
		}
		if got := call("workflow.run_list", map[string]string{"code": "loop"}).(pagination.Result[studio.WorkflowRun]); got.Total != 5 {
			t.Fatalf("invalid event changed run count to %d", got.Total)
		}
	}
}

type unavailableCompletionWriter struct{ outbox.Writer }

func (w unavailableCompletionWriter) Append(ctx context.Context, tx *gorm.DB, in outbox.AppendInput) (outbox.Envelope, error) {
	if in.EventType == "action.completed" {
		return outbox.Envelope{}, fmt.Errorf("test outbox unavailable")
	}
	return w.Writer.Append(ctx, tx, in)
}

func TestWorkflowEventDeliveryFailurePreservesSource(t *testing.T) {
	a, db, _ := newWorkflowWorkerFixture(t)
	owner := workflowActor("tenant-a", "*")
	auth.MustFromContext(owner).PrincipalID = "panic-owner"
	invoke := func(ctx context.Context, id, raw string) any {
		t.Helper()
		v, err := a.Actions.Invoke(ctx, id, json.RawMessage(raw))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return v
	}
	invoke(owner, "workflow.create", `{"code":"fault","name":"故障隔离","enabled":true,"graph_json":{"schema_version":1,"nodes":[{"type":"trigger.manual","id":"source","config":{},"position":{"x":0,"y":0}}],"edges":[]}}`)
	invoke(owner, "workflow.publish", `{"code":"fault","revision":1}`)
	invoke(owner, "workflow.trigger_create", `{"code":"fault","revision":2,"kind":"action_event","enabled":true,"config":{"action_id":"demo.doc_create"}}`)
	source := workflowActor("tenant-a", "demo.doc_create")
	invoke(source, "demo.doc_create", `{"title":"已投递"}`)
	if err := a.Outbox.Dispatcher.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	var delivery outbox.Delivery
	if err := db.Where("handler_name = ? AND last_error = ?", "workflow.match_action_event", "工作流事件处理异常").First(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	a.Outbox.Writer = unavailableCompletionWriter{a.Outbox.Writer}
	invoke(source, "demo.doc_create", `{"title":"事件不可用"}`)
	var successes int64
	if err := db.Model(&audit.Record{}).Where("action_id = ? AND actor_id = ? AND result = ?", "demo.doc_create", "tester", "success").Count(&successes).Error; err != nil || successes != 2 {
		t.Fatalf("source audit: %d %v", successes, err)
	}
	docs := invoke(owner, "demo.doc_list", "{}").(map[string]any)["items"].([]showcase.RevisionDoc)
	if len(docs) != 2 {
		t.Fatalf("source writes lost: %d", len(docs))
	}
}
