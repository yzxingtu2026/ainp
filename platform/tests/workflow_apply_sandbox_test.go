package tests

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// Replay the same edits through the offline compiler and the persisted Action.
// Each batch leaves a connected graph so no topology warning can mask a failure.
var scriptEdits = []struct {
	operations string
	nodes      []string
}{
	{`[
		{"op":"add_node","alias":"start","type":"trigger.manual"},
		{"op":"add_node","alias":"first","type":"script","config":{"language":"python","source":"print(1)"}},
		{"op":"add_node","alias":"finish","type":"end"},
		{"op":"connect","path":["start","first","finish"]}
	]`, []string{"first"}},
	{`[
		{"op":"insert_between","alias":"middle","from":"first","to":"finish","type":"script","config":{"language":"node","source":"console.log(2)"}},
		{"op":"duplicate_node","node":"middle","alias":"last"},
		{"op":"disconnect","from":"middle","to":"finish"},
		{"op":"connect","path":["middle","last","finish"]}
	]`, []string{"first", "middle", "last"}},
	{`[
		{"op":"insert_between","from":"last","to":"finish","alias":"loop","type":"iteration","config":{"input":"$input/items","output":{}}},
		{"op":"add_node","scope":["loop"],"alias":"first","type":"script","config":{"language":"python","source":"print(3)"}},
		{"op":"duplicate_node","scope":["loop"],"node":"first","alias":"local"},
		{"op":"connect","scope":["loop"],"path":["first","local"]}
	]`, []string{"first", "middle", "last", "loop"}},
	{`[
		{"op":"duplicate_node","node":"loop","alias":"copy"},
		{"op":"disconnect","from":"loop","to":"finish"},
		{"op":"connect","path":["loop","copy","finish"]},
		{"op":"disconnect","scope":["loop"],"from":"first","to":"local"},
		{"op":"remove_node","scope":["loop"],"node":"first"}
	]`, []string{"first", "middle", "last", "loop", "copy"}},
	{`[
		{"op":"remove_node","scope":["loop"],"node":"local"},
		{"op":"add_node","scope":["loop"],"alias":"next","type":"iteration.continue"},
		{"op":"disconnect","from":"loop","to":"copy"},
		{"op":"disconnect","from":"copy","to":"finish"},
		{"op":"remove_node","node":"copy"},
		{"op":"connect","from":"loop","to":"finish"}
	]`, []string{"first", "middle", "last"}},
	{`[
		{"op":"disconnect","from":"start","to":"first"},
		{"op":"disconnect","from":"first","to":"middle"},
		{"op":"disconnect","from":"middle","to":"last"},
		{"op":"disconnect","from":"last","to":"loop"},
		{"op":"remove_node","node":"middle"},
		{"op":"remove_node","node":"first"},
		{"op":"remove_node","node":"last"},
		{"op":"connect","from":"start","to":"loop"}
	]`, nil},
}

