package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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
)

func TestAttachmentEmptyTextUploadAndDownload(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_attach_empty_" + uuid.NewString()[:8]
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
	if err := testDB.Create(&model.TenantAccount{
		ID: "user-a", TenantID: "tenant-a", Username: "admin-a", PasswordHash: "x", Status: status.ActivationEnabled,
	}).Error; err != nil {
		t.Fatal(err)
	}
	sessionTokens, err := auth.NewTokenService("test-secret-for-attachments", "ainp", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, testDB, nil, sessionTokens)
	attachStorage(t, application)
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	svc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant,
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true,
		Permissions: []string{system.ActionAttachmentUploadPrepare, system.ActionAttachmentDownloadPrepare},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	system.RegisterAttachmentTransferRoutes(router, svc)
	emptySum := sha256.Sum256(nil)

	for _, testCase := range []struct {
		name        string
		contentType string
	}{
		{name: "empty.txt", contentType: "text/plain"},
		{name: "empty.md", contentType: "text/markdown"},
	} {
		prepared, err := svc.UploadPrepare(ctx, json.RawMessage(fmt.Sprintf(
			`{"original_name":%q,"content_type":%q,"size":0}`, testCase.name, testCase.contentType,
		)))
		if err != nil {
			t.Fatalf("empty %s prepare err=%v", testCase.contentType, err)
		}
		prep := prepared.(system.TransferPrepareView)
		uploadReq := httptest.NewRequest(http.MethodPut, prep.UploadURL, bytes.NewReader(nil))
		uploadReq.Header.Set("Authorization", "Bearer "+prep.Token)
		uploadReq.Header.Set("Content-Type", testCase.contentType)
		uploadResp := httptest.NewRecorder()
		router.ServeHTTP(uploadResp, uploadReq)
		if code := envelopeCode(uploadResp.Body.Bytes()); code != 0 {
			t.Fatalf("empty %s upload status=%d code=%d body=%s", testCase.contentType, uploadResp.Code, code, uploadResp.Body.String())
		}
		downPrepRaw, err := svc.DownloadPrepare(ctx, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID)))
		if err != nil {
			t.Fatalf("empty %s download prepare err=%v", testCase.contentType, err)
		}
		downPrep := downPrepRaw.(system.TransferPrepareView)
		if downPrep.Attachment.Status != string(status.AttachmentReady) || downPrep.Attachment.Size != 0 ||
			downPrep.Attachment.SHA256 != hex.EncodeToString(emptySum[:]) || downPrep.Attachment.ContentType != testCase.contentType {
			t.Fatalf("empty %s attachment = %#v", testCase.contentType, downPrep.Attachment)
		}
		downloadReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
		downloadReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
		downloadResp := httptest.NewRecorder()
		router.ServeHTTP(downloadResp, downloadReq)
		if downloadResp.Code != http.StatusOK || downloadResp.Body.Len() != 0 {
			t.Fatalf("empty %s download status=%d body=%q", testCase.contentType, downloadResp.Code, downloadResp.Body.String())
		}
	}

	for _, payload := range []string{
		`{"original_name":"empty.pdf","content_type":"application/pdf","size":0}`,
		`{"original_name":"empty.txt","content_type":"text/plain","size":0,"transport":"multipart"}`,
		`{"original_name":"neg.txt","content_type":"text/plain","size":-1}`,
	} {
		if _, err := svc.UploadPrepare(ctx, json.RawMessage(payload)); appErrorCode(err) != errs.CodeValidation {
			t.Fatalf("prepare %s must stay rejected, err=%v", payload, err)
		}
	}
}
