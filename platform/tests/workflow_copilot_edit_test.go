package tests

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

const copilotReplay = `{"code":"story","revision":1,"operations":[
 {"op":"add_node","alias":"start","type":"trigger.manual"},
 {"op":"set_input","node":"start","value":{"type":"object","properties":{"topic":{"type":"string","title":"主题"}}}},
 {"op":"add_node","alias":"writer","type":"agent","config":{"mode":"custom","arguments":{"message":"Write"}}},
 {"op":"set_binding","node":"writer","field":"message","source":{"root":"input","field":"topic"}},
 {"op":"add_node","alias":"movie","type":"video.generate","config":{"waive_confirmation":false,"arguments":{"model_alias":"video-default","duration":5}}},
 {"op":"set_binding","node":"movie","mode":"template","field":"prompt","source":{"node":"writer","field":"text"}},
 {"op":"add_node","alias":"finish","type":"end"},
 {"op":"set_output","node":"finish","field":"video","source":{"node":"movie","field":"media"}},
 {"op":"connect","path":["start","writer","movie","finish"]}
]}`

func newDraftRegistry(t *testing.T) *wf.Registry {
	t.Helper()
	r := wf.NewRuntimeRegistry()
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	return r
}
func draftBatch(t *testing.T, g wf.Graph, raw string) (studio.DraftEdit, error) {
	t.Helper()
	var req studio.ApplyRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}
	return studio.EditDraft(g, req, newDraftRegistry(t), nil, "en")
}
func emptyDraft() wf.Graph { return wf.Graph{SchemaVersion: 1, Nodes: []wf.Node{}, Edges: []wf.Edge{}} }
func TestWorkflowCopilotReplay(t *testing.T) {
	first, err := draftBatch(t, emptyDraft(), copilotReplay)
	if err != nil {
		t.Fatal(err)
	}
	second, err := draftBatch(t, emptyDraft(), copilotReplay)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("unstable replay %v", err)
	}
	g := first.Graph
	if len(g.Nodes) != 4 || len(g.Edges) != 3 || len(first.Aliases) != 4 || g.Nodes[2].Config["arguments"].(map[string]any)["prompt"] != "${$nodes/writer/text}" {
		t.Fatalf("replay: %+v", first)
	}
	for i, n := range g.Nodes {
		if n.Position == nil || i > 0 && *n.Position.X-*g.Nodes[i-1].Position.X < 280 {
			t.Fatal("overlapping nodes")
		}
	}
	*g.Nodes[2].Position.Y = 417
	before, _ := json.Marshal(g)
	change := `{"operations":[{"op":"update_node","node":"movie","patch":{"set":{"/arguments/duration":0,"/arguments/generate_audio":false}}}]}`
	updated, err := draftBatch(t, g, change)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(string(before), `"duration":5`, `"duration":0,"generate_audio":false`, 1)
	after, _ := json.Marshal(updated.Graph)
	if string(after) != want {
		t.Fatalf("nonlocal graph difference:\n%s\n%s", want, after)
	}
	for _, tc := range []struct{ op, want string }{
		{`{"op":"remove_node","node":"writer"}`, "writer → movie"},
		{`{"op":"set_binding","node":"movie","field":"prompt","source":{"node":"writer","field":"missing"}}`, "source"},
		{`{"op":"update_node","node":"movie","patch":{"unset":["/missing"]}}`, "missing"},
		{`{"op":"add_node","alias":"movie","type":"end"}`, "already"},
		{`{"op":"remove_binding","node":"movie","field":"missing","path":[]}`, "field"},
	} {
		_, err = draftBatch(t, g, `{"operations":[{"op":"set_metadata","name":"unsaved"},`+tc.op+`]}`)
		ae, ok := errs.AsAppError(err)
		if !ok || ae.Details == nil || !strings.Contains(ae.Details.Field, "operations[1]") || !strings.Contains(ae.Details.Reason+ae.Details.Field, tc.want) {
			t.Fatalf("diagnostic for %s: %+v", tc.op, ae)
		}
	}
	original, _ := json.Marshal(g)
	if string(original) != string(before) {
		t.Fatal("mutated base graph")
	}
}
func TestWorkflowCopilotIterationAndBranch(t *testing.T) {
	raw := `{"operations":[
 {"op":"add_node","alias":"start","type":"trigger.manual"},
 {"op":"add_node","alias":"choose","type":"branch"},{"op":"set_branch","node":"choose","source":{"root":"input","field":"ready"}},
 {"op":"add_node","alias":"loop","type":"iteration","config":{"output":{},"variables":{"seen":{"type":"number","initial":0}}}},
 {"op":"set_iteration","node":"loop","source":{"root":"input","field":"items"}},
 {"op":"add_node","scope":["loop"],"alias":"count","type":"iteration.set_variable","config":{"target":"seen","operation":"add","value":1}},
 {"op":"add_node","alias":"end","type":"end"},{"op":"connect","from":"start","to":"choose"},
 {"op":"connect","from":"choose","to":"loop","handle":"true"},{"op":"connect","from":"choose","to":"end","handle":"false"},
 {"op":"connect","from":"loop","to":"end"},
 {"op":"insert_between","from":"choose","to":"end","handle":"false","alias":"respond","type":"agent","config":{"mode":"custom","arguments":{"message":"No"}}}
 ]}`
	out, err := draftBatch(t, emptyDraft(), raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := wf.ReadIteration(out.Graph.Nodes[2])
	if err != nil || cfg.Graph.Nodes[0].Position == nil || out.Aliases["count"].Scope[0] != "loop" {
		t.Fatalf("body: %+v %v", cfg, err)
	}
	edges := out.Graph.Edges
	if edges[len(edges)-2] != (wf.Edge{Source: "choose", Target: "respond", SourceHandle: "false"}) {
		t.Fatal(edges)
	}
	copied, err := draftBatch(t, out.Graph, `{"operations":[{"op":"duplicate_node","node":"loop","alias":"another"},{"op":"connect","from":"start","to":"another"},{"op":"update_node","scope":["another"],"node":"count","patch":{"set":{"/value":2}}},{"op":"auto_layout","mode":"all"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := wf.ReadIteration(copied.Graph.Nodes[2])
	if !reflect.DeepEqual(cfg.Graph, again.Graph) {
		t.Fatal("edited original body")
	}
}
func TestWorkflowCopilotWriteExposure(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	provider := aitool.ActionProvider{Actions: a.Actions}
	actor := auth.MustFromContext(workflowActor("tenant", "workflow.update"))
	apply, err := provider.Get(context.Background(), "action:workflow.apply")
	if err != nil {
		t.Fatal(err)
	}
	if apply.VisibleToActor(actor) {
		t.Fatal("missing workflow.get accepted")
	}
	actor.Permissions = append(actor.Permissions, "workflow.get", "workflow.create")
	if !apply.VisibleToActor(actor) {
		t.Fatal("authorized apply hidden")
	}
	if err := aitool.ValidateArguments(apply.InputSchema, json.RawMessage(copilotReplay)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"workflow.create", "workflow.apply"} {
		def, _ := provider.Get(context.Background(), "action:"+id)
		// Draft edits follow the run's permission mode; only AlwaysConfirm actions
		// (publish / set_enabled / run / test_run / debug) stay hard-gated.
		for _, tc := range []struct {
			mode aitool.PermissionMode
			ask  bool
			auto bool
		}{
			{aitool.PermissionAsk, true, false},
			{aitool.PermissionAuto, false, true},
			{aitool.PermissionFull, false, true},
		} {
			ask, auto := tc.mode.Confirmation(*def)
			if ask != tc.ask || auto != tc.auto {
				t.Fatalf("draft edit confirmation %s mode=%s ask=%v auto=%v", id, tc.mode, ask, auto)
			}
		}
		ctx := auth.WithContext(context.Background(), actor)
		act, _ := a.Actions.Get(id)
		if !act.Meta.ShouldAudit() || wf.NodeAllowed(act.Meta, wf.ExecutionPolicy{AllowWrite: true}) == nil {
			t.Fatal("recursive editor allowed")
		}
		actor.WorkflowRunID = "run"
		if def.VisibleToActor(actor) {
			t.Fatal("recursive tool visible")
		}
		if _, err := a.Actions.Invoke(ctx, id, json.RawMessage(`{}`)); err == nil {
			t.Fatal("recursive invocation")
		}
		actor.WorkflowRunID = ""
	}
	actor.ToolInvocationID = "tool"
	for _, field := range []string{`"enabled":false`, `"graph_json":{}`, `"owner_id":"other"`} {
		_, err := a.Actions.Invoke(auth.WithContext(context.Background(), actor), "workflow.create", json.RawMessage(`{"code":"draft","name":"test",`+field+`}`))
		if err == nil {
			t.Fatalf("accepted %s", field)
		}
	}
}

func TestWorkflowCopilotStorage(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&studio.Workflow{}, &studio.WorkflowVersion{}, &studio.WorkflowTrigger{}); err != nil {
		t.Fatal(err)
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	const code = `{"code":"snapshot"}`
	call := func(tenant, key, id, body string) (any, error) {
		ctx := workflowActor(tenant, "*")
		auth.MustFromContext(ctx).IdempotencyKey = key
		return a.Actions.Invoke(ctx, "workflow."+id, json.RawMessage(body))
	}
	must := func(key, id, body string) any {
		t.Helper()
		out, err := call("t1", key, id, body)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	create := `{"code":"snapshot","name":"A","enabled":true,"graph_json":{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":17,"y":83}}],"edges":[]}}`
	must("create-1", "create", create)
	must("create-1", "create", create)
	must("publish-1", "publish", `{"code":"snapshot","revision":1}`)
	before := must("", "get", code).(studio.Detail)
	page := pagecontext.Envelope{
		SchemaVersion: pagecontext.SchemaVersion, PageType: "workflow.editor", RouteName: "ai_workflow-editor", Mode: "edit",
		ResourceRefs: []pagecontext.ResourceRef{{ResourceType: "workflow", ResourceID: before.Code, Revision: "2"}},
		UIState:      map[string]any{"workflow_id": before.ID, "selection": "node", "node": "start", "save_state": "saved"},
		Summary:      "untrusted canvas text",
	}
	resolved, err := a.PageContexts.Resolve(workflowActor("t1", "workflow.get"), page)
	if err != nil || len(resolved.TrustedRefs) != 1 || !strings.Contains(resolved.SafeSummary, `Selected node "start"`) ||
		strings.Contains(resolved.SafeSummary, page.Summary) {
		t.Fatalf("wrong canvas snapshot: %+v, %v", resolved, err)
	}
	const helpQuery = "navigation.help ai.workflows 创建与编辑工作流草稿"
	if slices.Contains(resolved.ToolHints.Queries, helpQuery) {
		t.Fatal("suggested page help without workflow.list")
	}
	withHelp, err := a.PageContexts.Resolve(workflowActor("t1", "workflow.get", "workflow.list"), page)
	if err != nil || !slices.Contains(withHelp.ToolHints.Queries, helpQuery) {
		t.Fatalf("missing workflow help hint: %+v, %v", withHelp, err)
	}
	for _, actor := range []context.Context{workflowActor("t1"), workflowActor("t2", "workflow.get")} {
		if _, err := a.PageContexts.Resolve(actor, page); err == nil {
			t.Fatal("canvas exposed after permission or tenant change")
		}
	}
	page.UIState["node"] = "missing"
	if _, err := a.PageContexts.Resolve(workflowActor("t1", "workflow.get"), page); err == nil {
		t.Fatal("unknown node promoted to selection")
	}
	page.UIState["selection"] = "multiple"
	resolved, err = a.PageContexts.Resolve(workflowActor("t1", "workflow.get"), page)
	if err != nil || !strings.Contains(resolved.SafeSummary, "Clarify") {
		t.Fatal("multiple selection lost")
	}

	preview := `{"code":"snapshot","revision":2,"dry_run":true,"operations":[{"op":"add_node","type":"end","alias":"end"},{"op":"connect","from":"start","to":"end"}]}`
	var emitted atomic.Int32
	a.Actions.SetCompletionHandler(func(ctx context.Context, id string, _ action.Completion) error { emitted.Add(1); return nil })
	result := must("", "apply", preview).(studio.ApplyResult)
	if result.Revision != 2 || !result.DryRun || emitted.Load() != 0 {
		t.Fatalf("preview wrote: %+v", result)
	}
	invalid := strings.Replace(preview, `"to":"end"`, `"to":"missing"`, 1)
	if _, err := call("t1", "invalid", "apply", strings.Replace(invalid, "true", "false", 1)); err == nil {
		t.Fatal("bad batch accepted")
	}
	if _, err := call("t2", "", "apply", preview); err == nil {
		t.Fatal("cross-tenant preview")
	}
	mid := must("", "get", code).(studio.Detail)
	if !reflect.DeepEqual(before, mid) {
		t.Fatal("preview or failed batch changed workflow")
	}
	save := strings.Replace(preview, "true", "false", 1)
	type attempt struct {
		key string
		err error
	}
	attempts := make(chan attempt, 2)
	start := make(chan struct{})
	for _, key := range []string{"one", "two"} {
		go func() { <-start; _, err := call("t1", key, "apply", save); attempts <- attempt{key, err} }()
	}
	close(start)
	winner := ""
	conflicts := 0
	for range 2 {
		result := <-attempts
		if result.err == nil {
			winner = result.key
			continue
		}
		e, ok := errs.AsAppError(result.err)
		if !ok || e.Code != errs.CodeRevisionConflict || e.Details == nil || e.Details.RefreshAction != "workflow.inspect" {
			t.Fatal(result.err)
		}
		conflicts++
	}
	if winner == "" || conflicts != 1 {
		t.Fatal("expected exactly one revision winner")
	}
	must(winner, "apply", save)
	after := must("", "get", code).(studio.Detail)
	if _, err := a.PageContexts.Resolve(workflowActor("t1", "workflow.get"), page); err == nil {
		t.Fatal("accepted stale editor revision after concurrent draft updates")
	}
	if after.Revision != 3 || !after.Enabled || after.Version.ID == before.Version.ID || len(after.Version.GraphJSON.Nodes) != 2 || emitted.Load() != 1 {
		t.Fatalf("save/replay changed the wrong state: %+v", after)
	}
	var old studio.WorkflowVersion
	if err := tenant.GuardedDB(db).WithContext(workflowActor("t1", "*")).Where("id=?", before.Version.ID).First(&old).Error; err != nil || !reflect.DeepEqual(old.GraphJSON, before.Version.GraphJSON) {
		t.Fatal("published graph changed", err)
	}
}
