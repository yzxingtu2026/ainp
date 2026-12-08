package tests

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
)

// The assistant must learn that one profile_update call binds the avatar itself,
// and rejections must say what to do next instead of a bare English string.
func TestProfileAvatarGuidanceReachesModelAndUser(t *testing.T) {
	if err := i18n.LoadDir(filepath.Join("..", "i18n")); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{i18n.LangZhCN, i18n.LangEn} {
		message := i18n.T(lang, "system.profile_avatar_not_image")
		if !strings.Contains(message, "image") {
			t.Fatalf("%s avatar rejection must explain the image requirement: %s", lang, message)
		}
		if translated := i18n.T(lang, "system.profile_avatar_unavailable"); translated == "" || translated == "system.profile_avatar_unavailable" {
			t.Fatalf("%s missing avatar unavailable translation", lang)
		}
	}

	application := app.New(&config.Config{}, openOutboxTestDB(t), nil, nil)
	attachStorage(t, application)
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	profileUpdate, ok := application.Actions.Get(system.ActionProfileUpdate)
	if !ok || profileUpdate.Meta.AI == nil || !strings.Contains(profileUpdate.Meta.AI.Summary, "自动绑定") {
		t.Fatalf("profile_update must state that one call binds the avatar: %#v", profileUpdate.Meta.AI)
	}
	bind, ok := application.Actions.Get(system.ActionAttachmentBind)
	if !ok || bind.Meta.AI == nil {
		t.Fatal("attachment bind is not exposed")
	}
	if !strings.Contains(bind.Meta.AI.Summary, "system.profile_update") {
		t.Fatalf("bind summary must point the avatar case at profile_update: %s", bind.Meta.AI.Summary)
	}
	if !strings.Contains(bind.Meta.AI.Summary, "system.account_profile/avatar") || !strings.Contains(bind.Meta.AI.Summary, "system.tenant_brand/logo") {
		t.Fatalf("registered policy fields were not projected into bind search text: %s", bind.Meta.AI.Summary)
	}
	if len(profileUpdate.Meta.AI.DynamicReferences) != 1 || !profileUpdate.Meta.AI.DynamicReferences[0].RequireEvidence || profileUpdate.Meta.AI.DynamicReferences[0].DiscoveryAction != system.ActionAttachmentGet {
		t.Fatalf("avatar write must require attachment evidence: %#v", profileUpdate.Meta.AI.DynamicReferences)
	}
	if sources := profileUpdate.Meta.AI.DynamicReferences[0].AdditionalEvidence; len(sources) != 1 || sources[0].Action != system.ActionAttachmentBind || sources[0].ValueField != "attachment_id" {
		t.Fatalf("avatar bind evidence must be limited to the supplied attachment ID: %#v", sources)
	}
	if err := application.Actions.ValidateDynamicReferences(); err != nil {
		t.Fatalf("attachment evidence resolver is not registered: %v", err)
	}
	var tagged bool
	for _, tag := range bind.Meta.AI.Tags {
		if tag == "头像" {
			tagged = true
		}
	}
	if !tagged {
		t.Fatalf("bind must be searchable by avatar: %#v", bind.Meta.AI.Tags)
	}
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(bind.Meta.AI.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"attachment_id", "resource_type", "resource_id", "field"} {
		if strings.TrimSpace(schema.Properties[field].Description) == "" {
			t.Fatalf("bind field %s has no model-facing description", field)
		}
	}
	if !strings.Contains(schema.Properties["resource_type"].Description, "system.account_profile") {
		t.Fatalf("resource_type description must name the avatar resource: %s", schema.Properties["resource_type"].Description)
	}
}
