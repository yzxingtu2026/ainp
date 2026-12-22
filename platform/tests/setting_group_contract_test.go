package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
)

func TestSettingGroupRegistrationValidation(t *testing.T) {
	registry := setting.NewRegistry()
	category := setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Groups: []setting.Group{{Key: "aigc", Title: "AIGC 生成"}}}
	if err := registry.RegisterCategory(category); err != nil {
		t.Fatal(err)
	}
	base := setting.Definition{Key: "ai.grouped", CategoryKey: "ai", Title: "归组设置", SchemaVersion: 1, GroupKey: "aigc", Fields: []setting.Field{{Key: "v", Type: setting.FieldBoolean, Label: "V"}}}
	if err := registry.RegisterDefinition(base); err != nil {
		t.Fatal(err)
	}
	unknown := base
	unknown.Key = "ai.unknown_group"
	unknown.GroupKey = "nope"
	if err := registry.RegisterDefinition(unknown); err == nil {
		t.Fatal("definition referencing unknown group must fail")
	}
	plain := setting.NewRegistry()
	if err := plain.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain"}); err != nil {
		t.Fatal(err)
	}
	orphan := base
	orphan.Key = "ai.orphan"
	if err := plain.RegisterDefinition(orphan); err == nil {
		t.Fatal("group_key without category groups must fail")
	}
	dup := setting.NewRegistry()
	if err := dup.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Groups: []setting.Group{{Key: "aigc", Title: "A"}, {Key: "aigc", Title: "B"}}}); err == nil {
		t.Fatal("duplicate group keys must fail")
	}
}

func TestSettingListProjectsGroupsPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_setting_group_" + uuid.NewString()[:8]
	if err := db.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	testDB, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "admin", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, testDB, nil, nil)
	attachStorage(t, application)
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	svc := system.NewSettingService(testDB, application.Settings)
	ctx := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true,
		Permissions: []string{system.ActionSettingList, system.ActionSettingUpdate, system.ActionSettingReset, system.ActionSettingGet},
	})
	listed, err := svc.List(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	categories := listed.(map[string]any)["categories"].([]system.SettingCategoryView)
	var ai *system.SettingCategoryView
	for i := range categories {
		if categories[i].Key == "ai" {
			ai = &categories[i]
		}
		if categories[i].Key == "general" && len(categories[i].Groups) != 0 {
			t.Fatalf("ungrouped category must not project groups: %#v", categories[i].Groups)
		}
	}
	if ai == nil {
		t.Fatal("ai category missing")
	}
	wantGroups := []string{"aigc", "tools", "assistant", "web_search"}
	if len(ai.Groups) != len(wantGroups) {
		t.Fatalf("ai groups=%#v", ai.Groups)
	}
	for i, key := range wantGroups {
		if ai.Groups[i].Key != key || ai.Groups[i].Title == "" {
			t.Fatalf("group %d=%#v", i, ai.Groups[i])
		}
	}
	wantDefinitionGroups := map[string]string{
		"ai.web_search":                    "web_search",
		"ai.default_speech_model":          "aigc",
		"ai.default_audio_model":           "aigc",
		"ai.audio_request_timeout_seconds": "aigc",
		"ai.default_image_model":           "aigc",
		"ai.image_request_timeout_seconds": "aigc",
		"ai.default_video_model":           "aigc",
		"ai.video_task_timeout_seconds":    "aigc",
		"ai.tool_search":                   "tools",
		"ai.tool_result":                   "tools",
		"ai.tool_repetition_threshold":     "tools",
		"ai.navigation_search":             "tools",
		"ai.memory_policy":                 "assistant",
		"ai.conversation_auto_title":       "assistant",
		"ai.assistant_personalization":     "assistant",
	}
	seen := map[string]bool{}
	for _, def := range ai.Definitions {
		want, ok := wantDefinitionGroups[def.Key]
		if !ok {
			continue
		}
		seen[def.Key] = true
		if def.GroupKey != want {
			t.Fatalf("%s group=%q want %q", def.Key, def.GroupKey, want)
		}
	}
	if len(seen) != len(wantDefinitionGroups) {
		t.Fatalf("missing grouped definitions: %d/%d", len(seen), len(wantDefinitionGroups))
	}
}
