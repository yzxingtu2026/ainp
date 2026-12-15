package tests

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func ordinarySeries(t *testing.T, seed int) []int {
	t.Helper()
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g, err := wf.LoadGraph([]byte(workflowV1), r)
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes, g.Edges = g.Nodes[:1], nil
	mapping := map[string]any{}
	for _, key := range []string{"a", "b", "c"} {
		g.Nodes = append(g.Nodes, wf.Node{ID: key, Type: "action", Config: map[string]any{"action_id": "demo.step"}, Position: g.Nodes[0].Position})
		g.Edges = append(g.Edges, wf.Edge{Source: "start", Target: key}, wf.Edge{Source: key, Target: "join"})
		mapping[key] = "$nodes/" + key
	}
	g.Nodes = append(g.Nodes, wf.Node{ID: "join", Type: "end", Config: map[string]any{"mapping": mapping}, Position: g.Nodes[0].Position})
	exec := workflowExecFunc(func(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
		switch n.ID {
		case "start":
			return json.Marshal(seed)
		case "join":
			return wf.Arguments(n, nil, in)
		}
		value, err := strconv.Atoi(in["start"])
		if err != nil {
			return nil, err
		}
		return json.Marshal(value + strings.Index("abc", n.ID) + 1)
	})
	store := new(workflowTestStore)
	p, err := workflowgraph.Compile(t.Context(), g, r, exec, store)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Run(t.Context(), "series")
	var joined map[string]int
	if err != nil || store.writes != 2 || json.Unmarshal(out["join"], &joined) != nil {
		t.Fatalf("ordinary DAG: %v, writes=%d, output=%s", err, store.writes, out["join"])
	}
	return []int{joined["a"], joined["b"], joined["c"]}
}

func TestWorkflowExecutionModes(t *testing.T) {
	local, err := fixture.LocalSeries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const limit = 5
	controls := map[int][]int{}
	for _, seed := range []int{10, 70} {
		want := ordinarySeries(t, seed)
		if !slices.Equal(want, []int{seed + 1, seed + 2, seed + 3}) {
			t.Fatalf("unexpected control: %v", want)
		}
		got, visits, capped, err := fixture.LoopSeries(t.Context(), seed, limit, false)
		if err != nil || capped || visits != 3 || !slices.Equal(got, want) {
			t.Fatalf("loop: %v, visits=%d, capped=%v, err=%v", got, visits, capped, err)
		}
		controls[seed] = want
	}
	var runs sync.WaitGroup
	start := make(chan struct{})
	for seed, want := range controls {
		runs.Go(func() {
			<-start
			for range 50 {
				got, err := local(t.Context(), seed)
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("local seed=%d: %v, err=%v", seed, got, err)
					return
				}
			}
		})
	}
	close(start)
	runs.Wait()
	_, visits, capped, err := fixture.LoopSeries(t.Context(), 10, limit, true)
	if !capped || visits != limit || err == nil {
		t.Fatalf("unbounded condition: visits=%d, capped=%v, err=%v", visits, capped, err)
	}
	t.Logf("DAG boundaries=2, local runs=2x50, loop visits=3, always-true visits=%d", visits)
}

