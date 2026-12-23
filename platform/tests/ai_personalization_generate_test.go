package tests

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/agentslot"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagent"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"gorm.io/gorm"
)

type personalizationCaptureGenerator struct {
	input  string
	output string
}

func (g *personalizationCaptureGenerator) Generate(_ context.Context, req aimodelruntime.GenerateRequest) (any, error) {
	g.input = req.Messages[0].Content[0].Text
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: g.output}}}, nil
}

func personalizationGenerateFixture(t *testing.T) (*gorm.DB, context.Context, *personalizationCaptureGenerator, *ai.PersonalizationService) {
	t.Helper()
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "personalization_generate_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(`CREATE SCHEMA "` + schema + `"`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(`DROP SCHEMA "` + schema + `" CASCADE`).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE tenant_accounts(tenant_id text,id text,status text,auth_version bigint,memory_epoch bigint,memory_cutoff timestamptz,memory_access_cutoff timestamptz,memory_write_cutoff timestamptz,memory_history_cutoff timestamptz,PRIMARY KEY(tenant_id,id));
 CREATE TABLE tenant_setting_values(tenant_id text,setting_key text,value_json jsonb);
 CREATE TABLE user_setting_values(tenant_id text,account_id text,setting_key text,value_json jsonb);
 CREATE TABLE ai_memory_dream_sources(tenant_id text,user_id text,item_id text);
 INSERT INTO tenant_accounts VALUES('t','u','enabled',1,5,NULL,NULL,NULL,NULL);`)

	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	now := time.Now().UTC()
	agentRow := ai.Agent{ID: "a", TenantID: "t", Code: "ops", Name: "运营助手", Source: "builtin", Visibility: "tenant", Status: "enabled", CurrentVersion: 1, ContractKey: "system.operations", ContractVersion: "1.0.0"}
	version := ai.AgentVersion{ID: "v", TenantID: "t", AgentID: "a", Version: 1, Kind: "release", ModelAlias: "chat-test", MemoryPolicy: json.RawMessage(`{"enabled":true}`), GenerationConfig: json.RawMessage(`{}`), ToolPolicy: json.RawMessage(`{}`), CreatedBy: "u"}
	binding := ai.AgentSlotBinding{ID: "b", TenantID: "t", SlotKey: ai.WorkspaceDefaultSlot, SlotVersion: "1.0.0", AgentID: "a", Revision: 1, CreatedBy: "u", UpdatedBy: "u"}
	conversation := ai.Conversation{ID: "c", TenantID: "t", OwnerUserID: "u", Title: "文章入库核查", AgentID: "a", AgentVersionID: "v", Purpose: "workspace", Visibility: "private", Status: "active", LastMessageAt: &now, CreatedAt: now}
	parts := func(items ...aimodelruntime.ContentPart) json.RawMessage {
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	messages := []ai.ConversationMessage{
		{ID: "m1", TenantID: "t", ConversationID: "c", Role: "user", Status: "committed", Sequence: 1, IdempotencyKey: "m1", Content: parts(aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "文章入库那事搞定没"})},
		{ID: "m2", TenantID: "t", ConversationID: "c", Role: "assistant", Status: "committed", Sequence: 2, IdempotencyKey: "m2", Content: parts(
			aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "我先查一下重复记录。"},
			aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "t1", ToolName: "demo"},
		)},
		{ID: "m3", TenantID: "t", ConversationID: "c", Role: "assistant", Status: "committed", Sequence: 3, IdempotencyKey: "m3", Content: parts(
			aimodelruntime.ContentPart{Type: aimodelruntime.PartReasoningText, Text: "内部思考不应外泄"},
			aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "查出 3 篇重复，还没清理。"},
		)},
	}
	for index, row := range []any{&agentRow, &version, &binding, &conversation, &messages[0], &messages[1], &messages[2]} {
		if err := fixture.Create(row).Error; err != nil {
			t.Fatalf("row %d: %v", index, err)
		}
	}

	contracts := aiagent.NewRegistry()
	if err := contracts.Register(aiagent.Contract{Key: "system.operations", Version: "1.0.0", Name: "运营助手契约", BaseInstructions: "测试契约指令", RequiredModelCapabilities: []string{"chat", "tools"}, SingletonScope: aiagent.SingletonTenant, UpgradePolicy: "manual", ConfigSchema: json.RawMessage(`{"type":"object"}`)}); err != nil {
		t.Fatal(err)
	}
	slotRegistry := agentslot.NewRegistry(contracts)
	if err := slotRegistry.Register(agentslot.Slot{Key: ai.WorkspaceDefaultSlot, Version: "1.0.0", Module: "workspace", Title: "默认 AI 工作台", DefaultContractKey: "system.operations", DefaultContractVersion: "1.0.0", RequiredCapabilities: []string{"chat", "tools"}, TenantOverride: true, UserOverride: true, FallbackPolicy: agentslot.FallbackFailClosed, UpgradePolicy: agentslot.UpgradeCompatible}); err != nil {
		t.Fatal(err)
	}
	agentsService := ai.NewAgentService(db, contracts, nil, aitool.NewRegistry())
	slots := ai.NewAgentSlotService(db, slotRegistry, agentsService)

	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Surface: auth.RealmTenant}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(setting.Definition{
		Key: ai.AssistantPersonalizationSettingKey, CategoryKey: "ai", Title: "Personalization",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1,
		Fields: []setting.Field{
			{Key: "enabled", Type: setting.FieldBoolean, Label: "Enabled", Default: false},
			{Key: "model_alias", Type: setting.FieldText, Label: "Alias", Default: ""},
		},
	}); err != nil {
		t.Fatal(err)
	}
	generator := &personalizationCaptureGenerator{}
	service := ai.NewPersonalizationService(db, setting.NewProvider(registry, personalizationEnabledStore{}), nil, generator)
	service.SetContextSources(slots, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "t", PrincipalID: "u", Realm: auth.RealmTenant, Language: "zh-CN"})
	return db, ctx, generator, service
}

func personalizationOutput(prompt string) string {
	body, _ := json.Marshal(map[string]any{
		"greeting": "杨总，随时为您效劳。",
		"suggestions": []map[string]any{{
			"title": "继续入库核查", "prompt": prompt, "source_type": "recent_conversation", "target_ref": nil,
		}},
	})
	return string(body)
}

// 生成输入须带上助手尾回复作为进展证据（工具段/思考段除外），
// 且点击简报放宽到 400 字自包含行动简报、超长仍拒绝。
func TestPersonalizationGenerateProjectsAssistantTailAndAcceptsActionBrief(t *testing.T) {
	_, ctx, generator, service := personalizationGenerateFixture(t)

	generator.output = personalizationOutput(strings.Repeat("查", 400))
	if err := service.Generate(ctx, "u", ai.WorkspaceDefaultSlot, 1); err != nil {
		t.Fatal(err)
	}
	var input struct {
		RecentConversation *struct {
			Messages []struct {
				Role string `json:"role"`
				Text string `json:"text"`
			} `json:"messages"`
		} `json:"recent_conversation"`
	}
	if err := json.Unmarshal([]byte(generator.input), &input); err != nil {
		t.Fatal(err)
	}
	if input.RecentConversation == nil || len(input.RecentConversation.Messages) != 3 {
		t.Fatalf("recent conversation must include user and assistant tails: %s", generator.input)
	}
	newest := input.RecentConversation.Messages[len(input.RecentConversation.Messages)-1]
	if newest.Role != "assistant" || newest.Text != "查出 3 篇重复，还没清理。" {
		t.Fatalf("newest assistant reply must be kept as progress evidence: %#v", newest)
	}
	if input.RecentConversation.Messages[0].Role != "user" || input.RecentConversation.Messages[0].Text != "文章入库那事搞定没" {
		t.Fatalf("user tone sample must be kept: %#v", input.RecentConversation.Messages[0])
	}
	if strings.Contains(generator.input, "内部思考不应外泄") {
		t.Fatal("reasoning must not leak into personalization context")
	}
	result, err := service.Read(ctx, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Freshness != "fresh" || len(result.Suggestions) != 1 || result.Suggestions[0].Prompt != strings.Repeat("查", 400) {
		t.Fatalf("400-rune action brief must persist and read back fresh: %#v", result)
	}

	generator.output = personalizationOutput(strings.Repeat("查", 401))
	if err := service.Generate(ctx, "u", ai.WorkspaceDefaultSlot, 2); err == nil || !strings.Contains(err.Error(), "suggestion_length") {
		t.Fatalf("over-length prompt must fail validation, got %v", err)
	}
}
