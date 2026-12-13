package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/knowledge"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestExposedActionOutputContracts(t *testing.T) {
	application := openRegisteredTestHost(t).App
	for _, registered := range application.Actions.List() {
		meta := registered.Meta.AI
		if meta == nil || !meta.ExposeTool {
			continue
		}
		var schema map[string]json.RawMessage
		if err := json.Unmarshal(meta.OutputSchema, &schema); err != nil || len(schema) == 0 {
			t.Errorf("%s must declare an output schema, got %s", registered.ID, meta.OutputSchema)
		}
	}

	// Check the catalog and the assistant's refreshed Tool Registry from the same host.
	catalogAction, ok := application.Actions.Get("workflow.node_catalog")
	if !ok {
		t.Fatal("missing workflow.node_catalog")
	}
	ctx := workflowActor("tenant-a", "*")
	result, err := catalogAction.Handler(ctx, json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]json.RawMessage{}
	for _, node := range result.(studio.Catalog).Actions {
		outputs[node.ActionID] = node.OutputSchema
	}
	for _, tc := range []struct {
		id         string
		wire       json.RawMessage
		wantSchema json.RawMessage
	}{
		{ai.ActionAgentGet, json.RawMessage(`{"id":"a","name":"客服","current_version":2,"managed_fields":["name"]}`), action.SchemaFor[agent.AgentDetail]()},
		{ai.ActionAgentList, json.RawMessage(`{"items":[{"id":"a","name":"客服"}],"page":1,"page_size":20,"total":1}`), action.SchemaFor[pagination.Result[agent.Agent]]()},
		{ai.ActionKnowledgeBaseGet, json.RawMessage(`{"code":"kb","retrieval_config":{"top_k":1}}`), action.SchemaFor[knowledge.KnowledgeBase]()},
		{system.ActionRoleDelete, json.RawMessage(`{"id":"r"}`), nil},
		{system.ActionAttachmentBind, json.RawMessage(`{"link_id":"l","attachment":{"original_name":"a.txt","size":2}}`), nil},
		{system.ActionNotificationList, json.RawMessage(`{"items":[{"read_at":null,"archived_at":null,"action_json":{}}],"page":1,"page_size":20,"total":1}`), nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			schema := outputs[tc.id]
			var root struct{ AdditionalProperties *bool }
			if err := json.Unmarshal(schema, &root); err != nil || root.AdditionalProperties == nil || *root.AdditionalProperties {
				t.Fatalf("expected a closed output object, got %s", schema)
			}
			if tc.wantSchema != nil && !bytes.Equal(schema, tc.wantSchema) {
				t.Fatalf("catalog output differs from handler DTO: %s", schema)
			}
			if err := aitool.ValidateArguments(schema, tc.wire); err != nil {
				t.Fatal(err)
			}
			def, ok := application.ToolRegistry.Get("action:" + tc.id)
			if !ok || !bytes.Equal(def.OutputSchema, schema) {
				t.Fatal("assistant tool and catalog output schemas differ")
			}
		})
	}
	t.Run("assistant discovery", func(t *testing.T) { testAssistantAgentDetailOutput(t, application, outputs[ai.ActionAgentGet]) })
}

func testAssistantAgentDetailOutput(t *testing.T, application *app.App, want json.RawMessage) {
	t.Helper()
	contract, ok := application.AgentContracts.Get("system.operations", "1.0.0")
	if !ok {
		t.Fatal("missing default assistant contract")
	}
	sources, err := json.Marshal(contract.AllowedToolSources)
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := json.Marshal(contract.AllowedToolCapabilities)
	if err != nil {
		t.Fatal(err)
	}
	ac := &auth.Context{
		Authenticated: true, TenantID: "output-contract", PrincipalID: "reader",
		SessionID: "session", AuthVersion: 1, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface,
		Permissions: []string{ai.ActionAgentGet},
	}
	ctx := auth.WithContext(context.Background(), ac)
	db, err := tenant.MigrationDB(application.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&tenant.Tenant{ID: ac.TenantID, Name: "Output contract"}).Error; err != nil {
		t.Fatal(err)
	}
	db, err = tenant.MigrationDB(application.DB)
	if err != nil {
		t.Fatal(err)
	}
	scope := tooling.ToolScope{
		ID: "assistant-output-contract", TenantID: ac.TenantID, PrincipalID: ac.PrincipalID,
		SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, Realm: string(ac.Realm), ClientSurface: ac.ClientSurface,
		AllowedSourcesJSON: sources, AllowedCapabilitiesJSON: capabilities, ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := db.Create(&scope).Error; err != nil {
		t.Fatal(err)
	}

	search, ok := application.ToolRegistry.Get("meta:tool.search")
	if !ok {
		t.Fatal("missing assistant search tool")
	}
	executor, ok := application.ToolRegistry.ExecutorFor(search)
	if !ok {
		t.Fatal("missing assistant search executor")
	}
	result, err := executor.Execute(aitool.WithScopeID(ctx, scope.ID), aitool.LoadedTool{Definition: search}, json.RawMessage(`{"query":"select:action__ai_agent_get"}`))
	if err != nil {
		t.Fatal(err)
	}
	visible := result.Data.(tooling.ModelToolSearchResponse)
	if len(visible.Tools) != 1 || visible.Tools[0].ID != "action:"+ai.ActionAgentGet || !bytes.Equal(visible.Tools[0].OutputSchema, want) {
		t.Fatalf("assistant did not receive the catalog output contract for %s (activation failures: %v)", ai.ActionAgentGet, visible.ActivationFailures)
	}
}

func TestAgentDetailOutputTitles(t *testing.T) {
	schema := action.SchemaFor[agent.AgentDetail]()
	var detail struct {
		Properties map[string]struct{ Title string }
	}
	if err := json.Unmarshal(schema, &detail); err != nil {
		t.Fatal(err)
	}
	for field, title := range map[string]string{"id": "智能体标识", "name": "智能体名称", "base_instructions": "基础指令", "managed_fields": "受管字段"} {
		if detail.Properties[field].Title != title {
			t.Errorf("field %s title = %q, want %q", field, detail.Properties[field].Title, title)
		}
	}
	if _, ok := detail.Properties["tenant_id"]; ok {
		t.Fatal("internal tenant ID leaked into the contract")
	}
}

func TestMemoryOutputWireTypes(t *testing.T) {
	memorySchema := action.SchemaFor[memory.MemoryItemView]()
	for _, evidence := range [][]memory.MemoryEvidence{nil, {{ID: "e1"}}} {
		value := memory.MemoryItemView{MemoryItem: memory.MemoryItem{PolicyJSON: []byte("{}")}, Evidence: evidence}
		wire, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := aitool.ValidateArguments(memorySchema, wire); err != nil {
			t.Fatal(err)
		}
	}
}
