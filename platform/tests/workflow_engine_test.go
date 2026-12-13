package tests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type workflowTestStore struct {
	data   []byte
	writes int
}

func (s *workflowTestStore) Get(context.Context, string) ([]byte, bool, error) {
	return s.data, len(s.data) > 0, nil
}
func (s *workflowTestStore) Set(_ context.Context, _ string, data []byte) error {
	s.data = data
	s.writes++
	return nil
}

type workflowExecFunc func(context.Context, wf.Node, wf.Outputs) (json.RawMessage, error)

func (f workflowExecFunc) ExecuteNode(c context.Context, n wf.Node, o wf.Outputs) (json.RawMessage, error) {
	return f(c, n, o)
}

func TestWorkflowCompileAndCheckpoint(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	annotated := strings.Replace(workflowV1, `"id":"hello"`, `"id":"hello","name":"问候","description":"向客户问好"`, 1)
	g, err := wf.LoadGraph([]byte(annotated), r)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(f func(*wf.Graph)) wf.Graph {
		x, e := wf.LoadGraph([]byte(workflowV1), r)
		if e != nil {
			t.Fatal(e)
		}
		f(&x)
		return x
	}
	for _, bad := range []wf.Graph{
		mutate(func(x *wf.Graph) { x.Edges = append(x.Edges, wf.Edge{Source: "hello", Target: "hello"}) }),
		mutate(func(x *wf.Graph) { x.Edges[0].Target = "absent" }),
		mutate(func(x *wf.Graph) { x.Nodes[1].Type = "unknown" }),
		mutate(func(x *wf.Graph) { x.Nodes[1].Type = "trigger.manual"; x.Nodes[1].Config = map[string]any{} }),
	} {
		if _, err := workflowgraph.Compile(context.Background(), bad, r, nil, nil); err == nil || strings.IndexFunc(err.Error(), func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
			t.Fatalf("accepted graph or missing Chinese diagnostic: %v", err)
		}
	}

	store := new(workflowTestStore)
	executor := workflowExecFunc(func(_ context.Context, n wf.Node, o wf.Outputs) (json.RawMessage, error) {
		if n.ID == "start" {
			return json.RawMessage(`{"amount":9007199254740993}`), nil
		}
		if o["start"] != `{"amount":9007199254740993}` {
			return nil, errors.New("parent output lost")
		}
		n.Config["mapping"] = map[string]any{"copy": "$nodes/start/amount"}
		return wf.Arguments(n, nil, o)
	})
	p, err := workflowgraph.Compile(context.Background(), g, r, executor, store)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Run(context.Background(), "run")
	if err != nil || store.writes == 0 || !strings.Contains(string(out["hello"]), `"copy":9007199254740993`) {
		t.Fatalf("checkpoint/precision: %v %v writes=%d", out, err, store.writes)
	}
}

func TestWorkflowCheckpointedBranchFanIn(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	base, err := wf.LoadGraph([]byte(workflowV1), r)
	if err != nil {
		t.Fatal(err)
	}
	spec := wf.Graph{SchemaVersion: 1, Nodes: []wf.Node{base.Nodes[0]}}
	for _, id := range []string{"choose", "left", "right", "parallel", "join"} {
		n := base.Nodes[1]
		n.ID = id
		if id == "choose" {
			n.Type = "branch"
			n.Config = map[string]any{"condition": "$input/bool"}
		}
		spec.Nodes = append(spec.Nodes, n)
	}
	spec.Edges = []wf.Edge{{Source: "start", Target: "choose"}, {Source: "start", Target: "parallel"}, {Source: "choose", Target: "left", SourceHandle: "true"}, {Source: "choose", Target: "right", SourceHandle: "false"}, {Source: "left", Target: "join"}, {Source: "right", Target: "join"}, {Source: "parallel", Target: "join"}}
	for _, route := range []string{"true", "false"} {
		p, err := workflowgraph.Compile(context.Background(), spec, r, workflowExecFunc(func(_ context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
			switch n.ID {
			case "choose":
				return json.RawMessage(route), nil
			case "join":
				branch := "left"
				if route == "false" {
					branch = "right"
				}
				if len(in) != 2 || in[branch] == "" || in["parallel"] == "" {
					return nil, errors.New("join received wrong outputs")
				}
			}
			return json.Marshal(n.ID)
		}), new(workflowTestStore))
		if err != nil {
			t.Fatal(err)
		}
		out, err := p.Run(context.Background(), "branch")
		if err != nil || string(out["join"]) != `"join"` {
			t.Fatal(route, out, err)
		}
	}
}

