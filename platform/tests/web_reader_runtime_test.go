package tests

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	ai "github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/webreading"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

func webToolFixture(t *testing.T, slot aitool.RuntimeSlot, modelName string) (*gorm.DB, *ai.ToolService, string) {
	t.Helper()
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&ai.ToolScope{}, &ai.ToolInvocation{}, &ai.ToolConfirmation{}); err != nil {
		t.Fatal(err)
	}
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	rt, err := outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.RegisterDefinition(outbox.Definition{EventType: "ai.tool_invocation.finished.v1", SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	registry := aitool.NewRegistry()
	if err := registry.RegisterSlot(slot); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	service := ai.NewToolService(db, registry, signer, rt.Writer)
	ctx := webActor()
	ac := auth.MustFromContext(ctx)
	store := tenant.GuardedDB(db).WithContext(ctx)
	runID := "web-run"
	run := ai.AgentRun{ID: runID, TenantID: ac.TenantID, UserID: ac.PrincipalID, ConversationID: "web-conversation", AgentVersionID: "web-version", Status: "running", ToolPermissionMode: aitool.PermissionAsk, BudgetJSON: json.RawMessage(`{}`)}
	if err := store.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	allowed, _ := json.Marshal([]string{slot.Definition().ID})
	scope := ai.ToolScope{ID: "web-scope", TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: ac.ClientSurface, Audience: ac.Audience, Realm: string(ac.Realm), SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, AgentRunID: &runID, AllowedToolsJSON: allowed, ExpiresAt: time.Now().Add(time.Hour)}
	if err := store.Create(&scope).Error; err != nil {
		t.Fatal(err)
	}
	_, tools, err := service.ProjectModelTools(ctx, scope.ID)
	if err != nil || len(tools) != 1 || tools[0].Name != modelName {
		t.Fatalf("runtime projection: %+v %v", tools, err)
	}
	loaded, err := service.Load(ctx, ai.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{slot.Definition().ID}})
	if err != nil {
		t.Fatal(err)
	}
	handle := loaded.(ai.ToolLoadResponse).Tools[0].Handle
	return db, service, handle
}

func TestWebReaderToolRuntimePostgres(t *testing.T) {
	reader := webFixture(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("credentials forwarded")
		}
		resp := webResponse(req, "text/html; charset=utf-8", articleHTML())
		resp.Header.Set("Set-Cookie", "session=private-cookie-sentinel")
		return resp, nil
	})
	db, service, handle := webToolFixture(t, webreading.New(reader), "builtin__web_read")
	ctx := webActor()
	ac := auth.MustFromContext(ctx)
	store := tenant.GuardedDB(db).WithContext(ctx)
	for i := 0; i < 5; i++ {
		value, err := service.Execute(ctx, ai.ToolExecuteRequest{Handle: handle, ToolCallID: time.Now().Format("150405.000000000"), Arguments: json.RawMessage(`{"url":"` + webTestURL + `"}`)})
		if err != nil {
			t.Fatal(err)
		}
		result := value.(*aitool.Result)
		if i < 4 {
			raw, _ := json.Marshal(result.Data)
			if result.Status != "completed" || !strings.Contains(string(raw), `"untrusted":true`) || !strings.Contains(string(raw), "中文语义") {
				t.Fatalf("runtime result: %s", raw)
			}
		} else if result.Status != "failed" || result.ErrorCategory != "web_reading_budget_exhausted" {
			t.Fatalf("budget not enforced: %+v", result)
		}
	}
	var invocations []ai.ToolInvocation
	if err := store.Order("created_at").Find(&invocations).Error; err != nil || len(invocations) != 5 {
		t.Fatalf("invocation facts: %d %v", len(invocations), err)
	}
	var events []outbox.Event
	if err := db.Where("event_type=?", "ai.tool_invocation.finished.v1").Find(&events).Error; err != nil || len(events) != 5 {
		t.Fatalf("outbox: %d %v", len(events), err)
	}
	for _, inv := range invocations {
		raw, _ := json.Marshal(inv)
		if strings.Contains(string(raw), "private-cookie-sentinel") || strings.Contains(string(raw), "Authorization") {
			t.Fatal("header leaked into invocation")
		}
	}
	for _, event := range events {
		raw, _ := json.Marshal(event)
		for _, forbidden := range []string{"private-cookie-sentinel", "Authorization", "中文语义", webTestURL} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("outbox contains private/full payload: %s", forbidden)
			}
		}
	}
	other := *ac
	other.TenantID = "t2"
	if _, err := service.Execute(auth.WithContext(context.Background(), &other), ai.ToolExecuteRequest{Handle: handle, ToolCallID: "cross-tenant", Arguments: json.RawMessage(`{"url":"` + webTestURL + `"}`)}); err == nil {
		t.Fatal("cross tenant handle accepted")
	}
}

