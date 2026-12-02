package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/platformresource"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	systemmodel "github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

func TestPlatformResourceContractsEnforceTenantPolicyStateAndAudit(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_platform_resource_" + uuid.NewString()[:8]
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	auditor := audit.NewGormRecorder(db)
	if err := auditor.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	for _, row := range []tenant.Tenant{{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}, {ID: "tenant-b", Name: "B", Status: status.ActivationEnabled}} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []systemmodel.TenantAccount{
		{ID: "actor-a", TenantID: "tenant-a", Username: "actor-a", DisplayName: "Actor A", PasswordHash: "x", Status: status.ActivationEnabled, AuthVersion: 1},
		{ID: "target-a", TenantID: "tenant-a", Username: "target-a", DisplayName: "Target A", PasswordHash: "x", Status: status.ActivationEnabled, AuthVersion: 1},
		{ID: "actor-b", TenantID: "tenant-b", Username: "actor-b", DisplayName: "Actor B", PasswordHash: "x", Status: status.ActivationEnabled, AuthVersion: 1},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	application := app.New(&config.Config{}, db, auditor, nil)
	attachStorage(t, application)
	const resourcePermission = "orders:read"
	if err := application.AttachmentPolicies.Register(attachment.FuncPolicy{Type: "example.order", Fn: func(ctx context.Context, _, _, resourceID, _ string) error {
		if !auth.MustFromContext(ctx).HasPermission(resourcePermission) || resourceID == "denied" {
			return platformresource.ErrForbidden
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	if err := application.PlatformResources.Validate(); err != nil {
		t.Fatal(err)
	}

	ctxA := platformResourceContext("tenant-a", "actor-a", resourcePermission, "orders:manage")
	ctxAOther := platformResourceContext("tenant-a", "target-a", resourcePermission, "orders:manage")
	ctxAWrongKind := platformResourceContext("tenant-a", "actor-a", resourcePermission, "orders:manage")
	wrongKindAuth, _ := auth.FromContext(ctxAWrongKind)
	wrongKindAuth.Principal.Kind = auth.PrincipalKind("example.operator")
	ctxADenied := platformResourceContext("tenant-a", "actor-a")
	ctxB := platformResourceContext("tenant-b", "actor-b", resourcePermission, "orders:manage")
	payload := []byte("controlled-platform-resource")
	svc := system.NewAttachmentService(db, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)
	prepared, err := svc.UploadPrepare(ctxA, []byte(fmt.Sprintf(`{"original_name":"contract.txt","content_type":"text/plain","size":%d}`, len(payload))))
	if err != nil {
		t.Fatal(err)
	}
	prep := prepared.(system.TransferPrepareView)
	claims, err := svc.ParseTransferToken(prep.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompleteUpload(ctxA, claims, bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	ownedRequest := platformresource.OwnedUploadOpenRequest{AttachmentID: prep.Attachment.ID, MaxBytes: int64(len(payload))}
	ownedContent, err := application.PlatformResources.Attachments.OpenOwnedUpload(ctxA, ownedRequest)
	if err != nil {
		t.Fatal(err)
	}
	ownedPayload, err := io.ReadAll(ownedContent.Reader)
	closeErr := ownedContent.Reader.Close()
	if err != nil || closeErr != nil || !bytes.Equal(ownedPayload, payload) {
		t.Fatalf("owned upload read payload=%q err=%v close_err=%v", ownedPayload, err, closeErr)
	}
	if ownedContent.Metadata.Size != int64(len(payload)) || ownedContent.Metadata.ContentType != "text/plain" || ownedContent.Metadata.Variant != platformresource.AttachmentVariantOriginal {
		t.Fatalf("unexpected owned upload metadata: %#v", ownedContent.Metadata)
	}
	for name, testCase := range map[string]struct {
		ctx     context.Context
		request platformresource.OwnedUploadOpenRequest
		wantErr error
	}{
		"same tenant other principal":  {ctx: ctxAOther, request: ownedRequest, wantErr: platformresource.ErrUnavailable},
		"same id other principal kind": {ctx: ctxAWrongKind, request: ownedRequest, wantErr: platformresource.ErrUnavailable},
		"cross tenant":                 {ctx: ctxB, request: ownedRequest, wantErr: platformresource.ErrUnavailable},
		"missing authentication":       {ctx: context.Background(), request: ownedRequest, wantErr: platformresource.ErrForbidden},
		"size budget exceeded":         {ctx: ctxA, request: platformresource.OwnedUploadOpenRequest{AttachmentID: prep.Attachment.ID, MaxBytes: int64(len(payload) - 1)}, wantErr: platformresource.ErrUnavailable},
	} {
		t.Run("owned upload "+name, func(t *testing.T) {
			if content, openErr := application.PlatformResources.Attachments.OpenOwnedUpload(testCase.ctx, testCase.request); !errors.Is(openErr, testCase.wantErr) || content != nil {
				if content != nil {
					_ = content.Reader.Close()
				}
				t.Fatalf("content=%#v err=%v", content, openErr)
			}
		})
	}
	if err := db.WithContext(ctxAWrongKind).Transaction(func(tx *gorm.DB) error {
		_, bindErr := svc.BindResource(ctxAWrongKind, tx, attachment.ResourceLinkRequest{AttachmentID: prep.Attachment.ID, ResourceType: "example.order", ResourceID: "wrong-kind-order", Field: "documents"})
		return bindErr
	}); err == nil {
		t.Fatal("same principal id with a different kind must not bind the upload")
	}
	if err := db.Exec(`CREATE TABLE example_orders (id varchar(64) PRIMARY KEY, tenant_id varchar(64) NOT NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		if createErr := tx.Exec(`INSERT INTO example_orders (id, tenant_id) VALUES (?, ?)`, "order-1", "tenant-a").Error; createErr != nil {
			return createErr
		}
		_, bindErr := svc.BindResource(ctxA, tx, attachment.ResourceLinkRequest{AttachmentID: prep.Attachment.ID, ResourceType: "example.order", ResourceID: "order-1", Field: "documents"})
		return bindErr
	}); err != nil {
		t.Fatal(err)
	}

	request := platformresource.AttachmentOpenRequest{AttachmentID: prep.Attachment.ID, Binding: platformresource.AttachmentBindingQuery{ResourceType: "example.order", ResourceID: "order-1", Field: "documents"}}
	content, err := application.PlatformResources.Attachments.Open(ctxA, request)
	if err != nil {
		t.Fatal(err)
	}
	if content.Metadata.Size != int64(len(payload)) || content.Metadata.ContentType != "text/plain" || content.Metadata.Variant != platformresource.AttachmentVariantOriginal {
		t.Fatalf("unexpected attachment metadata: %#v", content.Metadata)
	}
	_ = content.Reader.Close()
	if exists, err := application.PlatformResources.Attachments.BindingExists(ctxA, request); err != nil || !exists {
		t.Fatalf("binding exists=%v err=%v", exists, err)
	}
	if _, err := application.PlatformResources.Attachments.Open(ctxADenied, request); !errors.Is(err, platformresource.ErrForbidden) {
		t.Fatalf("policy denial err=%v", err)
	}
	if _, err := application.PlatformResources.Attachments.Open(ctxB, request); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("cross-tenant attachment err=%v", err)
	}
	thumb := request
	thumb.Variant = platformresource.AttachmentVariantThumb
	if _, err := application.PlatformResources.Attachments.Open(ctxA, thumb); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("missing variant err=%v", err)
	}
	tdb, err := tenant.TenantDB(ctxA, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := tenant.TenantExec(tdb, `WITH scoped AS (SELECT id FROM attachments WHERE tenant_id = ? AND id = ?)
UPDATE attachments SET status = ? WHERE id IN (SELECT id FROM scoped)`, prep.Attachment.ID, status.AttachmentFailed); err != nil {
		t.Fatal(err)
	}
	if _, err := application.PlatformResources.Attachments.Open(ctxA, request); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("non-ready attachment err=%v", err)
	}
	if _, err := application.PlatformResources.Attachments.OpenOwnedUpload(ctxA, ownedRequest); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("non-ready owned upload err=%v", err)
	}
	type storedAttachment struct{ ObjectKey string }
	storedRows, err := tenant.TenantRaw[storedAttachment](tdb, "SELECT object_key FROM attachments WHERE tenant_id = ? AND id = ? LIMIT 1", prep.Attachment.ID)
	if err != nil || len(storedRows) != 1 {
		t.Fatal(err)
	}
	if err := tenant.TenantExec(tdb, `WITH scoped AS (SELECT id FROM attachments WHERE tenant_id = ? AND id = ?)
UPDATE attachments SET status = ? WHERE id IN (SELECT id FROM scoped)`, prep.Attachment.ID, status.AttachmentReady); err != nil {
		t.Fatal(err)
	}
	if err := application.Storage.Delete(ctxA, storedRows[0].ObjectKey); err != nil {
		t.Fatal(err)
	}
	if _, err := application.PlatformResources.Attachments.Open(ctxA, request); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("missing object err=%v", err)
	}
	if _, err := application.PlatformResources.Attachments.OpenOwnedUpload(ctxA, ownedRequest); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("missing owned upload object err=%v", err)
	}

	target := auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "target-a"}
	projection, err := application.PlatformResources.Principals.Get(ctxA, target)
	if err != nil || projection.DisplayName != "Target A" || !projection.Active || projection.Revision != 1 {
		t.Fatalf("principal projection=%#v err=%v", projection, err)
	}
	if _, err := application.PlatformResources.Principals.Get(ctxB, target); !errors.Is(err, platformresource.ErrUnavailable) {
		t.Fatalf("cross-tenant principal err=%v", err)
	}
	if _, err := application.PlatformResources.Principals.Invalidate(ctxADenied, platformresource.PrincipalInvalidation{Principal: target, ExpectedRevision: 1, RequiredPermission: "orders:manage", Reason: "member disabled"}); !errors.Is(err, platformresource.ErrForbidden) {
		t.Fatalf("missing invalidation permission err=%v", err)
	}

	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, invalidateErr := application.PlatformResources.Principals.Invalidate(ctxA, platformresource.PrincipalInvalidation{Principal: target, ExpectedRevision: 1, RequiredPermission: "orders:manage", Reason: "member disabled"})
			results <- invalidateErr
		}()
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for result := range results {
		switch {
		case result == nil:
			successes++
		case errors.Is(result, platformresource.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent invalidation error: %v", result)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent invalidation successes=%d conflicts=%d", successes, conflicts)
	}
	var auditCount int64
	if err := db.Model(&audit.Record{}).Where("tenant_id = ? AND action_id = ? AND resource_id = ?", "tenant-a", "system.platform_resource_principal_invalidate", "target-a").Count(&auditCount).Error; err != nil || auditCount != 1 {
		t.Fatalf("audit count=%d err=%v", auditCount, err)
	}
}

func platformResourceContext(tenantID, principalID string, permissions ...string) context.Context {
	return auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: tenantID, PrincipalID: principalID, Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: principalID}, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, RequestID: uuid.NewString(), Client: "test", Permissions: permissions})
}

func TestAttachmentResourceLinkCleanupContract(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_link_cleanup_" + uuid.NewString()[:8]
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	for _, row := range []tenant.Tenant{{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}, {ID: "tenant-b", Name: "B", Status: status.ActivationEnabled}} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	application := app.New(&config.Config{}, db, nil, nil)
	attachStorage(t, application)
	if err := application.AttachmentPolicies.RegisterCleanup(attachment.FuncCleanupPolicy{Type: "example.order", Fn: func(ctx context.Context, tenantID, _, resourceID string, _ []string) error {
		ac := auth.MustFromContext(ctx)
		if tenantID != ac.TenantID || !ac.HasPermission("orders:cleanup") || resourceID == "denied" {
			return platformresource.ErrForbidden
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	ctxA := platformResourceContext("tenant-a", "admin-a", "orders:cleanup")
	ctxDenied := platformResourceContext("tenant-a", "actor-a")
	ctxB := platformResourceContext("tenant-b", "admin-b", "orders:cleanup")
	attachmentRepo := func(ctx context.Context) *tenant.Repository[systemmodel.Attachment] {
		t.Helper()
		tdb, repoErr := tenant.TenantDB(ctx, db)
		if repoErr != nil {
			t.Fatal(repoErr)
		}
		repo, repoErr := tenant.NewTenantRepository[systemmodel.Attachment](tdb)
		if repoErr != nil {
			t.Fatal(repoErr)
		}
		return repo
	}
	linkRepo := func(ctx context.Context) *tenant.Repository[systemmodel.AttachmentLink] {
		t.Helper()
		tdb, repoErr := tenant.TenantDB(ctx, db)
		if repoErr != nil {
			t.Fatal(repoErr)
		}
		repo, repoErr := tenant.NewTenantRepository[systemmodel.AttachmentLink](tdb)
		if repoErr != nil {
			t.Fatal(repoErr)
		}
		return repo
	}
	for _, row := range []systemmodel.Attachment{
		{ID: "ready", TenantID: "tenant-a", Provider: "local", ObjectKey: "ready", OriginalName: "ready.txt", ContentType: "text/plain", Status: status.AttachmentReady, UploaderID: "actor-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "pending", TenantID: "tenant-a", Provider: "local", ObjectKey: "pending", OriginalName: "pending.txt", ContentType: "text/plain", Status: status.AttachmentPending, UploaderID: "actor-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "failed", TenantID: "tenant-a", Provider: "local", ObjectKey: "failed", OriginalName: "failed.txt", ContentType: "text/plain", Status: status.AttachmentFailed, UploaderID: "actor-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "deleting", TenantID: "tenant-a", Provider: "local", ObjectKey: "deleting", OriginalName: "deleting.txt", ContentType: "text/plain", Status: status.AttachmentDeleting, UploaderID: "actor-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "soft-deleted", TenantID: "tenant-a", Provider: "local", ObjectKey: "soft", OriginalName: "soft.txt", ContentType: "text/plain", Status: status.AttachmentReady, UploaderID: "actor-a", UploaderKind: string(auth.PrincipalKindAccount)},
		{ID: "other-tenant", TenantID: "tenant-b", Provider: "local", ObjectKey: "other", OriginalName: "other.txt", ContentType: "text/plain", Status: status.AttachmentReady, UploaderID: "actor-b", UploaderKind: string(auth.PrincipalKindAccount)},
	} {
		createCtx := ctxA
		if row.TenantID == "tenant-b" {
			createCtx = ctxB
		}
		if err := attachmentRepo(createCtx).Create(&row); err != nil {
			t.Fatal(err)
		}
	}
	createLink := func(id, tenantID, attachmentID, resourceID, field string) {
		t.Helper()
		createCtx := ctxA
		if tenantID == "tenant-b" {
			createCtx = ctxB
		}
		if err := linkRepo(createCtx).Create(&systemmodel.AttachmentLink{ID: id, TenantID: tenantID, AttachmentID: attachmentID, ResourceType: "example.order", ResourceID: resourceID, Field: field}); err != nil {
			t.Fatal(err)
		}
	}
	createLink("ready-link", "tenant-a", "ready", "order-1", "documents")
	createLink("pending-link", "tenant-a", "pending", "order-1", "documents")
	createLink("failed-link", "tenant-a", "failed", "order-1", "documents")
	createLink("deleting-link", "tenant-a", "deleting", "order-1", "images")
	createLink("soft-link", "tenant-a", "soft-deleted", "order-1", "documents")
	createLink("orphan-link", "tenant-a", "missing-row", "order-1", "documents")
	createLink("shared-attachment-link", "tenant-a", "ready", "order-2", "documents")
	createLink("other-tenant-link", "tenant-b", "other-tenant", "order-1", "documents")
	if deleted := attachmentRepo(ctxA).DeleteWhere("id = ?", "soft-deleted"); deleted.Error != nil || deleted.RowsAffected != 1 {
		err := deleted.Error
		if err == nil {
			err = fmt.Errorf("soft delete affected %d rows", deleted.RowsAffected)
		}
		t.Fatal(err)
	}
	scopes := []attachment.ResourceLinkCleanupScope{{ResourceType: "example.order", ResourceID: "order-1"}}
	var cleanup attachment.ResourceLinkCleanupResult
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		var cleanupErr error
		cleanup, cleanupErr = application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, scopes)
		return cleanupErr
	}); err != nil || cleanup.Deleted != 6 || cleanup.Missing != 0 {
		t.Fatalf("mixed cleanup result=%#v err=%v", cleanup, err)
	}
	if countLinks(t, db, "tenant-a", "ready", "order-2") != 1 || countLinks(t, db, "tenant-b", "other-tenant", "order-1") != 1 {
		t.Fatal("cleanup deleted a link outside the resource scope")
	}
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		var cleanupErr error
		cleanup, cleanupErr = application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, scopes)
		return cleanupErr
	}); err != nil || cleanup.Deleted != 0 || cleanup.Missing != 1 {
		t.Fatalf("idempotent cleanup result=%#v err=%v", cleanup, err)
	}
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		_, cleanupErr := application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, []attachment.ResourceLinkCleanupScope{scopes[0], scopes[0]})
		return cleanupErr
	}); err == nil {
		t.Fatal("duplicate scopes must be rejected")
	}
	createLink("field-doc", "tenant-a", "ready", "field-order", "documents")
	createLink("field-image", "tenant-a", "pending", "field-order", "images")
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		got, cleanupErr := application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, []attachment.ResourceLinkCleanupScope{{ResourceType: "example.order", ResourceID: "field-order", Fields: []string{"documents"}}})
		if cleanupErr == nil && (got.Deleted != 1 || got.Missing != 0) {
			t.Fatalf("field cleanup result=%#v", got)
		}
		return cleanupErr
	}); err != nil || countLinks(t, db, "tenant-a", "pending", "field-order") != 1 {
		t.Fatalf("field-scoped cleanup err=%v", err)
	}
	createLink("rollback-ready", "tenant-a", "ready", "rollback", "documents")
	createLink("rollback-failed", "tenant-a", "failed", "denied", "documents")
	rollbackScopes := []attachment.ResourceLinkCleanupScope{
		{ResourceType: "example.order", ResourceID: "rollback"},
		{ResourceType: "example.order", ResourceID: "denied"},
	}
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		_, cleanupErr := application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, rollbackScopes)
		return cleanupErr
	}); err == nil || countLinks(t, db, "tenant-a", "ready", "rollback") != 1 || countLinks(t, db, "tenant-a", "failed", "denied") != 1 {
		t.Fatal("policy denial must roll back the complete cleanup batch")
	}
	if err := db.WithContext(ctxDenied).Transaction(func(tx *gorm.DB) error {
		_, cleanupErr := application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxDenied, tx, []attachment.ResourceLinkCleanupScope{{ResourceType: "example.order", ResourceID: "rollback"}})
		return cleanupErr
	}); err == nil || countLinks(t, db, "tenant-a", "ready", "rollback") != 1 {
		t.Fatal("cleanup permission denial must preserve the link")
	}
	if err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
		_, cleanupErr := application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, []attachment.ResourceLinkCleanupScope{{ResourceType: "unregistered.type", ResourceID: "x"}})
		return cleanupErr
	}); err == nil {
		t.Fatal("unregistered cleanup policy must be denied")
	}
	createLink("concurrent-link", "tenant-a", "pending", "concurrent", "documents")
	results := make(chan attachment.ResourceLinkCleanupResult, 2)
	errorsCh := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var got attachment.ResourceLinkCleanupResult
			err := db.WithContext(ctxA).Transaction(func(tx *gorm.DB) error {
				var cleanupErr error
				got, cleanupErr = application.PlatformResources.AttachmentLinks.UnbindByResourceScopes(ctxA, tx, []attachment.ResourceLinkCleanupScope{{ResourceType: "example.order", ResourceID: "concurrent"}})
				return cleanupErr
			})
			results <- got
			errorsCh <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatalf("concurrent cleanup failed: %v", err)
		}
	}
	deleted, missing := 0, 0
	for got := range results {
		deleted += got.Deleted
		missing += got.Missing
	}
	if deleted != 1 || missing != 1 {
		t.Fatalf("concurrent cleanup deleted=%d missing=%d", deleted, missing)
	}
}

func countLinks(t *testing.T, db *gorm.DB, tenantID, attachmentID, resourceID string) int64 {
	t.Helper()
	tdb, err := tenant.TenantDB(platformResourceContext(tenantID, "link-counter"), db)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := tenant.NewTenantRepository[systemmodel.AttachmentLink](tdb)
	if err != nil {
		t.Fatal(err)
	}
	count, err := repo.Where("attachment_id=? AND resource_id=?", attachmentID, resourceID).Count()
	if err != nil {
		t.Fatal(err)
	}
	return count
}
