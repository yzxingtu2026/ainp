package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

func TestWorkflowCopilotExecutionContracts(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	provider := aitool.ActionProvider{Actions: a.Actions}
	for _, verb := range []string{"debug_node", "test_run", "run", "run_cancel", "run_trace", "run_get"} {
		d, err := provider.Get(context.Background(), "action:workflow."+verb)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
		if verb == "run_get" || verb == "run_trace" {
			if d.SideEffect != aitool.SideEffectRead {
				t.Fatal(verb)
			}
			continue
		}
		for _, mode := range []aitool.PermissionMode{aitool.PermissionAsk, aitool.PermissionAuto, aitool.PermissionFull} {
			ask, _ := mode.Confirmation(*d)
			if !ask {
				t.Fatalf("%s skipped confirmation in %s", verb, mode)
			}
		}
		if verb == "run" && d.AsyncMode != aitool.AsyncDetached || (verb == "test_run" || verb == "debug_node") && d.AsyncMode != aitool.AsyncWait {
			t.Fatalf("%s async mode %q", verb, d.AsyncMode)
		}
		if verb == "debug_node" || verb == "test_run" {
			if !strings.Contains(string(d.InputSchema), `"revision"`) || d.VisibleToActor(auth.MustFromContext(workflowActor("tenant", "workflow.run"))) {
				t.Fatal("draft admission contract", verb)
			}
			meta, _ := a.Actions.Get(d.RuntimeRef)
			if meta.Meta.EmitsCompletion() {
				t.Fatal("debug admission emits a trigger", verb)
			}
		}
	}
}

