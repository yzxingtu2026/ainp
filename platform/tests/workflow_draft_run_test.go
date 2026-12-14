package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowDraftRunPermissionContract(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	act, ok := a.Actions.Get("workflow.draft_run")
	if !ok || act.Meta.PermissionCode(act.ID) != "workflow.update" || act.Meta.AI.ExposeTool || act.Meta.AI.ExclusionReason == "" || act.Meta.Idempotency == nil || act.Meta.Audit == nil || !*act.Meta.Audit {
		t.Fatalf("invalid draft run contract: %+v", act.Meta)
	}
	_, err := a.Actions.Invoke(workflowActor("a", "workflow.run"), act.ID, json.RawMessage(`{"code":"draft","revision":1}`))
	if err == nil {
		t.Fatal("run permission admitted editor-only action")
	}
	// The update permission passes authorization and reaches the scheduler guard.
	_, err = a.Actions.Invoke(workflowActor("a", "workflow.update"), act.ID, json.RawMessage(`{"code":"draft","revision":1}`))
	if err == nil || !strings.Contains(err.Error(), "调度未启用") {
		t.Fatalf("update permission did not reach scheduler: %v", err)
	}
}

func TestWorkflowDraftRunAndPublishNodeDenials(t *testing.T) {
	a, db, _ := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	if err := access.RegisterRoleActions(a, access.NewRoleService(db, nil, a.Actions, a.Capabilities)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     string
		access action.AccessMode
		effect string
	}{
		{"demo.public", action.AccessPublic, "read"},
		{"demo.external", action.AccessPermission, "external"},
	} {
		ai := action.ExcludeFromAI(action.AIExcludePendingSafetyReview)
		ai.Risk, ai.SideEffect, ai.RequiresConfirmation = "medium", tc.effect, tc.effect == "external"
		if err := a.RegisterAction(action.Action{
			ID: tc.id, Meta: action.Metadata{Capability: "demo", Access: tc.access, AI: ai},
			Handler: func(context.Context, json.RawMessage) (any, error) {
				t.Fatal("denied node executed")
				return nil, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id, key, reason string
	}{
		{access.ActionRoleCreate, "workflow.node_risk_denied", "风险过高或未分级"},
		{"demo.public", "workflow.node_public_denied", "公开动作"},
		{"demo.external", "workflow.node_side_effect_denied", "副作用类型"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			// Keep the rejected action inside the iteration, as in a saved high-risk write workflow.
			graph := strings.NewReplacer("system.account_list", access.ActionRoleList, "username", "name",
				"system.account_get", tc.id, `"id":"$item/id"`, `"id":"$item/id","name":"$item/name","status":"$item/status"`).Replace(string(iterationFixture))
			create := `{"code":"` + tc.id + `","name":"节点拒绝"}`
			if _, err := a.Actions.Invoke(ctx, "workflow.create", json.RawMessage(create)); err != nil {
				t.Fatal(err)
			}
			update := `{"code":"` + tc.id + `","revision":1,"graph_json":` + graph + `}`
			if _, err := a.Actions.Invoke(ctx, "workflow.update", json.RawMessage(update)); err != nil {
				t.Fatalf("save draft: %v", err)
			}
			for _, verb := range []string{"workflow.draft_run", "workflow.publish"} {
				_, err := a.Actions.Invoke(ctx, verb, json.RawMessage(`{"code":"`+tc.id+`","revision":2}`))
				e, ok := errs.AsAppError(err)
				if !ok || e.Code != errs.CodeValidation || e.Key() != tc.key {
					t.Fatalf("%s: expected %s, got %+v", verb, tc.key, e)
				}
				if len(e.Fields) != 1 || e.Fields[0].Field != "graph_json" ||
					!strings.Contains(e.Fields[0].Message, "detail") || !strings.Contains(e.Fields[0].Message, tc.reason) {
					t.Fatalf("%s: missing node or reason in %+v", verb, e.Fields)
				}
			}
		})
	}
}

func TestWorkflowDraftRunSnapshotAndEvents(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).PrincipalID = "creator"
	auth.MustFromContext(ctx).AuthVersion = 1
	call := func(verb string, body any) (any, error) {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return a.Actions.Invoke(ctx, "workflow."+verb, raw)
	}
	invoke := func(verb string, body any) any {
		t.Helper()
		v, err := call(verb, body)
		if err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		return v
	}
	makeGraph := func(value string) json.RawMessage {
		return json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"write","type":"action","config":{"action_id":"demo.doc_create","arguments":{"title":"` + value + `"}},"position":{"x":10,"y":0}}],"edges":[{"source":"start","target":"write"}]}`)
	}
	invoke("create", map[string]any{"code": "draft", "name": "草稿", "enabled": false})
	if _, err := call("draft_run", map[string]any{"code": "draft", "revision": 1}); err == nil {
		t.Fatal("empty graph admitted")
	}
	invoke("update", map[string]any{"code": "draft", "revision": 1, "graph_json": makeGraph("before")})
	if _, err := call("draft_run", map[string]any{"code": "draft", "revision": 1}); err == nil {
		t.Fatal("stale revision admitted")
	}
	if _, err := call("run", map[string]any{"code": "draft"}); err == nil {
		t.Fatal("unpublished production run admitted")
	}
	policy := settings.NewSettingService(db, a.Settings)
	if _, err := policy.Update(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":0,"values":{"allow_write":false,"allow_destructive":false}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := call("draft_run", map[string]any{"code": "draft", "revision": 2}); err == nil {
		t.Fatal("write-disabled draft admitted")
	} else if e, ok := errs.AsAppError(err); !ok || e.Key() != "workflow.write_disabled" {
		t.Fatalf("setting not identified: %v", err)
	}
	if _, err := policy.Reset(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":1}`)); err != nil {
		t.Fatal(err)
	}
	run := invoke("draft_run", map[string]any{"code": "draft", "revision": 2}).(studio.WorkflowRun)
	if run.TriggerSource != studio.DraftDebug || run.GraphSnapshot == nil {
		t.Fatalf("not a frozen draft: %+v", run)
	}
	cancelled := invoke("draft_run", map[string]any{"code": "draft", "revision": 2}).(studio.WorkflowRun)
	cancelled = invoke("run_cancel", studio.RunRequest{RunID: cancelled.ID}).(studio.WorkflowRun)
	if cancelled.Status != studio.Cancelled {
		t.Fatal("queued draft not cancelled")
	}
	// Save again before the worker starts, then publish the same draft row.
	invoke("update", map[string]any{"code": "draft", "revision": 2, "graph_json": makeGraph("after")})
	invoke("publish", map[string]any{"code": "draft", "revision": 3})
	if _, err := call("draft_run", map[string]any{"code": "draft", "revision": 4}); err == nil {
		t.Fatal("published version admitted as draft")
	}
	invoke("update", map[string]any{"code": "draft", "revision": 4, "enabled": true})
	invoke("trigger_create", map[string]any{"code": "draft", "revision": 5, "kind": "action_event", "enabled": true, "config": map[string]any{"action_id": "demo.doc_create", "allow_workflow": true}})
	// Direct handler delivery proves the gate regardless of dispatcher timing.
	handler, ok := a.Outbox.Handlers.Get("workflow.match_action_event")
	if !ok {
		t.Fatal("missing matcher")
	}
	event := outbox.Envelope{ID: "draft-event", EventType: "action.completed", AggregateID: "demo.doc_create", TenantID: "tenant-a", Realm: auth.RealmTenant, OccurredAt: time.Now().UTC().Add(time.Second), Payload: json.RawMessage(`{"input":{"title":"before"},"output":{}}`), Metadata: map[string]string{"workflow_run_id": run.ID, "workflow_depth": "1"}}
	if err := handler.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	history := invoke("run_list", map[string]any{"code": "draft", "trigger_source": studio.DraftDebug}).(pagination.Result[studio.WorkflowRun])
	if history.Total != 2 {
		t.Fatalf("draft filter: %+v", history)
	}
	other := invoke("run_list", map[string]any{"code": "draft", "trigger_source": "action_event"}).(pagination.Result[studio.WorkflowRun])
	if other.Total != 0 {
		t.Fatal("draft event fanned out")
	}
	if _, err := a.Actions.Invoke(workflowActor("tenant-b", "*"), "workflow.run_get", json.RawMessage(`{"run_id":"`+run.ID+`"}`)); err == nil {
		t.Fatal("cross tenant run exposed")
	}
	// Independent API and worker process consume the same persisted snapshot.
	a.Outbox.Start(ctx)
	defer a.Outbox.Stop()
	startWorkflowWorker(t, schema, "events")
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		got := invoke("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		if got.FinishedAt != nil {
			if got.Status != studio.Succeeded {
				t.Fatalf("draft failed: %+v", got)
			}
			tdb, err := tenant.TenantDB(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			nodes, err := tenant.NewTenantRepository[studio.WorkflowNodeRun](tdb)
			if err != nil {
				t.Fatal(err)
			}
			node, err := nodes.First("run_id=? AND node_id=?", run.ID, "write")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(node.InputJSON), "before") || strings.Contains(string(node.InputJSON), "after") {
				t.Fatalf("draft snapshot changed: %s", node.InputJSON)
			}
			all := invoke("run_list", map[string]any{"code": "draft"}).(pagination.Result[studio.WorkflowRun])
			if all.Total != 2 {
				t.Fatalf("draft completion fanned out: %+v", all)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("draft worker timed out")
}
