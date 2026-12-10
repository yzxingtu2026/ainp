package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/mcpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	attachmentjobs "github.com/yzxingtu2026/ainp/platform/modules/system/attachments/jobs"
	attachmentmodel "github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
	systemmodel "github.com/yzxingtu2026/ainp/platform/modules/system/model"
)

func TestAttachmentWorkerProcessHelper(t *testing.T) {
	if os.Getenv("AINP_ATTACHMENT_WORKER_HELPER") != "1" {
		t.Skip("invoked by attachment API integration test")
	}
	dsn, storeDir, id := os.Getenv("AINP_ATTACHMENT_WORKER_DSN"), os.Getenv("AINP_ATTACHMENT_WORKER_STORE"), os.Getenv("AINP_ATTACHMENT_WORKER_ID")
	if dsn == "" || storeDir == "" || id == "" {
		t.Fatal("worker configuration incomplete")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: storeDir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(&config.Config{}, db, nil, nil)
	a.Storage = store
	a.TransferTokens, err = attachment.NewTransferTokenService("test-secret-for-attachments", "ainp")
	if err != nil {
		t.Fatal(err)
	}
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = system.Register(a); err != nil {
		t.Fatal(err)
	}
	handler, ok := a.Jobs.Registry.Handler(system.TypeGenerateThumb)
	if !ok {
		t.Fatal("thumbnail worker handler missing")
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true, Client: "worker-test"})
	fixture, err := tenant.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	var ready outbox.Event
	if err := fixture.Where("event_type = ? AND aggregate_id = ?", attachmentjobs.EventAttachmentReadyV1, id).First(&ready).Error; err != nil {
		t.Fatal(err)
	}
	if err = handler.Handle(ctx, job.Envelope{TenantID: "tenant-a", ActorID: "user-a", Realm: auth.RealmTenant}, ready.PayloadJSON, thumbTestReporter{}); err != nil {
		t.Fatal(err)
	}
}

func TestAttachmentAPITransferAndWorkerAcrossProcesses(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_attach_process_" + uuid.NewString()[:8]
	if err = db.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	testDSN := dsn + " search_path=" + schema
	testDB, err := database.Open(testDSN)
	if err != nil {
		t.Fatal(err)
	}
	if err = system.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	if err = outbox.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	if err = testDB.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err = testDB.Create(&systemmodel.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "admin", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(t.TempDir(), "shared-objects")
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: storeDir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := attachment.NewTransferTokenService("test-secret-for-attachments", "ainp")
	if err != nil {
		t.Fatal(err)
	}
	appAPI := app.New(&config.Config{}, testDB, nil, nil)
	appAPI.Storage, appAPI.TransferTokens = store, tokens
	appAPI.Outbox, err = outbox.NewRuntime(testDB, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	appAPI.Jobs, err = job.NewRuntime(testDB, job.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = system.Register(appAPI); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true, Permissions: []string{system.ActionAttachmentUploadPrepare}})
	svc := system.NewAttachmentService(testDB, store, tokens, appAPI.AttachmentPolicies, nil)
	svc.SetOutboxWriter(appAPI.Outbox.Writer)
	payload := mustPNG(t, 320, 240)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	system.RegisterAttachmentTransferRoutes(router, svc)
	server := mcpserver.NewActionServer(appAPI.Actions, nil)
	mcpHTTP := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{DisableLocalhostProtection: true})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			// The OAuth adapter supplies this trusted context in production. Scope
			// enforcement and Action execution remain in the real MCP adapter.
			trusted := mcpserver.ContextWithPrincipalForTest(ctx, map[string]bool{mcpserver.ScopeWrite: true})
			mcpHTTP.ServeHTTP(w, r.WithContext(trusted))
			return
		}
		router.ServeHTTP(w, r)
	}))
	defer api.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "attachment-process-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: api.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	prepared, err := session.CallTool(ctx, &mcp.CallToolParams{Name: mcpserver.MCPToolName(system.ActionAttachmentUploadPrepare), Arguments: map[string]any{"original_name": "process.png", "content_type": "image/png", "size": len(payload)}})
	if err != nil || prepared.IsError {
		t.Fatalf("API MCP prepare failed: %v", err)
	}
	encoded, err := json.Marshal(prepared.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Result system.TransferPrepareView `json:"result"`
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	view := result.Result
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, api.URL+view.UploadURL, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+view.Token)
	req.Header.Set("Content-Type", "image/png")
	resp, err := api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	responseBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || envelopeCode(responseBody) != 0 {
		t.Fatalf("API transfer failed: %v %s", err, responseBody)
	}
	worker := exec.Command(os.Args[0], "-test.run=^TestAttachmentWorkerProcessHelper$", "-test.timeout=3m")
	worker.Env = append(os.Environ(), "AINP_ATTACHMENT_WORKER_HELPER=1", "AINP_ATTACHMENT_WORKER_DSN="+testDSN, "AINP_ATTACHMENT_WORKER_STORE="+storeDir, "AINP_ATTACHMENT_WORKER_ID="+view.Attachment.ID)
	if output, err := worker.CombinedOutput(); err != nil {
		t.Fatalf("worker process failed: %v\n%s", err, output)
	}
	tenantDB, err := tenant.TenantDB(ctx, testDB)
	if err != nil {
		t.Fatal(err)
	}
	attachments, _ := tenant.NewTenantRepository[attachmentmodel.Attachment](tenantDB)
	row, err := attachments.GetByID(view.Attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.GetThumbStatus() != status.AttachmentThumbReady || row.ThumbObjectKey == "" {
		t.Fatalf("worker did not persist thumbnail result: %#v", row)
	}
	rc, _, err := store.Open(ctx, row.ThumbObjectKey)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var first [2]byte
	if _, err = rc.Read(first[:]); err != nil || !bytes.Equal(first[:], []byte{0xff, 0xd8}) {
		t.Fatalf("worker thumbnail is not JPEG: %x %v", first, err)
	}
}
