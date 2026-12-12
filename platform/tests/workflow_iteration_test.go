package tests

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

//go:embed testdata/workflow/iteration.json
var iterationFixture []byte

func iterationGraph(t *testing.T) (wf.Graph, *wf.Registry) {
	t.Helper()
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g, err := wf.LoadGraph(iterationFixture, r)
	if err != nil {
		t.Fatal(err)
	}
	return g, r
}

func addIterationControl(g wf.Graph, control string) {
	body := g.Nodes[2].Config["graph"].(map[string]any)
	nodes := body["nodes"].([]any)
	position := map[string]any{"x": 0, "y": 0}
	condition := map[string]any{"rules": []any{map[string]any{"left": "$index", "operator": "eq", "right": 1}}}
	body["nodes"] = append(nodes, map[string]any{"id": "choose", "type": "branch", "position": position, "config": condition},
		map[string]any{"id": "signal", "type": control, "position": position, "config": map[string]any{}})
	body["edges"] = []any{map[string]any{"source": "choose", "target": "signal", "source_handle": "true"}, map[string]any{"source": "choose", "target": "detail", "source_handle": "false"}}
}

type iterationExecutor struct {
	input   json.RawMessage
	summary wf.IterationSummary
}

func (e *iterationExecutor) ExecuteIteration(ctx context.Context, n wf.Node, parents wf.Outputs, loop wf.IterationFunc) (json.RawMessage, error) {
	summary, out, err := loop(ctx, e.input, parents, "parent")
	e.summary = summary
	return out, err
}

func (e *iterationExecutor) ExecuteNode(ctx context.Context, n wf.Node, parents wf.Outputs) (json.RawMessage, error) {
	scope := wf.CurrentItem(ctx)
	switch n.ID {
	case "accounts", "start":
		return e.input, nil
	case "choose":
		evaluated, err := wf.EvaluateBranch(n, nil, parents, "en", scope)
		if err != nil {
			return nil, err
		}
		return json.Marshal(evaluated.Result)
	case "detail":
		if scope == nil || scope.ParentRunID != "parent" {
			return nil, errors.New("missing item scope")
		}
	}
	return wf.Arguments(n, e.input, parents, scope)
}

func TestWorkflowIterationExecution(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	const items = `[{"id":9007199254740993},{"id":2},{"id":3}]`
	for _, tc := range []struct {
		name, items, control, policy, want, message          string
		max, executed, completed, continued, broken, skipped int
	}{
		{name: "normal", items: items, want: `{"ids":[9007199254740993,2,3]}`, executed: 3, completed: 3},
		{name: "empty", items: "[]", want: `{"ids":[]}`},
		{name: "continue", items: items, control: "iteration.continue", want: `{"ids":[9007199254740993,null,3]}`, executed: 3, completed: 2, continued: 1},
		{name: "break", items: items, control: "iteration.break", want: `{"ids":[9007199254740993,null]}`, executed: 2, completed: 1, broken: 1},
		{name: "skip", items: `[{"id":1},{},{"id":3}]`, policy: "skip", want: `{"ids":[1,null,3]}`, executed: 3, completed: 2, skipped: 1},
		{name: "fail", items: `[{"id":1},{},{"id":3}]`, message: "index 1", executed: 2, completed: 1},
		{name: "limit", items: items, max: 2, message: "length 3 exceeds the iteration limit of 2"},
		{name: "non-array", items: "null", message: "requires an array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, r := iterationGraph(t)
			cfg := g.Nodes[2].Config
			if tc.control != "" {
				addIterationControl(g, tc.control)
			}
			if tc.policy != "" {
				cfg["on_item_error"] = tc.policy
			}
			if tc.max != 0 {
				cfg["max_iterations"] = tc.max
			}
			ctx := i18n.WithLang(t.Context(), "en")
			e := &iterationExecutor{input: json.RawMessage(`{"items":` + tc.items + "}")}
			p, err := workflowgraph.Compile(ctx, g, r, e, new(workflowTestStore))
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Run(ctx, "iteration-test")
			if tc.message != "" {
				if err == nil || !strings.Contains(err.Error(), tc.message) {
					t.Fatalf("expected %q, got %v", tc.message, err)
				}
			} else if err != nil || string(out["end"]) != tc.want {
				t.Fatalf("output %s, error %v", out["end"], err)
			}
			s := e.summary
			if s.Executed != tc.executed || s.Completed != tc.completed || s.Continued != tc.continued || s.Broken != tc.broken || len(s.SkipErrors) != tc.skipped {
				t.Fatalf("summary %+v", s)
			}
			if tc.skipped > 0 && (s.SkipErrors[0].Index != 1 || s.SkipErrors[0].Reason == "") {
				t.Fatal(s.SkipErrors)
			}
		})
	}
}