// Drive the real background task worker in fresh processes. The Workflow Run
// executes in a separate workflow worker, including after the observer times out.
func TestWorkflowCopilotObserverRecovery(t *testing.T) {
	for _, outcome := range []string{"succeeded", "failed", "cancelled", "timed_out"} {
		t.Run(outcome, func(t *testing.T) {
			a, db, schema := newWorkflowWorkerFixture(t)
			if err := ai.AutoMigrate(db); err != nil {
				t.Fatal(err)
			}
			ctx := workflowActor("tenant-a", "*")
			actor := auth.MustFromContext(ctx)
			actor.PrincipalID = "user-a"
			actor.AuthVersion = 1
			invoke := func(verb string, args any) any {
				t.Helper()
				raw, _ := json.Marshal(args)
				v, err := a.Actions.Invoke(ctx, "workflow."+verb, raw)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			graph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","position":{"x":0,"y":0},"config":{}},{"id":"fail","type":"action","position":{"x":50,"y":0},"config":{"action_id":"demo.step","arguments":{"value":"fail"}}}],"edges":[{"source":"start","target":"fail"}]}`)
			invoke("create", map[string]any{"code": "observer", "name": "observer", "graph_json": graph})
			dbt := tenant.GuardedDB(db).WithContext(ctx)
			service := workflowObserverService(t, db, a)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			run := ai.AgentRun{ID: uuid.NewString(), UserID: "user-a", ConversationID: uuid.NewString(), Status: "waiting_confirmation", Revision: 1, BudgetJSON: json.RawMessage("{}"), IdempotencyKey: uuid.NewString()}
			check(dbt.Create(&run).Error)
			check(dbt.Create(&ai.Conversation{ID: run.ConversationID, TenantID: "tenant-a", OwnerUserID: "user-a", Title: "observer", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: "workspace", Visibility: "private", Status: "active", Revision: 1}).Error)
			scope := ai.ToolScope{ID: uuid.NewString(), PrincipalID: "user-a", ConversationID: &run.ConversationID, AgentRunID: &run.ID, AllowedToolsJSON: json.RawMessage("[]"), AllowedSourcesJSON: json.RawMessage("[]"), AllowedCapabilitiesJSON: json.RawMessage("[]"), LoadedToolsJSON: json.RawMessage("[]"), ExpiresAt: time.Now().Add(time.Hour)}
			check(dbt.Create(&scope).Error)
			inv := ai.ToolInvocation{ID: uuid.NewString(), PrincipalID: "user-a", ScopeID: scope.ID, AgentRunID: &run.ID, ToolCallID: "call", ToolID: "action:workflow.debug_node", Status: "running", StartedAt: time.Now()}
			check(dbt.Create(&inv).Error)
			c := ai.ToolConfirmation{ID: uuid.NewString(), PrincipalID: "user-a", InvocationID: inv.ID, ScopeID: scope.ID, ToolID: inv.ToolID, ToolCallID: inv.ToolCallID, Status: "approved", ExpiresAt: time.Now().Add(time.Hour), ArgumentsJSON: json.RawMessage("{}"), ArgumentsSummaryJSON: json.RawMessage("{}")}
			check(dbt.Create(&c).Error)
			step := ai.AgentStep{ID: uuid.NewString(), RunID: run.ID, Status: "waiting", ConfirmationID: &c.ID, ToolInvocationID: &inv.ID}
			check(dbt.Create(&step).Error)
			caller := *actor
			caller.AgentRunID = run.ID
			caller.ToolInvocationID = inv.ID
			caller.IdempotencyKey = inv.ID
			callctx := aitool.WithScopeID(auth.WithContext(ctx, &caller), scope.ID)
			node := "start"
			if outcome == "failed" {
				node = "fail"
			}
			args, _ := json.Marshal(map[string]any{"code": "observer", "revision": 1, "node_id": node})
			def, err := (&aitool.ActionProvider{Actions: a.Actions}).Get(ctx, inv.ToolID)
			check(err)
			card, err := a.ToolRegistry.PrepareConfirmation(callctx, *def, args)
			check(err)
			a.StageApprovedBackgroundTask = service.StageApprovedBackgroundTask
			_, err = a.Actions.Invoke(aitool.WithApprovedImpact(callctx, inv.ToolID, card.ImpactHash, c.ExpiresAt), def.RuntimeRef, args)
			check(err)
			var task ai.BackgroundTask
			check(dbt.Where("invocation_id=?", inv.ID).First(&task).Error)
			var wr studio.WorkflowRun
			check(dbt.Where("tool_invocation_id=?", inv.ID).First(&wr).Error)
			worker := func() {
				t.Helper()
				cmd := exec.Command(os.Args[0], "-test.run=^TestWorkflowCopilotObserverSubprocess$")
				cmd.Env = append(os.Environ(), "AINP_WORKFLOW_OBSERVER_SCHEMA="+schema, "AINP_WORKFLOW_OBSERVER_TASK="+task.ID)
				if raw, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("worker: %v %s", err, raw)
				}
			}
			worker()
			check(dbt.First(&task, "id=?", task.ID).Error)
			if task.Status != "queued" || task.LeaseOwner != "" {
				t.Fatalf("nonterminal task: %s", task.Status)
			}
			if outcome == "timed_out" {
				check(dbt.Model(&task).Update("deadline_at", time.Now().Add(-time.Second)).Error)
				worker()
			}
			if outcome == "cancelled" {
				invoke("run_cancel", studio.RunRequest{RunID: wr.ID})
			}
			a.Outbox.Start(ctx)
			defer a.Outbox.Stop()
			startWorkflowWorker(t, schema, "events")
			deadline := time.Now().Add(25 * time.Second)
			for wr.FinishedAt == nil && time.Now().Before(deadline) {
				time.Sleep(100 * time.Millisecond)
				check(dbt.First(&wr, "id=?", wr.ID).Error)
			}
			expected := outcome
			if outcome == "timed_out" {
				expected = "succeeded"
			}
			if wr.Status != expected {
				t.Fatalf("workflow status %s, want %s", wr.Status, expected)
			}
			worker()
			worker()
			check(dbt.First(&task, "id=?", task.ID).Error)
			check(dbt.First(&inv, "id=?", inv.ID).Error)
			want := outcome
			if want == "succeeded" {
				want = "completed"
			}
			if task.Status != want || !strings.Contains(string(inv.ResultJSON), wr.ID) {
				t.Fatalf("terminal status=%s result=%s", task.Status, inv.ResultJSON)
			}
			var resumes, requests int64
			check(dbt.Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", run.ID, "ai.agent_run.resume_requested.v1").Count(&resumes).Error)
			check(dbt.Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", wr.ID, "workflow.run_requested.v1").Count(&requests).Error)
			if resumes != 1 || requests != 1 {
				t.Fatalf("resume=%d workflow admission=%d", resumes, requests)
			}
		})
	}
}

func workflowObserverService(t *testing.T, db *gorm.DB, a *app.App) *ai.AgentRuntimeService {
	t.Helper()
	defs := outbox.NewDefinitionRegistry()
	for _, kind := range []string{"ai.background_task.requested.v1", "ai.agent_run.resume_requested.v1", "ai.tool_invocation.finished.v1"} {
		if err := defs.Register(outbox.Definition{EventType: kind, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	writer := outbox.NewWriter(defs)
	tools := ai.NewToolService(db, a.ToolRegistry, nil, writer)
	service := ai.NewAgentRuntimeService(db, nil, nil, tools, nil, writer, workflowObserverAuthorization{}, nil)
	if err := service.RegisterLocalTaskExecutor(workflow.RunObservationTask, a.WorkflowTaskObserver); err != nil {
		t.Fatal(err)
	}
	return service
}

type workflowObserverAuthorization struct{ testTaskAuthorization }

func (a workflowObserverAuthorization) LoadAuthorization(ctx context.Context, req auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	snapshot, err := a.testTaskAuthorization.LoadAuthorization(ctx, req)
	if err == nil {
		snapshot.Permissions = []string{"workflow.run_get"}
	}
	return snapshot, err
}

func TestWorkflowCopilotObserverSubprocess(t *testing.T) {
	schema := os.Getenv("AINP_WORKFLOW_OBSERVER_SCHEMA")
	if schema == "" {
		t.Skip("worker subprocess")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	service := workflowObserverService(t, db, a)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).PrincipalID = "user-a"
	err = service.ExecuteBackgroundTask(ctx, os.Getenv("AINP_WORKFLOW_OBSERVER_TASK"), testTaskReporter{})
	if err != nil && !job.IsPermanent(err) && !job.IsCancelled(err) && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestWorkflowCopilotTracePermissionsAndMedia(t *testing.T) {
	a, db, _ := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	raw := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	call := func(in context.Context, verb string, args any) (any, error) {
		auth.MustFromContext(in).IdempotencyKey = uuid.NewString()
		return a.Actions.Invoke(in, "workflow."+verb, raw(args))
	}
	_, err := call(ctx, "create", map[string]any{"code": "trace", "name": "trace", "graph_json": json.RawMessage(`{"schema_version":1,"nodes":[{"id":"begin","type":"trigger.manual","position":{"x":0,"y":0},"config":{}},{"id":"end","type":"end","position":{"x":1,"y":0},"config":{"mapping":{"title":"$nodes/begin/title"}}}],"edges":[{"source":"begin","target":"end"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	r, err := call(ctx, "node_debug", map[string]any{"code": "trace", "revision": 1, "node_id": "begin"})
	if err != nil {
		t.Fatal(err)
	}
	run := r.(studio.WorkflowRun)
	q := tenant.GuardedDB(db).WithContext(ctx)
	rev := strings.Repeat("a", 64)
	attachment := uuid.NewString()
	info := workflow.MediaInfo{MediaRef: workflow.MediaRef{AttachmentID: attachment, Revision: rev, MediaType: "image"}}
	a.WorkflowInputAttachments = func(context.Context, string) (workflow.MediaInfo, error) { return info, nil }
	output := raw(map[string]any{"attachment_id": attachment, "revision": rev, "secret": "fixture-secret", "internal": "https://private.invalid/path"})
	parent := studio.WorkflowNodeRun{ID: uuid.NewString(), RunID: run.ID, NodeID: "begin", RunSnapshot: studio.RunSnapshot{Status: studio.Succeeded, StartedAt: time.Now(), OutputJSON: output}}
	if err := q.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	idx := 3
	child := studio.WorkflowNodeRun{ID: uuid.NewString(), RunID: run.ID, NodeID: "draw", ParentRunID: &parent.ID, ItemIndex: &idx, MediaFailure: &aimodelruntime.MediaFailure{ReasonCode: "size", Parameter: "size"}, RunSnapshot: studio.RunSnapshot{Status: studio.Failed, StartedAt: time.Now(), Error: "fixture-secret https://private.invalid"}}
	if err := q.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	if err := q.Model(&run).Update("status", studio.Failed).Error; err != nil {
		t.Fatal(err)
	}
	view, err := call(aitool.WithScopeID(workflowActor("tenant-a", "workflow.run_get"), "test"), "run_get", studio.RunRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if view.(studio.RunSummary).FailedNode != "" {
		t.Fatal("node disclosed without node history permission")
	}
	trace := map[string]any{"run_id": run.ID, "scope": "detail", "node_id": "draw"}
	if _, err = call(workflowActor("tenant-a", "workflow.run_get"), "run_trace", trace); err == nil {
		t.Fatal("detail readable without permission")
	}
	if _, err = call(workflowActor("tenant-b", "*"), "run_trace", trace); err == nil {
		t.Fatal("cross-tenant run readable")
	}
	value, err := call(ctx, "run_trace", trace)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(studio.TraceResult).Nodes[0]
	if got.Field != "size" || !got.Retryable || got.Item == nil || *got.Item != 3 || strings.Contains(string(raw(got)), "fixture-secret") {
		t.Fatal(got)
	}
	trace["node_id"] = "begin"
	value, err = call(ctx, "run_trace", trace)
	if err != nil {
		t.Fatal(err)
	}
	safe := string(raw(value))
	if strings.Contains(safe, "fixture-secret") || strings.Contains(safe, "private.invalid") || !strings.Contains(safe, attachment) {
		t.Fatal("invalid redaction or missing authorized asset")
	}
	history := map[string]any{"code": "trace", "revision": 1, "node_id": "end", "source_run_id": run.ID}
	if _, err = call(ctx, "debug_node", history); err != nil {
		t.Fatal(err)
	}
	info.Revision = strings.Repeat("b", 64)
	if _, err = call(ctx, "debug_node", history); err == nil {
		t.Fatal("expired historical attachment accepted")
	}
	history["revision"] = 2
	if _, err = call(ctx, "debug_node", history); err == nil {
		t.Fatal("stale revision accepted")
	}
}
