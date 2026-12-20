package tests

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"gorm.io/gorm"
)

func TestConversationAutoTitleValidationAndSourceBounds(t *testing.T) {
	if !conversation.ValidGeneratedTitle("采购申请流程") {
		t.Fatal("valid short title was rejected")
	}
	for _, title := range []string{"", "标题超过限制标题超过限制标题超过限制标题超过限制", "标题\n污染"} {
		if conversation.ValidGeneratedTitle(title) {
			t.Fatalf("invalid title accepted: %q", title)
		}
	}
	content, err := json.Marshal([]aimodelruntime.ContentPart{
		{Type: aimodelruntime.PartInputText, Text: "第一条问题"},
		{Type: aimodelruntime.PartInputFile, Text: "不得作为正文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := conversation.TitleSourceText(content, aimodelruntime.PartInputText); got != "第一条问题" {
		t.Fatalf("first question source = %q", got)
	}
}

type autoTitleSettings struct {
	mu     sync.Mutex
	values map[string]setting.StoredValue
}

func (s *autoTitleSettings) Get(_ context.Context, tenantID, key string) (*setting.StoredValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[tenantID+"\x00"+key]
	if !ok {
		return nil, nil
	}
	copy := value
	copy.Values = map[string]any{}
	for key, value := range value.Values {
		copy.Values[key] = value
	}
	return &copy, nil
}

func (s *autoTitleSettings) Put(context.Context, string, string, int64, int, map[string]any, string) (*setting.StoredValue, error) {
	return nil, errors.New("not used")
}
func (s *autoTitleSettings) Delete(context.Context, string, string, int64) error {
	return errors.New("not used")
}

func newAutoTitleProvider(t *testing.T, values map[string]map[string]any) *setting.Provider {
	t.Helper()
	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:creation-outline", Surface: auth.RealmTenant, Groups: []setting.Group{{Key: "assistant", Title: "助手", Order: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(setting.Definition{
		Key: aiconversation.AutoTitleSetting, CategoryKey: "ai", GroupKey: "assistant", Title: "自动标题", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1,
		Fields: []setting.Field{{Key: "enabled", Type: setting.FieldBoolean, Label: "启用", Default: false}, {Key: "model_alias", Type: setting.FieldText, Label: "模型", Default: ""}},
	}); err != nil {
		t.Fatal(err)
	}
	store := &autoTitleSettings{values: map[string]setting.StoredValue{}}
	for tenant, row := range values {
		store.values[tenant+"\x00"+aiconversation.AutoTitleSetting] = setting.StoredValue{SchemaVersion: 1, Values: row}
	}
	return setting.NewProvider(registry, store)
}

func TestConversationAutoTitleAliasIsTenantScopedAndNormalized(t *testing.T) {
	provider := newAutoTitleProvider(t, map[string]map[string]any{
		"tenant-a": {"enabled": true, "model_alias": "  chat-a  "},
		"tenant-b": {"enabled": false, "model_alias": "chat-b"},
	})
	for _, tc := range []struct {
		name, tenant, want string
	}{
		{name: "enabled trims alias", tenant: "tenant-a", want: "chat-a"},
		{name: "disabled hides alias", tenant: "tenant-b", want: ""},
		{name: "missing tenant uses defaults", tenant: "tenant-c", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := aiconversation.AutoTitleAlias(context.Background(), provider, tc.tenant)
			if err != nil || got != tc.want {
				t.Fatalf("alias=%q err=%v, want %q", got, err, tc.want)
			}
		})
	}
}

type autoTitleModel struct {
	mu     sync.Mutex
	calls  int
	output string
}

func (m *autoTitleModel) Generate(context.Context, aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	m.mu.Lock()
	output := m.output
	if output == "" {
		output = `{"title":"采购流程"}`
	}
	m.mu.Unlock()
	return &aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: output}}}, nil
}
func (*autoTitleModel) Stream(context.Context, aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error) {
	return nil, errors.New("stream not used")
}
func (m *autoTitleModel) Calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

type autoTitleAuthorization struct{}

func (autoTitleAuthorization) LoadAuthorization(_ context.Context, req auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	return &auth.AuthorizationSnapshot{TenantID: req.TenantID, Principal: req.Principal, PrincipalID: req.PrincipalID, SessionID: req.SessionID, Audience: req.Audience, ClientSurface: req.ClientSurface, AuthVersion: req.AuthVersion}, nil
}

type autoTitleModelFactory struct{ model *autoTitleModel }