// Called by the existing API/Worker fixture so the exact same module registration
// is present in the child process; the test Transport is intentionally offline.
func registerWebReaderWorkflowFixture(t *testing.T, a *app.App) {
	if os.Getenv("AINP_WEB_READER_WORKER_FIXTURE") != "1" {
		return
	}
	if err := a.RegisterCapability(capability.Capability{ID: "ai", Module: "ai"}); err != nil {
		t.Fatal(err)
	}
	r := webFixture(func(req *http.Request) (*http.Response, error) {
		if os.Getenv("AINP_WEB_READER_WORKER_SPA") == "1" {
			return spaResponse(req), nil
		}
		return webResponse(req, "text/html; charset=utf-8", articleHTML()), nil
	})
	registerSearchWorker(t, a)
	provider := settings.NewSettingService(a.DB, a.Settings, a.CredentialCipher).Provider()
	remote := webreader.NewAliyunReader(webRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/readpage/scrape" || req.Header.Get("X-API-Key") != "worker-fixture" {
			return nil, io.ErrUnexpectedEOF
		}
		return webResponse(req, "application/json", readPageReply), nil
	}))
	if err := webreading.Register(a, webreader.NewRouterWithAliyun(provider, r, remote)); err != nil {
		t.Fatal(err)
	}
}

func TestWebReaderWorkflowWorker(t *testing.T) {
	t.Setenv("AINP_WEB_READER_WORKER_SPA", "0")
	testWebReaderWorkflowWorker(t, "中文语义", false)
}

func TestWebReaderBrowserWorkflowWorker(t *testing.T) {
	requireWebBrowser(t)
	t.Setenv("AINP_WEB_READER_WORKER_SPA", "1")
	testWebReaderWorkflowWorker(t, "动态单元格", false)
}

func TestWebReaderAliyunWorkflowWorker(t *testing.T) {
	t.Setenv("AINP_WEB_READER_WORKER_SPA", "0")
	testWebReaderWorkflowWorker(t, "阿里云正文", true)
}

