package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowHTTPFixtureWorker(t *testing.T) {
	var calls atomic.Int32
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/huge" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, strings.Repeat(" ", 1<<20))
			fmt.Fprint(w, "1")
			return
		}
		if r.URL.Path == "/reject" {
			w.WriteHeader(503)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/orders/A19" || string(raw) != `{"amount":9007199254740993}` || r.Header.Get("Authorization") != "Bearer "+fixtureSecret {
			w.WriteHeader(400)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", fixtureSecret)
		json.NewEncoder(w).Encode(map[string]string{"order": "A19", "echo": fixtureSecret})
	})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, db, schema := newWorkflowWorkerFixture(t)
	owner := workflowActor("tenant-a", "*")
	auth.MustFromContext(owner).AuthVersion = 1
	editor := workflowActor("tenant-a", "workflow.update")
	call := func(ctx context.Context, verb string, in any) (any, error) {
		raw, e := json.Marshal(in)
		check(e)
		return a.Actions.Invoke(ctx, "workflow."+verb, raw)
	}
	invoke := func(ctx context.Context, verb string, in any) any {
		t.Helper()
		v, e := call(ctx, verb, in)
		check(e)
		return v
	}
	reject := func(ctx context.Context, verb string, in any, want string) {
		t.Helper()
		_, e := call(ctx, verb, in)
		if e == nil || !strings.Contains(e.Error(), want) || strings.Contains(e.Error(), fixtureSecret) {
			t.Fatalf("unexpected error for %s: %v", verb, e)
		}
	}
	name := "orders"
	invoke(owner, "credential_create", map[string]string{"name": name, "origin": fixtureURL, "mode": "bearer", "value": fixtureSecret})
	other := workflowActor("tenant-b", "*")
	if got := invoke(other, "credential_list", map[string]any{}).(pagination.Result[studio.CredentialInfo]); got.Total != 0 {
		t.Fatal("cross-tenant credential visible")
	}
	info := invoke(owner, "credential_list", map[string]any{})
	publicJSON, _ := json.Marshal(info)
	if strings.Contains(string(publicJSON), "ciphertext") || strings.Contains(string(publicJSON), fixtureSecret) {
		t.Fatal("credential list exposes secret")
	}
	cfg := map[string]any{"method": "POST", "url": fixtureURL + "/orders/${$nodes/start/order}", "body_type": "json", "body": "${$nodes/start/payload}", "credential_name": name}
	example := json.RawMessage(`{"order":"A19","payload":{"amount":9007199254740993}}`)
	preview := map[string]any{"config": cfg, "parents": map[string]json.RawMessage{"start": example}}
	reject(workflowActor("tenant-a", "workflow.get"), "http_test", preview, "forbidden")
	reject(other, "http_test", preview, "不可用")
	if got := invoke(editor, "http_test", preview).(httpnode.Result); got.StatusCode != 200 || got.Body.(map[string]any)["echo"] != "[已脱敏]" {
		t.Fatal("preview output invalid")
	}
	for path, want := range map[string]string{"http://127.0.0.1": "目标为内网地址", fixtureURL + "/huge": "超过", fixtureURL + "/reject": "503"} {
		reject(editor, "http_test", map[string]any{"config": map[string]any{"method": "GET", "url": path}}, want)
	}
	node := func(id, typ string, config map[string]any) any {
		return map[string]any{"id": id, "type": typ, "position": map[string]int{"x": 1, "y": 2}, "config": config}
	}
	graph := map[string]any{"schema_version": 1, "nodes": []any{node("start", "trigger.manual", map[string]any{}), node("post", "http", cfg)}, "edges": []any{map[string]string{"source": "start", "target": "post"}}}
	invoke(owner, "create", map[string]any{"code": "order-sync", "name": "订单同步", "enabled": true, "graph_json": graph})
	invoke(owner, "publish", map[string]any{"code": "order-sync", "revision": 1})
	startWorkflowWorker(t, schema, "no")
	run := invoke(owner, "run", map[string]any{"code": "order-sync", "input": example}).(studio.WorkflowRun)
	check(a.Outbox.Dispatcher.Tick(owner))
	until := time.Now().Add(25 * time.Second)
	for time.Now().Before(until) {
		run = invoke(owner, "run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		if run.FinishedAt != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if run.Status != studio.Succeeded || !strings.Contains(string(run.OutputJSON), "A19") || calls.Load() != 2 {
		t.Fatalf("worker run status=%s error=%s calls=%d", run.Status, run.Error, calls.Load())
	}
	nodes := invoke(owner, "node_run_list", map[string]any{"run_id": run.ID}).(pagination.Result[studio.WorkflowNodeRun])
	var snapshot studio.WorkflowNodeRun
	for _, n := range nodes.Items {
		if n.NodeID == "post" {
			snapshot = n
		}
	}
	var input map[string]any
	check(json.Unmarshal(snapshot.InputJSON, &input))
	if len(input) != 1 || input["credential_name"] != name || !strings.Contains(string(snapshot.OutputJSON), "duration_ms") {
		t.Fatal("unexpected HTTP node snapshot")
	}
	var audits []audit.Record
	check(db.Find(&audits).Error)
	var success, denied bool
	for _, r := range audits {
		if r.ActionID == "workflow.http_test" && r.Permission == "workflow.update" {
			if r.Result == "success" {
				success = true
			}
			if r.Result == "failure" {
				denied = true
			}
		}
	}
	if !success || !denied {
		t.Fatal("preview audit missing")
	}
	for _, table := range []string{"workflow_versions", "workflow_credentials", "workflow_runs", "workflow_node_runs", (audit.Record{}).TableName()} {
		var leaked int64
		check(db.Raw("SELECT count(*) FROM "+table+" AS t WHERE strpos(row_to_json(t)::text, ?) > 0", fixtureSecret).Scan(&leaked).Error)
		if leaked != 0 {
			t.Fatalf("plaintext found in %s", table)
		}
	}
	invoke(owner, "credential_delete", map[string]string{"name": name})
	reject(editor, "http_test", preview, "不可用")
}
