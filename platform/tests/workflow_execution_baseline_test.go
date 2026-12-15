package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

var errPrefixCommitted = errors.New("iteration prefix committed")

// Run the existing compiled iteration body. The fixture only substitutes
// storage for successful child nodes and a deterministic detail action.
type iterationSample struct {
	iterationExecutor
	store         *executionStore
	calls, reused int
}

func (e *iterationSample) ExecuteNode(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
	s := e.store
	if n.ID != "detail" {
		if s.job.Phase == "rebuild" && (n.ID == "start" || n.ID == "accounts") {
			return nil, errors.New("replayed upstream node")
		}
		return e.iterationExecutor.ExecuteNode(ctx, n, in)
	}
	item := wf.CurrentItem(ctx)
	if item == nil || item.ParentRunID != "parent" {
		return nil, errors.New("missing parent")
	}
	if s.job.Phase == "prefix" && item.Index == s.job.Items*4/5 {
		return nil, &wf.IterationInterruption{Cause: errPrefixCommitted}
	}
	key := item.ParentRunID + "/" + strconv.Itoa(item.Index) + "/" + n.ID
	var value string
	s.reads++
	err := s.db.QueryRow(ctx, "SELECT value FROM facts WHERE run=$1 AND node=$2", s.job.Run, key).Scan(&value)
	if err == nil {
		e.reused++
		return json.RawMessage(value), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	e.calls++
	out, err := e.iterationExecutor.ExecuteNode(ctx, n, in)
	if err != nil {
		return nil, err
	}
	return out, s.record(ctx, key, string(out))
}

func runIterationSample(t *testing.T, s *executionStore, g wf.Graph, r *wf.Registry) {
	n := s.job.Items
	ids := make([]int, n)
	items := make([]map[string]int, n)
	for i := range items {
		ids[i] = i + 1
		items[i] = map[string]int{"id": ids[i]}
	}
	input, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatal(err)
	}
	if s.job.Phase == "rebuild" {
		input = nil // the only list available to the new worker is in the checkpoint
	}
	e := &iterationSample{iterationExecutor: iterationExecutor{input: input}, store: s}
	p, err := workflowgraph.Compile(t.Context(), g, r, e, s)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := p.Run(t.Context(), s.job.Run)
	elapsed := time.Since(start)
	t.Logf("n=%d phase=%s us=%d reads=%d writes=%d checkpoint_bytes=%d checkpoint_written=%d calls=%d reused=%d",
		n, s.job.Phase, elapsed.Microseconds(), s.reads, s.writes, s.lastBytes, s.bytesWritten, e.calls, e.reused)
	cut := n * 4 / 5
	if s.lastBytes == 0 {
		t.Fatal("no persisted checkpoint")
	}
	if s.job.Phase == "prefix" {
		if !errors.Is(err, errPrefixCommitted) || e.calls != cut || e.reused != 0 {
			t.Fatalf("wrong interruption: %v", err)
		}
		return
	}
	want, marshalErr := json.Marshal(map[string][]int{"ids": ids})
	if err != nil || marshalErr != nil || !bytes.Equal(out["end"], want) || e.summary.Completed != n ||
		e.summary.Executed != n || e.calls != n-cut || e.reused != cut {
		t.Fatalf("wrong recovery: %v, summary=%+v", err, e.summary)
	}
}
