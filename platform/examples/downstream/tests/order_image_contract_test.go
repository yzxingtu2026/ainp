package downstream_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ainp-downstream/composition"
	downstreammigrations "example.com/ainp-downstream/migrations"
	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

func TestOrderImageActionAtomicContract(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_order_image_" + uuid.NewString()[:8]
	if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	disabled := false
	cfg := &config.Config{
		Database: config.DatabaseConfig{DSN: dsn + " search_path=" + schema},
		Auth:     config.AuthConfig{JWT: config.JWTConfig{Secret: "order-image-test-secret", Issuer: "ainp-test", TTL: "15m"}, RefreshTTL: "720h"},
		AI:       config.AIConfig{CredentialEncryptionKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="},
		Storage:  config.StorageConfig{Provider: "local", Local: config.StorageLocalConfig{RootDir: t.TempDir()}},
		Outbox:   config.OutboxConfig{Enabled: &disabled}, Jobs: config.JobsConfig{Enabled: &disabled},
	}
	p, err := host.OpenInstalled(context.Background(), cfg, host.WithModules(composition.Modules...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.App.Outbox = nil; _ = p.Close() })
	orderMigration, err := downstreammigrations.FS().ReadFile("0001_orders.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.DB.Exec(string(orderMigration)).Error; err != nil {
		t.Fatal(err)
	}
	fixtureDB := func() *gorm.DB {
		db, migrationErr := tenant.MigrationDB(p.DB)
		if migrationErr != nil {
			t.Fatal(migrationErr)
		}
		return db
	}
	if err := fixtureDB().Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"alice", "bob"} {
		if err := fixtureDB().Exec(`INSERT INTO tenant_accounts
			(id, tenant_id, username, password_hash, status, auth_version, created_at, updated_at)
			VALUES (?, 'tenant-a', ?, 'x', ?, 1, now(), now())`, user, user, status.ActivationEnabled).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct{ id, owner, mime string }{
		{"own-image", "alice", "image/png"}, {"other-image", "bob", "image/png"}, {"document", "alice", "application/pdf"},
	} {
		item := model.Attachment{ID: row.id, TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/" + row.id, OriginalName: row.id, ContentType: row.mime, Size: 10, Status: status.AttachmentReady, UploaderID: row.owner, UploaderKind: string(auth.PrincipalKindAccount)}
		if err := fixtureDB().Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}
	registered, ok := p.App.Actions.Get("orders.create_with_image")
	if !ok || registered.Meta.AI == nil || len(registered.Meta.AI.DynamicReferences) != 1 || !registered.Meta.AI.DynamicReferences[0].RequireEvidence {
		t.Fatalf("order image action lacks evidence contract: %#v", registered)
	}
	bind, ok := p.App.Actions.Get(system.ActionAttachmentBind)
	if !ok || bind.Meta.AI == nil || !strings.Contains(bind.Meta.AI.Summary, "example.order/image") {
		t.Fatalf("order policy is absent from bind search projection: %#v", bind.Meta.AI)
	}
	actor := &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "alice", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "alice"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Permissions: []string{"orders:create", "orders:read"}, IdempotencyKey: "order-image-1"}
	ctx := auth.WithContext(context.Background(), actor)
	catalogActor := *actor
	catalogActor.Permissions = []string{"orders:create", "workflow.node_catalog"}
	result, err := p.App.Actions.Invoke(auth.WithContext(ctx, &catalogActor), "workflow.node_catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	encodedCatalog, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var projected struct {
		Actions []struct {
			ID        string          `json:"action_id"`
			Input     json.RawMessage `json:"input_schema"`
			Output    json.RawMessage `json:"output_schema"`
			Candidate bool            `json:"event_trigger_candidate"`
		}
	}
	if err := json.Unmarshal(encodedCatalog, &projected); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range projected.Actions {
		if item.ID == "orders.list" || strings.HasPrefix(item.ID, "demo.") {
			t.Fatalf("inaccessible or unassembled action: %s", item.ID)
		}
		if item.ID == "orders.create_with_image" {
			found = item.Candidate && strings.Contains(string(item.Input), `"title":"附件标识"`) && strings.Contains(string(item.Output), `"title":"订单标识"`)
		}
	}
	if !found {
		t.Fatal("missing downstream workflow projection or Chinese schema titles")
	}
	input := json.RawMessage(`{"attachment_id":"own-image"}`)
	created, err := p.App.Actions.Invoke(ctx, "orders.create_with_image", input)
	if err != nil {
		t.Fatalf("one-call order image write failed: %v", err)
	}
	var order struct {
		ID string `json:"id"`
	}
	encoded, _ := json.Marshal(created)
	if err := json.Unmarshal(encoded, &order); err != nil || order.ID == "" {
		t.Fatalf("invalid order result: %s, %v", encoded, err)
	}
	count := func(table, condition string, args ...any) int64 {
		var n int64
		if err := p.DB.Raw("SELECT count(*) FROM "+table+" WHERE "+condition, args...).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("downstream_orders", "tenant_id=? AND id=?", "tenant-a", order.ID) != 1 || count("attachment_links", "tenant_id=? AND attachment_id=? AND resource_type=? AND resource_id=? AND field=?", "tenant-a", "own-image", "example.order", order.ID, "image") != 1 {
		t.Fatal("one action must commit both order and image link")
	}
	replayed, err := p.App.Actions.Invoke(ctx, "orders.create_with_image", input)
	replayJSON, _ := json.Marshal(replayed)
	var replayOrder struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(replayJSON, &replayOrder)
	if err != nil || replayOrder.ID != order.ID || count("downstream_orders", "tenant_id=?", "tenant-a") != 1 || count("attachment_links", "tenant_id=?", "tenant-a") != 1 {
		t.Fatalf("same idempotency key must replay one order and one link: %s, %v", replayJSON, err)
	}
	if err := p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, bindErr := attachment.EnsureBoundImage(ctx, tx, p.App.PlatformResources.AttachmentLinks, attachment.ResourceLinkRequest{AttachmentID: "own-image", ResourceType: "example.order", ResourceID: order.ID, Field: "image"})
		return bindErr
	}); err != nil || count("attachment_links", "tenant_id=? AND resource_id=?", "tenant-a", order.ID) != 1 {
		t.Fatalf("same link replay must be idempotent: %v", err)
	}
	const rollbackID = "rolled-back-order"
	if err := p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tdb, tenantErr := tenant.TenantDB(ctx, tx)
		if tenantErr != nil {
			return tenantErr
		}
		if tenantErr = tenant.TenantExec(tdb, `INSERT INTO downstream_orders (tenant_id, id, created_at) VALUES (?, ?, now())`, rollbackID); tenantErr != nil {
			return tenantErr
		}
		if _, tenantErr = attachment.EnsureBoundImage(ctx, tx, p.App.PlatformResources.AttachmentLinks, attachment.ResourceLinkRequest{AttachmentID: "own-image", ResourceType: "example.order", ResourceID: rollbackID, Field: "image"}); tenantErr != nil {
			return tenantErr
		}
		return fmt.Errorf("simulate subsequent business failure")
	}); err == nil || count("downstream_orders", "tenant_id=? AND id=?", "tenant-a", rollbackID) != 0 || count("attachment_links", "tenant_id=? AND resource_id=?", "tenant-a", rollbackID) != 0 {
		t.Fatalf("failed transaction must roll back both order and link: %v", err)
	}
	for _, rejected := range []struct{ id, key string }{{"document", "attachment.image_required"}, {"other-image", "attachment.image_owner_required"}} {
		// Exercise the action handler so the shared image validator reports its
		// precise reason; tool evidence rejects unknown IDs earlier in the path.
		_, err := registered.Handler(ctx, json.RawMessage(fmt.Sprintf(`{"attachment_id":%q}`, rejected.id)))
		appErr, ok := errs.AsAppError(err)
		if !ok || appErr.Code != errs.CodeValidation || appErr.Key() != rejected.key {
			t.Fatalf("%s rejection=%v", rejected.id, err)
		}
		if count("downstream_orders", "tenant_id=?", "tenant-a") != 1 || count("attachment_links", "tenant_id=?", "tenant-a") != 1 {
			t.Fatalf("%s rejection left a partial write", rejected.id)
		}
	}
	if err := p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, bindErr := attachment.EnsureBoundImage(ctx, tx, p.App.PlatformResources.AttachmentLinks, attachment.ResourceLinkRequest{AttachmentID: "own-image", ResourceType: "unregistered.order", ResourceID: order.ID, Field: "image"})
		return bindErr
	}); err == nil {
		t.Fatal("unregistered policy accepted image binding")
	} else if appErr, ok := errs.AsAppError(err); !ok || appErr.Key() != "attachment.binding_policy_required" {
		t.Fatalf("unregistered policy has no actionable error: %v", err)
	}
}

func TestOrderImageActionableGuidanceTranslations(t *testing.T) {
	if err := i18n.LoadDir(filepath.Join("..", "..", "..", "i18n")); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{i18n.LangZhCN, i18n.LangEn} {
		for _, key := range []string{"attachment.image_required", "attachment.image_owner_required", "attachment.binding_policy_required", "attachment.binding_denied"} {
			if message := i18n.T(lang, key); message == key || len(message) < 16 {
				t.Fatalf("%s %s lacks actionable guidance: %q", lang, key, message)
			}
		}
	}
}
