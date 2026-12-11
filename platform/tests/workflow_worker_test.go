package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/asynqadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

type workflowAuthorization struct{}

func (workflowAuthorization) Kind() auth.PrincipalKind { return auth.PrincipalKindAccount }
func (workflowAuthorization) CurrentAccountPermissions(_ context.Context, owner string) ([]string, error) {
	if owner == "creator" {
		return []string{"demo.step"}, nil
	}
	return nil, auth.ErrAuthorizationInvalid
}
func (workflowAuthorization) LoadAuthorization(_ context.Context, r auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	perms := []string{"workflow.run"}
	if r.PrincipalID != "restricted" {
		perms = append(perms, "demo.step")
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
	a.Outbox, err = outbox.NewRuntime(db, config.OutboxConfig{})
	check(err)
	opt := asynqadapter.RedisOpt{Addr: os.Getenv("AINP_TEST_REDIS_ADDR")}
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{Enabled: true, Transport: workflowTransport{asynqadapter.NewClientTransport(opt), queue}})
	check(err)
	t.Cleanup(func() { a.Jobs.Close() })
	check(module.Register(a))
	check(a.RegisterCapability(capability.Capability{ID: "demo", Name: "测试"}))
	meta := action.ExcludeFromAI(action.AIExcludePendingSafetyReview)
	meta.Risk = "low"
	meta.SideEffect = "read"
	type input struct {
		Value string `json:"value"`
	}
	var retryCalls atomic.Int32
	check(a.RegisterAction(action.Action{ID: "demo.step", Meta: action.Metadata{Capability: "demo", Name: "测试节点", AI: meta}, Handler: action.JSON(func(ctx context.Context, in input) (any, error) {
		if in.Value == "fail" || (in.Value == "retry" && retryCalls.Add(1) == 1) {
			return nil, fmt.Errorf("test failure")
		}
		if in.Value == "timeout" || in.Value == "cancel" || (in.Value == "pause" && os.Getenv("WORKFLOW_TEST_FIRST") == "yes") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return map[string]string{"value": in.Value}, nil
	})}))
	for _, risk := range []string{"high", "critical", "medium"} {
		m := *meta
		m.Risk = risk
		m.RequiresConfirmation = true
		check(a.RegisterAction(action.Action{ID: "demo." + risk, Meta: action.Metadata{Capability: "demo", Name: risk, AI: &m}, Handler: func(context.Context, json.RawMessage) (any, error) { return nil, nil }}))
	}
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
	server := asynq.NewServer(asynq.RedisClientOpt{Addr: os.Getenv("AINP_TEST_REDIS_ADDR")}, asynq.Config{Concurrency: 2, Queues: map[string]int{schema: 1}, TaskCheckInterval: 100 * time.Millisecond, DelayedTaskCheckInterval: time.Second, RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Second }})
	if err := server.Run(asynqadapter.NewMux(db, a.Jobs.Registry, a.Jobs.Store)); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowWorkerRecoveryAndPolicies(t *testing.T) {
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
	for _, n := range []int{90, 91} {
		m, e := migrations.Find(n)
		check(e)
		check(db.Exec(m.SQL).Error)
	}
	check(outbox.AutoMigrate(db))
	check(job.AutoMigrate(db))
	check(audit.NewGormRecorder(db).AutoMigrate())
	a := workflowRuntimeFixture(t, db, schema)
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
	publish("owner-denied") // explicit medium-risk waiver and authorized owner
	w := create("graph", []any{trigger, step("once", "first"), node("choose", "branch", map[string]any{"condition": "$input/route"}), step("selected", "pause"), step("skipped", "fail"), step("parallel", "other"), node("join", "action", map[string]any{"action_id": "demo.step", "mapping": map[string]string{"value": "$nodes/selected/value"}})},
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
	logPath := filepath.Join(t.TempDir(), "worker.log")
	worker := func(first string) *exec.Cmd {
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
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr})
	t.Cleanup(func() { inspector.DeleteQueue(schema, true); inspector.Close() })
	first := worker("yes")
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
	worker("no")
	// Asynq's crash detector waits for lease expiry plus clock skew tolerance.
	wait(4*time.Minute, func() bool { return get(r.ID).FinishedAt != nil })
	done := get(r.ID)
	rows := nodesFor(r.ID)
	if done.Status != studio.Succeeded || len(rows) != 6 || rows["skipped"].ID != "" || rows["join"].Status != studio.Succeeded || !strings.Contains(string(rows["join"].OutputJSON), "pause") {
		t.Fatalf("resume: %+v nodes=%+v", done, rows)
	}
	var count int64
	check(db.Model(&audit.Record{}).Where("trace_id=? AND action_id=? AND actor_id=? AND client=? AND result=?", r.ID, "demo.step", "publisher", "workflow", "success").Count(&count).Error)
	if count != 4 {
		t.Fatalf("expected each selected action exactly once, audit count=%d", count)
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