func checkScriptGrant(t *testing.T, g wf.Graph, nodes []string) {
	t.Helper()
	var want *wf.SandboxGrant
	if nodes != nil {
		want = &wf.SandboxGrant{Nodes: nodes, Actions: []string{}}
	}
	if !reflect.DeepEqual(g.Sandbox, want) {
		t.Fatalf("sandbox = %+v, want %+v", g.Sandbox, want)
	}
	if _, err := workflowgraph.Compile(t.Context(), g, newDraftRegistry(t), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowApplySandbox(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	apply, err := (&aitool.ActionProvider{Actions: a.Actions}).Get(t.Context(), "action:workflow.apply")
	if err != nil {
		t.Fatal(err)
	}
	g := emptyDraft()
	for i, step := range scriptEdits {
		body := fmt.Sprintf(`{"code":"scripts","revision":%d,"dry_run":true,"operations":%s}`, i+1, step.operations)
		if err := aitool.ValidateArguments(apply.InputSchema, json.RawMessage(body)); err != nil {
			t.Fatal(err)
		}
		edit, err := draftBatch(t, g, body)
		if err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
		g = edit.Graph
		checkScriptGrant(t, g, step.nodes)
		if i == 4 && (edit.Summary.Removed != 4 || edit.Summary.Disconnected != 3) {
			t.Fatalf("missing removed body in preview: %+v", edit.Summary)
		}
	}
}

func TestWorkflowApplySandboxIteration(t *testing.T) {
	base, err := draftBatch(t, emptyDraft(), `{"operations":[
		{"op":"add_node","alias":"loop","type":"iteration","config":{"input":"$input/items","output":{}}},
		{"op":"add_node","scope":["loop"],"alias":"next","type":"iteration.continue"}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	const insert = `{"op":"add_node","scope":["loop"],"alias":"local","type":"script","config":{"language":"python","source":"print(1)"}}`
	if _, err := draftBatch(t, base.Graph, `{"operations":[`+insert+`,{"op":"remove_node","node":"loop"}]}`); err == nil {
		t.Fatal("temporary script enabled deleting an ordinary iteration body")
	}
	edited, err := draftBatch(t, base.Graph, `{"operations":[`+insert+`,
		{"op":"connect","scope":["loop"],"from":"local","to":"next"},
		{"op":"insert_between","scope":["loop"],"from":"local","to":"next","alias":"other","type":"script","config":{"language":"node","source":"console.log(1)"}},
		{"op":"duplicate_node","node":"loop","alias":"clone"}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	if grant := edited.Graph.Sandbox; grant == nil || !reflect.DeepEqual(grant.Nodes, []string{"loop", "clone"}) {
		t.Fatalf("container grants: %+v", grant)
	}
	edited.Graph.Sandbox = nil
	if _, err := draftBatch(t, edited.Graph, `{"operations":[{"op":"auto_layout","mode":"all"}]}`); err == nil {
		t.Fatal("layout granted an existing unbound script")
	}
}

func TestWorkflowApplySandboxPreservesActions(t *testing.T) {
	initial, err := draftBatch(t, emptyDraft(), `{"operations":`+scriptEdits[0].operations+`}`)
	if err != nil {
		t.Fatal(err)
	}
	g := initial.Graph
	g.Sandbox.Actions = []string{"workflow.list", "system.role_list"}
	before, _ := json.Marshal(g)
	if _, err := draftBatch(t, g, `{"operations":[{"op":"remove_node","node":"first"}]}`); err == nil {
		t.Fatal("removed a connected script")
	}
	for _, tc := range []struct {
		operations string
		nodes      []string
	}{
		{`[{"op":"update_node","node":"start","name":"Start"}]`, []string{"first"}},
		{scriptEdits[1].operations, []string{"first", "middle", "last"}},
		{`[
			{"op":"disconnect","from":"start","to":"first"},
			{"op":"disconnect","from":"first","to":"finish"},
			{"op":"remove_node","node":"first"},
			{"op":"add_node","alias":"replacement","type":"script","config":{"language":"node","source":"console.log(4)"}},
			{"op":"connect","path":["start","replacement","finish"]}
		]`, []string{"replacement"}},
	} {
		edit, err := draftBatch(t, g, `{"operations":`+tc.operations+`}`)
		if err != nil {
			t.Fatal(err)
		}
		want := &wf.SandboxGrant{Nodes: tc.nodes, Actions: g.Sandbox.Actions}
		if !reflect.DeepEqual(edit.Graph.Sandbox, want) {
			t.Fatalf("sandbox = %+v, want %+v", edit.Graph.Sandbox, want)
		}
	}
	after, _ := json.Marshal(g)
	if string(before) != string(after) {
		t.Fatal("modified original graph")
	}
}

func TestWorkflowApplySandboxCatalog(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	req := json.RawMessage(`{"kind":"node","ids":["script"]}`)
	if _, err := a.Actions.Invoke(workflowActor("tenant-a", "workflow.node_catalog"), "workflow.catalog_describe", req); err == nil {
		t.Fatal("script exposed without execution permission")
	}
	if _, err := a.Actions.Invoke(workflowActor("tenant-a", "workflow.node_catalog", "workflow.script_execute"), "workflow.catalog_describe", req); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowApplySandboxStorage(t *testing.T) {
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
	must := func(id, key, body string) any {
		t.Helper()
		ctx := workflowActor("tenant-a", "workflow.get", "workflow.update", "workflow.create", "workflow.script_execute")
		auth.MustFromContext(ctx).IdempotencyKey = key
		out, err := a.Actions.Invoke(ctx, "workflow."+id, json.RawMessage(body))
		if err != nil {
			t.Fatalf("%s %s: %v", id, key, err)
		}
		return out
	}
	get := func() studio.Detail { return must("get", "", `{"code":"scripts"}`).(studio.Detail) }
	must("create", "create-scripts", `{"code":"scripts","name":"Scripts"}`)
	for i, step := range scriptEdits {
		before := get()
		for _, preview := range []bool{true, false} {
			body := fmt.Sprintf(`{"code":"scripts","revision":%d,"dry_run":%t,"operations":%s}`, before.Revision, preview, step.operations)
			key := ""
			want := before.Revision
			if !preview {
				key = fmt.Sprintf("save-scripts-%d", i)
				want++
			}
			if i == 0 {
				ctx := workflowActor("tenant-a", "workflow.get", "workflow.update")
				auth.MustFromContext(ctx).IdempotencyKey = "denied-" + key
				_, err := a.Actions.Invoke(ctx, "workflow.apply", json.RawMessage(body))
				ae, ok := errs.AsAppError(err)
				if !ok || ae.Details == nil || strings.TrimSpace(ae.Details.Reason) != "permission" || !reflect.DeepEqual(get(), before) {
					t.Fatalf("expected permission denial without changes: %+v", err)
				}
			}
			result := must("apply", key, body).(studio.ApplyResult)
			if result.DryRun != preview || result.Revision != want || !result.Preflight.Valid || len(result.Preflight.Errors)+len(result.Preflight.Warnings) != 0 {
				t.Fatalf("batch %d: %+v", i, result)
			}
			after := get()
			if preview {
				if !reflect.DeepEqual(before, after) {
					t.Fatal("preview changed draft")
				}
			} else {
				if after.Revision != want {
					t.Fatalf("revision %d, want %d", after.Revision, want)
				}
				checkScriptGrant(t, after.Version.GraphJSON, step.nodes)
			}
		}
	}
}
