package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

func TestSettingChangeReachesIndependentProvider(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_setting_event_" + uuid.NewString()[:8]
	if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "admin", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, db, nil, nil)
	attachStorage(t, application)
	runtime, err := outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	application.Outbox = runtime
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	writer := system.NewSettingService(db, application.Settings)
	writer.SetOutboxWriter(runtime.Writer)
	reader := system.NewSettingService(db, application.Settings)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", Permissions: []string{system.ActionSettingList, system.ActionSettingUpdate}})
	read := func() float64 {
		t.Helper()
		eff, err := reader.Provider().Get(ctx, "tenant-a", "general.preferences")
		if err != nil {
			t.Fatal(err)
		}
		return eff.Values["page_size"].(float64)
	}
	if got := read(); got != 20 {
		t.Fatalf("default = %v", got)
	}
	watchCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	settings.NewChangeWatcher(db, reader.Provider()).Start(watchCtx)
	_, err = writer.Update(ctx, json.RawMessage(`{"key":"general.preferences","revision":0,"values":{"page_size":30,"dark_mode":true,"language":"en-US","tags":[],"brand_color":"#112233","notes":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	var events []outbox.Event
	if err := db.Where("event_type = ?", settings.SettingChangedEvent).Find(&events).Error; err != nil || len(events) != 1 {
		t.Fatalf("outbox fact = %d, %v", len(events), err)
	}
	if strings.Contains(string(events[0].PayloadJSON), "#112233") || events[0].TenantID != "tenant-a" {
		t.Fatal("event leaked value or tenant identity")
	}
	deadline := time.Now().Add(2 * time.Second)
	for read() != 30 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := read(); got != 30 {
		t.Fatalf("independent provider stayed stale: %v", got)
	}
	if got := read(); got != 30 {
		t.Fatalf("event replay changed value: %v", got)
	}
}
