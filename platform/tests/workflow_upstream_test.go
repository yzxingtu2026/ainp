package tests

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func accountBranchGraph() wf.Graph {
	zero := 0.0
	node := func(id, kind string, config map[string]any) wf.Node {
		return wf.Node{ID: id, Type: kind, Position: &wf.Position{X: &zero, Y: &zero}, Config: config}
	}
	return wf.Graph{SchemaVersion: 1, Nodes: []wf.Node{
		node("start", "trigger.manual", map[string]any{}),
		node("accounts", "action", map[string]any{"action_id": "system.account_list", "mapping": map[string]any{"keyword": "$input/keyword"}}),
		node("gate", "branch", map[string]any{"rules": []any{map[string]any{"left": "$nodes/accounts/total", "operator": "gt", "right": 0}}}),
		node("detail", "action", map[string]any{"action_id": "system.account_get", "mapping": map[string]any{"id": "$nodes/accounts/items/0/id"}}),
		node("end", "end", map[string]any{"mapping": map[string]any{"id": "$nodes/detail/id", "count": "$nodes/accounts/total"}}),
	}, Edges: []wf.Edge{{Source: "start", Target: "accounts"}, {Source: "accounts", Target: "gate"}, {Source: "gate", Target: "detail", SourceHandle: "true"}, {Source: "gate", Target: "end", SourceHandle: "false"}, {Source: "detail", Target: "end"}}}
}

func TestWorkflowUpstreamResolution(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	graph := accountBranchGraph()
	run := wf.NewRunOutputs(graph)
	run.Record("accounts", `{"total":1,"items":[{"id":"alice"}]}`)
	for _, tc := range []struct {
		path, want       string
		parents          wf.Outputs
		skipped, invalid bool
	}{
		{"$nodes/accounts/items/0/id", `{"v":"alice"}`, nil, false, false},
		{"$nodes/accounts/total", `{"v":3}`, wf.Outputs{"accounts": `{"total":3}`}, false, false},
		{"$nodes/detail/id", `{"v":null}`, nil, true, false},
		{"$nodes/detail", `{"v":null}`, wf.Outputs{"detail": "null"}, false, false},
		{"$nodes/accounts/missing", "", nil, false, true},
		{"$nodes/accounts/items/1", "", nil, false, true},
		{"$nodes/detail/bad~2key", "", nil, false, true},
		{"$nodes/elsewhere", "", nil, false, true},
	} {
		b := run.Bindings("end", "en")
		n := wf.Node{ID: "end", Config: map[string]any{"mapping": map[string]any{"v": tc.path}}}
		got, err := b.Arguments(n, nil, tc.parents)
		if tc.invalid {
			if err == nil || !strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), "Node end") {
				t.Fatalf("%s: %v", tc.path, err)
			}
			continue
		}
		paths := b.SkippedSources()
		if err != nil || string(got) != tc.want || (tc.skipped && !slices.Equal(paths, []string{tc.path})) || (!tc.skipped && len(paths) != 0) {
			t.Fatalf("%s: %s, %v, %v", tc.path, got, paths, err)
		}
	}
}

func TestWorkflowUpstreamCompile(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		idx  int
		path string
		ok   bool
	}{
		{2, "$nodes/start/count", true}, {2, "$nodes/detail/id", false},
		{3, "$nodes/accounts/items/0/id", true}, {3, "$nodes/end/id", false},
		{4, "$nodes/accounts/items/0/id", true}, {4, "$nodes/absent", false},
	} {
		g := accountBranchGraph()
		n := g.Nodes[tc.idx]
		if n.Type == "branch" {
			n.Config["rules"] = []any{map[string]any{"left": "$nodes/start/count", "operator": "eq", "right": map[string]any{"path": tc.path}}}
		} else {
			n.Config["mapping"] = map[string]any{"id": tc.path}
		}
		_, err := workflowgraph.Compile(context.Background(), g, r, nil, nil)
		if (err == nil) != tc.ok || (err != nil && (!strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), n.ID))) {
			t.Fatalf("%s %s: %v", n.ID, tc.path, err)
		}
	}
}

