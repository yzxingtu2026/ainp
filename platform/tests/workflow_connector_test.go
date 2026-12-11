package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/connector"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowHTTPFixtureOpenAPI(t *testing.T) {
	fixture, err := os.ReadFile("testdata/workflow/connector.yaml")
	if err != nil {
		t.Fatal(err)
	}
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/spec" {
			w.Write(fixture)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/orders/A19" || r.URL.Query().Get("locale") != "zh" || string(raw) != `{"amount":17}` || (r.Header.Get("X-Merchant") != fixtureSecret && r.URL.Query().Get("X-Merchant") != fixtureSecret && r.Header.Get("Authorization") != "Bearer "+fixtureSecret) {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"order": "A19", "echo": fixtureSecret})
	})
	ctx := context.Background()
	spec, err := httpnode.ReadDocument(ctx, fixtureURL+"/spec", httpnode.Credential{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ scheme, mode, key string }{
		{"type: apiKey, in: header, name: X-Merchant", "header", "X-Merchant"},
		{"type: apiKey, in: query, name: X-Merchant", "query", "X-Merchant"},
		{"type: http, scheme: bearer", "bearer", ""},
	} {
		raw := strings.Replace(string(spec), "type: apiKey, in: header, name: X-Merchant", tc.scheme, 1)
		caps, err := connector.ImportOpenAPI([]byte(raw))
		if err != nil || len(caps) != 2 {
			t.Fatalf("import: %v %d", err, len(caps))
		}
		cap := caps[1]
		if cap.Name != "submit" || cap.Operation.Security.Mode != tc.mode || caps[0].Operation.Security.Mode != "" || !strings.Contains(string(cap.InputSchema), "参数 code") {
			t.Fatalf("schema or authentication mapping: %+v", cap)
		}
		args, err := cap.Arguments(json.RawMessage(`{"code":"A19","locale":"zh","body":{"amount":17}}`))
		if err != nil {
			t.Fatal(err)
		}
		cred := httpnode.Credential{Mode: tc.mode, Key: tc.key, Value: fixtureSecret, Origin: fixtureURL + ":80"}
		res, err := cap.Operation.Call(ctx, fixtureURL, "orders", cred, args)
		if err != nil {
			t.Fatal(err)
		}
		if res.Body.(map[string]any)["echo"] != "[已脱敏]" {
			t.Fatal("unredacted API output")
		}
		for _, host := range []string{"127.0.0.1", "169.254.169.254", "[fc00::1]", "mixed.workflow.test", "rebound.workflow.test"} {
			base := "http://" + host
			cred.Origin, _ = httpnode.Origin(base)
			if _, err := cap.Operation.Call(ctx, base, "orders", cred, args); err != httpnode.ErrInternalAddress {
				t.Fatalf("private destination %s: %v", host, err)
			}
		}
	}
	for _, bad := range []string{"invalid", strings.Replace(string(spec), "#/components/schemas/Order", "https://example.org/order.json", 1)} {
		if _, err := connector.ImportOpenAPI([]byte(bad)); err == nil || !strings.Contains(err.Error(), "无效") {
			t.Fatalf("invalid document: %v", err)
		}
	}
}
func TestWorkflowHTTPFixtureMCPFailures(t *testing.T) {
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
			return
		}
		fmt.Fprint(w, fixtureSecret)
	})
	for _, tc := range []struct{ url, message string }{{"http://missing.workflow.test", "不可达"}, {fixtureURL + "/slow", "超时"}, {fixtureURL + "/bad", "协议错误"}, {"http://127.0.0.1", "内网地址"}, {"http://rebound.workflow.test", "内网地址"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_, err := connector.DiscoverMCP(ctx, tc.url, httpnode.Credential{})
		cancel()
		if err == nil || !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), fixtureSecret) {
			t.Errorf("%s: %v", tc.url, err)
		}
	}
}
func workflowMCPFixture(t *testing.T) (*mcp.Server, *atomic.Int32) {
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "orders", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	type input struct {
		Code string `json:"code"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "lookup", Description: "查询订单 " + fixtureSecret}, func(ctx context.Context, req *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Code + " " + fixtureSecret}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{DisableLocalhostProtection: true})
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureSecret {
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	})
	return server, &calls
}
func TestWorkflowHTTPFixtureMCP(t *testing.T) {
	_, calls := workflowMCPFixture(t)
	cred := httpnode.Credential{Mode: "bearer", Origin: fixtureURL + ":80", Value: fixtureSecret}
	caps, err := connector.DiscoverMCP(context.Background(), fixtureURL, cred)
	if err != nil || len(caps) != 1 || strings.Contains(caps[0].Description, fixtureSecret) {
		t.Fatalf("MCP discovery: %v", err)
	}
	result, err := connector.CallMCP(context.Background(), fixtureURL, cred, caps[0].Name, map[string]any{"code": "A19"})
	if err != nil || calls.Load() != 1 || !strings.Contains(string(result), "A19") || strings.Contains(string(result), fixtureSecret) {
		t.Fatalf("MCP call: %v", err)
	}
}
func TestWorkflowHTTPFixtureConnectorWorker(t *testing.T) {
	server, calls := workflowMCPFixture(t)
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).AuthVersion = 1
	other := workflowActor("tenant-b", "*")
	invoke := func(ctx context.Context, id string, in any) (any, error) {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return a.Actions.Invoke(ctx, "workflow."+id, b)
	}
	must := func(id string, in any) any {
		t.Helper()
		v, err := invoke(ctx, id, in)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	must("credential_create", map[string]string{"name": "merchant", "origin": fixtureURL, "mode": "bearer", "value": fixtureSecret})
	config := map[string]any{"code": "orders", "name": "订单", "kind": "mcp", "endpoint": fixtureURL, "credential_name": "merchant", "enabled": true}
	must("connector_save", config)
	preview := must("capability_preview", map[string]string{"code": "orders"}).(studio.CapabilityPreview)
	if len(preview.Capabilities) != 1 || preview.SnapshotVersion != 1 {
		t.Fatal("missing preview")
	}
	cap := preview.Capabilities[0]
	binding := map[string]any{"connector_code": "orders", "capability": cap.Name, "fingerprint": cap.Fingerprint, "arguments": map[string]string{"code": "A19"}}
	node := func(id, kind string, cfg map[string]any) any {
		return map[string]any{"id": id, "type": kind, "position": map[string]int{"x": 1, "y": 2}, "config": cfg}
	}
	graph := map[string]any{"schema_version": 1, "nodes": []any{node("start", "trigger.manual", map[string]any{}), node("lookup", "connector.call", binding)}, "edges": []any{map[string]string{"source": "start", "target": "lookup"}}}
	wf := map[string]any{"code": "lookup", "name": "查询", "enabled": true, "graph_json": graph}
	must("create", wf)
	rev := map[string]any{"code": "lookup", "revision": 1}
	if _, err := invoke(ctx, "publish", rev); err == nil || !strings.Contains(err.Error(), "免确认") {
		t.Fatalf("confirmation: %v", err)
	}
	binding["waive_confirmation"] = true
	must("update", map[string]any{"code": "lookup", "revision": 1, "graph_json": graph})
	rev["revision"] = 2
	must("publish", rev)
	if v, err := invoke(other, "connector_list", map[string]any{}); err != nil || v.(pagination.Result[studio.ConnectorInfo]).Total != 0 {
		t.Fatal("connector visible across tenants")
	}
	if _, err := invoke(other, "capability_preview", map[string]string{"code": "orders"}); err == nil {
		t.Fatal("cross tenant preview")
	}
	if _, err := invoke(other, "create", wf); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(other, "publish", map[string]any{"code": "lookup", "revision": 1}); err == nil || !strings.Contains(err.Error(), "失效") {
		t.Fatalf("cross tenant publish: %v", err)
	}
	startWorkflowWorker(t, schema, "no")
	run := must("run", map[string]string{"code": "lookup"}).(studio.WorkflowRun)
	if err := a.Outbox.Dispatcher.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(25 * time.Second)
	for run.FinishedAt == nil && time.Now().Before(until) {
		time.Sleep(100 * time.Millisecond)
		run = must("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
	}
	if run.Status != studio.Succeeded || calls.Load() != 1 || !strings.Contains(string(run.OutputJSON), "A19") {
		t.Fatalf("worker: %s %s", run.Status, run.Error)
	}
	server.RemoveTools("lookup")
	must("connector_refresh", map[string]any{"code": "orders", "revision": 1})
	if _, err := invoke(ctx, "run", map[string]string{"code": "lookup"}); err == nil || !strings.Contains(err.Error(), "失效") {
		t.Fatalf("stale binding: %v", err)
	}
	for _, table := range []string{"workflow_connectors", "workflow_versions", "workflow_node_runs", "workflow_runs", (audit.Record{}).TableName()} {
		var count int64
		if err := db.Raw("SELECT count(*) FROM "+table+" AS t WHERE strpos(row_to_json(t)::text, ?) > 0", fixtureSecret).Scan(&count).Error; err != nil || count != 0 {
			t.Fatalf("%s retained secret: %v", table, err)
		}
	}
}
