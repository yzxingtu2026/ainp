package tests

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func aggregateGroup(name string, paths ...string) any {
	sources := make([]any, len(paths))
	for i, path := range paths {
		sources[i] = path
	}
	return map[string]any{"name": name, "sources": sources}
}

func accountAggregateGraph() wf.Graph {
	g := accountBranchGraph()
	for i, e := range g.Edges {
		if e.Target == "end" {
			g.Edges[i].Target = "merge"
		}
	}
	merge := wf.Node{ID: "merge", Type: "aggregate", Position: g.Nodes[0].Position, Config: map[string]any{
		"groups": []any{aggregateGroup("username", "$nodes/detail/username"), aggregateGroup("display_name", "$nodes/detail/display_name")},
	}}
	g.Nodes[4].Config["mapping"] = map[string]any{"username": "$nodes/merge/username", "display_name": "$nodes/merge/display_name"}
	g.Nodes = append(g.Nodes, merge)
	g.Edges = append(g.Edges, wf.Edge{Source: "merge", Target: "end"})
	return g
}

func dualAggregateGraph() wf.Graph {
	g := accountAggregateGraph()
	left, right := &g.Nodes[1], &g.Nodes[3]
	left.Config = map[string]any{"action_id": "demo.step", "arguments": map[string]any{"value": "left"}}
	right.Config = map[string]any{"action_id": "demo.step", "arguments": map[string]any{"value": "right"}}
	g.Nodes[5].Config["groups"] = []any{aggregateGroup("winner", "$nodes/detail/value", "$nodes/accounts/value")}
	g.Nodes[4].Config["mapping"] = map[string]any{"winner": "$nodes/merge/winner"}
	g.Nodes = slices.Delete(g.Nodes, 2, 3)
	g.Edges = []wf.Edge{{Source: "start", Target: "accounts"}, {Source: "start", Target: "detail"}, {Source: "accounts", Target: "merge"}, {Source: "detail", Target: "merge"}, {Source: "merge", Target: "end"}}
	return g
}

func TestWorkflowAggregateValues(t *testing.T) {
	graph := dualAggregateGraph()
	n := graph.Nodes[4]
	for _, tc := range []struct {
		label, first, second, want string
		matched                    int
		skipped                    []int
	}{
		{"both live", `"right"`, `"left"`, `"right"`, 1, nil},
		{"skipped first", "", "42", "42", 2, []int{1}},
		{"null first", "null", "false", "false", 2, nil},
		{"zero", "0", "1", "0", 1, nil},
		{"empty string", `""`, "true", `""`, 1, nil},
		{"array", "[]", "[1]", "[]", 1, nil},
		{"object", "{}", "", "{}", 1, []int{2}},
		{"all null", "null", "null", "null", 0, nil},
		{"all skipped", "", "", "null", 0, []int{1, 2}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			run := wf.NewRunOutputs(graph)
			for id, value := range map[string]string{"detail": tc.first, "accounts": tc.second} {
				if value != "" {
					run.Record(id, `{"value":`+value+"}")
				}
			}
			out, trace, err := run.Bindings("merge", "en").EvaluateAggregate(n, nil, "en")
			raw, _ := json.Marshal(out)
			if err != nil || string(raw) != `{"winner":`+tc.want+"}" || len(trace) != 1 {
				t.Fatalf("output %s, trace %+v, error %v", raw, trace, err)
			}
			match := trace[0]
			if (match.Matched == nil) != (tc.matched == 0) || match.Matched != nil && *match.Matched != tc.matched || !slices.Equal(match.Skipped, tc.skipped) {
				t.Fatalf("trace %+v", match)
			}
		})
	}
}

func TestWorkflowAggregateCompile(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	schema := func(id string) json.RawMessage {
		if id == "system.account_get" {
			return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"username":{"type":"string"},"roles":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"}},"additionalProperties":false}}}}`)
		}
		return nil
	}
	for _, tc := range []struct {
		name          string
		groups        []any
		path, errText string
	}{
		{"nested typed output", []any{aggregateGroup("team", "$nodes/detail/roles")}, "$nodes/merge/team/0/label", ""},
		{"unknown schema", []any{aggregateGroup("team", "$nodes/accounts/roles", "$nodes/detail/roles")}, "$nodes/merge/team/0/label", ""},
		{"wrong nested key", []any{aggregateGroup("team", "$nodes/detail/roles")}, "$nodes/merge/team/0/missing", "missing"},
		{"type mismatch", []any{aggregateGroup("team", "$nodes/detail/roles", "$nodes/detail/username")}, "", "team"},
		{"unreachable", []any{aggregateGroup("team", "$nodes/end")}, "", "candidate 1"},
		{"invalid path", []any{aggregateGroup("team", "$input/x")}, "", "candidate 1"},
		{"reserved ID", []any{aggregateGroup("accountId", "$nodes/detail/username")}, "", "Group 1"},
		{"credential", []any{aggregateGroup("api_key", "$nodes/detail/username")}, "", "Group 1"},
		{"oversized", []any{aggregateGroup(strings.Repeat("名", 43), "$nodes/detail/username")}, "", "Group 1"},
		{"duplicate", []any{aggregateGroup("a", "$nodes/detail"), aggregateGroup("a", "$nodes/detail")}, "", "Group 2"},
		{"too many groups", slices.Repeat([]any{aggregateGroup("a", "$nodes/detail")}, 17), "", "16"},
		{"too many candidates", []any{aggregateGroup("a", slices.Repeat([]string{"$nodes/detail"}, 9)...)}, "", "8"},
		{"no candidates", []any{aggregateGroup("a")}, "", "8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := accountAggregateGraph()
			g.Nodes[5].Config["groups"] = tc.groups
			g.Nodes[4].Config = map[string]any{}
			if tc.path != "" {
				g.Nodes[4].Config["mapping"] = map[string]any{"v": tc.path}
			}
			_, err := workflowgraph.Compile(i18n.WithLang(t.Context(), "en"), g, r, nil, nil, schema)
			if (err == nil) != (tc.errText == "") || err != nil && !strings.Contains(err.Error(), tc.errText) {
				t.Fatalf("got %v, want %q", err, tc.errText)
			}
			if tc.name == "type mismatch" {
				_, err = workflowgraph.Compile(i18n.WithLang(t.Context(), "zh-CN"), g, r, nil, nil, schema)
				if err == nil || !strings.Contains(err.Error(), "team 的候选 2") {
					t.Fatalf("Chinese diagnostic: %v", err)
				}
			}
		})
	}
}

