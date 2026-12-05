package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/permission"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

type fakeEinoActionGateway struct {
	result   *aitool.Result
	called   int
	toolID   string
	args     string
	ready    bool
	resolved *aitool.Result
}

type fakeEinoMetaGateway struct {
	searchInput aitool.MetaSearchInput
	loadInput   aitool.MetaLoadInput
}

func (f *fakeEinoMetaGateway) Search(_ context.Context, input aitool.MetaSearchInput) (any, error) {
	f.searchInput = input
	return map[string]any{"scope_id": "scope-1", "items": []string{"action:demo.hello"}}, nil
}
func (f *fakeEinoMetaGateway) Load(_ context.Context, input aitool.MetaLoadInput) (any, error) {
	f.loadInput = input
	return map[string]any{"scope_id": "scope-1", "newly_loaded_tool_ids": input.ToolIDs}, nil
}

func TestEinoMetaToolsKeepSearchAndLoadContracts(t *testing.T) {
	gw := &fakeEinoMetaGateway{}
	search := &einoadapter.MetaTool{ID: "meta:tool.search", ModelName: "meta__tool_search", Gateway: gw,
		InputSchema: action.SchemaFor[aitool.MetaSearchInput]()}
	info, err := search.Info(context.Background())
	if err != nil || info.Name != "meta__tool_search" {
		t.Fatalf("search tool Info: %#v %v", info, err)
	}
	result, err := search.InvokableRun(context.Background(), `{"query":"采购订单","limit":2}`)
	if err != nil || !strings.Contains(result, `"action:demo.hello"`) || gw.searchInput.Query != "采购订单" || gw.searchInput.Limit != 2 {
		t.Fatalf("search bridge: %q %v %#v", result, err, gw.searchInput)
	}
	if _, err := search.InvokableRun(context.Background(), `{"query":" "}`); err == nil {
		t.Fatal("empty query reached the gateway")
	}
	load := &einoadapter.MetaTool{ID: "meta:tool.load", ModelName: "meta__tool_load", Gateway: gw,
		InputSchema: action.SchemaFor[aitool.MetaLoadInput]()}
	result, err = load.InvokableRun(context.Background(), `{"tool_ids":["action:demo.hello"]}`)
	if err != nil || !strings.Contains(result, `"action:demo.hello"`) || len(gw.loadInput.ToolIDs) != 1 {
		t.Fatalf("load bridge: %q %v %#v", result, err, gw.loadInput)
	}
	if _, err := load.InvokableRun(context.Background(), `{"tool_ids":[]}`); err == nil {
		t.Fatal("empty load reached the gateway")
	}
}

func (f *fakeEinoActionGateway) Invoke(_ context.Context, toolID, _ string, args json.RawMessage) (*aitool.Result, error) {
	f.called++
	f.toolID, f.args = toolID, string(args)
	return f.result, nil
}

func (f *fakeEinoActionGateway) ResolveConfirmation(_ context.Context, _ string) (*aitool.Result, bool, error) {
	return f.resolved, f.ready, nil
}

type fakeEinoCheckpoint struct{ values map[string][]byte }

func (f *fakeEinoCheckpoint) Get(_ context.Context, id string) ([]byte, bool, error) {
	b, ok := f.values[id]
	return b, ok, nil
}
func (f *fakeEinoCheckpoint) Set(_ context.Context, id string, b []byte) error {
	f.values[id] = append([]byte(nil), b...)
	return nil
}

func testEinoActionTool(g einoadapter.ActionToolGateway) *einoadapter.ActionTool {
	return &einoadapter.ActionTool{
		Definition: aitool.Definition{ID: "action:demo.hello", Source: aitool.SourceAction, Status: "enabled", DescriptionForLLM: "Read a greeting", InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)},
		ModelName:  "demo_hello", Gateway: g,
	}
}

