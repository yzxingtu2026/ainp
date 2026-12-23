package tests

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"gorm.io/gorm"
)

type personalizationEnabledStore struct{}

func (personalizationEnabledStore) Get(context.Context, string, string) (*setting.StoredValue, error) {
	return &setting.StoredValue{SchemaVersion: 1, Revision: 1, Values: map[string]any{"enabled": true, "model_alias": "chat-test"}}, nil
}

func (personalizationEnabledStore) Put(context.Context, string, string, int64, int, map[string]any, string) (*setting.StoredValue, error) {
	panic("unexpected setting write")
}

func (personalizationEnabledStore) Delete(context.Context, string, string, int64) error {
	panic("unexpected setting delete")
}

// 微秒级大整数 revision 经 JSON 往返后若按 float64 比较会永不相等，
// 导致带 memory_profile_revision 的 ready 快照被误判 stale 返回兜底文案。
func TestPersonalizationReadKeepsFreshSnapshotWithLargeProfileRevision(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "personalization_read_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(`CREATE SCHEMA "` + schema + `"`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(`DROP SCHEMA "` + schema + `" CASCADE`).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ai.AssistantPersonalizationSnapshot{}, &memory.MemoryCurrentProfile{}); err != nil {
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
 CREATE TABLE ai_memory_items(tenant_id text,user_id text,id text,revision bigint,status text,agent_id text,project_id text,sensitivity text,valid_from timestamptz,valid_to timestamptz,expires_at timestamptz,PRIMARY KEY(tenant_id,id));
 CREATE TABLE ai_memory_dream_sources(tenant_id text,user_id text,item_id text);
 INSERT INTO tenant_accounts VALUES('t','u','enabled',1,5,NULL,NULL,NULL,NULL);`)

	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	const largeRevision = uint64(1797936921260486)
	profile := memory.MemoryCurrentProfile{ID: "profile-1", TenantID: "t", UserID: "u", SourceRevision: largeRevision, Status: "ready", ProfileJSON: []byte(`{}`), ContentHash: "hash", SourceItemsJSON: []byte(`[]`)}
	snapshot := ai.AssistantPersonalizationSnapshot{
		ID: "snap-1", TenantID: "t", AccountID: "u", SlotKey: ai.WorkspaceDefaultSlot,
		Locale: "zh-CN", Timezone: "UTC", ContextScope: "global",
		Greeting:           "杨总，随时为您效劳。",
		SuggestionsJSON:    []byte(`[{"title":"继续文章入库核查","prompt":"继续处理文章重复入库核查的相关工作","source_type":"recent_conversation","target_ref":null}]`),
		SourceVersionsJSON: []byte(`{"memory_epoch":"5","memory_enabled":true,"history_enabled":true,"memory_profile_revision":1797936921260486}`),
		ModelAlias:         "chat-test", PromptVersion: "1.3.0", Status: "ready", GenerationRevision: 1,
		GeneratedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(24 * time.Hour),
	}
	for _, row := range []any{&profile, &snapshot} {
		if err := fixture.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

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
	service := ai.NewPersonalizationService(db, setting.NewProvider(registry, personalizationEnabledStore{}), nil, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "t", PrincipalID: "u", Realm: auth.RealmTenant, Language: "zh-CN"})

	result, err := service.Read(ctx, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Freshness != "fresh" {
		t.Fatalf("ready snapshot with matching large profile revision must stay fresh, got %q", result.Freshness)
	}
	if !strings.Contains(result.Greeting, "杨总，随时为您效劳。") || len(result.Suggestions) != 1 || result.Suggestions[0].Title != "继续文章入库核查" {
		t.Fatalf("personalized snapshot must win over fallback: %#v", result)
	}
}