func TestWorkflowIterationControlPriority(t *testing.T) {
	g, r := iterationGraph(t)
	addIterationControl(g, "iteration.continue")
	body := g.Nodes[2].Config["graph"].(map[string]any)
	// A normal sibling and a break terminal run alongside the selected branch.
	makeNode := func(id, kind string, config map[string]any) map[string]any {
		return map[string]any{"id": id, "type": kind, "position": map[string]any{"x": 0, "y": 0}, "config": config}
	}
	body["nodes"] = append(body["nodes"].([]any), makeNode("entry", "action", map[string]any{"action_id": "demo.step"}), makeNode("stop", "iteration.break", map[string]any{}))
	body["edges"] = append(body["edges"].([]any), map[string]any{"source": "entry", "target": "choose"}, map[string]any{"source": "entry", "target": "stop"})
	// Select continue at index zero.
	body["nodes"].([]any)[1].(map[string]any)["config"].(map[string]any)["rules"].([]any)[0].(map[string]any)["right"] = 0
	e := &iterationExecutor{input: json.RawMessage(`{"items":[{"id":1},{"id":2}]}`)}
	p, err := workflowgraph.Compile(t.Context(), g, r, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Run(t.Context(), "")
	if err != nil || string(out["end"]) != `{"ids":[null]}` || e.summary.Broken != 1 {
		t.Fatal(out, e.summary, err)
	}
}

func TestWorkflowIterationContracts(t *testing.T) {
	actions := func(id string) json.RawMessage {
		if id == "system.account_list" {
			return json.RawMessage(`{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}},"additionalProperties":false}`)
		}
		return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"additionalProperties":false}`)
	}
	g, r := iterationGraph(t)
	schema, err := r.OutputSchema(g.Nodes[2], actions)
	if err != nil {
		t.Fatal(err)
	}
	field := schema["properties"].(map[string]any)["details"].(map[string]any)
	if field["type"] != "array" || field["items"].(map[string]any)["type"] != "string" {
		t.Fatal(schema)
	}
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil, actions); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"input scalar", "$nodes/accounts/items", "$nodes/accounts/total"}, {"input from child", "$nodes/accounts/items", "$nodes/detail/id"},
		{"child reads outer", "$item/id", "$nodes/accounts/items"}, {"child reads input", "$item/id", "$input/id"},
		{"invalid output", "$nodes/detail/id", "$nodes/detail/missing"}, {"undeclared output source", "$nodes/detail/id", "$nodes/accounts/items"},
		{"outer reads item", "$nodes/loop/details", "$item"}, {"outer reads index", "$nodes/loop/details", "$index"},
		{"nested iteration", `"id":"detail","type":"action"`, `"id":"detail","type":"iteration"`},
		{"trigger in body", `"id":"detail","type":"action"`, `"id":"detail","type":"trigger.manual"`},
		{"end in body", `"id":"detail","type":"action"`, `"id":"detail","type":"end"`},
		{"break outside", `"type":"trigger.manual"`, `"type":"iteration.break"`},
		{"continue outside", `"type":"trigger.manual"`, `"type":"iteration.continue"`},
		{"zero limit", `"input":"$nodes`, `"max_iterations":0,"input":"$nodes`},
		{"excessive limit", `"input":"$nodes`, `"max_iterations":1001,"input":"$nodes`},
		{"unknown policy", `"input":"$nodes`, `"on_item_error":"ignore","input":"$nodes`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bad wf.Graph
			if err := json.Unmarshal([]byte(strings.Replace(string(iterationFixture), tc.from, tc.to, 1)), &bad); err != nil {
				t.Fatal(err)
			}
			if _, err := workflowgraph.Compile(t.Context(), bad, r, nil, nil, actions); err == nil {
				t.Fatal("invalid graph compiled")
			}
		})
	}
}

// Uses the same immutable published graph and account actions in the request
// process and the out-of-process Asynq worker. The node debug case injects a
// mock list into that same compiled loop.
func TestWorkflowIterationAccountWorker(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	ac := auth.MustFromContext(ctx)
	ac.PrincipalID = "creator"
	ac.AuthVersion = 1
	if err := db.AutoMigrate(&model.TenantAccount{}, &model.AccountRole{}, &model.Role{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice", "bob", "carol"} {
		if err := db.WithContext(ctx).Create(&model.TenantAccount{ID: id, TenantID: ac.TenantID, Username: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	down, err := os.ReadFile("../migrations/down/0099_workflow_iteration.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(string(down)).Error; err != nil {
		t.Fatal(err)
	}
	migration, err := migrations.Find(99)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(migration.SQL).Error; err != nil {
		t.Fatal(err)
	}
	a.Outbox.Start(ctx)
	defer a.Outbox.Stop()
	startWorkflowWorker(t, schema, "events")
	invoke := func(t *testing.T, verb string, body any) any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		v, err := a.Actions.Invoke(ctx, "workflow."+verb, raw)
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	for _, tc := range []struct {
		name, control, want string
		count               int
	}{
		{"accounts", "", "alice,bob,carol", 3}, {"continued", "iteration.continue", "alice,,carol", 3},
		{"broken", "iteration.break", "alice,", 2}, {"debug", "", "bob", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := iterationGraph(t)
			if tc.control != "" {
				addIterationControl(g, tc.control)
			}
			invoke(t, "create", map[string]any{"code": tc.name, "name": tc.name, "graph_json": g})
			var run studio.WorkflowRun
			if tc.name == "debug" {
				run = invoke(t, "node_debug", map[string]any{"code": tc.name, "node_id": "loop", "revision": 1, "upstream": map[string]any{"accounts": map[string]any{"items": []any{map[string]any{"id": "bob"}}}}}).(studio.WorkflowRun)
			} else {
				invoke(t, "publish", map[string]any{"code": tc.name, "revision": 1})
				invoke(t, "update", map[string]any{"code": tc.name, "revision": 2, "enabled": true})
				run = invoke(t, "run", map[string]any{"code": tc.name}).(studio.WorkflowRun)
			}
			for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
				run = invoke(t, "run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
				if run.FinishedAt != nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if run.Status != studio.Succeeded {
				t.Fatalf("run %+v", run)
			}
			var out struct {
				IDs  []string `json:"ids"`
				Loop struct {
					Details []string `json:"details"`
				} `json:"loop"`
			}
			if err := json.Unmarshal(run.OutputJSON, &out); err != nil {
				t.Fatal(err)
			}
			ids := out.IDs
			if tc.name == "debug" {
				ids = out.Loop.Details
			}
			if strings.Join(ids, ",") != tc.want {
				t.Fatalf("unexpected aggregate %s", run.OutputJSON)
			}
			rows := invoke(t, "node_run_list", map[string]any{"run_id": run.ID}).(pagination.Result[studio.WorkflowNodeRun]).Items
			var parent string
			for _, row := range rows {
				if row.NodeID == "loop" && row.ParentRunID == nil {
					parent = row.ID
					var summary wf.IterationSummary
					if err := json.Unmarshal(row.InputJSON, &summary); err != nil || summary.Executed != tc.count {
						t.Fatalf("summary %s, err %v", row.InputJSON, err)
					}
				}
			}
			seen := map[int]bool{}
			for _, row := range rows {
				if row.NodeID == "choose" || row.NodeID == "detail" || row.NodeID == "signal" {
					if row.ParentRunID == nil || *row.ParentRunID != parent || row.ItemIndex == nil || *row.ItemIndex < 0 || *row.ItemIndex >= tc.count {
						t.Fatalf("child %+v", row)
					}
					seen[*row.ItemIndex] = true
				}
			}
			if len(seen) != tc.count {
				t.Fatalf("missing rounds: %v", seen)
			}
		})
	}
}

func TestWorkflowIterationBodyTopology(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"second entry", func(body map[string]any) { body["edges"] = body["edges"].([]any)[:1] }},
		{"terminal outgoing", func(body map[string]any) {
			body["edges"] = append(body["edges"].([]any), map[string]any{"source": "signal", "target": "detail"})
		}},
		{"cycle", func(body map[string]any) {
			body["edges"] = append(body["edges"].([]any), map[string]any{"source": "detail", "target": "choose"})
		}},
		{"branch entry reads outer node", func(body map[string]any) {
			rule := body["nodes"].([]any)[1].(map[string]any)["config"].(map[string]any)["rules"].([]any)[0].(map[string]any)
			rule["right"] = map[string]any{"path": "$nodes/accounts/items"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, r := iterationGraph(t)
			addIterationControl(g, "iteration.break")
			tc.change(g.Nodes[2].Config["graph"].(map[string]any))
			if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err == nil {
				t.Fatal("invalid topology accepted")
			}
		})
	}
}

func TestWorkflowIterationIntermediateOutput(t *testing.T) {
	g, r := iterationGraph(t)
	body := g.Nodes[2].Config["graph"].(map[string]any)
	// A child with the same ID as the outer source must not overwrite that source.
	body["nodes"] = append(body["nodes"].([]any), map[string]any{"id": "accounts", "type": "action", "config": map[string]any{"action_id": "demo.step"}, "position": map[string]any{"x": 1, "y": 0}})
	body["edges"] = []any{map[string]any{"source": "detail", "target": "accounts"}}
	e := &iterationExecutor{input: json.RawMessage(`{"items":[{"id":12},{"id":24}]}`)}
	p, err := workflowgraph.Compile(t.Context(), g, r, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Run(t.Context(), "")
	if err != nil || string(out["end"]) != `{"ids":[12,24]}` {
		t.Fatal(out, err)
	}
}
