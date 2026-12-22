package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/websearch"
	slot "github.com/yzxingtu2026/ainp/platform/modules/ai/experience/websearch"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

func checkSearchSecrets(t *testing.T, svc *settings.SettingService, ctx, other context.Context, inspection *gorm.DB) {
	t.Helper()
	if _, err := svc.Update(ctx, json.RawMessage(`{"key":"ai.web_search","revision":0,"values":{"provider":"aliyun"}}`)); err == nil {
		t.Fatal("plain update allowed")
	}
	for i, change := range []string{
		`{"key":"ai.web_search","revision":0,"values":{"read_provider":"aliyun"},"secrets":{"bocha_api_key":"bocha-fixture","aliyun_api_key":"aliyun-fixture"}}`,
		`{"key":"ai.web_search","revision":1,"values":{"provider":"aliyun"}}`,
		`{"key":"ai.web_search","revision":2,"clear_secret_fields":["aliyun_api_key"]}`,
		`{"key":"ai.web_search","revision":3,"values":{"provider":"bocha"},"clear_secret_fields":["bocha_api_key"]}`,
	} {
		value, err := svc.UpdateSecret(ctx, json.RawMessage(change))
		if err != nil {
			t.Fatal(err)
		}
		view := value.(settings.SettingDefinitionView)
		if secretConfigured(view, "bocha_api_key") != (i < 3) || secretConfigured(view, "aliyun_api_key") != (i < 2) {
			t.Fatal("incorrect secret_configured projection")
		}
		public, _ := json.Marshal(view)
		stored := loadSettingPayload(t, inspection, "tenant-a", websearch.SettingKey)
		if strings.Contains(string(public), "v1:") || strings.Contains(string(public), "-fixture") || strings.Contains(string(stored), "-fixture") || i < 3 && !strings.Contains(string(stored), "v1:") || strings.Contains(auth.MustFromContext(ctx).AuditSummary, "-fixture") {
			t.Fatal("unsafe setting persistence or projection")
		}
		eff, err := svc.Provider().GetFresh(ctx, "tenant-a", websearch.SettingKey)
		if err != nil || eff.Values["read_provider"] != "aliyun" || (eff.Values["bocha_api_key"] == "bocha-fixture") != (i < 3) || (eff.Values["aliyun_api_key"] == "aliyun-fixture") != (i < 2) || (eff.Values["provider"] == "aliyun") != (i == 1 || i == 2) {
			t.Fatal("switch, retention or clear failed")
		}
		if i == 2 {
			if _, err := websearch.New(svc.Provider()).Search(ctx, websearch.Request{Query: "测试"}); err != websearch.ErrNotConfigured {
				t.Fatal("cleared active key must fail closed")
			}
		}
	}
	eff, err := svc.Provider().GetFresh(other, "tenant-b", websearch.SettingKey)
	if err != nil || eff.Revision != 0 || len(eff.Values) != 4 || eff.Values["read_provider"] != "builtin" {
		t.Fatal("tenant isolation")
	}
}

const searchReply = `{"code":200,"data":{"webPages":{"value":[{"name":"云栖大会时间","url":"https://example.com/info","snippet":"参考摘要"}]}}}`