func testWebReaderWorkflowWorker(t *testing.T, expected string, paid bool) {
	t.Helper()
	t.Setenv("AINP_WEB_READER_WORKER_FIXTURE", "1")
	a, _, schema := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	auth.MustFromContext(ctx).AuthVersion = 1
	call := func(verb string, body any) any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		v, err := a.Actions.Invoke(ctx, "workflow."+verb, raw)
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	graph := json.RawMessage(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{"input_schema":{"type":"object","properties":{"url":{"type":"string","title":"网页地址"}},"required":["url"]}},"position":{"x":0,"y":0}},{"id":"read","type":"ai.web_read","config":{"arguments":{"mode":"full"},"mapping":{"url":"$input/url"}},"position":{"x":400,"y":0}}],"edges":[{"source":"start","target":"read"}]}`)
	if paid {
		svc := settings.NewSettingService(a.DB, a.Settings, a.CredentialCipher)
		if _, err := svc.UpdateSecret(ctx, json.RawMessage(`{"key":"ai.web_search","revision":0,"values":{"read_provider":"aliyun"},"secrets":{"aliyun_api_key":"worker-fixture"}}`)); err != nil {
			t.Fatal(err)
		}
		call("create", map[string]any{"code": "read-denied", "name": "未授权读取", "enabled": true, "graph_json": graph})
		if _, err := a.Actions.Invoke(ctx, "workflow.publish", json.RawMessage(`{"code":"read-denied","revision":1}`)); err == nil {
			t.Fatal("paid reader published without authorization")
		}
		graph = json.RawMessage(strings.Replace(string(graph), `"arguments":`, `"waive_confirmation":true,"arguments":`, 1))
	}
	call("create", map[string]any{"code": "web-read", "name": "网页阅读", "enabled": true, "graph_json": graph})
	call("publish", map[string]any{"code": "web-read", "revision": 1})
	startWorkflowWorker(t, schema, "no")
	run := call("run", map[string]any{"code": "web-read", "input": map[string]any{"url": webTestURL}}).(studio.WorkflowRun)
	if err := a.Outbox.Dispatcher.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got := call("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		if got.FinishedAt != nil {
			if got.Status != studio.Succeeded {
				t.Fatalf("worker run: %+v", got)
			}
			rows := call("node_run_list", studio.RunRequest{RunID: run.ID}).(pagination.Result[studio.WorkflowNodeRun])
			for _, row := range rows.Items {
				if row.NodeID == "read" {
					var page webreader.Result
					if json.Unmarshal(row.OutputJSON, &page) != nil || !page.Untrusted || page.Mode != "full" || !strings.Contains(page.Markdown, expected) {
						t.Fatal("unexpected worker output")
					}
					if paid && (page.Fallback || strings.Contains(string(row.OutputJSON), "worker-fixture")) {
						t.Fatal("paid provider missing or secret leaked")
					}
					if os.Getenv("AINP_WEB_READER_WORKER_SPA") == "1" && (!page.Fallback || !page.Truncated || !strings.Contains(page.Warning, "JavaScript rendered")) {
						t.Fatal("worker did not use bounded rendering fallback")
					}
					return
				}
			}
			t.Fatal("missing read node result")
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("independent worker did not finish web reading")
}

// A pre-existing handle must re-project the current tenant policy at execution.
func TestWebReaderProviderSwitchPostgres(t *testing.T) {
	p, v := searchSettings(t)
	calls := 0
	builtin := webFixture(func(r *http.Request) (*http.Response, error) {
		return webResponse(r, "text/html; charset=utf-8", articleHTML()), nil
	})
	remote := webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return webResponse(r, "application/json", readPageReply), nil
	}))
	db, svc, handle := webToolFixture(t, webreading.New(webreader.NewRouterWithAliyun(p, builtin, remote)), "builtin__web_read")
	ctx := webActor()
	execute := func(id string) *aitool.Result {
		t.Helper()
		out, err := svc.Execute(ctx, tooling.ToolExecuteRequest{Handle: handle, ToolCallID: id, Arguments: json.RawMessage(`{"url":"` + webTestURL + `"}`)})
		if err != nil {
			t.Fatal(err)
		}
		return out.(*aitool.Result)
	}
	if execute("local").Status != "completed" || calls != 0 {
		t.Fatal("local read charged")
	}
	v["read_provider"] = "aliyun"
	pending := execute("external")
	if pending.Status != "confirmation_required" || calls != 0 {
		t.Fatal("missing confirmation")
	}
	confirmation := pending.Data.(tooling.ToolConfirmation)
	got, err := svc.Approve(ctx, tooling.ToolConfirmationRequest{ID: confirmation.ID})
	if err != nil || got.(*aitool.Result).Status != "completed" || calls != 1 {
		t.Fatal("approved call failed", err)
	}
	v["read_provider"] = "builtin"
	if execute("local-again").Status != "completed" || calls != 1 {
		t.Fatal("stale paid projection")
	}
	var events []outbox.Event
	if err := db.Where("event_type=?", "ai.tool_invocation.finished.v1").Find(&events).Error; err != nil || len(events) != 3 {
		t.Fatal("missing events", err)
	}
	raw, _ := json.Marshal(events)
	for _, forbidden := range []string{"阿里云正文", "aliyun-fixture", "X-API-Key", webTestURL} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("unsafe web reading event")
		}
	}
}
