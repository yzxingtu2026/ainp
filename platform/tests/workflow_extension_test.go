package tests

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/examples/workflowdemo"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowExtensionRegistration(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	typ := wf.NodeType{ID: "demo.transform", Title: "变换", ConfigSchema: schema, OutputSchema: schema}
	executor := wf.Extension{Execute: func(context.Context, wf.Node, json.RawMessage, wf.InvokeAction) (json.RawMessage, error) {
		return nil, nil
	}}
	r := wf.NewRuntimeRegistry()
	if r.Register(typ) == nil {
		t.Fatal("runtime admitted schema without executable")
	}
	for _, tc := range []struct {
		owner, id string
		cfg, out  json.RawMessage
		e         wf.Extension
	}{
		{"other", typ.ID, schema, schema, executor}, {"demo", "demo.", schema, schema, executor}, {"trigger", "trigger.other", schema, schema, executor},
		{"demo", typ.ID, json.RawMessage(`{"type":"array"}`), schema, executor}, {"demo", typ.ID, schema, json.RawMessage(`{"type":"object","required":true}`), executor}, {"demo", typ.ID, schema, schema, wf.Extension{}},
	} {
		n := typ
		n.ID = tc.id
		n.ConfigSchema = tc.cfg
		n.OutputSchema = tc.out
		if r.RegisterExtension(tc.owner, n, tc.e) == nil {
			t.Fatalf("accepted invalid extension %s", tc.id)
		}
	}
	if len(r.List()) != 0 {
		t.Fatal("partial registration")
	}
	if err := r.RegisterExtension("demo", typ, executor); err != nil {
		t.Fatal(err)
	}
	if r.RegisterExtension("demo", typ, executor) == nil {
		t.Fatal("duplicate accepted")
	}
	if r.ValidateOutput(typ.ID, json.RawMessage(`[]`)) == nil {
		t.Fatal("invalid executor output accepted")
	}
}

func TestWorkflowExampleCatalog(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	catalog := func() studio.Catalog {
		v, err := a.Actions.Invoke(workflowActor("a", "*"), "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.(studio.Catalog)
	}
	hasNode := func(c studio.Catalog) bool {
		for _, n := range c.NodeTypes {
			if n.ID == "demo.echo_transform" && n.Category == "demo" {
				return true
			}
		}
		return false
	}
	echo := func(c studio.Catalog) studio.ActionNode {
		for _, a := range c.Actions {
			if a.ActionID == "demo.echo_text" {
				return a
			}
		}
		return studio.ActionNode{}
	}
	before := catalog()
	if hasNode(before) || echo(before).ActionID != "" {
		t.Fatal("unassembled example leaked")
	}
	if err := (workflowdemo.Module{}).Register(a); err != nil {
		t.Fatal(err)
	}
	after := catalog()
	item := echo(after)
	if !hasNode(after) || item.Capability != "demo" || !strings.Contains(string(item.InputSchema), "输入文本") || !strings.Contains(string(item.OutputSchema), "回显内容") {
		t.Fatalf("example catalog: %+v", after)
	}
}

func TestWorkflowExampleWorker(t *testing.T) {
	a, db, schema := newWorkflowWorkerFixture(t)
	actor := workflowActor("tenant-a", "*")
	auth.MustFromContext(actor).AuthVersion = 1
	call := func(verb string, body any) (any, error) {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return a.Actions.Invoke(actor, "workflow."+verb, raw)
	}
	invoke := func(verb string, body any) any {
		t.Helper()
		v, err := call(verb, body)
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	graph, err := os.ReadFile("../examples/workflowdemo/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	create := func(code string, graph json.RawMessage) {
		invoke("create", map[string]any{"code": code, "name": code, "enabled": true, "graph_json": graph})
	}
	create("sample", graph)
	rev := map[string]any{"code": "sample", "revision": 1}
	invoke("publish", rev)
	startWorkflowWorker(t, schema, "no")
	run := func(code string, input map[string]string) studio.WorkflowRun {
		t.Helper()
		r := invoke("run", map[string]any{"code": code, "input": input}).(studio.WorkflowRun)
		if err := a.Outbox.Dispatcher.Tick(actor); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(25 * time.Second)
		for time.Now().Before(until) {
			r = invoke("run_get", studio.RunRequest{RunID: r.ID}).(studio.WorkflowRun)
			if r.FinishedAt != nil {
				return r
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("workflow timed out")
		return r
	}
	r := run("sample", map[string]string{"text": " hello "})
	if r.Status != studio.Succeeded {
		t.Fatal(r.Error)
	}
	rows := invoke("node_run_list", studio.RunRequest{RunID: r.ID}).(pagination.Result[studio.WorkflowNodeRun])
	messages := map[string]string{}
	for _, n := range rows.Items {
		var result struct{ Message string }
		if err := json.Unmarshal(n.OutputJSON, &result); err != nil {
			t.Fatal(err)
		}
		messages[n.NodeID] = result.Message
	}
	if messages["echo"] != " hello " || messages["transform"] != "收到：hello" {
		t.Fatal(messages)
	}
	var audits int64
	if err := db.Model(&audit.Record{}).Where("trace_id=? AND tenant_id=? AND action_id=? AND actor_id=? AND client=? AND result=?", r.ID, "tenant-a", "demo.echo_text", "tester", "workflow", "success").Count(&audits).Error; err != nil || audits != 2 {
		t.Fatalf("actor chain: %d %v", audits, err)
	}

	policyGraph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"s","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},{"id":"p","type":"fixture.step","config":{"timeout_seconds":1,"retries":1,"mapping":{"value":"$input/value"}},"position":{"x":1,"y":0}}],"edges":[{"source":"s","target":"p"}]}`)
	create("policies", policyGraph)
	policyRev := map[string]any{"code": "policies", "revision": 1}
	ac := auth.MustFromContext(actor)
	ac.Permissions = []string{"workflow.publish"}
	if _, err := call("publish", policyRev); err == nil || !strings.Contains(err.Error(), "demo.step") {
		t.Fatal("custom publish permission", err)
	}
	ac.Permissions = []string{"*"}
	invoke("publish", policyRev)
	for _, tc := range []struct{ value, status, reason string }{{"retry", studio.Succeeded, ""}, {"timeout", studio.Failed, "超时"}, {"fail", studio.Failed, "失败"}} {
		got := run("policies", map[string]string{"value": tc.value})
		if got.Status != tc.status || !strings.Contains(got.Error, tc.reason) {
			t.Fatalf("%s: %+v", tc.value, got)
		}
	}
	ac.PrincipalID = "restricted"
	got := run("policies", map[string]string{"value": "ok"})
	if got.Status != studio.Failed || !strings.Contains(got.Error, "无权") {
		t.Fatalf("runtime permission: %+v", got)
	}
	var denied int64
	if err := db.Model(&audit.Record{}).Where("tenant_id=? AND action_id=? AND actor_id=? AND result=?", "tenant-a", "demo.step", "restricted", "failure").Count(&denied).Error; err != nil || denied != 1 {
		t.Fatalf("denied audit: %d %v", denied, err)
	}
}
