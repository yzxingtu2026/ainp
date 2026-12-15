package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// The parent is the decision server. Every command, including a retry, runs
// in a new OS process. Only the private schema and job coordinates cross over.
type executionJob struct {
	Schema, Run, Phase string
	Items              int
}

func executionDB(t *testing.T, schema string) *pgx.Conn {
	t.Helper()
	cfg, err := pgx.ParseConfig(os.Getenv("AINP_TEST_DATABASE_DSN"))
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	cfg.RuntimeParams["search_path"] = schema
	db, err := pgx.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("test database connection failed (%T)", err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	return db
}

func (j executionJob) worker(t *testing.T, phase string) {
	t.Helper()
	j.Phase = phase
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowExecutionPostgres$", "-test.v")
	cmd.Env = append(os.Environ(), "WORKFLOW_EXECUTION_JOB="+string(raw))
	log, err := cmd.CombinedOutput()
	wantExit := 0
	if phase == "before-checkpoint" || phase == "after-checkpoint" {
		wantExit = 23
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantExit {
		t.Fatalf("%s/%s: worker failed (%v), want exit %d\n%s", j.Run, phase, err, wantExit, log)
	}
	t.Logf("worker pid=%d run=%s phase=%s exit=%d\n%s", cmd.ProcessState.Pid(), j.Run, phase, wantExit, log)
}

func TestWorkflowExecutionPostgres(t *testing.T) {
	if os.Getenv("AINP_TEST_DATABASE_DSN") == "" {
		t.Skip("AINP_TEST_DATABASE_DSN required for cross-process evidence")
	}
	if raw := os.Getenv("WORKFLOW_EXECUTION_JOB"); raw != "" {
		var j executionJob
		if err := json.Unmarshal([]byte(raw), &j); err != nil {
			t.Fatal(err)
		}
		store := &executionStore{db: executionDB(t, j.Schema), job: j}
		var rawGraph []byte
		err := store.db.QueryRow(t.Context(), "SELECT graph FROM runs WHERE id=$1 AND version=$2", j.Run, j.version()).Scan(&rawGraph)
		if err != nil {
			t.Fatalf("pinned graph unavailable: %v", err)
		}
		r := new(wf.Registry)
		if err := wf.RegisterBuiltins(r); err != nil {
			t.Fatal(err)
		}
		graph, err := wf.LoadGraph(rawGraph, r)
		if err != nil {
			t.Fatal(err)
		}
		if j.Items > 0 {
			runIterationSample(t, store, graph, r)
		} else {
			runApprovalWorker(t, store, graph)
		}
		return
	}

	schema := "workflow_probe_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	db := executionDB(t, schema)
	ctx := t.Context()
	if _, err := db.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	_, err := db.Exec(ctx, `
		CREATE TABLE runs (
			id text PRIMARY KEY, version text NOT NULL, graph bytea NOT NULL, checkpoint bytea,
			status text NOT NULL DEFAULT 'running', generation int NOT NULL DEFAULT 0,
			target text NOT NULL DEFAULT '', reason text NOT NULL DEFAULT '',
			decision boolean NOT NULL DEFAULT false, result text);
		CREATE TABLE facts (
			run text REFERENCES runs, node text, value text NOT NULL, PRIMARY KEY (run,node))`)
	if err != nil {
		t.Fatal(err)
	}
	var version, fsync string
	if err = db.QueryRow(ctx, "SELECT current_setting('server_version'),current_setting('fsync')").Scan(&version, &fsync); err != nil {
		t.Fatal(err)
	}
	t.Logf("decision server pid=%d PostgreSQL=%s fsync=%s", os.Getpid(), version, fsync)
	create := func(t *testing.T, id string, size int) executionJob {
		t.Helper()
		job := executionJob{Schema: schema, Run: id, Items: size}
		graph := approvalSpec()
		if size > 0 {
			graph, _ = iterationGraph(t)
			graph.Nodes[2].Config["max_iterations"] = 1000
		}
		raw, err := json.Marshal(graph)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "INSERT INTO runs(id,version,graph) VALUES ($1,$2,$3)", id, job.version(), raw); err != nil {
			t.Fatal(err)
		}
		return job
	}
	for _, phase := range []string{"pause", "before-checkpoint", "after-checkpoint"} {
		t.Run(phase, func(t *testing.T) {
			j := create(t, phase, 0)
			j.worker(t, phase)
			if phase == "before-checkpoint" {
				j.worker(t, "retry")
			}
			verifyApproval(t, db, j, phase != "after-checkpoint")
		})
	}
	for _, size := range []int{10, 100, 1000} {
		for sample := 1; sample <= 3; sample++ {
			name := fmt.Sprintf("iteration-%d-%d", size, sample)
			t.Run(name, func(t *testing.T) {
				j := create(t, name, size)
				j.worker(t, "prefix")
				j.worker(t, "rebuild")
			})
		}
	}
}

func (j executionJob) version() string {
	if j.Items > 0 {
		return "iteration-v1/eino-0.9.23"
	}
	return "account-v1/eino-0.9.23"
}

type executionStore struct {
	db                                     *pgx.Conn
	job                                    executionJob
	generation                             int
	reads, writes, bytesWritten, lastBytes int
}

func (s *executionStore) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if id != s.job.Run {
		return nil, false, errors.New("wrong run")
	}
	var data []byte
	var version string
	s.reads++
	err := s.db.QueryRow(ctx, "SELECT version,checkpoint FROM runs WHERE id=$1 AND generation=$2 AND status='running'", id, s.generation).Scan(&version, &data)
	if err != nil {
		return nil, false, err
	}
	if version != s.job.version() {
		return nil, false, errors.New("incompatible graph version")
	}
	if len(data) == 0 && (s.job.Phase == "resume" || s.job.Phase == "retry" || s.job.Phase == "rebuild") {
		return nil, false, errors.New("expected checkpoint missing")
	}
	s.lastBytes = len(data)
	return data, len(data) > 0, nil
}