func TestWorkflowActionEventFilterAndMapping(t *testing.T) {
	raw := json.RawMessage(`{"input":{"code":"orders","large":9007199254740993},"output":{"id":"document","nullable":null}}`)
	cfg := wf.ActionEventConfig{
		Filters: map[string]json.RawMessage{"$input/input/large": json.RawMessage("9007199254740993"), "$input/output/nullable": json.RawMessage("null")},
		Mapping: map[string]string{"id": "$input/output/id", "number": "$input/input/large"},
	}
	input, matched, err := cfg.EventInput(raw)
	if err != nil || !matched || string(input) != `{"id":"document","number":9007199254740993}` {
		t.Fatalf("mapping: %s %v %v", input, matched, err)
	}
	for _, key := range []string{"$input/output/absent", "$input/input/code"} {
		cfg.Filters[key] = json.RawMessage("null")
		_, matched, err = cfg.EventInput(raw)
		if err != nil || matched {
			t.Fatalf("unexpected match for %s", key)
		}
		delete(cfg.Filters, key)
	}
	cfg.Mapping["id"] = "$input/output/missing"
	if _, matched, err = cfg.EventInput(raw); !matched || err == nil {
		t.Fatal("missing mapped field did not fail")
	}
}

func TestWorkflowActionEventPortableConfig(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	valid := []map[string]any{
		{"action_id": "demo.doc_create", "filters": map[string]any{"$input/resource_id": "record-1"}},
		{"action_id": "demo.doc_create", "filters": map[string]any{"$input/output/title": "https://example.org/doc"}},
		{"action_id": "demo.doc_create", "filters": map[string]any{"$input/output/id": "dd81ca63-e48a-4127-b0d1-802286214e36"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"record": "$input/output/id", "ref": "$input/resource_id"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"id": "$input/output/id"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"access_token": "$input/output/id"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"resource_id": "$input/resource_id"}},
	}
	for _, config := range valid {
		if err := r.ValidateConfig("trigger.action_event", config); err != nil {
			t.Fatalf("valid event config rejected: %v: %v", config, err)
		}
	}
	invalid := []map[string]any{
		{"action_id": "demo.doc_create", "filters": map[string]any{"$nodes/start/id": "x"}},
		{"action_id": "demo.doc_create", "filters": map[string]any{"$input//title": "x"}},
		{"action_id": "demo.doc_create", "filters": map[string]any{"$input/output/title": strings.Repeat("x", 1025)}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"resource_id": "literal"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"record": "$nodes/start/id"}},
		{"action_id": "demo.doc_create", "mapping": map[string]any{"record": "$input/output/id", "credential_name": "plain"}},
		{"action_id": "dd81ca63-e48a-4127-b0d1-802286214e36"},
	}
	for _, config := range invalid {
		if err := r.ValidateConfig("trigger.action_event", config); err == nil {
			t.Fatalf("invalid event config accepted: %v", config)
		}
	}
	graph := `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.action_event","config":{"action_id":"demo.doc_create","filters":{"$input/resource_id":"record-1"},"mapping":{"record":"$input/output/id"}},"position":{"x":0,"y":0}}],"edges":[]}`
	if _, err := wf.LoadGraph([]byte(graph), r); err != nil {
		t.Fatalf("event trigger draft rejected: %v", err)
	}
}