func accountWorker(t *testing.T) func(string, any) any {
	t.Helper()
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	ac := auth.MustFromContext(ctx)
	ac.PrincipalID, ac.AuthVersion = "creator", 1
	if err := db.AutoMigrate(&model.TenantAccount{}, &model.AccountRole{}, &model.Role{}); err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Create(&model.TenantAccount{ID: "alice", TenantID: ac.TenantID, Username: "alice", DisplayName: "Alice Example"}).Error; err != nil {
		t.Fatal(err)
	}
	a.Outbox.Start(ctx)
	t.Cleanup(a.Outbox.Stop)
	startWorkflowWorker(t, schema, "no")
	return func(verb string, body any) any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		out, err := a.Actions.Invoke(ctx, "workflow."+verb, raw)
		if err != nil {
			t.Fatal(verb, err)
		}
		return out
	}
}

func TestWorkflowUpstreamAccountWorker(t *testing.T) {
	invoke := accountWorker(t)
	const code = "account-branch"
	invoke("create", map[string]any{"code": code, "name": code, "enabled": true, "graph_json": accountBranchGraph()})
	invoke("publish", map[string]any{"code": code, "revision": 1})
	for _, keyword := range []string{"alice", "absent"} {
		r := invoke("run", map[string]any{"code": code, "input": map[string]string{"keyword": keyword}}).(studio.WorkflowRun)
		for deadline := time.Now().Add(25 * time.Second); r.FinishedAt == nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			r = invoke("run_get", studio.RunRequest{RunID: r.ID}).(studio.WorkflowRun)
		}
		var result map[string]any
		if r.Status != studio.Succeeded || json.Unmarshal(r.OutputJSON, &result) != nil {
			t.Fatalf("%s: %+v", keyword, r)
		}
		wantID, wantCount := any("alice"), 1.0
		var skipped []string
		if keyword == "absent" {
			wantID, wantCount = nil, 0
			skipped = []string{"$nodes/detail/id"}
		}
		if id, ok := result["id"]; !ok || id != wantID || result["count"] != wantCount {
			t.Fatalf("%s: %s", keyword, r.OutputJSON)
		}
		rows := invoke("node_run_list", map[string]any{"run_id": r.ID}).(pagination.Result[studio.WorkflowNodeRun]).Items
		index := slices.IndexFunc(rows, func(row studio.WorkflowNodeRun) bool { return row.NodeID == "end" })
		if index < 0 || !slices.Equal(skipped, rows[index].SkippedSources) {
			t.Fatalf("%s snapshots: %+v", keyword, rows)
		}
	}
}

func TestWorkflowUpstreamCheckpointedRoutes(t *testing.T) {
	g := accountBranchGraph()
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, list, want string
		skipped          []string
	}{
		{"nonempty", `{"total":1,"items":[{"id":"alice"}]}`, `{"count":1,"id":"alice"}`, nil},
		{"empty", `{"total":0,"items":[]}`, `{"count":0,"id":null}`, []string{"$nodes/detail/id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := wf.NewRunOutputs(g)
			var paths []string
			executor := workflowExecFunc(func(_ context.Context, n wf.Node, parents wf.Outputs) (json.RawMessage, error) {
				b := registry.Bindings(n.ID, "en")
				var out json.RawMessage
				var err error
				switch n.ID {
				case "start":
					out = json.RawMessage(`{}`)
				case "accounts":
					out = json.RawMessage(tc.list)
				case "gate":
					trace, e := b.EvaluateBranch(n, nil, parents, "en")
					if e != nil {
						return nil, e
					}
					out, err = json.Marshal(trace.Result)
				default:
					out, err = b.Arguments(n, nil, parents)
				}
				if n.ID == "end" {
					paths = b.SkippedSources()
				}
				if err == nil {
					registry.Record(n.ID, string(out))
				}
				return out, err
			})
			p, err := workflowgraph.Compile(t.Context(), g, r, executor, new(workflowTestStore))
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Run(t.Context(), "checkpoint")
			if err != nil || string(out["end"]) != tc.want || !slices.Equal(paths, tc.skipped) {
				t.Fatalf("%v %v %v", out, paths, err)
			}
		})
	}
}