func TestWorkflowAggregateJoin(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		graph wf.Graph
		gate  bool
		want  string
	}{
		{"detail", accountAggregateGraph(), true, `{"display_name":"Alice","username":"alice"}`},
		{"empty", accountAggregateGraph(), false, `{"display_name":null,"username":null}`},
		{"both", dualAggregateGraph(), false, `{"winner":"right"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := tc.graph
			run := wf.NewRunOutputs(g)
			exec := workflowExecFunc(func(ctx context.Context, n wf.Node, parents wf.Outputs) (json.RawMessage, error) {
				b := run.Bindings(n.ID, "en")
				var out json.RawMessage
				var err error
				switch n.Type {
				case "branch":
					out, err = json.Marshal(tc.gate)
				case "aggregate":
					values, _, e := b.EvaluateAggregate(n, parents, "en")
					if e != nil {
						return nil, e
					}
					out, err = json.Marshal(values)
				case "action":
					if n.Config["action_id"] == "system.account_get" {
						out = json.RawMessage(`{"username":"alice","display_name":"Alice"}`)
					} else {
						out, err = b.Arguments(n, json.RawMessage(`{"keyword":"alice"}`), parents)
					}
				default:
					out, err = b.Arguments(n, nil, parents)
				}
				run.Record(n.ID, string(out))
				return out, err
			})
			p, err := workflowgraph.Compile(t.Context(), g, r, exec, new(workflowTestStore))
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Run(t.Context(), "join")
			if err != nil || string(out["end"]) != tc.want {
				t.Fatalf("%v %v", out, err)
			}
		})
	}
}

func TestWorkflowAggregateWorker(t *testing.T) {
	invoke := accountWorker(t)
	for _, tc := range []struct {
		code, keyword string
		graph         wf.Graph
		want          map[string]any
		skipped       bool
	}{
		{"agg-detail", "alice", accountAggregateGraph(), map[string]any{"username": "alice", "display_name": "Alice Example"}, false},
		{"agg-empty", "absent", accountAggregateGraph(), map[string]any{"username": nil, "display_name": nil}, true},
		{"agg-both", "", dualAggregateGraph(), map[string]any{"winner": "right"}, false},
	} {
		t.Log(tc.code)
		invoke("create", map[string]any{"code": tc.code, "name": tc.code, "enabled": true, "graph_json": tc.graph})
		invoke("publish", map[string]any{"code": tc.code, "revision": 1})
		r := invoke("run", map[string]any{"code": tc.code, "input": map[string]string{"keyword": tc.keyword}}).(studio.WorkflowRun)
		for deadline := time.Now().Add(25 * time.Second); r.FinishedAt == nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			r = invoke("run_get", studio.RunRequest{RunID: r.ID}).(studio.WorkflowRun)
		}
		var result map[string]any
		if r.Status != studio.Succeeded || json.Unmarshal(r.OutputJSON, &result) != nil || !reflect.DeepEqual(result, tc.want) {
			t.Fatalf("run %s: %s %s", r.Status, r.OutputJSON, r.Error)
		}
		rows := invoke("node_run_list", map[string]any{"run_id": r.ID}).(pagination.Result[studio.WorkflowNodeRun]).Items
		i := slices.IndexFunc(rows, func(row studio.WorkflowNodeRun) bool { return row.NodeID == "merge" })
		var trace []wf.AggregateMatch
		if i < 0 || json.Unmarshal(rows[i].InputJSON, &trace) != nil || len(trace) != len(tc.want) {
			t.Fatalf("missing trace: %+v", rows)
		}
		for _, m := range trace {
			if tc.skipped && (m.Matched != nil || !slices.Equal(m.Skipped, []int{1})) || !tc.skipped && (m.Matched == nil || *m.Matched != 1 || len(m.Skipped) != 0) {
				t.Fatalf("group %s: %+v", m.Name, m)
			}
		}
	}
}