func TestWebSearchToolRuntimePostgres(t *testing.T) {
	p, _ := searchSettings(t)
	calls := 0
	engine := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return webResponse(r, "application/json", searchReply), nil
	}), nil)
	db, service, handle := webToolFixture(t, slot.New(engine), "builtin__web_search")
	ctx := webActor()
	pending, err := service.Execute(ctx, tooling.ToolExecuteRequest{Handle: handle, ToolCallID: "search-1", Arguments: json.RawMessage(`{"query":"云栖大会"}`)})
	if err != nil || pending.(*aitool.Result).Status != "confirmation_required" || calls != 0 {
		t.Fatalf("pre-confirmation: %v", err)
	}
	c := pending.(*aitool.Result).Data.(tooling.ToolConfirmation)
	approved, err := service.Approve(ctx, tooling.ToolConfirmationRequest{ID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	result := approved.(*aitool.Result)
	raw, _ := json.Marshal(result.Data)
	if result.Status != "completed" || !strings.Contains(string(raw), `"untrusted":true`) || !strings.Contains(string(raw), "参考摘要") || strings.Contains(string(raw), "-fixture") {
		t.Fatal("wrong search result after approval")
	}
	if _, err := service.Approve(ctx, tooling.ToolConfirmationRequest{ID: c.ID}); err == nil || calls != 1 {
		t.Fatal("paid call replayed")
	}
	var events []outbox.Event
	if err := db.Where("event_type=?", "ai.tool_invocation.finished.v1").Find(&events).Error; err != nil || len(events) != 1 {
		t.Fatalf("search event: %v", err)
	}
	event, _ := json.Marshal(events)
	for _, text := range []string{"云栖大会", "参考摘要", "-fixture", "Authorization"} {
		if strings.Contains(string(event), text) {
			t.Fatal("sensitive event payload")
		}
	}
}

// Both processes use a real encrypted tenant setting and the same offline provider.
func registerSearchWorker(t *testing.T, a *app.App) {
	t.Helper()
	service := settings.NewSettingService(a.DB, a.Settings, a.CredentialCipher)
	engine := websearch.NewWithTransport(service.Provider(), webRoundTrip(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["query"] != "云栖大会" || r.Header.Get("Authorization") != "Bearer worker-fixture" {
			return nil, websearch.ErrProvider
		}
		return webResponse(r, "application/json", searchReply), nil
	}), nil)
	if err := slot.Register(a, engine); err != nil {
		t.Fatal(err)
	}
}

func TestWebSearchWorkflowWorker(t *testing.T) {
	t.Setenv("AINP_WEB_READER_WORKER_FIXTURE", "1")
	a, db, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).AuthVersion = 1
	svc := system.NewSettingService(db, a.Settings, a.CredentialCipher)
	if _, err := svc.UpdateSecret(ctx, json.RawMessage(`{"key":"ai.web_search","revision":0,"secrets":{"bocha_api_key":"worker-fixture"}}`)); err != nil {
		t.Fatal(err)
	}
	invoke := func(verb string, body any) (any, error) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return a.Actions.Invoke(ctx, "workflow."+verb, raw)
	}
	call := func(verb string, body any) any {
		t.Helper()
		v, err := invoke(verb, body)
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	graph := `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{"input_schema":{"type":"object","properties":{"query":{"type":"string","title":"搜索词"}},"required":["query"]}},"position":{"x":0,"y":0}},{"id":"search","type":"ai.web_search","config":{"waive_confirmation":true,"mapping":{"query":"$input/query"}},"position":{"x":400,"y":0}}],"edges":[{"source":"start","target":"search"}]}`
	for code, invalid := range map[string]string{"search-denied": strings.Replace(graph, `"waive_confirmation":true`, `"waive_confirmation":false`, 1), "search-generic": strings.Replace(graph, `"type":"ai.web_search","config":{`, `"type":"action","config":{"action_id":"ai.web_search",`, 1)} {
		_, err := invoke("create", map[string]any{"code": code, "name": code, "enabled": true, "graph_json": json.RawMessage(invalid)})
		if err == nil {
			_, err = invoke("publish", map[string]any{"code": code, "revision": 1})
		}
		if err == nil {
			t.Fatalf("%s was published without paid extension authorization", code)
		}
	}
	call("create", map[string]any{"code": "web-search", "name": "联网搜索", "enabled": true, "graph_json": json.RawMessage(graph)})
	call("publish", map[string]any{"code": "web-search", "revision": 1})
	startWorkflowWorker(t, schema, "no")
	run := call("run", map[string]any{"code": "web-search", "input": map[string]any{"query": "云栖大会"}}).(studio.WorkflowRun)
	if err := a.Outbox.Dispatcher.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got := call("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		if got.FinishedAt == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if got.Status != studio.Succeeded {
			t.Fatalf("worker status: %s, %s", got.Status, got.Error)
		}
		rows := call("node_run_list", studio.RunRequest{RunID: run.ID}).(pagination.Result[studio.WorkflowNodeRun])
		for _, row := range rows.Items {
			if row.NodeID != "search" {
				continue
			}
			var result websearch.Result
			if json.Unmarshal(row.OutputJSON, &result) != nil || !result.Untrusted || len(result.Items) != 1 || result.Items[0].Snippet != "参考摘要" || strings.Contains(string(row.OutputJSON), "worker-fixture") {
				t.Fatal("invalid worker search output")
			}
			return
		}
		t.Fatal("missing search node")
	}
	t.Fatal("independent worker did not finish web search")
}