func TestWorkflowEndOutput(t *testing.T) {
	registry := new(wf.Registry)
	if err := wf.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	base, err := wf.LoadGraph([]byte(workflowV1), registry)
	if err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"order":"A123"}`)
	execute := workflowExecFunc(func(_ context.Context, n wf.Node, parents wf.Outputs) (json.RawMessage, error) {
		switch n.Type {
		case "end":
			return wf.Arguments(n, input, parents)
		case "trigger.manual":
			return input, nil
		default:
			return json.RawMessage(`{"total":9007199254740993}`), nil
		}
	})
	check := func(g wf.Graph, want string) {
		t.Helper()
		p, err := workflowgraph.Compile(t.Context(), g, registry, execute, new(workflowTestStore))
		if err != nil {
			t.Fatal(err)
		}
		outputs, err := p.Run(t.Context(), "run")
		if err != nil {
			t.Fatal(err)
		}
		got, err := g.RunOutput(outputs)
		if err != nil || string(got) != want {
			t.Fatalf("got %s (%v), want %s", got, err, want)
		}
	}
	check(base, `{"hello":{"total":9007199254740993}}`)
	end := wf.Node{ID: "result", Type: "end", Config: map[string]any{"mapping": map[string]any{"order": "$input/order", "total": "$nodes/hello/total"}}, Position: base.Nodes[0].Position}
	g := base
	parallel := base.Nodes[1]
	parallel.ID = "parallel"
	g.Nodes = append(g.Nodes, parallel, end)
	g.Edges = append(g.Edges, wf.Edge{Source: "hello", Target: end.ID}, wf.Edge{Source: "start", Target: "parallel"})
	check(g, `{"order":"A123","total":9007199254740993}`)
	named := g
	named.Nodes = append([]wf.Node{}, g.Nodes...)
	named.Nodes[len(named.Nodes)-1].Config = map[string]any{"mapping": map[string]any{"user_id": "$input/order"}}
	check(named, `{"user_id":"A123"}`)

	for name, mutate := range map[string]func(*wf.Graph){
		"duplicate": func(g *wf.Graph) {
			other := end
			other.ID = "another"
			g.Nodes = append(g.Nodes, other)
			g.Edges = append(g.Edges, wf.Edge{Source: "start", Target: other.ID})
		},
		"outgoing":     func(g *wf.Graph) { g.Edges = append(g.Edges, wf.Edge{Source: end.ID, Target: "parallel"}) },
		"disconnected": func(g *wf.Graph) { g.Edges = base.Edges },
		"unrelated source": func(g *wf.Graph) {
			g.Nodes[len(g.Nodes)-1].Config = map[string]any{"mapping": map[string]any{"x": "$nodes/parallel/total"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := g
			bad.Nodes = append([]wf.Node{}, g.Nodes...)
			bad.Edges = append([]wf.Edge{}, g.Edges...)
			mutate(&bad)
			if _, err := workflowgraph.Compile(t.Context(), bad, registry, execute, nil); err == nil {
				t.Fatal("accepted invalid end")
			}
		})
	}
	// A branch may finish on a leaf other than end, with its own node snapshot.
	branch := parallel
	branch.ID, branch.Type, branch.Config = "choose", "branch", map[string]any{"condition": "$input/test"}
	g.Nodes = append(g.Nodes, branch)
	g.Edges = []wf.Edge{{Source: "start", Target: "choose"}, {Source: "choose", Target: "hello", SourceHandle: "true"}, {Source: "choose", Target: "parallel", SourceHandle: "false"}, {Source: "hello", Target: end.ID}}
	previous := execute
	execute = func(ctx context.Context, n wf.Node, parents wf.Outputs) (json.RawMessage, error) {
		if n.Type == "branch" {
			return json.RawMessage("false"), nil
		}
		return previous(ctx, n, parents)
	}
	check(g, `{}`)
}