func TestEinoActionToolProjectsSchemaAndReadResult(t *testing.T) {
	gw := &fakeEinoActionGateway{result: &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Summary: "greeting returned", Data: map[string]any{"message": "hello"}}}
	actionTool := testEinoActionTool(gw)
	info, err := actionTool.Info(context.Background())
	if err != nil || info.Name != "demo_hello" {
		t.Fatalf("Info = %v, %v", info, err)
	}
	inputSchema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || inputSchema.Type != "object" || len(inputSchema.Required) != 1 || inputSchema.Required[0] != "name" {
		t.Fatalf("Action schema was not projected: %#v, %v", inputSchema, err)
	}
	output, err := actionTool.InvokableRun(context.Background(), `{"name":"PoC"}`)
	if err != nil || !strings.Contains(output, `"message":"hello"`) || gw.called != 1 || gw.toolID != "action:demo.hello" || gw.args != `{"name":"PoC"}` {
		t.Fatalf("read-only Action invocation: output=%q err=%v calls=%d", output, err, gw.called)
	}
	if _, err := actionTool.InvokableRun(context.Background(), `[]`); err == nil || gw.called != 1 {
		t.Fatal("invalid arguments reached the gateway")
	}
}

func TestEinoActionToolInterruptsForGovernedConfirmation(t *testing.T) {
	gw := &fakeEinoActionGateway{result: &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusConfirmationRequired, Data: einoadapter.ActionConfirmation{ID: "confirmation-1", ExpiresAt: time.Now().Add(10 * time.Minute)}}}
	store := &fakeEinoCheckpoint{values: map[string][]byte{}}
	trace, err := einoadapter.RunPoC(context.Background(), einoadapter.NewScriptedPoCModel(), testEinoActionTool(gw), store, "issue9", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello"}}, false)
	if err != nil || !trace.Interrupted || gw.called != 1 || len(store.values["issue9"]) == 0 {
		t.Fatalf("Eino confirmation interrupt: trace=%+v err=%v calls=%d checkpoint=%d", trace, err, gw.called, len(store.values["issue9"]))
	}
	gw.ready = true
	gw.resolved = &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Summary: "approved Action completed"}
	resumed, err := einoadapter.ResumePoC(context.Background(), einoadapter.NewScriptedPoCModel(), testEinoActionTool(gw), store, "issue9")
	if err != nil || resumed.Interrupted || resumed.ToolEvents == 0 || resumed.AssistantEvents == 0 || gw.called != 1 {
		t.Fatalf("Eino confirmation resume: trace=%+v err=%v calls=%d", resumed, err, gw.called)
	}
}

func TestEinoActionToolExpiredConfirmationPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("ainp_eino_expiry_%d", time.Now().UnixNano())
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE tenants(id varchar(64) PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants(id) VALUES ('t1')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}

	var executions int
	actions := action.NewRegistry(permission.NewChecker(), nil)
	type input struct {
		Name string `json:"name" validate:"required"`
	}
	if err := actions.Register(action.Action{ID: "demo.hello", Handler: func(context.Context, json.RawMessage) (any, error) {
		executions++
		return map[string]any{"message": "unexpected"}, nil
	}, Meta: action.Metadata{Capability: "demo", Access: action.AccessAuthenticated, Name: "测试操作", AI: &action.AIMeta{
		ExposeTool: true, ToolTitle: "执行测试操作", Risk: "high", SideEffect: "write", RequiresConfirmation: true, Summary: "执行测试操作",
		HumanDescription: "验证过期确认", ResultSummary: "操作完成", InputSchema: action.InputSchemaFor[input](),
	}}}); err != nil {
		t.Fatal(err)
	}
	registry := aitool.NewRegistry()
	if err := registry.RegisterProvider(&aitool.ActionProvider{Actions: actions}, &aitool.ActionExecutor{Actions: actions}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner(strings.Repeat("e", 32))
	if err != nil {
		t.Fatal(err)
	}
	service := ai.NewToolService(db, registry, signer, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "t1", PrincipalID: "u1", SessionID: "s1", AuthVersion: 1, Realm: auth.RealmTenant})
	scope := ai.ToolScope{ID: "scope-eino-expiry", TenantID: "t1", PrincipalID: "u1", Realm: string(auth.RealmTenant), SessionID: "s1", AuthVersion: 1,
		AllowedSourcesJSON: json.RawMessage(`["action"]`), AllowedCapabilitiesJSON: json.RawMessage(`["demo"]`),
		AllowedToolsJSON: json.RawMessage(`[]`), LoadedToolsJSON: json.RawMessage(`[]`), ExpiresAt: time.Now().Add(time.Hour)}
	if err := tenantdata.GuardedDB(db).WithContext(ctx).Create(&scope).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Load(ctx, ai.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{"action:demo.hello"}}); err != nil {
		t.Fatal(err)
	}
	actionTool, err := tooling.NewEinoActionTool(ctx, service, scope.ID, "action:demo.hello")
	if err != nil {
		t.Fatal(err)
	}
	// The scripted PoC model emits the fixed tool name demo_hello.
	actionTool.ModelName = "demo_hello"
	store := &fakeEinoCheckpoint{values: map[string][]byte{}}
	trace, err := einoadapter.RunPoC(ctx, einoadapter.NewScriptedPoCModel(), actionTool, store, "eino-expiry", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello"}}, false)
	if err != nil || !trace.Interrupted || executions != 0 {
		t.Fatalf("initial interrupt: trace=%+v err=%v executions=%d", trace, err, executions)
	}
	var confirmation ai.ToolConfirmation
	if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("tool_call_id=?", "poc-call-1").First(&confirmation).Error; err != nil {
		t.Fatal(err)
	}
	if err := tenantdata.GuardedDB(db).WithContext(ctx).Model(&confirmation).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	resumed, err := einoadapter.ResumePoC(ctx, einoadapter.NewScriptedPoCModel(), actionTool, store, "eino-expiry")
	if err != nil || resumed.Interrupted || resumed.ToolEvents == 0 || executions != 0 {
		t.Fatalf("expired resume: trace=%+v err=%v executions=%d", resumed, err, executions)
	}
	var invocation ai.ToolInvocation
	if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("id=?", confirmation.InvocationID).First(&invocation).Error; err != nil {
		t.Fatal(err)
	}
	if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("id=?", confirmation.ID).First(&confirmation).Error; err != nil {
		t.Fatal(err)
	}
	var result aitool.Result
	if err := json.Unmarshal(invocation.ResultJSON, &result); err != nil {
		t.Fatal(err)
	}
	if confirmation.Status != ai.ToolConfirmationExpired || invocation.Status != ai.ToolInvocationFailed || result.CallID != "poc-call-1" || result.ErrorCategory != "confirmation_expired" || result.Status != aitool.ResultStatusFailed {
		t.Fatalf("expired state: confirmation=%s invocation=%s result=%+v", confirmation.Status, invocation.Status, result)
	}
}

func TestEinoActionToolRealProviderSmoke(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, base, model, key string
	}{
		{"openai_compatible", "openai_compatible", "AINP_TEST_LLM_BASE_URL", "AINP_TEST_LLM_MODEL", "AINP_TEST_LLM_API_KEY"},
		{"anthropic", "anthropic", "AINP_TEST_LLM_RESPONSES_BASE_URL", "AINP_TEST_LLM_RESPONSES_MODEL", "AINP_TEST_LLM_RESPONSES_API_KEY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, modelName, key := os.Getenv(tc.base), os.Getenv(tc.model), os.Getenv(tc.key)
			if base == "" || modelName == "" || key == "" {
				t.Skip("real LLM test environment is incomplete")
			}
			ctx := context.Background()
			model, err := einoadapter.NewPoCModel(ctx, einoadapter.PoCModelConfig{Protocol: tc.protocol, BaseURL: base, Model: modelName, APIKey: key})
			if err != nil {
				t.Fatal(err)
			}
			gw := &fakeEinoActionGateway{result: &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "greeting returned", Data: map[string]any{"message": "hello PoC"}}}
			trace, err := einoadapter.RunPoC(ctx, model, testEinoActionTool(gw), nil, "", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello for name PoC, then report its message."}}, false)
			if err != nil || gw.called == 0 || trace.ToolEvents == 0 {
				t.Fatalf("real LLM tool call: trace=%+v err=%v calls=%d", trace, err, gw.called)
			}
		})
	}
}
