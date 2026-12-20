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
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowNodeDebugPermissionContract(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	act, ok := a.Actions.Get("workflow.node_debug")
	if !ok || act.Meta.PermissionCode(act.ID) != "workflow.update" || act.Meta.AI.ExposeTool || act.Meta.Idempotency == nil || act.Meta.Audit == nil || !*act.Meta.Audit {
		t.Fatalf("invalid debug contract: %+v", act.Meta)
	}
	for _, permission := range []string{"workflow.run", "workflow.update"} {
		_, err := a.Actions.Invoke(workflowActor("a", permission), act.ID, json.RawMessage(`{"code":"draft","node_id":"step"}`))
		if err == nil {
			t.Fatal("expected scheduler or permission rejection")
		}
		if strings.Contains(err.Error(), "调度未启用") != (permission == "workflow.update") {
			t.Fatalf("incorrect permission gate: %v", err)
		}
	}
}

func TestWorkflowNodeDebugSnapshotLatestAndIsolation(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).PrincipalID = "creator"
	auth.MustFromContext(ctx).AuthVersion = 1
	call := func(verb string, body any) (any, error) {
		raw, _ := json.Marshal(body)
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
	invoke("create", map[string]any{"code": "single", "name": "单节点", "enabled": false})
	graph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"write","type":"action","config":{"action_id":"demo.doc_create","mapping":{"title":"$nodes/start/title"}},"position":{"x":10,"y":0}},{"id":"downstream","type":"action","config":{"action_id":"demo.doc_create","arguments":{"title":"must-not-run"}},"position":{"x":20,"y":0}}],"edges":[{"source":"start","target":"write"},{"source":"write","target":"downstream"}]}`)
	invoke("update", map[string]any{"code": "single", "revision": 1, "graph_json": graph})
	for _, body := range []map[string]any{
		{"code": "single", "node_id": "missing"},
		{"code": "single", "node_id": "write", "upstream": map[string]any{"downstream": map[string]any{}}},
		{"code": "single", "node_id": "write", "revision": 1},
	} {
		if _, err := call("node_debug", body); err == nil {
			t.Fatalf("invalid debug admitted: %+v", body)
		}
	}
	empty := invoke("node_run_latest", map[string]any{"code": "single", "node_id": "write"})
	if row, ok := empty.(*studio.NodeRunLatest); !ok || row != nil {
		t.Fatalf("expected no history: %+v", empty)
	}
	policy := settings.NewSettingService(db, a.Settings)
	if _, err := policy.Update(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":0,"values":{"allow_write":false,"allow_destructive":false}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := call("node_debug", map[string]any{"code": "single", "node_id": "write"}); err == nil || !strings.Contains(err.Error(), "写入") {
		t.Fatalf("write policy ignored: %v", err)
	}
	if _, err := policy.Reset(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":1}`)); err != nil {
		t.Fatal(err)
	}
	restricted := workflowActor("tenant-a", "workflow.update")
	auth.MustFromContext(restricted).PrincipalID = "creator"
	if _, err := a.Actions.Invoke(restricted, "workflow.node_debug", json.RawMessage(`{"code":"single","node_id":"write"}`)); err == nil {
		t.Fatal("target action permission bypassed")
	}
	// A non-owner must be checked with their own permissions, not the owner's.
	other := workflowActor("tenant-a", "workflow.update")
	auth.MustFromContext(other).PrincipalID = "other"
	if _, err := a.Actions.Invoke(other, "workflow.node_debug", json.RawMessage(`{"code":"single","node_id":"write"}`)); err == nil || !strings.Contains(err.Error(), "demo.doc_create") {
		t.Fatalf("non-owner target action permission bypassed: %v", err)
	}
	run := invoke("node_debug", map[string]any{"code": "single", "node_id": "write", "revision": 2, "input": map[string]any{"title": "run-input"}, "upstream": map[string]any{"start": map[string]any{"title": "mock-edited"}}}).(studio.WorkflowRun)
	if run.TriggerSource != studio.NodeDebug || run.GraphSnapshot == nil {
		t.Fatalf("missing snapshot: %+v", run)
	}
	// Saving and publishing before queue consumption cannot change the target/mocks.
	invoke("update", map[string]any{"code": "single", "revision": 2, "graph_json": json.RawMessage(strings.ReplaceAll(string(graph), "$nodes/start/title", "$input/title"))})
	invoke("publish", map[string]any{"code": "single", "revision": 3})
	invoke("update", map[string]any{"code": "single", "revision": 4, "enabled": true})
	invoke("trigger_create", map[string]any{"code": "single", "revision": 5, "kind": "action_event", "enabled": true, "config": map[string]any{"action_id": "demo.doc_create", "allow_workflow": true}})
	a.Outbox.Start(ctx)
	defer a.Outbox.Stop()
	startWorkflowWorker(t, schema, "events")
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		got := invoke("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		if got.FinishedAt == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if got.Status != studio.Succeeded {
			t.Fatalf("debug failed: %+v", got)
		}
		nodes := invoke("node_run_list", map[string]any{"run_id": run.ID}).(pagination.Result[studio.WorkflowNodeRun])
		if nodes.Total != 1 || nodes.Items[0].NodeID != "write" || !strings.Contains(string(nodes.Items[0].InputJSON), "mock-edited") {
			t.Fatalf("not isolated: %+v", nodes)
		}
		latest := invoke("node_run_latest", map[string]any{"code": "single", "node_id": "write"}).(studio.NodeRunLatest)
		if latest.RunID != run.ID || latest.TriggerSource != studio.NodeDebug || !strings.Contains(string(latest.RunInput), "run-input") {
			t.Fatalf("wrong provenance: %+v", latest)
		}
		handler, _ := a.Outbox.Handlers.Get("workflow.match_action_event")
		if err := handler.Handle(ctx, outbox.Envelope{ID: "debug-event", EventType: "action.completed", AggregateID: "demo.doc_create", TenantID: "tenant-a", Realm: auth.RealmTenant, OccurredAt: time.Now().UTC(), Metadata: map[string]string{"workflow_run_id": run.ID, "workflow_depth": "1"}}); err != nil {
			t.Fatal(err)
		}
		history := invoke("run_list", map[string]any{"code": "single", "trigger_source": studio.NodeDebug}).(pagination.Result[studio.WorkflowRun])
		events := invoke("run_list", map[string]any{"code": "single", "trigger_source": "action_event"}).(pagination.Result[studio.WorkflowRun])
		if events.Total != 0 {
			t.Fatalf("debug fanned out: %+v", events)
		}
		if history.Total != 1 {
			t.Fatalf("wrong history: %+v", history)
		}
		raw := json.RawMessage(`{"code":"single","node_id":"write"}`)
		if _, err := a.Actions.Invoke(workflowActor("tenant-b", "*"), "workflow.node_run_latest", raw); err == nil {
			t.Fatal("cross-tenant history exposed")
		}
		return
	}
	t.Fatal("debug worker timed out")
}

