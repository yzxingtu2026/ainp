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
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

func TestUserToolPermissionModePreference(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_tool_perm_pref_" + uuid.NewString()[:8]
	if err := db.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	testDB, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	fixtureDB := func() *gorm.DB {
		db, migrationErr := tenant.MigrationDB(testDB)
		if migrationErr != nil {
			t.Fatal(migrationErr)
		}
		return db
	}
	if err := system.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	if err := fixtureDB().Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range []model.TenantAccount{
		{ID: "user-a", TenantID: "tenant-a", Username: "alice", PasswordHash: "x", DisplayName: "Alice", Status: status.ActivationEnabled},
		{ID: "user-b", TenantID: "tenant-a", Username: "bob", PasswordHash: "x", DisplayName: "Bob", Status: status.ActivationEnabled},
	} {
		if err := fixtureDB().Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	application := app.New(&config.Config{}, testDB, nil, nil)
	attachStorage(t, application)
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	svc := system.NewUserSettingService(testDB, application.Settings)
	ctx := func(user string) context.Context {
		return auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: user, Realm: auth.RealmTenant, Authenticated: true})
	}
	base := map[string]any{
		"preferred_address_override": "",
		"timezone":                   "Asia/Shanghai",
		"locale":                     "zh-CN",
		"response_style":             "standard",
		"date_format":                "YYYY-MM-DD",
		"time_format":                "24h",
		"history_reference_enabled":  true,
		"auto_memory_enabled":        true,
	}
	payload := func(revision int64, values map[string]any) json.RawMessage {
		raw, marshalErr := json.Marshal(map[string]any{"revision": revision, "values": values})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		return raw
	}

	defaults, err := svc.Get(ctx("user-a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	view := defaults.(system.SettingDefinitionView)
	if view.Values["tool_permission_mode"] != "ask" || view.Source != "default" {
		t.Fatalf("default tool permission mode = %#v", view.Values)
	}

	// Older clients omit the field entirely; the default must survive.
	if _, err := svc.Update(ctx("user-a"), payload(0, base)); err != nil {
		t.Fatalf("legacy update without tool_permission_mode: %v", err)
	}
	prefs, err := svc.Preferences(ctx("user-a"))
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ToolPermissionMode != "ask" {
		t.Fatalf("carried default mode = %q", prefs.ToolPermissionMode)
	}

	withMode := func(mode string) map[string]any {
		values := map[string]any{}
		for k, v := range base {
			values[k] = v
		}
		values["tool_permission_mode"] = mode
		return values
	}
	updated, err := svc.Update(ctx("user-a"), payload(1, withMode("full")))
	if err != nil {
		t.Fatal(err)
	}
	if updated.(system.SettingDefinitionView).Revision != 2 {
		t.Fatalf("updated revision = %#v", updated)
	}
	prefs, err = svc.Preferences(ctx("user-a"))
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ToolPermissionMode != "full" {
		t.Fatalf("saved mode = %q", prefs.ToolPermissionMode)
	}

	// A later legacy update must not silently reset the user's choice.
	if _, err := svc.Update(ctx("user-a"), payload(2, base)); err != nil {
		t.Fatal(err)
	}
	prefs, err = svc.Preferences(ctx("user-a"))
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ToolPermissionMode != "full" {
		t.Fatalf("legacy update reset mode to %q", prefs.ToolPermissionMode)
	}

	if _, err := svc.Update(ctx("user-a"), payload(3, withMode("yolo"))); appErrorCode(err) != errs.CodeValidation {
		t.Fatalf("invalid mode accepted: %v", err)
	}
	other, err := svc.Get(ctx("user-b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.(system.SettingDefinitionView).Values["tool_permission_mode"] != "ask" {
		t.Fatal("permission preference leaked to another user")
	}
}
