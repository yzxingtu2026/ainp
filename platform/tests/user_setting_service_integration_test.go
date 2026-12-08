package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func TestUserSettingsAreSelfOnlyAndRevisioned(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_user_setting_" + uuid.NewString()[:8]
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
	for _, u := range []model.TenantAccount{{ID: "user-a", TenantID: "tenant-a", Username: "alice", PasswordHash: "x", DisplayName: "Alice", Status: status.ActivationEnabled}, {ID: "user-b", TenantID: "tenant-a", Username: "bob", PasswordHash: "x", DisplayName: "Bob", Status: status.ActivationEnabled}} {
		if err := fixtureDB().Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []model.Attachment{
		{ID: "avatar-a", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/avatar-a", OriginalName: "avatar.png", ContentType: "image/png", Size: 10, Status: status.AttachmentReady, UploaderID: "user-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "avatar-b", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/avatar-b", OriginalName: "other.png", ContentType: "image/png", Size: 10, Status: status.AttachmentReady, UploaderID: "user-b", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "avatar-c", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/avatar-c", OriginalName: "generated.png", ContentType: "image/png", Size: 10, Status: status.AttachmentReady, UploaderID: "user-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "avatar-rollback", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/avatar-rollback", OriginalName: "rollback.png", ContentType: "image/png", Size: 10, Status: status.AttachmentReady, UploaderID: "user-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "avatar-doc", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/avatar-doc", OriginalName: "notes.pdf", ContentType: "application/pdf", Size: 10, Status: status.AttachmentReady, UploaderID: "user-a", UploaderKind: string(auth.PrincipalKindAccount)},
	} {
		if err := fixtureDB().Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := fixtureDB().Create(&model.AttachmentLink{ID: "avatar-link-a", TenantID: "tenant-a", AttachmentID: "avatar-a", ResourceType: system.AccountProfileAttachmentResourceType, ResourceID: "user-a", Field: system.AccountProfileAvatarField}).Error; err != nil {
		t.Fatal(err)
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

	defaults, err := svc.Get(ctx("user-a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.(system.SettingDefinitionView).Revision != 0 || defaults.(system.SettingDefinitionView).Source != "default" {
		t.Fatalf("defaults=%#v", defaults)
	}
	payload := json.RawMessage(`{"revision":0,"values":{"preferred_address_override":"老板","timezone":"Asia/Shanghai","locale":"zh-CN","response_style":"concise","date_format":"YYYY-MM-DD","time_format":"24h","auto_memory_enabled":false}}`)
	updated, err := svc.Update(ctx("user-a"), payload)
	if err != nil {
		t.Fatal(err)
	}
	if updated.(system.SettingDefinitionView).Revision != 1 {
		t.Fatalf("updated=%#v", updated)
	}
	if _, err := svc.Update(ctx("user-a"), payload); appErrorCode(err) != errs.CodeConflict {
		t.Fatalf("stale revision=%v", err)
	}
	other, err := svc.Get(ctx("user-b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.(system.SettingDefinitionView).Values["preferred_address_override"] != "" {
		t.Fatal("private preference leaked to another user")
	}
	badTZ := json.RawMessage(`{"revision":1,"values":{"preferred_address_override":"","timezone":"Mars/Base","locale":"zh-CN","response_style":"standard","date_format":"YYYY-MM-DD","time_format":"24h","auto_memory_enabled":true}}`)
	if _, err := svc.Update(ctx("user-a"), badTZ); appErrorCode(err) != errs.CodeValidation {
		t.Fatalf("invalid timezone=%v", err)
	}
	prefs, err := svc.Preferences(ctx("user-a"))
	if err != nil {
		t.Fatal(err)
	}
	if prefs.PreferredAddressOverride != "老板" || prefs.AutoMemoryEnabled {
		t.Fatalf("typed prefs=%#v", prefs)
	}

	userService := system.NewAccountService(testDB, system.NewAuthService(testDB))
	userService.SetAttachmentLinker(application.AttachmentResourceLinker)
	updatedProfile, err := userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Updated"}`))
	if err != nil {
		t.Fatal(err)
	}
	if updatedProfile.(system.AccountSelfProfileView).DisplayName != "Alice Updated" {
		t.Fatalf("updated self profile=%#v", updatedProfile)
	}
	if updatedProfile.(system.AccountSelfProfileView).AvatarAttachmentID != nil {
		t.Fatalf("legacy profile update unexpectedly changed avatar: %#v", updatedProfile)
	}
	updatedProfile, err = userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Updated","avatar_attachment_id":"avatar-a"}`))
	if err != nil {
		t.Fatal(err)
	}
	avatarID := updatedProfile.(system.AccountSelfProfileView).AvatarAttachmentID
	if avatarID == nil || *avatarID != "avatar-a" {
		t.Fatalf("avatar was not saved: %#v", updatedProfile)
	}
	if _, err := userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Updated","avatar_attachment_id":"avatar-b"}`)); appErrorCode(err) != errs.CodeValidation {
		t.Fatalf("other user's avatar must be rejected: %v", err)
	}
	// One call binds and writes atomically: no pre-existing link is required.
	updatedProfile, err = userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Updated","avatar_attachment_id":"avatar-c"}`))
	if err != nil {
		t.Fatalf("unbound own image must succeed in one call: %v", err)
	}
	if avatarID := updatedProfile.(system.AccountSelfProfileView).AvatarAttachmentID; avatarID == nil || *avatarID != "avatar-c" {
		t.Fatalf("avatar was not saved atomically: %#v", updatedProfile)
	}
	var atomicLinks int64
	if err := fixtureDB().Table("attachment_links").Where("tenant_id = ? AND attachment_id = ? AND resource_type = ? AND resource_id = ? AND field = ?", "tenant-a", "avatar-c", system.AccountProfileAttachmentResourceType, "user-a", system.AccountProfileAvatarField).Count(&atomicLinks).Error; err != nil || atomicLinks != 1 {
		t.Fatalf("atomic bind did not commit exactly one link: count=%d err=%v", atomicLinks, err)
	}
	if _, err := userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Replay","avatar_attachment_id":"avatar-c"}`)); err != nil {
		t.Fatalf("same link replay must still update profile: %v", err)
	}
	if err := fixtureDB().Table("attachment_links").Where("tenant_id = ? AND attachment_id = ? AND resource_type = ? AND resource_id = ? AND field = ?", "tenant-a", "avatar-c", system.AccountProfileAttachmentResourceType, "user-a", system.AccountProfileAvatarField).Count(&atomicLinks).Error; err != nil || atomicLinks != 1 {
		t.Fatalf("same link replay duplicated link: count=%d err=%v", atomicLinks, err)
	}
	rollback := errors.New("business write failed")
	imageLinks := application.AttachmentResourceLinker.(attachment.ImageResourceLinker)
	if err := testDB.WithContext(ctx("user-a")).Transaction(func(tx *gorm.DB) error {
		if _, err := attachment.EnsureBoundImage(ctx("user-a"), tx, imageLinks, attachment.ResourceLinkRequest{AttachmentID: "avatar-rollback", ResourceType: system.AccountProfileAttachmentResourceType, ResourceID: "user-a", Field: system.AccountProfileAvatarField}); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("expected business write rollback: %v", err)
	}
	var rolledBackLinks int64
	if err := fixtureDB().Table("attachment_links").Where("tenant_id=? AND attachment_id=?", "tenant-a", "avatar-rollback").Count(&rolledBackLinks).Error; err != nil || rolledBackLinks != 0 {
		t.Fatalf("failed business write left link: count=%d err=%v", rolledBackLinks, err)
	}
	// A non-image must roll back the whole write, leaving no half-bound state.
	if _, err := userService.UpdateSelfProfile(ctx("user-a"), json.RawMessage(`{"display_name":"Alice Rolled Back","avatar_attachment_id":"avatar-doc"}`)); appErrorCode(err) != errs.CodeValidation {
		t.Fatalf("non-image avatar must be rejected: %v", err)
	}
	var rolledBack model.TenantAccount
	if err := fixtureDB().Raw("SELECT * FROM tenant_accounts WHERE tenant_id = ? AND id = ?", "tenant-a", "user-a").Scan(&rolledBack).Error; err != nil {
		t.Fatal(err)
	}
	if rolledBack.DisplayName != "Alice Replay" {
		t.Fatalf("failed avatar write must roll back display_name: %s", rolledBack.DisplayName)
	}
	var docLinks int64
	if err := fixtureDB().Table("attachment_links").Where("tenant_id = ? AND attachment_id = ?", "tenant-a", "avatar-doc").Count(&docLinks).Error; err != nil || docLinks != 0 {
		t.Fatalf("rejected avatar left a link behind: count=%d err=%v", docLinks, err)
	}
	if err := application.AttachmentPolicies.Allow(ctx("user-a"), system.AccountProfileAttachmentResourceType, "tenant-a", "user-a", "user-a", system.AccountProfileAvatarField); err != nil {
		t.Fatalf("self avatar policy rejected owner: %v", err)
	}
	if err := application.AttachmentPolicies.Allow(ctx("user-a"), system.AccountProfileAttachmentResourceType, "tenant-a", "user-a", "user-b", system.AccountProfileAvatarField); err == nil {
		t.Fatal("self avatar policy allowed another user's resource")
	}
	var alice, bob model.TenantAccount
	if err := fixtureDB().Raw("SELECT * FROM tenant_accounts WHERE tenant_id = ? AND id = ?", "tenant-a", "user-a").Scan(&alice).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixtureDB().Raw("SELECT * FROM tenant_accounts WHERE tenant_id = ? AND id = ?", "tenant-a", "user-b").Scan(&bob).Error; err != nil {
		t.Fatal(err)
	}
	if alice.DisplayName != "Alice Replay" || bob.DisplayName != "Bob" {
		t.Fatalf("self update escaped owner boundary: alice=%q bob=%q", alice.DisplayName, bob.DisplayName)
	}
	currentHash, err := bcrypt.GenerateFromPassword([]byte("Current@123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixtureDB().Exec("UPDATE tenant_accounts SET password_hash = ? WHERE tenant_id = ? AND id = ?", string(currentHash), "tenant-a", "user-a").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := userService.UpdateSelfPassword(ctx("user-a"), json.RawMessage(`{"current_password":"wrong","new_password":"Next@1234"}`)); appErrorCode(err) != errs.CodeInvalidCredentials {
		t.Fatalf("wrong current password=%v", err)
	}
	if _, err := userService.UpdateSelfPassword(ctx("user-a"), json.RawMessage(`{"current_password":"Current@123","new_password":"weak"}`)); appErrorCode(err) != errs.CodeValidation {
		t.Fatalf("weak new password=%v", err)
	}
	result, err := userService.UpdateSelfPassword(ctx("user-a"), json.RawMessage(`{"current_password":"Current@123","new_password":"Next@1234"}`))
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["reauthentication_required"] != true {
		t.Fatalf("password update result=%#v", result)
	}
	if err := fixtureDB().Raw("SELECT * FROM tenant_accounts WHERE tenant_id = ? AND id = ?", "tenant-a", "user-a").Scan(&alice).Error; err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(alice.PasswordHash), []byte("Next@1234")) != nil {
		t.Fatal("new password was not persisted")
	}
	if alice.AuthVersion != 2 {
		t.Fatalf("auth_version=%d want 2", alice.AuthVersion)
	}
}
