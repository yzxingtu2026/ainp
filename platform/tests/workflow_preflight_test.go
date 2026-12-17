package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

const preflightGraph = `{"schema_version":1,"nodes":[
    {"id":"analyze","type":"trigger.manual","position":{"x":0,"y":0},"config":{"input_schema":{"type":"object","properties":{"video_prompt":{"type":"string","title":"视频提示词"}}}}},
    {"id":"finish","type":"end","position":{"x":400,"y":0},"config":{"mapping":{"result":"$nodes/analyze/prompt"}}}
],"edges":[{"source":"analyze","target":"finish"}]}`

func TestWorkflowPreflightEngine(t *testing.T) {
	r := newDraftRegistry(t)
	var g wf.Graph
	if err := json.Unmarshal([]byte(preflightGraph), &g); err != nil {
		t.Fatal(err)
	}
	err := studio.ValidateDraft(g, r, nil, "en")
	var binding *wf.BindingError
	if !errors.As(err, &binding) || binding.Field != "mapping.result" || binding.Path != "$nodes/analyze/prompt" {
		t.Fatalf("location: %v", err)
	}
	repaired, err := draftBatch(t, g, `{"operations":[{"op":"set_output","node":"finish","field":"result","source":{"node":"analyze","field":"video_prompt"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflowgraph.Compile(context.Background(), repaired.Graph, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err = workflowgraph.Compile(context.Background(), emptyDraft(), r, nil, nil)
	var missing *workflowgraph.IncompleteTopology
	if !errors.As(err, &missing) || missing.Reason != "entry" {
		t.Fatalf("empty draft: %v", err)
	}
	contract := json.RawMessage(`{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}},"additionalProperties":false}`)
	for _, tc := range []struct {
		config         map[string]any
		valid, dynamic bool
	}{
		{map[string]any{}, false, false},
		{map[string]any{"arguments": map[string]any{"n": 1}}, true, false},
		{map[string]any{"mapping": map[string]any{"n": "$nodes/analyze/video_prompt"}}, false, false},
		{map[string]any{"mapping": map[string]any{"n": "$input/dynamic"}}, true, true},
	} {
		graph := g
		if tc.dynamic {
			graph = emptyDraft()
		}
		deferred, err := r.CheckStaticArguments(graph, wf.Node{Type: "action", Config: tc.config}, nil, nil, contract)
		if (err == nil) != tc.valid || deferred != tc.dynamic {
			t.Fatalf("%v: deferred=%v, err=%v", tc.config, deferred, err)
		}
	}
}
func TestWorkflowPreflightModeAuthorization(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	act, _ := a.Actions.Get("workflow.validate")
	if act.Meta.AI.SideEffect != "read" || !act.Meta.AI.ExposeTool || act.Meta.WorkflowCandidate() {
		t.Fatal("invalid tool metadata")
	}
	for _, mode := range []string{"run", "publish"} {
		_, err := a.Actions.Invoke(workflowActor("tenant", "workflow.get"), act.ID, json.RawMessage(fmt.Sprintf(`{"code":"story","revision":1,"mode":%q}`, mode)))
		ae, ok := errs.AsAppError(err)
		if !ok || ae.Code != errs.CodeForbidden {
			t.Fatalf("expected forbidden before loading target: %v", err)
		}
	}
}

// Exercises the Action registry and real version transactions when the PostgreSQL
// fixture is configured. No worker or remote provider is needed for these reads.
func TestWorkflowPreflightStorage(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	models := []any{&studio.Workflow{}, &studio.WorkflowVersion{}, &studio.WorkflowTrigger{}, &attachment.ResourceLink{}, &studio.WorkflowRun{}, &job.Run{}, &outbox.Event{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	call := func(id, body string) any {
		t.Helper()
		ctx := workflowActor("t1", "*")
		auth.MustFromContext(ctx).IdempotencyKey = fmt.Sprintf("check-%s-%d", id, len(body))
		out, err := a.Actions.Invoke(ctx, "workflow."+id, json.RawMessage(body))
		if err != nil {
			t.Fatal(id, err)
		}
		return out
	}
	call("create", `{"code":"story","name":"Story","graph_json":`+preflightGraph+`}`)
	snapshot := func() []any {
		t.Helper()
		out := []any{call("get", `{"code":"story"}`)}
		for _, m := range models {
			var count int64
			if err := tenant.GuardedDB(db).WithContext(workflowActor("t1", "*")).Model(m).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			out = append(out, count)
		}
		return out
	}
	before := snapshot()
	validate := func(mode string, revision int) studio.ValidationResult {
		return call("validate", fmt.Sprintf(`{"code":"story","revision":%d,"mode":%q}`, revision, mode)).(studio.ValidationResult)
	}
	for _, mode := range []string{"draft", "run", "publish"} {
		report := validate(mode, 1)
		if report.Valid || len(report.Errors) != 1 {
			t.Fatal(report)
		}
		d := report.Errors[0]
		if d.Code != "binding" || d.NodeID != "finish" || d.Field != "config.mapping.result" || !slices.Equal(d.Candidates, []string{"$nodes/analyze/video_prompt"}) {
			t.Fatal(d)
		}
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("preflight changed workflow or durable facts")
	}
	call("apply", `{"code":"story","revision":1,"operations":[{"op":"set_output","node":"finish","field":"result","source":{"node":"analyze","field":"video_prompt"}}]}`)
	if report := validate("publish", 2); !report.Valid {
		t.Fatal(report)
	}
	_, err := a.Actions.Invoke(workflowActor("t1", "*"), "workflow.validate", json.RawMessage(`{"code":"story","revision":1,"mode":"draft"}`))
	ae, ok := errs.AsAppError(err)
	if !ok || ae.Code != errs.CodeRevisionConflict {
		t.Fatal("stale graph", err)
	}
	call("publish", `{"code":"story","revision":2}`)
	if report := validate("publish", 3); report.Valid || report.Errors[0].Code != "no_draft" {
		t.Fatal(report)
	}
}
