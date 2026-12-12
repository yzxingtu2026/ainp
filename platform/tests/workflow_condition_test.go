package tests

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowBranchConditions(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		op, input string
		want      bool
		typeError bool
	}{
		{"eq", `[{"x":[1,20]},{"x":[1.0,2e1]}]`, true, false},
		{"ne", `["1",1]`, true, false},
		{"eq", `[{"a":null},{"b":null}]`, false, false},
		{"eq", `[[],{}]`, false, false},
		{"eq", `[null]`, true, false},
		{"empty", `[]`, true, false}, {"empty", `[null]`, true, false}, {"empty", `[""]`, true, false},
		{"empty", `[[]]`, true, false}, {"empty", `[{}]`, true, false}, {"not_empty", `[0]`, true, false},
		{"not_empty", `[false]`, true, false},
		{"gt", `[9007199254740993,9007199254740992]`, true, false}, {"gte", `[1e12,1000000000000.0]`, true, false},
		{"lt", `[-0.0101,-1e-2]`, true, false}, {"lte", `[-0,0]`, true, false},
		{"gt", `["2",1]`, false, true}, {"lte", `[2,null]`, false, true}, {"lt", `[true,2]`, false, true},
		{"contains", `["支付宝","付"]`, true, false}, {"not_contains", `["active","z"]`, true, false},
		{"starts_with", `["active","act"]`, true, false}, {"ends_with", `["active","act"]`, false, false},
		{"contains", `[[1],1]`, false, true}, {"starts_with", `["ok",1]`, false, true},
		{"is_true", `[true]`, true, false}, {"is_false", `[false]`, true, false}, {"is_false", `["false"]`, false, true},
		{"is_true", `[]`, false, true},
	} {
		t.Run(tc.op+"/"+tc.input, func(t *testing.T) {
			rule := map[string]any{"left": "$input/0", "operator": tc.op}
			switch tc.op {
			case "empty", "not_empty", "is_true", "is_false":
			default:
				rule["right"] = map[string]any{"path": "$input/1"}
			}
			node := wf.Node{ID: "choose", Config: map[string]any{"rules": []any{rule}}}
			got, err := wf.EvaluateBranch(node, json.RawMessage(tc.input), nil, "en")
			if tc.typeError {
				if err == nil || !strings.Contains(err.Error(), "choose, condition 1") {
					t.Fatalf("diagnostic: %v", err)
				}
				return
			}
			if err != nil || got.Result != tc.want || len(got.Rules) != 1 || got.Rules[0].Result != tc.want {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	rules := []any{map[string]any{"left": "$nodes/order/a~1b", "operator": "eq", "right": "ok"}, map[string]any{"left": "$input/count", "operator": "gt", "right": 10}}
	n := wf.Node{ID: "gate", Config: map[string]any{"rules": rules}}
	parents := wf.Outputs{"order": `{"a/b":"ok"}`}
	for _, mode := range []string{"all", "any"} {
		n.Config["match"] = mode
		trace, err := wf.EvaluateBranch(n, json.RawMessage(`{"count":5}`), parents, "en")
		if err != nil || trace.Result != (mode == "any") || len(trace.Rules) != 2 {
			t.Fatal(trace, err)
		}
	}
	_, err := wf.EvaluateBranch(n, json.RawMessage(`{}`), parents, "zh-CN")
	if err == nil || !strings.Contains(err.Error(), "节点 gate 的第 2 条条件") {
		t.Fatal(err)
	}
	n.Config = map[string]any{"condition": "$nodes/order/enabled"}
	trace, err := wf.EvaluateBranch(n, nil, wf.Outputs{"order": `{"enabled":true}`}, "en")
	if err != nil || !trace.Result || trace.Rules[0].Operator != "is_true" {
		t.Fatal(trace, err)
	}
}

func TestWorkflowBranchCompile(t *testing.T) {
	registry := new(wf.Registry)
	if err := wf.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	base, err := wf.LoadGraph([]byte(workflowV1), registry)
	if err != nil {
		t.Fatal(err)
	}
	node := base.Nodes[1]
	node.ID = "choose"
	node.Type = "branch"
	other := base.Nodes[1]
	other.ID = "other"
	graph := wf.Graph{SchemaVersion: 1, Nodes: []wf.Node{base.Nodes[0], node, base.Nodes[1], other}, Edges: []wf.Edge{{Source: "start", Target: "choose"}, {Source: "choose", Target: "hello", SourceHandle: "true"}, {Source: "choose", Target: "other", SourceHandle: "false"}}}
	validRule := map[string]any{"left": "$input/missing", "operator": "eq", "right": nil}
	limit := make([]any, 16)
	for i := range limit {
		limit[i] = validRule
	}
	for _, tc := range []struct {
		config map[string]any
		valid  bool
	}{
		{map[string]any{"condition": "$input"}, true}, {map[string]any{"condition": ""}, false}, {map[string]any{"condition": "$nodes/other"}, false},
		{map[string]any{"rules": limit, "match": "any"}, true}, {map[string]any{"rules": append(limit, validRule)}, false},
		{map[string]any{"condition": "$input", "rules": []any{validRule}}, false}, {map[string]any{"rules": []any{}}, false},
		{map[string]any{"match": "bad", "rules": []any{validRule}}, false}, {map[string]any{"rules": []any{map[string]any{"left": "$nodes/start", "operator": "eq", "right": map[string]any{"path": "$nodes/start/name"}}}}, true},
	} {
		graph.Nodes[1].Config = tc.config
		_, err := workflowgraph.Compile(context.Background(), graph, registry, nil, nil)
		if (err == nil) != tc.valid {
			t.Fatalf("config %v: %v", tc.config, err)
		}
	}
	for _, rule := range []map[string]any{
		{"left": "$input", "operator": "bad"}, {"left": "bad", "operator": "empty"}, {"left": "$nodes/other", "operator": "empty"},
		{"left": "$input", "operator": "eq"}, {"left": "$input", "operator": "gt", "right": []any{}}, {"left": "$input", "operator": "is_true", "right": false},
		{"left": "$input", "operator": "eq", "right": map[string]any{"path": "$nodes/other"}}, {"left": "$input", "operator": "eq", "right": map[string]any{"path": "bad"}},
	} {
		graph.Nodes[1].Config = map[string]any{"rules": []any{rule}}
		if _, err := workflowgraph.Compile(context.Background(), graph, registry, nil, nil); err == nil {
			t.Fatalf("accepted %+v", rule)
		}
	}
}

// Exercise the published graph and inspector APIs across the real queue boundary.
func TestWorkflowBranchWorkerRoutes(t *testing.T) {
	app, _, schema := newWorkflowWorkerFixture(t)
	actor := workflowActor("tenant-a", "*")
	auth.MustFromContext(actor).AuthVersion = 1
	invoke := func(verb string, body any) any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		result, err := app.Actions.Invoke(actor, "workflow."+verb, raw)
		if err != nil {
			t.Fatal(verb, err)
		}
		return result
	}
	app.Outbox.Start(actor)
	defer app.Outbox.Stop()
	startWorkflowWorker(t, schema, "no")
	node := func(id, kind string, config map[string]any) wf.Node {
		x, y := 0.0, 0.0
		return wf.Node{ID: id, Type: kind, Config: config, Position: &wf.Position{X: &x, Y: &y}}
	}
	step := func(id string) wf.Node {
		return node(id, "action", map[string]any{"action_id": "demo.step", "arguments": map[string]any{"value": id}})
	}
	for _, mode := range []string{"all", "any", "legacy"} {
		cfg := map[string]any{"match": mode, "rules": []any{
			map[string]any{"left": "$nodes/start/amount", "operator": "gt", "right": 100},
			map[string]any{"left": "$input/active", "operator": "is_true"},
		}}
		count := 2
		if mode == "legacy" {
			cfg = map[string]any{"condition": "$input/active"}
			count = 1
		}
		graph := wf.Graph{
			SchemaVersion: 1,
			Nodes:         []wf.Node{node("start", "trigger.manual", map[string]any{}), node("gate", "branch", cfg), step("yes"), step("no")},
			Edges: []wf.Edge{
				{Source: "start", Target: "gate"},
				{Source: "gate", Target: "yes", SourceHandle: "true"},
				{Source: "gate", Target: "no", SourceHandle: "false"},
			},
		}
		code := "branch-" + mode
		invoke("create", map[string]any{"code": code, "name": code, "enabled": true, "graph_json": graph})
		invoke("publish", map[string]any{"code": code, "revision": 1})
		for _, active := range []bool{true, false} {
			amount := 50
			if mode == "all" {
				amount = 150
			}
			r := invoke("run", map[string]any{"code": code, "input": map[string]any{"amount": amount, "active": active}}).(studio.WorkflowRun)
			deadline := time.Now().Add(25 * time.Second)
			for r.FinishedAt == nil && time.Now().Before(deadline) {
				time.Sleep(100 * time.Millisecond)
				r = invoke("run_get", studio.RunRequest{RunID: r.ID}).(studio.WorkflowRun)
			}
			if r.Status != studio.Succeeded {
				t.Fatalf("%s run %s: %s %s", mode, r.ID, r.Status, r.Error)
			}
			rows := invoke("node_run_list", map[string]any{"run_id": r.ID}).(pagination.Result[studio.WorkflowNodeRun])
			ran := map[string]bool{}
			for _, row := range rows.Items {
				ran[row.NodeID] = true
				if row.NodeID == "gate" {
					var trace wf.BranchEvaluation
					if err := json.Unmarshal(row.InputJSON, &trace); err != nil || len(trace.Rules) != count || trace.Result != active || string(row.OutputJSON) != strconv.FormatBool(active) {
						t.Fatalf("%s: %s / %s", mode, row.InputJSON, row.OutputJSON)
					}
				}
			}
			if !ran["gate"] || ran["yes"] != active || ran["no"] == active {
				t.Fatalf("%s (%t) unexpected executed nodes %v", mode, active, ran)
			}
		}
	}
}