func (s *executionStore) Set(ctx context.Context, id string, data []byte) error {
	return s.Commit(ctx, id, data, "", "")
}

func (s *executionStore) Commit(ctx context.Context, id string, data []byte, target, reason string) error {
	if id != s.job.Run || len(data) == 0 {
		return errors.New("invalid checkpoint")
	}
	status := "running"
	if target != "" {
		status = "paused"
	}
	tag, err := s.db.Exec(ctx, `UPDATE runs SET checkpoint=$1,status=$2,target=$3,reason=$4
		WHERE id=$5 AND version=$6 AND generation=$7 AND status='running'`,
		data, status, target, reason, id, s.job.version(), s.generation)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("stale checkpoint")
	}
	if target != "" && s.job.Phase == "after-checkpoint" {
		os.Exit(23) // committed pause, no notification or caller acknowledgement
	}
	s.writes++
	s.bytesWritten += len(data)
	s.lastBytes = len(data)
	return nil
}

func (s *executionStore) record(ctx context.Context, node, value string) error {
	s.writes++
	_, err := s.db.Exec(ctx, "INSERT INTO facts(run,node,value) VALUES ($1,$2,$3)", s.job.Run, node, value)
	return err // duplicate execution is a hard failure, never an upsert
}

func approvalSpec() wf.Graph {
	g := accountAggregateGraph()
	g.Nodes[3].Config = map[string]any{"action_id": "demo.step"}
	g.Nodes[4].Config["mapping"] = map[string]any{"count": "$nodes/accounts/total", "choice": "$nodes/merge/choice"}
	g.Nodes[5].Config["groups"] = []any{aggregateGroup("choice", "$nodes/detail/value", "$nodes/decline/value")}
	g.Nodes = append(g.Nodes, wf.Node{ID: "decline", Type: "action", Position: g.Nodes[0].Position, Config: map[string]any{"action_id": "demo.step"}})
	for i, edge := range g.Edges {
		if edge.SourceHandle == "false" {
			g.Edges[i].Target = "decline"
		}
	}
	g.Edges = append(g.Edges, wf.Edge{Source: "decline", Target: "merge"})
	return g
}

func approvalExecutor(g wf.Graph, facts wf.Outputs, decide bool, persist func(context.Context, string, string) error) workflowExecFunc {
	outputs := wf.NewRunOutputs(g)
	for node, value := range facts {
		outputs.Record(node, value)
	}
	return func(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
		if value, ok := facts[n.ID]; ok {
			return json.RawMessage(value), nil
		}
		b := outputs.Bindings(n.ID, "en")
		var raw json.RawMessage
		var err error
		switch n.ID {
		case "start":
			raw = json.RawMessage(`{}`)
		case "accounts":
			raw = json.RawMessage(`{"total":7}`)
		case "gate": // uninterrupted control
			return json.Marshal(decide)
		case "detail", "decline":
			raw, err = json.Marshal(map[string]string{"value": n.ID})
		case "merge":
			values, _, e := b.EvaluateAggregate(n, in, "en")
			if e != nil {
				return nil, e
			}
			raw, err = json.Marshal(values)
		case "end":
			raw, err = b.Arguments(n, nil, in)
		default:
			return nil, errors.New("unexpected node")
		}
		if err != nil {
			return nil, err
		}
		if persist != nil {
			if err := persist(ctx, n.ID, string(raw)); err != nil {
				return nil, err
			}
		}
		outputs.Record(n.ID, string(raw))
		return raw, nil
	}
}