func TestWorkflowExecutionCheckpointErrors(t *testing.T) {
	store := new(workflowTestStore)
	err := fixture.UnsupportedState(t.Context(), store)
	if err == nil || store.writes != 0 || !strings.Contains(err.Error(), "chan") {
		t.Fatalf("unsupported state: %v, writes=%d", err, store.writes)
	}
	t.Logf("unsupported state: %v", err)
	g, r := iterationGraph(t)
	calls := 0
	exec := workflowExecFunc(func(context.Context, wf.Node, wf.Outputs) (json.RawMessage, error) {
		calls++
		return nil, errors.New("unexpected replay")
	})
	store.data = []byte("invalid checkpoint")
	p, err := workflowgraph.Compile(t.Context(), g, r, exec, store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Run(t.Context(), "old"); err == nil || !strings.Contains(err.Error(), "load checkpoint") || calls != 0 {
		t.Fatalf("corrupt checkpoint: %v, calls=%d", err, calls)
	}
	t.Logf("corrupt checkpoint: %v, calls=%d", err, calls)
}

// Keep exactly the bytes written by the unmodified v1 compiler after accounts.
// Returning an error simulates losing the acknowledgement of the second write.
type legacyBoundary struct{ workflowTestStore }

var errBoundarySaved = errors.New("boundary saved")

func (b *legacyBoundary) Set(ctx context.Context, id string, data []byte) error {
	if err := b.workflowTestStore.Set(ctx, id, data); err != nil {
		return err
	}
	if b.writes == 2 {
		return errBoundarySaved
	}
	return nil
}

func TestWorkflowExecutionLegacyCheckpoint(t *testing.T) {
	ctx := t.Context()
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g := approvalSpec()
	store := new(legacyBoundary)
	facts := wf.Outputs{}
	save := func(_ context.Context, node, output string) error {
		facts[node] = output
		return nil
	}
	p, err := workflowgraph.Compile(ctx, g, r, approvalExecutor(g, facts, true, save), store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(ctx, "v1"); !errors.Is(err, errBoundarySaved) || len(facts) != 2 {
		t.Fatalf("expected accounts boundary: %v", err)
	}
	changed := approvalSpec()
	changed.Nodes[2].ID = "new-gate"
	for i, edge := range changed.Edges {
		if edge.Source == "gate" {
			changed.Edges[i].Source = "new-gate"
		}
		if edge.Target == "gate" {
			changed.Edges[i].Target = "new-gate"
		}
	}
	for _, graph := range []wf.Graph{changed, g} {
		var visited []string
		execute := approvalExecutor(graph, facts, true, nil)
		restarted := workflowExecFunc(func(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
			visited = append(visited, n.ID)
			return execute(ctx, n, in)
		})
		p, err := workflowgraph.Compile(ctx, graph, r, restarted, &workflowTestStore{data: store.data})
		if err != nil {
			t.Fatal(err)
		}
		out, err := p.Run(ctx, "v1")
		if graph.Nodes[2].ID != "gate" {
			if err == nil || !strings.Contains(err.Error(), "node:gate") || len(visited) != 0 {
				t.Fatalf("incompatible: %v, visited=%v", err, visited)
			}
			t.Logf("incompatible: %v, visits=0", err)
		} else if err != nil || string(out["end"]) != `{"choice":"detail","count":7}` || !slices.Equal(visited, []string{"gate", "detail", "merge", "end"}) {
			t.Fatalf("legacy: %v, visited=%v, out=%s", err, visited, out["end"])
		}
	}
}

type memoryApproval struct {
	workflowTestStore
	target string
}

func (m *memoryApproval) Commit(ctx context.Context, id string, data []byte, target, reason string) error {
	m.target = target
	return m.Set(ctx, id, data)
}

func TestWorkflowExecutionApproval(t *testing.T) {
	g := approvalSpec()
	store := new(memoryApproval)
	facts := wf.Outputs{}
	save := func(_ context.Context, node, output string) error {
		facts[node] = output
		return nil
	}
	run := func(resume fixture.ApprovalResume) (fixture.ApprovalResult, error) {
		return fixture.RunApproval(t.Context(), g, approvalExecutor(g, facts, false, save), store, "approval", resume)
	}
	result, err := run(fixture.ApprovalResume{})
	if err != nil || !result.Waiting || store.target == "" || store.writes != 3 || len(facts) != 2 {
		t.Fatalf("pause: %+v, writes=%d err=%v", result, store.writes, err)
	}
	for _, bad := range []fixture.ApprovalResume{{}, {Target: "other", Accounts: facts["accounts"]}, {Target: store.target, Accounts: "changed"}} {
		if _, err := run(bad); err == nil || store.writes != 3 || len(facts) != 2 {
			t.Fatalf("invalid resume advanced: writes=%d facts=%d err=%v", store.writes, len(facts), err)
		}
	}
	result, err = run(fixture.ApprovalResume{Target: store.target, Accounts: facts["accounts"], Approved: true})
	if err != nil || result.Waiting || result.Output["end"] != `{"choice":"detail","count":7}` {
		t.Fatalf("resume: %+v, err=%v", result, err)
	}
}