func (f autoTitleModelFactory) NewChatModel(context.Context, string, ...aimodel.Feature) (einoadapter.ChatModel, error) {
	return f.model, nil
}

func autoTitleContext(tenant string) context.Context {
	return auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: tenant, PrincipalID: "user-" + tenant, Realm: auth.RealmTenant, Principal: auth.PrincipalRef{Kind: auth.PrincipalKind("ainp.account"), ID: "user-" + tenant}})
}

func insertAutoTitleFixture(t *testing.T, db *gorm.DB, id, tenant, user, titleState string, temporary bool, trigger string, title string) {
	t.Helper()
	conversationDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := conversationDB.Create(&ai.Conversation{ID: id, TenantID: tenant, OwnerUserID: user, AutoTitleState: titleState, Temporary: temporary, Title: title, AgentID: "agent-a", AgentVersionID: "version-a", Purpose: ai.ConversationPurposeWorkspace, Visibility: "private", Status: "active", Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	question, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "采购流程怎么走"}})
	answer, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: "请先提交采购申请"}})
	messageDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := messageDB.Create(&ai.ConversationMessage{ID: id + "-question", TenantID: tenant, ConversationID: id, Role: "user", Status: "committed", Sequence: 1, Content: question, IdempotencyKey: id + "-question"}).Error; err != nil {
		t.Fatal(err)
	}
	if trigger == "" {
		trigger = id + "-question"
	}
	terminal := id + "-answer"
	if err := messageDB.Create(&ai.ConversationMessage{ID: terminal, TenantID: tenant, ConversationID: id, Role: "assistant", Status: "committed", Sequence: 2, RunID: func() *string { v := id + "-run"; return &v }(), Content: answer, IdempotencyKey: terminal}).Error; err != nil {
		t.Fatal(err)
	}
	if trigger != "" && trigger != id+"-question" {
		if err := messageDB.Create(&ai.ConversationMessage{ID: trigger, TenantID: tenant, ConversationID: id, Role: "user", Status: "committed", Sequence: 3, Content: question, IdempotencyKey: trigger}).Error; err != nil {
			t.Fatal(err)
		}
	}
	terminalPtr := terminal
	runDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := runDB.Create(&ai.AgentRun{ID: id + "-run", TenantID: tenant, UserID: user, PrincipalKind: string(auth.PrincipalKindAccount), AuthVersion: 1, ConversationID: id, ConversationRevision: 1, TriggerMessageID: trigger, AgentVersionID: "version-a", Status: "completed", TerminalMessageID: &terminalPtr, BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: id + "-run", Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
}
func autoTitleHandler(t *testing.T, db *gorm.DB, provider *setting.Provider, model *autoTitleModel) job.Handler {
	t.Helper()
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	runtime := ai.NewAgentRuntimeService(db, nil, nil, nil, nil, nil, autoTitleAuthorization{}, nil)
	runtime.SetSettingProvider(provider)
	runtime.SetModelRuntime(autoTitleModelFactory{model: model})
	application := app.New(&config.Config{}, db, nil, nil)
	if err := application.Capabilities.Register(capability.Capability{ID: "ai", Name: "AI", Description: "AI", Icon: "mdi:creation-outline"}); err != nil {
		t.Fatal(err)
	}
	var err error
	application.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.RegisterAgentRuntime(application, runtime); err != nil {
		t.Fatal(err)
	}
	handler, ok := application.Jobs.Registry.Handler("ai.conversation.generate_title")
	if !ok {
		t.Fatal("auto-title handler was not registered")
	}
	return handler
}

func TestConversationAutoTitleLifecyclePostgres(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&ai.Conversation{}); err != nil {
		t.Fatal(err)
	}
	readConversation := func(id string) ai.Conversation {
		t.Helper()
		q, err := tenantdata.MigrationDB(db)
		if err != nil {
			t.Fatal(err)
		}
		var value ai.Conversation
		if err := q.Where("id=?", id).First(&value).Error; err != nil {
			t.Fatal(err)
		}
		return value
	}
	provider := newAutoTitleProvider(t, map[string]map[string]any{
		"tenant-a": {"enabled": true, "model_alias": "chat-a"},
		"tenant-b": {"enabled": false, "model_alias": "chat-b"},
	})
	model := &autoTitleModel{}
	handler := autoTitleHandler(t, db, provider, model)
	insertAutoTitleFixture(t, db, "auto-title", "tenant-a", "user-tenant-a", "pending", false, "", "新会话")
	ctx := autoTitleContext("tenant-a")
	payload := json.RawMessage(`{"run_id":"auto-title-run"}`)
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, payload, nil); err != nil {
		t.Fatal(err)
	}
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, payload, nil); err != nil {
		t.Fatal(err)
	}
	var row ai.Conversation
	row = readConversation("auto-title")
	if row.Title != "采购流程" || row.AutoTitleState != "" || model.Calls() != 1 {
		t.Fatalf("idempotent title result=%#v calls=%d", row, model.Calls())
	}

	insertAutoTitleFixture(t, db, "manual-title", "tenant-a", "user-tenant-a", "pending", false, "", "新会话")
	service := ai.NewConversationService(db, nil)
	if _, err := service.Update(ctx, ai.ConversationUpdateRequest{ID: "manual-title", Title: "手动标题", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, json.RawMessage(`{"run_id":"manual-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	row = readConversation("manual-title")
	if row.Title != "手动标题" || model.Calls() != 1 {
		t.Fatalf("manual rename overwritten: %#v calls=%d", row, model.Calls())
	}

	insertAutoTitleFixture(t, db, "temporary-title", "tenant-a", "user-tenant-a", "pending", true, "", "新会话")
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, json.RawMessage(`{"run_id":"temporary-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 1 {
		t.Fatalf("temporary conversation reached model: calls=%d", model.Calls())
	}

	insertAutoTitleFixture(t, db, "later-title", "tenant-a", "user-tenant-a", "pending", false, "later-title-second", "新会话")
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, json.RawMessage(`{"run_id":"later-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 1 {
		t.Fatalf("later turn reached model: calls=%d", model.Calls())
	}

	model.mu.Lock()
	model.output = `{"unexpected":"field"}`
	model.mu.Unlock()
	insertAutoTitleFixture(t, db, "invalid-title", "tenant-a", "user-tenant-a", "pending", false, "", "新会话")
	if err := handler.Handle(ctx, job.Envelope{Attempt: 1}, json.RawMessage(`{"run_id":"invalid-title-run"}`), nil); err == nil {
		t.Fatal("invalid structured title response succeeded")
	}
	model.mu.Lock()
	model.output = ""
	model.mu.Unlock()
	row = readConversation("invalid-title")
	if row.Title != "新会话" || row.AutoTitleState != "" {
		t.Fatalf("invalid response changed title: %#v", row)
	}

	insertAutoTitleFixture(t, db, "recovery-title", "tenant-a", "user-tenant-a", "generating", false, "", "新会话")
	oldClaim := time.Now().UTC().Add(-10 * time.Minute)
	claimDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := claimDB.Model(&ai.Conversation{}).Where("id=?", "recovery-title").Update("auto_title_claimed_at", oldClaim).Error; err != nil {
		t.Fatal(err)
	}
	if err := handler.Handle(ctx, job.Envelope{Attempt: 2}, json.RawMessage(`{"run_id":"recovery-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	row = readConversation("recovery-title")
	if row.Title != "采购流程" || row.AutoTitleState != "" {
		t.Fatalf("expired claim was not recovered: %#v", row)
	}

	insertAutoTitleFixture(t, db, "retry-title", "tenant-a", "user-tenant-a", "generating", false, "", "新会话")
	freshClaimDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := freshClaimDB.Model(&ai.Conversation{}).Where("id=?", "retry-title").Update("auto_title_claimed_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	calls := model.Calls()
	if err := handler.Handle(ctx, job.Envelope{Attempt: 2}, json.RawMessage(`{"run_id":"retry-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	row = readConversation("retry-title")
	if row.Title != "新会话" || row.AutoTitleState != "" || model.Calls() != calls {
		t.Fatalf("fresh claim replayed instead of preserving fallback: %#v calls=%d want=%d", row, model.Calls(), calls)
	}

	insertAutoTitleFixture(t, db, "disabled-title", "tenant-b", "user-tenant-b", "pending", false, "", "新会话")
	calls = model.Calls()
	if err := handler.Handle(autoTitleContext("tenant-b"), job.Envelope{Attempt: 1}, json.RawMessage(`{"run_id":"disabled-title-run"}`), nil); err != nil {
		t.Fatal(err)
	}
	row = readConversation("disabled-title")
	if row.AutoTitleState != "" || model.Calls() != calls {
		t.Fatalf("disabled tenant title state=%q calls=%d want=%d", row.AutoTitleState, model.Calls(), calls)
	}
}