func runApprovalWorker(t *testing.T, s *executionStore, g wf.Graph) {
	ctx := t.Context()
	var target string
	var decision bool
	if s.job.Phase == "resume" {
		err := s.db.QueryRow(ctx, `UPDATE runs SET status='running'
			WHERE id=$1 AND status='queued' AND generation=1 AND version=$2
			RETURNING generation,target,decision`, s.job.Run, s.job.version()).Scan(&s.generation, &target, &decision)
		if err != nil || target == "" {
			t.Fatalf("claim resume: %v", err)
		}
	}
	rows, err := s.db.Query(ctx, "SELECT node,value FROM facts WHERE run=$1", s.job.Run)
	if err != nil {
		t.Fatal(err)
	}
	facts := wf.Outputs{}
	for rows.Next() {
		var node, value string
		if err := rows.Scan(&node, &value); err != nil {
			t.Fatal(err)
		}
		facts[node] = value
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	execute := approvalExecutor(g, facts, false, s.record)
	var visited []string
	counted := workflowExecFunc(func(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
		visited = append(visited, n.ID)
		out, err := execute(ctx, n, in)
		if err == nil && n.ID == "accounts" && s.job.Phase == "before-checkpoint" {
			os.Exit(23) // committed node, previous boundary still points at accounts
		}
		return out, err
	})
	resume := fixture.ApprovalResume{Target: target, Approved: decision, Accounts: facts["accounts"]}
	result, err := fixture.RunApproval(ctx, g, counted, s, s.job.Run, resume)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("generation=%d waiting=%t restored=%d visited=%v writes=%d checkpoint_bytes=%d", s.generation, result.Waiting, len(facts), visited, s.writes, s.lastBytes)
	if s.job.Phase != "resume" {
		if !result.Waiting || result.Output != nil || (s.job.Phase == "retry" && strings.Join(visited, ",") != "accounts") {
			t.Fatalf("unexpected progress before decision: %v, %v", result, visited)
		}
		return
	}
	out := result.Output
	if result.Waiting || len(visited) != 3 || visited[1] != "merge" || visited[2] != "end" || out["end"] == "" {
		t.Fatalf("unexpected progress after decision: %v, %v", result, visited)
	}
	tag, err := s.db.Exec(ctx, "UPDATE runs SET status='done',result=$1 WHERE id=$2 AND status='running' AND generation=$3", out["end"], s.job.Run, s.generation)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("finish: %v", err)
	}
}

func verifyApproval(t *testing.T, db *pgx.Conn, j executionJob, decision bool) {
	t.Helper()
	ctx := t.Context()
	var target, reason string
	var size, count int
	err := db.QueryRow(ctx, `SELECT target,reason,octet_length(checkpoint),(SELECT count(*) FROM facts WHERE run=$1)
		FROM runs WHERE id=$1 AND status='paused' AND generation=0`, j.Run).Scan(&target, &reason, &size, &count)
	if err != nil || size == 0 || count != 2 || target == "" || reason != "account.review.v1" {
		t.Fatalf("pause: reason=%s bytes=%d facts=%d err=%v", reason, size, count, err)
	}
	t.Logf("server recovered pause reason=%s bytes=%d facts=%d", reason, size, count)
	for i, value := range []bool{decision, !decision} {
		tag, err := db.Exec(ctx, `UPDATE runs SET status='queued',generation=generation+1,decision=$1
			WHERE id=$2 AND target=$3 AND generation=0 AND status='paused'`, value, j.Run, target)
		if err != nil || tag.RowsAffected() != int64(1-i) {
			t.Fatalf("decision #%d: %d rows, err=%v", i+1, tag.RowsAffected(), err)
		}
	}
	j.worker(t, "resume")
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g := approvalSpec()
	p, err := workflowgraph.Compile(ctx, g, r, approvalExecutor(g, nil, decision, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	control, err := p.Run(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var result string
	err = db.QueryRow(ctx, `SELECT result,(SELECT count(*) FROM facts WHERE run=$1)
		FROM runs WHERE id=$1 AND status='done' AND generation=1`, j.Run).Scan(&result, &count)
	route := "decline"
	if decision {
		route = "detail"
	}
	if err != nil || result != string(control["end"]) || result != fmt.Sprintf(`{"choice":%q,"count":7}`, route) || count != 5 {
		t.Fatalf("result=%s control=%s facts=%d err=%v", result, control["end"], count, err)
	}
	t.Logf("decision rows=1,0 result=%s control=equal facts=%d", result, count)
}
