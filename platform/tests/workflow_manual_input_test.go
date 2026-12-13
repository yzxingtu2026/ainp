package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

const manualGraph = `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{"input_schema":{"type":"object","properties":{"name":{"type":"string","title":"姓名"},"count":{"type":"integer","title":"数量","default":9007199254740993}},"required":["name"]}},"position":{"x":0,"y":0}},{"id":"end","type":"end","config":{"mapping":{"name":"$input/name"}},"position":{"x":1,"y":0}}],"edges":[{"source":"start","target":"end"}]}`

func TestWorkflowManualInputContract(t *testing.T) {
	reg := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(reg); err != nil {
		t.Fatal(err)
	}
	graph, err := workflow.LoadGraph([]byte(manualGraph), reg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = workflowgraph.Compile(context.Background(), graph, reg, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{`"string"`, `"null"`}, {`"title":"姓名"`, `"description":"姓名"`}, {`"name":{`, `"name":{},"name":{`},
		{`"name":{`, `"a/b":{`}, {`"required":["name"]`, `"required":["name","name"]`},
		{`"default":9007199254740993`, `"default":false`}, {`"title":"姓名"`, `"title":"姓名","items":{}`},
	} {
		if _, err := workflow.LoadGraph([]byte(strings.Replace(manualGraph, tc[0], tc[1], 1)), reg); err == nil {
			t.Fatalf("accepted %s", tc[1])
		}
	}
	for _, path := range []string{"$input/missing", "$nodes/start/missing", "$input/name/child"} {
		graph.Nodes[1].Config["mapping"] = map[string]any{"name": path}
		if _, err = workflowgraph.Compile(context.Background(), graph, reg, nil, nil); err == nil {
			t.Fatal("accepted " + path)
		}
	}
	for _, input := range []string{`{}`, `{"name":false}`, `{"name":null}`, `{"name":"陈","count":1.1}`} {
		_, err := graph.PrepareInput(json.RawMessage(input))
		if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeValidation || len(e.Fields) != 1 || !strings.HasPrefix(e.Fields[0].Field, "input.") || e.Fields[0].MessageKey == "" {
			t.Fatalf("%s: %v", input, err)
		}
	}
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	_, failure := graph.PrepareInput(json.RawMessage(`{}`))
	recorder := httptest.NewRecorder()
	httpCtx, _ := gin.CreateTestContext(recorder)
	httpCtx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/workflows/run", nil)
	httpCtx.Request = httpCtx.Request.WithContext(auth.WithContext(httpCtx.Request.Context(), &auth.Context{Language: i18n.LangZhCN}))
	response.Fail(httpCtx, failure)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "input.name") || !strings.Contains(recorder.Body.String(), "此字段为必填项") {
		t.Fatalf("unexpected validation response: %d %s", recorder.Code, recorder.Body.String())
	}
	got, err := graph.PrepareInput(json.RawMessage(`{"name":"陈","more":false}`))
	if err != nil || string(got) != `{"count":9007199254740993,"more":false,"name":"陈"}` {
		t.Fatalf("%s: %v", got, err)
	}
	delete(graph.Nodes[0].Config, "input_schema")
	free := json.RawMessage(`{"value":[null,3]}`)
	got, err = graph.PrepareInput(free)
	if err != nil || string(got) != string(free) {
		t.Fatalf("%s: %v", got, err)
	}
}

func TestWorkflowManualInputRunVersions(t *testing.T) {
	a, _, _ := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	actor := auth.MustFromContext(ctx)
	actor.PrincipalID = "creator"
	actor.AuthVersion = 1
	invoke := func(verb, body string) any {
		t.Helper()
		v, err := a.Actions.Invoke(ctx, "workflow."+verb, json.RawMessage(body))
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	invoke("create", fmt.Sprintf(`{"code":"typed","name":"字段","enabled":true,"graph_json":%s}`, manualGraph))
	if d := invoke("get", `{"code":"typed"}`).(studio.Detail); d.InputSchema != nil {
		t.Fatal("unpublished schema projected")
	}
	invoke("publish", `{"code":"typed","revision":1}`)
	draft := strings.ReplaceAll(manualGraph, "name", "draftField")
	invoke("update", fmt.Sprintf(`{"code":"typed","revision":2,"graph_json":%s}`, draft))
	if d := invoke("get", `{"code":"typed"}`).(studio.Detail); d.InputSchema.Properties["name"].Title != "姓名" {
		t.Fatal("wrong detail schema")
	}
	if list := invoke("list", `{}`).(pagination.Result[studio.Workflow]); list.Items[0].InputSchema.Properties["name"].Title != "姓名" {
		t.Fatal("wrong list schema")
	}
	for _, tc := range []struct{ source, verb, body, field string }{
		{"manual", "run", `{"code":"typed"}`, "name"},
		{"assistant", "run", `{"code":"typed","input":{"name":false}}`, "name"},
		{"workflow", "run", `{"code":"typed"}`, "name"},
		{"draft", "draft_run", `{"code":"typed","revision":3}`, "draftField"},
		{"debug", "node_debug", `{"code":"typed","revision":3,"node_id":"end"}`, "draftField"},
	} {
		actor.WorkflowRunID, actor.AgentRunID = "", ""
		switch tc.source {
		case "assistant":
			actor.AgentRunID = "agent"
		case "workflow":
			actor.WorkflowRunID = "workflow"
		}
		_, err := a.Actions.Invoke(ctx, "workflow."+tc.verb, json.RawMessage(tc.body))
		if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeValidation || len(e.Fields) != 1 || e.Fields[0].Field != "input."+tc.field {
			t.Fatalf("%s: %v", tc.source, err)
		}
	}
	// An action event can also be bound to a workflow with a manual trigger.
	invoke("trigger_create", `{"code":"typed","revision":3,"kind":"action_event","enabled":true,"config":{"action_id":"demo.doc_create","mapping":{"name":"$input/input/title"}}}`)
	handler, ok := a.Outbox.Handlers.Get("workflow.match_action_event")
	if !ok {
		t.Fatal("missing event handler")
	}
	event := outbox.Envelope{ID: uuid.NewString(), Realm: auth.RealmTenant, TenantID: "tenant-a", EventType: "action.completed", AggregateID: "demo.doc_create", OccurredAt: time.Now().UTC().Add(time.Second), Payload: json.RawMessage(`{"input":{"title":false}}`)}
	if e, ok := errs.AsAppError(handler.Handle(ctx, event)); !ok || len(e.Fields) != 1 || e.Fields[0].Field != "input.name" {
		t.Fatalf("event accepted invalid input: %v", e)
	}
	if runs := invoke("run_list", `{"code":"typed"}`).(pagination.Result[studio.WorkflowRun]); runs.Total != 0 {
		t.Fatal("invalid input enqueued")
	}
	run := invoke("run", `{"code":"typed","input":{"name":"陈"}}`).(studio.WorkflowRun)
	if !strings.Contains(string(run.InputJSON), `"count":9007199254740993`) {
		t.Fatalf("missing default: %s", run.InputJSON)
	}
}