func TestWorkflowNodeDebugDestructivePolicy(t *testing.T) {
	a, db, _ := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	actor := auth.MustFromContext(ctx)
	actor.PrincipalID = "creator"
	actor.AuthVersion = 1
	meta := action.ExcludeFromAI(action.AIExcludePendingSafetyReview)
	meta.Risk = "medium"
	meta.SideEffect = "destructive"
	if err := a.RegisterAction(action.Action{ID: "demo.debug_destructive", Meta: action.Metadata{Capability: "demo", Name: "删除测试", AI: meta}, Handler: action.JSON(func(context.Context, struct{}) (any, error) { return map[string]any{"ok": true}, nil })}); err != nil {
		t.Fatal(err)
	}
	call := func(verb string, body any) (any, error) {
		raw, _ := json.Marshal(body)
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
	invoke("create", map[string]any{"code": "destructive", "name": "删除开关", "enabled": false})
	graph := map[string]any{"schema_version": 1, "nodes": []any{
		map[string]any{"id": "start", "type": "trigger.manual", "config": map[string]any{}, "position": map[string]int{"x": 0, "y": 0}},
		map[string]any{"id": "del", "type": "action", "config": map[string]any{"action_id": "demo.debug_destructive"}, "position": map[string]int{"x": 10, "y": 0}},
	}, "edges": []any{map[string]string{"source": "start", "target": "del"}}}
	invoke("update", map[string]any{"code": "destructive", "revision": 1, "graph_json": graph})
	policy := settings.NewSettingService(db, a.Settings)
	if _, err := policy.Update(ctx, json.RawMessage(`{"key":"workflow.execution_policy","revision":0,"values":{"allow_write":true,"allow_destructive":false}}`)); err != nil {
		t.Fatal(err)
	}
	_, err := call("node_debug", map[string]any{"code": "destructive", "node_id": "del", "revision": 2})
	if err == nil || !strings.Contains(err.Error(), "允许工作流执行删除类动作") {
		t.Fatalf("destructive switch ignored: %v", err)
	}
}
