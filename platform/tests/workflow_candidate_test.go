package tests

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowCandidateProjection(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	type empty struct{}
	metadata := func(risk, effect string, confirm bool) *action.AIMeta {
		return &action.AIMeta{ExposeTool: true, ToolTitle: "测试动作", Summary: "Test action", HumanDescription: "Test action", ResultSummary: "Done", Risk: risk, SideEffect: effect, RequiresConfirmation: confirm, InputSchema: action.InputSchemaFor[empty](), OutputSchema: action.SchemaFor[empty]()}
	}
	excluded := action.ExcludeFromAI(action.AIExcludeInternalRuntime)
	excluded.InputSchema = action.InputSchemaFor[empty]()
	excluded.Risk, excluded.SideEffect = "low", "read"
	for _, tc := range []struct {
		id             string
		ai             *action.AIMeta
		excluded, want bool
	}{
		{"default", metadata("low", "read", false), false, true},
		{"medium_write", metadata("medium", "write", true), false, true},
		{"high", metadata("high", "write", true), false, false},
		{"critical", metadata("critical", "read", true), false, false},
		{"opt_out", metadata("low", "read", false), true, false},
		{"internal", excluded, false, false},
		{"unclassified", nil, false, false},
		{"nil_opt_out", nil, true, false},
	} {
		meta := action.Metadata{Capability: "demo", AI: tc.ai, WorkflowExcluded: tc.excluded}
		if meta.WorkflowCandidate() != tc.want {
			t.Fatalf("candidate %s: %+v", tc.id, meta)
		}
		if err := a.Actions.Register(action.Action{ID: "demo." + tc.id, Meta: meta, Handler: action.JSON(func(context.Context, empty) (any, error) { return empty{}, nil })}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := workflowActor("a", "*")
	value, err := a.Actions.Invoke(ctx, "workflow.node_catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := value.(studio.Catalog)
	seen := map[string]studio.ActionNode{}
	for _, item := range catalog.Actions {
		seen[item.ActionID] = item
		registered, ok := a.Actions.Get(item.ActionID)
		if !ok || registered.Meta.WorkflowCandidate() != item.WorkflowCandidate {
			t.Fatalf("incomplete catalog projection: %+v", item)
		}
		wire, err := json.Marshal(item)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(wire, &fields) != nil || fields["workflow_candidate"] == nil {
			t.Fatalf("candidate flag missing on wire: %s %v", wire, err)
		}
	}
	if len(catalog.Actions) != len(a.Actions.List()) || !seen["demo.default"].WorkflowCandidate || seen["demo.opt_out"].WorkflowCandidate || len(seen["demo.opt_out"].InputSchema) == 0 || len(seen["demo.internal"].InputSchema) == 0 {
		t.Fatalf("excluded entries or schemas lost: %+v", catalog)
	}
	for _, id := range []string{"demo.high", "demo.critical", "demo.medium_write"} {
		item, ok := seen[id]
		if !ok || len(item.InputSchema) == 0 || len(item.OutputSchema) == 0 || item.WorkflowCandidate != (id == "demo.medium_write") {
			t.Fatalf("risk projection for %s: %+v", id, item)
		}
	}
	auth.MustFromContext(ctx).Permissions = []string{"workflow.node_catalog", "demo.opt_out"}
	value, err = a.Actions.Invoke(ctx, "workflow.node_catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range value.(studio.Catalog).Actions {
		registered, ok := a.Actions.Get(item.ActionID)
		if !ok || !auth.MustFromContext(ctx).HasPermission(registered.Meta.PermissionCode(item.ActionID)) {
			t.Fatalf("unauthorized or non-candidate action leaked into the palette: %+v", item)
		}
	}
	auth.MustFromContext(ctx).Realm = auth.RealmPlatform
	cat, _ := a.Actions.Get("workflow.node_catalog")
	value, err = cat.Handler(ctx, nil)
	if err != nil || len(value.(studio.Catalog).Actions) != 0 {
		t.Fatal("realm filtering changed", err)
	}

	// Legacy graphs compile independently of the palette. Only run the allowed actions here.
	ctx = workflowActor("a", "*")
	for _, id := range []string{"opt_out", "internal", "high"} {
		raw := `{"schema_version":1,"nodes":[{"id":"s","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"n","type":"action","config":{"action_id":"demo.` + id + `"},"position":{"x":1,"y":0}}],"edges":[{"source":"s","target":"n"}]}`
		graph, err := wf.LoadGraph([]byte(raw), a.WorkflowNodes)
		if err != nil {
			t.Fatal(err)
		}
		if err := graph.ValidateLanguage(a.WorkflowNodes, "zh-CN"); err != nil {
			t.Fatal(err)
		}
		executor := workflowExecFunc(func(ctx context.Context, n wf.Node, _ wf.Outputs) (json.RawMessage, error) {
			if n.Type != "action" {
				return json.RawMessage(`{}`), nil
			}
			result, err := a.Actions.Invoke(ctx, n.Config["action_id"].(string), json.RawMessage(`{}`))
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		})
		program, err := workflowgraph.Compile(ctx, graph, a.WorkflowNodes, executor, new(workflowTestStore))
		if err != nil {
			t.Fatal(err)
		}
		if id == "high" {
			continue
		}
		out, err := program.Run(ctx, "legacy-"+id)
		if err != nil || string(out["n"]) != "{}" {
			t.Fatalf("legacy execution %s: %v %v", id, out, err)
		}
	}
}
