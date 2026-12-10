package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/mcpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/middleware"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	aimodule "github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
)

func TestAttachmentUploadBindDownloadRangeAndIsolation(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_attach_" + uuid.NewString()[:8]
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
	for _, row := range []tenant.Tenant{
		{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled},
		{ID: "tenant-b", Name: "B", Status: status.ActivationEnabled},
	} {
		if err := testDB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []model.TenantAccount{
		{ID: "user-a", TenantID: "tenant-a", Username: "admin-a", PasswordHash: "x", Status: status.ActivationEnabled},
		{ID: "user-a2", TenantID: "tenant-a", Username: "peer-a", PasswordHash: "x", Status: status.ActivationEnabled},
		{ID: "user-b", TenantID: "tenant-b", Username: "admin-b", PasswordHash: "x", Status: status.ActivationEnabled},
	} {
		if err := testDB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	sessionTokens, err := auth.NewTokenService("test-secret-for-attachments", "ainp", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, testDB, nil, sessionTokens)
	attachStorage(t, application)
	const resourceReadPermission = "demo.task.attachment_read"
	denied := 0
	policyChecks := 0
	if err := application.AttachmentPolicies.Register(attachment.FuncPolicy{
		Type: "demo.task",
		Fn: func(ctx context.Context, _, userID, resourceID, _ string) error {
			policyChecks++
			if !auth.MustFromContext(ctx).HasPermission(resourceReadPermission) {
				return fmt.Errorf("missing resource permission")
			}
			if resourceID == "task-deny" {
				denied++
				return fmt.Errorf("denied")
			}
			if userID == "" {
				return fmt.Errorf("missing user")
			}
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	svc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)

	perms := []string{
		system.ActionAttachmentUploadPrepare, system.ActionAttachmentDownloadPrepare,
		system.ActionAttachmentBind, system.ActionAttachmentUnbind,
		system.ActionAttachmentListByResource, system.ActionAttachmentDelete, resourceReadPermission,
	}
	ctxA := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant,
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true, Permissions: perms,
	})
	ctxA2 := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a2", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a2"}, Realm: auth.RealmTenant,
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true, Permissions: perms,
	})
	ctxB := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-b", PrincipalID: "user-b", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-b"}, Realm: auth.RealmTenant,
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true, Permissions: perms,
	})
	ctxA2WithoutResourcePermission := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a2", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a2"}, Realm: auth.RealmTenant,
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true,
		Permissions: []string{system.ActionAttachmentDownloadPrepare},
	})

	payload := []byte("hello-attachment-range-0123456789")
	prepared, err := svc.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
		`{"original_name":"note.txt","content_type":"text/plain","size":%d}`, len(payload),
	)))
	if err != nil {
		t.Fatal(err)
	}
	prep := prepared.(system.TransferPrepareView)
	if prep.Attachment.Status != string(status.AttachmentPending) || prep.Token == "" || prep.UploadURL == "" || prep.Method != http.MethodPut || prep.Transport != attachment.TransferTransportRaw || prep.FieldName != "" {
		t.Fatalf("prepare = %#v", prep)
	}
	if _, err := svc.DownloadPrepare(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); appErrorCode(err) != errs.CodeNotFound {
		t.Fatalf("pending attachment download prepare err=%v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(
		middleware.RequestID(),
		middleware.AcceptLanguage(),
		middleware.Auth(middleware.AuthOptions{
			Tokens: application.Tokens, Authorization: application.Authorization, ClientSurfaces: application.ClientSurfaces,
		}),
	)
	system.RegisterAttachmentTransferRoutes(router, svc)
	uploadReq := httptest.NewRequest(http.MethodPut, prep.UploadURL, bytes.NewReader(payload))
	uploadReq.Header.Set("Authorization", "Bearer "+prep.Token)
	uploadReq.Header.Set("Content-Type", "text/plain")
	uploadResp := httptest.NewRecorder()
	router.ServeHTTP(uploadResp, uploadReq)
	if code := envelopeCode(uploadResp.Body.Bytes()); code != 0 {
		t.Fatalf("upload status=%d code=%d body=%s", uploadResp.Code, code, uploadResp.Body.String())
	}
	if _, err := svc.DownloadPrepare(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); err != nil {
		t.Fatalf("unbound uploader download prepare err=%v", err)
	}

	// upload token one-shot / not pending after success
	replayReq := httptest.NewRequest(http.MethodPut, prep.UploadURL, bytes.NewReader(payload))
	replayReq.Header.Set("Authorization", "Bearer "+prep.Token)
	replayResp := httptest.NewRecorder()
	router.ServeHTTP(replayResp, replayReq)
	if code := envelopeCode(replayResp.Body.Bytes()); code == 0 {
		t.Fatalf("expected upload token replay rejection, body=%s", replayResp.Body.String())
	}

	if _, err := svc.Bind(ctxA, json.RawMessage(fmt.Sprintf(
		`{"attachment_id":%q,"resource_type":"unknown.type","resource_id":"x","field":"file"}`, prep.Attachment.ID,
	))); appErrorCode(err) != errs.CodeForbidden {
		t.Fatalf("unregistered resource bind err=%v", err)
	}
	if _, err := svc.Bind(ctxA, json.RawMessage(fmt.Sprintf(
		`{"attachment_id":%q,"resource_type":"demo.task","resource_id":"task-deny","field":"file"}`, prep.Attachment.ID,
	))); appErrorCode(err) != errs.CodeForbidden {
		t.Fatalf("policy deny bind err=%v", err)
	}
	if denied == 0 {
		t.Fatal("expected access policy invoked")
	}
	if _, err := svc.Bind(ctxA, json.RawMessage(fmt.Sprintf(
		`{"attachment_id":%q,"resource_type":"demo.task","resource_id":"task-1","field":"file"}`, prep.Attachment.ID,
	))); err != nil {
		t.Fatal(err)
	}

	listed, err := svc.ListByResource(ctxA, json.RawMessage(`{"resource_type":"demo.task","resource_id":"task-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	items := listed.(map[string]any)["items"].([]system.AttachmentView)
	if len(items) != 1 || items[0].ID != prep.Attachment.ID || items[0].Status != string(status.AttachmentReady) {
		t.Fatalf("list = %#v", listed)
	}
	adminList, err := svc.List(ctxA, json.RawMessage(`{"scope":"mine","page":1,"page_size":20}`))
	if err != nil {
		t.Fatal(err)
	}
	adminPage := adminList.(pagination.Result[system.AttachmentView])
	if len(adminPage.Items) != 1 || adminPage.Items[0].UploaderName != "admin-a" {
		t.Fatalf("attachment uploader names = %#v", adminPage.Items)
	}
	toolActor := *auth.MustFromContext(ctxA)
	toolActor.ToolInvocationID = "tool-invocation-attachment-get"
	toolDetail, err := svc.Get(auth.WithContext(context.Background(), &toolActor), json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID)))
	if err != nil {
		t.Fatal(err)
	}
	encodedToolDetail, _ := json.Marshal(toolDetail)
	for _, forbidden := range []string{"object_key", "provider", "download_url", "token", "base64"} {
		if strings.Contains(strings.ToLower(string(encodedToolDetail)), forbidden) {
			t.Fatalf("attachment_get Tool result exposes %q: %s", forbidden, encodedToolDetail)
		}
	}

	if _, err := svc.DownloadPrepare(ctxB, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); appErrorCode(err) != errs.CodeNotFound {
		t.Fatalf("cross-tenant download prepare err=%v", err)
	}
	if _, err := svc.DownloadPrepare(ctxA2WithoutResourcePermission, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); appErrorCode(err) != errs.CodeForbidden {
		t.Fatalf("permission policy must reject download prepare, err=%v", err)
	}

	checksBeforePrepare := policyChecks
	downPrepRaw, err := svc.DownloadPrepare(ctxA2, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID)))
	if err != nil {
		t.Fatal(err)
	}
	downPrep := downPrepRaw.(system.TransferPrepareView)
	documentRequest := aimodelruntime.DocumentResolveRequest{AttachmentID: prep.Attachment.ID, Revision: downPrep.Attachment.SHA256, Purpose: "model_input"}
	document, err := svc.ResolveDocument(ctxA2, documentRequest)
	if err != nil || len(document.Sections) != 1 || !strings.Contains(document.Sections[0].Text, "hello-attachment-range") || document.ParserVersion == "" {
		t.Fatalf("document resolve = %#v, %v", document, err)
	}
	if _, err = svc.ResolveDocument(ctxA2WithoutResourcePermission, documentRequest); documentErrorCategory(err) != aimodelruntime.DocumentUnavailable {
		t.Fatalf("resource policy must reject document resolve, err=%v", err)
	}
	if _, err = svc.ResolveDocument(ctxB, documentRequest); documentErrorCategory(err) != aimodelruntime.DocumentUnavailable {
		t.Fatalf("cross-tenant document resolve must fail closed, err=%v", err)
	}
	inspected, err := svc.ContentInspect(ctxA2, system.AttachmentContentInspectRequest{AttachmentID: prep.Attachment.ID, AttachmentRevision: downPrep.Attachment.SHA256, Question: "attachment"})
	if err != nil {
		t.Fatal(err)
	}
	inspection := inspected.(system.AttachmentContentInspectResult)
	if inspection.ContentKind != "document" || inspection.Status != system.InspectStatusReady || !inspection.Untrusted || inspection.AttachmentRevision != downPrep.Attachment.SHA256 || len(inspection.Observations) != 1 || !strings.Contains(inspection.Observations[0].Text, "hello-attachment-range") {
		t.Fatalf("unexpected document inspection: %#v", inspection)
	}
	if _, err = svc.ContentInspect(ctxB, system.AttachmentContentInspectRequest{AttachmentID: prep.Attachment.ID, AttachmentRevision: downPrep.Attachment.SHA256}); inspectErrorCategory(err) != "attachment_unavailable" {
		t.Fatalf("cross-tenant inspection category=%q err=%v", inspectErrorCategory(err), err)
	}
	if _, err = svc.ContentInspect(ctxA2WithoutResourcePermission, system.AttachmentContentInspectRequest{AttachmentID: prep.Attachment.ID, AttachmentRevision: downPrep.Attachment.SHA256}); inspectErrorCategory(err) != "attachment_unavailable" {
		t.Fatalf("revoked inspection category=%q err=%v", inspectErrorCategory(err), err)
	}
	if _, err = svc.ContentInspect(ctxA2, system.AttachmentContentInspectRequest{AttachmentID: prep.Attachment.ID, AttachmentRevision: "stale-revision"}); inspectErrorCategory(err) != "attachment_revision_changed" {
		t.Fatalf("stale inspection category=%q err=%v", inspectErrorCategory(err), err)
	}
	if err = aimodule.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	toolRegistry := aitool.NewRegistry()
	if err = toolRegistry.RegisterProvider(&aitool.ActionProvider{Actions: application.Actions}, &aitool.ActionExecutor{Actions: application.Actions}); err != nil {
		t.Fatal(err)
	}
	if err = toolRegistry.Refresh(ctxA2); err != nil {
		t.Fatal(err)
	}
	toolSigner, err := aitool.NewHandleSigner(strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	toolService := aimodule.NewToolService(testDB, toolRegistry, toolSigner, nil)
	conversationID := "conversation-attachment-inspect"
	runID := "run-attachment-inspect-tool"
	toolScopeActor := *auth.MustFromContext(ctxA2)
	toolScopeActor.SessionID = "session-attachment-inspect"
	toolCtx := auth.WithContext(context.Background(), &toolScopeActor)
	deniedToolActor := *auth.MustFromContext(ctxA2WithoutResourcePermission)
	deniedToolActor.SessionID = toolScopeActor.SessionID
	deniedToolCtx := auth.WithContext(context.Background(), &deniedToolActor)
	toolScope := aimodule.ToolScope{
		ID: "scope-attachment-inspect", TenantID: "tenant-a", PrincipalID: "user-a2", PrincipalKind: string(auth.PrincipalKindAccount),
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: string(auth.RealmTenant), SessionID: toolScopeActor.SessionID, AgentRunID: &runID, ConversationID: &conversationID,
		AllowedSourcesJSON: json.RawMessage(`["action"]`), AllowedCapabilitiesJSON: json.RawMessage(`["system"]`), AllowedToolsJSON: json.RawMessage(`[]`), LoadedToolsJSON: json.RawMessage(`[]`), ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	contracts, err := aimodule.NewBuiltinAgentContractRegistry()
	if err != nil {
		t.Fatal(err)
	}
	contract, ok := contracts.Get("system.operations", "1.0.0")
	if !ok {
		t.Fatal("system.operations contract is not registered")
	}
	toolScope.AllowedSourcesJSON, _ = json.Marshal(contract.AllowedToolSources)
	toolScope.AllowedCapabilitiesJSON, _ = json.Marshal(contract.AllowedToolCapabilities)
	scopeRun := aimodule.AgentRun{ID: runID, TenantID: toolScope.TenantID, UserID: toolScope.PrincipalID, SessionID: toolScope.SessionID, ConversationID: conversationID, AgentVersionID: "attachment-test-version", Status: "running", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: runID}
	if err = tenant.GuardedDB(testDB).WithContext(toolCtx).Create(&scopeRun).Error; err != nil {
		t.Fatal(err)
	}
	if err = tenant.GuardedDB(testDB).WithContext(toolCtx).Create(&toolScope).Error; err != nil {
		t.Fatal(err)
	}
	searchedTools, err := toolService.Search(toolCtx, aimodule.ToolSearchRequest{ScopeID: toolScope.ID, Query: "查看附件内容", Capability: "system", Source: aitool.SourceAction, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	inspectToolID := "action:" + system.ActionAttachmentContentInspect
	foundInspectTool := false
	for _, candidate := range searchedTools.(aimodule.ToolSearchResponse).Items {
		if candidate.ID == inspectToolID {
			foundInspectTool = true
			break
		}
	}
	if !foundInspectTool {
		t.Fatalf("system.operations scope did not discover %s: %#v", inspectToolID, searchedTools)
	}
	uploadPrepareToolID := "action:" + system.ActionAttachmentUploadPrepare
	uploadSearch, err := toolService.Search(toolCtx, aimodule.ToolSearchRequest{ScopeID: toolScope.ID, Query: uploadPrepareToolID, Capability: "system", Source: aitool.SourceAction, Limit: 10})
	if err != nil || !registryHasMatch(uploadSearch.(aimodule.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == uploadPrepareToolID }) {
		t.Fatalf("system.operations Contract scope did not discover %s: %#v %v", uploadPrepareToolID, uploadSearch, err)
	}
	bindToolID := "action:" + system.ActionAttachmentBind
	bindSearch, err := toolService.Search(toolCtx, aimodule.ToolSearchRequest{ScopeID: toolScope.ID, Query: bindToolID, Capability: "system", Source: aitool.SourceAction, Limit: 10})
	if err != nil || !registryHasMatch(bindSearch.(aimodule.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == bindToolID }) {
		t.Fatalf("authorized binding tool missing: %#v %v", bindSearch, err)
	}
	deniedScopeResult, deniedScopeErr := toolService.Search(deniedToolCtx, aimodule.ToolSearchRequest{ScopeID: toolScope.ID, Query: bindToolID, Capability: "system", Source: aitool.SourceAction, Limit: 10})
	if deniedScopeErr != nil || registryHasMatch(deniedScopeResult.(aimodule.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == "action:"+system.ActionAttachmentBind }) {
		t.Fatalf("Contract ToolScope leaked a permission-protected Action: result=%#v err=%v", deniedScopeResult, deniedScopeErr)
	}
	loadedTools, err := toolService.Load(toolCtx, aimodule.ToolLoadRequest{ScopeID: toolScope.ID, ToolIDs: []string{inspectToolID}})
	if err != nil {
		t.Fatal(err)
	}
	loadedInspect := loadedTools.(aimodule.ToolLoadResponse)
	if len(loadedInspect.Tools) != 1 || loadedInspect.Tools[0].Definition.ID != inspectToolID {
		t.Fatalf("unexpected loaded inspection tool: %#v", loadedInspect)
	}
	inspectArguments := json.RawMessage(fmt.Sprintf(`{"attachment_id":%q,"attachment_revision":%q,"question":"attachment"}`, prep.Attachment.ID, downPrep.Attachment.SHA256))
	toolResultValue, err := toolService.Execute(toolCtx, aimodule.ToolExecuteRequest{Handle: loadedInspect.Tools[0].Handle, ToolCallID: "inspect-tool-authorized", Arguments: inspectArguments})
	if err != nil {
		t.Fatal(err)
	}
	toolResult := toolResultValue.(*aitool.Result)
	toolInspection, ok := toolResult.Data.(map[string]any)
	toolObservations, observationsOK := toolInspection["observations"].([]any)
	if toolResult.Status != "completed" || !ok || toolInspection["untrusted"] != true || toolInspection["content_kind"] != "document" || !observationsOK || len(toolObservations) != 1 {
		t.Fatalf("unexpected authorized inspection Tool result: %#v", toolResult)
	}
	deniedToolResult, deniedToolErr := toolService.Execute(deniedToolCtx, aimodule.ToolExecuteRequest{Handle: loadedInspect.Tools[0].Handle, ToolCallID: "inspect-tool-revoked", Arguments: inspectArguments})
	if deniedToolErr != nil {
		t.Fatal(deniedToolErr)
	}
	deniedResult, _ := deniedToolResult.(*aitool.Result)
	if deniedResult == nil || deniedResult.Status != "failed" || deniedResult.ErrorCategory != "attachment_unavailable" {
		t.Fatalf("revoked actor inspection Tool result: %#v", deniedResult)
	}
	if err = prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	imagePayload, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	imagePrepared, err := svc.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
		`{"original_name":"invoice.png","content_type":"image/png","size":%d}`, len(imagePayload),
	)))
	if err != nil {
		t.Fatal(err)
	}
	imagePrep := imagePrepared.(system.TransferPrepareView)
	imageUpload := httptest.NewRequest(http.MethodPut, imagePrep.UploadURL, bytes.NewReader(imagePayload))
	imageUpload.Header.Set("Authorization", "Bearer "+imagePrep.Token)
	imageUpload.Header.Set("Content-Type", "image/png")
	imageUploadResponse := httptest.NewRecorder()
	router.ServeHTTP(imageUploadResponse, imageUpload)
	if code := envelopeCode(imageUploadResponse.Body.Bytes()); code != 0 {
		t.Fatalf("image upload code=%d body=%s", code, imageUploadResponse.Body.String())
	}
	imageDownload, err := svc.DownloadPrepare(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, imagePrep.Attachment.ID)))
	if err != nil {
		t.Fatal(err)
	}
	imageRevision := imageDownload.(system.TransferPrepareView).Attachment.SHA256
	vision := &attachmentInspectGenerationRuntime{}
	svc.SetModelRuntimeProvider(func() aimodelruntime.GenerationRuntime { return vision })
	visionActor := *auth.MustFromContext(ctxA)
	visionActor.AgentRunID = "run-attachment-inspect"
	visionCtx := aimodelruntime.WithModelAlias(auth.WithContext(context.Background(), &visionActor), "agent-vision")
	imageInspected, err := svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{
		AttachmentID: imagePrep.Attachment.ID, AttachmentRevision: imageRevision, Question: "What is the total?",
	})
	if err != nil {
		t.Fatal(err)
	}
	imageInspection := imageInspected.(system.AttachmentContentInspectResult)
	if imageInspection.ContentKind != "image" || !imageInspection.Untrusted || len(imageInspection.Observations) != 1 || imageInspection.Observations[0].Text != "A visible invoice total of 100.00." {
		t.Fatalf("unexpected image inspection: %#v", imageInspection)
	}
	if vision.request.ModelAlias != "agent-vision" || vision.request.Metadata["agent_run_id"] != "run-attachment-inspect" || vision.request.EnableTools || vision.request.ToolScopeID != "" {
		t.Fatalf("unexpected vision runtime request: %#v", vision.request)
	}
	if parts := vision.request.Messages[0].Content; len(parts) != 2 || parts[1].ImageAttachmentID != imagePrep.Attachment.ID || parts[1].AttachmentRevision != imageRevision {
		t.Fatalf("vision attachment reference changed: %#v", vision.request.Messages)
	}
	vision.err = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Message: "vision unsupported"}
	if _, err = svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{AttachmentID: imagePrep.Attachment.ID, AttachmentRevision: imageRevision}); inspectErrorCategory(err) != "capability_not_supported" {
		t.Fatalf("unsupported vision category=%q err=%v", inspectErrorCategory(err), err)
	}
	vision.err = errs.ValidationKey("ai.model.vision_not_supported", "model does not support vision")
	if _, err = svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{AttachmentID: imagePrep.Attachment.ID, AttachmentRevision: imageRevision}); inspectErrorCategory(err) != "capability_not_supported" {
		t.Fatalf("resolver vision rejection category=%q err=%v", inspectErrorCategory(err), err)
	}
	visionAppErr, _ := errs.AsAppError(err)
	if visionAppErr == nil || visionAppErr.Code != errs.CodeValidation || !strings.Contains(visionAppErr.Message, "agent-vision") || !strings.Contains(visionAppErr.Message, "ai.deployment_update") {
		t.Fatalf("vision rejection must stay recoverable with actionable guidance, err=%v", err)
	}
	vision.err = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "image attachment revision changed"}
	if _, err = svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{AttachmentID: imagePrep.Attachment.ID, AttachmentRevision: imageRevision}); inspectErrorCategory(err) != "attachment_revision_changed" {
		t.Fatalf("runtime revision drift category=%q err=%v", inspectErrorCategory(err), err)
	}
	staleRequest := documentRequest
	staleRequest.Revision = "stale-revision"
	if _, err = svc.ResolveDocument(ctxA2, staleRequest); documentErrorCategory(err) != aimodelruntime.DocumentUnavailable {
		t.Fatalf("stale document revision must fail closed, err=%v", err)
	}
	if policyChecks != checksBeforePrepare+10 {
		t.Fatalf("download, document, and inspection policy checks=%d want=%d", policyChecks, checksBeforePrepare+10)
	}
	checksAfterPrepare := policyChecks

	for _, invalid := range []struct {
		name       string
		path       string
		input      attachment.IssueTransferInput
		wantStatus int
		wantCode   int
	}{
		{
			name: "cross tenant", path: downPrep.DownloadURL,
			input:      attachment.IssueTransferInput{TenantID: "tenant-b", PrincipalID: "user-b", AttachmentID: prep.Attachment.ID, Op: attachment.OpDownload, Variant: "original", Size: int64(len(payload)), TTL: time.Minute},
			wantStatus: http.StatusOK, wantCode: errs.CodeNotFound,
		},
		{
			name: "operation mismatch", path: downPrep.DownloadURL,
			input:      attachment.IssueTransferInput{TenantID: "tenant-a", PrincipalID: "user-a2", AttachmentID: prep.Attachment.ID, Op: attachment.OpUpload, Size: int64(len(payload)), TTL: time.Minute},
			wantStatus: http.StatusForbidden, wantCode: errs.CodeForbidden,
		},
		{
			name: "size mismatch", path: downPrep.DownloadURL,
			input:      attachment.IssueTransferInput{TenantID: "tenant-a", PrincipalID: "user-a2", AttachmentID: prep.Attachment.ID, Op: attachment.OpDownload, Variant: "original", Size: int64(len(payload) + 1), TTL: time.Minute},
			wantStatus: http.StatusForbidden, wantCode: errs.CodeForbidden,
		},
		{
			name: "attachment id mismatch", path: "/api/v1/attachments/transfer/other-attachment",
			input:      attachment.IssueTransferInput{TenantID: "tenant-a", PrincipalID: "user-a2", AttachmentID: prep.Attachment.ID, Op: attachment.OpDownload, Variant: "original", Size: int64(len(payload)), TTL: time.Minute},
			wantStatus: http.StatusForbidden, wantCode: errs.CodeForbidden,
		},
	} {
		t.Run("download token "+invalid.name, func(t *testing.T) {
			token, _, _, issueErr := application.TransferTokens.Issue(invalid.input)
			if issueErr != nil {
				t.Fatal(issueErr)
			}
			req := httptest.NewRequest(http.MethodGet, invalid.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			if resp.Code != invalid.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", resp.Code, invalid.wantStatus, resp.Body.String())
			}
			if code := envelopeCode(resp.Body.Bytes()); code != invalid.wantCode {
				t.Fatalf("code=%d want=%d body=%s", code, invalid.wantCode, resp.Body.String())
			}
		})
	}
	tamperedReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	tamperedReq.Header.Set("Authorization", "Bearer "+downPrep.Token+"x")
	tamperedResp := httptest.NewRecorder()
	router.ServeHTTP(tamperedResp, tamperedReq)
	if tamperedResp.Code != http.StatusUnauthorized {
		t.Fatalf("tampered token status=%d body=%s", tamperedResp.Code, tamperedResp.Body.String())
	}
	if policyChecks != checksAfterPrepare {
		t.Fatalf("invalid transfer repeated resource access policy: checks=%d want=%d", policyChecks, checksAfterPrepare)
	}

	headReq := httptest.NewRequest(http.MethodHead, downPrep.DownloadURL, nil)
	headReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
	headResp := httptest.NewRecorder()
	router.ServeHTTP(headResp, headReq)
	if headResp.Code != http.StatusOK || headResp.Header().Get("Content-Length") != fmt.Sprintf("%d", len(payload)) {
		t.Fatalf("head status=%d len=%s", headResp.Code, headResp.Header().Get("Content-Length"))
	}
	if !strings.Contains(headResp.Header().Get("Content-Disposition"), "note.txt") {
		t.Fatalf("disposition=%q", headResp.Header().Get("Content-Disposition"))
	}
	queryReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL+"?token="+downPrep.Token, nil)
	queryResp := httptest.NewRecorder()
	router.ServeHTTP(queryResp, queryReq)
	if queryResp.Code != http.StatusOK || !bytes.Equal(queryResp.Body.Bytes(), payload) {
		t.Fatalf("query transfer status=%d body=%q", queryResp.Code, queryResp.Body.Bytes())
	}

	rangeReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	rangeReq.Header.Set("X-Attachment-Token", downPrep.Token)
	rangeReq.Header.Set("Range", "bytes=6-15")
	rangeResp := httptest.NewRecorder()
	router.ServeHTTP(rangeResp, rangeReq)
	if rangeResp.Code != http.StatusPartialContent {
		t.Fatalf("range status=%d body=%s", rangeResp.Code, rangeResp.Body.String())
	}
	got := rangeResp.Body.Bytes()
	if string(got) != string(payload[6:16]) {
		t.Fatalf("range body=%q want=%q", got, payload[6:16])
	}
	if !strings.HasPrefix(rangeResp.Header().Get("Content-Range"), "bytes 6-15/") {
		t.Fatalf("content-range=%q", rangeResp.Header().Get("Content-Range"))
	}

	fullReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	fullReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
	fullResp := httptest.NewRecorder()
	router.ServeHTTP(fullResp, fullReq)
	body, _ := io.ReadAll(fullResp.Body)
	if fullResp.Code != http.StatusOK || !bytes.Equal(body, payload) {
		t.Fatalf("full download status=%d body=%q", fullResp.Code, body)
	}
	if policyChecks != checksAfterPrepare {
		t.Fatalf("transfer repeated resource access policy: checks=%d want=%d", policyChecks, checksAfterPrepare)
	}

	if _, err := svc.Delete(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); err == nil {
		t.Fatal("expected delete blocked while linked")
	}
	if _, err := svc.Unbind(ctxA, json.RawMessage(fmt.Sprintf(
		`{"attachment_id":%q,"resource_type":"demo.task","resource_id":"task-1","field":"file"}`, prep.Attachment.ID,
	))); err != nil {
		t.Fatal(err)
	}
	checksAfterUnbind := policyChecks
	unboundReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	unboundReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
	unboundResp := httptest.NewRecorder()
	router.ServeHTTP(unboundResp, unboundReq)
	if unboundResp.Code != http.StatusOK || !bytes.Equal(unboundResp.Body.Bytes(), payload) {
		t.Fatalf("prepared token must remain valid after unbind: status=%d body=%q", unboundResp.Code, unboundResp.Body.Bytes())
	}
	if policyChecks != checksAfterUnbind {
		t.Fatalf("unbound transfer repeated resource access policy: checks=%d want=%d", policyChecks, checksAfterUnbind)
	}

	guardedDB := tenant.GuardedDB(testDB).WithContext(ctxA)
	if err := guardedDB.Model(&model.Attachment{}).Where("id = ?", prep.Attachment.ID).Update("status", status.AttachmentDeleting).Error; err != nil {
		t.Fatal(err)
	}
	deletingReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	deletingReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
	deletingResp := httptest.NewRecorder()
	router.ServeHTTP(deletingResp, deletingReq)
	if code := envelopeCode(deletingResp.Body.Bytes()); code != errs.CodeNotFound {
		t.Fatalf("deleting attachment was transferred: status=%d body=%s", deletingResp.Code, deletingResp.Body.String())
	}
	if err := guardedDB.Model(&model.Attachment{}).Where("id = ?", prep.Attachment.ID).Update("status", status.AttachmentReady).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Delete(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); err != nil {
		t.Fatal(err)
	}
	deletedReq := httptest.NewRequest(http.MethodGet, downPrep.DownloadURL, nil)
	deletedReq.Header.Set("Authorization", "Bearer "+downPrep.Token)
	deletedResp := httptest.NewRecorder()
	router.ServeHTTP(deletedResp, deletedReq)
	if code := envelopeCode(deletedResp.Body.Bytes()); code != errs.CodeNotFound {
		t.Fatalf("deleted attachment was transferred: status=%d body=%s", deletedResp.Code, deletedResp.Body.String())
	}
	if _, err := svc.DownloadPrepare(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID))); appErrorCode(err) != errs.CodeNotFound {
		t.Fatalf("deleted download prepare err=%v", err)
	}

	multipartPayload := []byte("multipart-content-from-mini-program")
	multipartPrepared, err := svc.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
		`{"original_name":"mini.txt","content_type":"text/plain","size":%d,"transport":"multipart"}`, len(multipartPayload),
	)))
	if err != nil {
		t.Fatal(err)
	}
	multipartPrep := multipartPrepared.(system.TransferPrepareView)
	if multipartPrep.Method != http.MethodPost || multipartPrep.Transport != attachment.TransferTransportMultipart || multipartPrep.FieldName != "file" {
		t.Fatalf("multipart prepare = %#v", multipartPrep)
	}
	wrongMethodReq := httptest.NewRequest(http.MethodPut, multipartPrep.UploadURL, bytes.NewReader(multipartPayload))
	wrongMethodReq.Header.Set("Authorization", "Bearer "+multipartPrep.Token)
	wrongMethodResp := httptest.NewRecorder()
	router.ServeHTTP(wrongMethodResp, wrongMethodReq)
	if code := envelopeCode(wrongMethodResp.Body.Bytes()); code == 0 {
		t.Fatalf("multipart token must reject raw PUT: %s", wrongMethodResp.Body.String())
	}
	multipartBody, multipartType := multipartFileBody(t, multipartPrep.FieldName, "untrusted-name.exe", "application/x-untrusted", multipartPayload)
	multipartReq := httptest.NewRequest(http.MethodPost, multipartPrep.UploadURL, bytes.NewReader(multipartBody))
	multipartReq.Header.Set("Authorization", "Bearer "+multipartPrep.Token)
	multipartReq.Header.Set("Content-Type", multipartType)
	multipartResp := httptest.NewRecorder()
	router.ServeHTTP(multipartResp, multipartReq)
	if code := envelopeCode(multipartResp.Body.Bytes()); code != 0 {
		t.Fatalf("multipart upload status=%d code=%d body=%s", multipartResp.Code, code, multipartResp.Body.String())
	}
	var multipartEnvelope struct {
		Data struct {
			Attachment system.AttachmentView `json:"attachment"`
		} `json:"data"`
	}
	if err := json.Unmarshal(multipartResp.Body.Bytes(), &multipartEnvelope); err != nil {
		t.Fatal(err)
	}
	if multipartEnvelope.Data.Attachment.OriginalName != "mini.txt" || multipartEnvelope.Data.Attachment.ContentType != "text/plain" {
		t.Fatalf("multipart metadata was not preserved: %#v", multipartEnvelope.Data.Attachment)
	}
	replayBody, replayType := multipartFileBody(t, multipartPrep.FieldName, "again.txt", "text/plain", multipartPayload)
	replayMultipartReq := httptest.NewRequest(http.MethodPost, multipartPrep.UploadURL, bytes.NewReader(replayBody))
	replayMultipartReq.Header.Set("Authorization", "Bearer "+multipartPrep.Token)
	replayMultipartReq.Header.Set("Content-Type", replayType)
	replayMultipartResp := httptest.NewRecorder()
	router.ServeHTTP(replayMultipartResp, replayMultipartReq)
	if code := envelopeCode(replayMultipartResp.Body.Bytes()); code == 0 {
		t.Fatalf("expected multipart token replay rejection: %s", replayMultipartResp.Body.String())
	}

	rawMismatchPrepared, err := svc.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
		`{"original_name":"raw-mismatch.txt","content_type":"text/plain","size":%d}`, len(multipartPayload),
	)))
	if err != nil {
		t.Fatal(err)
	}
	rawMismatchPrep := rawMismatchPrepared.(system.TransferPrepareView)
	rawAsMultipartBody, rawAsMultipartType := multipartFileBody(t, "file", "raw.txt", "text/plain", multipartPayload)
	rawAsMultipartReq := httptest.NewRequest(http.MethodPost, rawMismatchPrep.UploadURL, bytes.NewReader(rawAsMultipartBody))
	rawAsMultipartReq.Header.Set("Authorization", "Bearer "+rawMismatchPrep.Token)
	rawAsMultipartReq.Header.Set("Content-Type", rawAsMultipartType)
	rawAsMultipartResp := httptest.NewRecorder()
	router.ServeHTTP(rawAsMultipartResp, rawAsMultipartReq)
	if code := envelopeCode(rawAsMultipartResp.Body.Bytes()); code == 0 {
		t.Fatalf("raw token must reject multipart POST: %s", rawAsMultipartResp.Body.String())
	}

	concurrentPrepared, err := svc.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
		`{"original_name":"concurrent.txt","content_type":"text/plain","size":%d,"transport":"multipart"}`, len(multipartPayload),
	)))
	if err != nil {
		t.Fatal(err)
	}
	concurrentPrep := concurrentPrepared.(system.TransferPrepareView)
	start := make(chan struct{})
	responses := make([]*httptest.ResponseRecorder, 2)
	requestBodies := make([][]byte, len(responses))
	contentTypes := make([]string, len(responses))
	for i := range responses {
		requestBodies[i], contentTypes[i] = multipartFileBody(t, "file", "concurrent.txt", "text/plain", multipartPayload)
	}
	var wg sync.WaitGroup
	for i := range responses {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, concurrentPrep.UploadURL, bytes.NewReader(requestBodies[index]))
			req.Header.Set("Authorization", "Bearer "+concurrentPrep.Token)
			req.Header.Set("Content-Type", contentTypes[index])
			responses[index] = httptest.NewRecorder()
			<-start
			router.ServeHTTP(responses[index], req)
		}(i)
	}
	close(start)
	wg.Wait()
	successes := 0
	for _, response := range responses {
		if envelopeCode(response.Body.Bytes()) == 0 {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent multipart successes=%d bodies=%q / %q", successes, responses[0].Body.String(), responses[1].Body.String())
	}

	uploadFixture := func(service *system.AttachmentService, name, contentType string, payload []byte) system.TransferPrepareView {
		t.Helper()
		prepared, err := service.UploadPrepare(ctxA, json.RawMessage(fmt.Sprintf(
			`{"original_name":%q,"content_type":%q,"size":%d}`, name, contentType, len(payload),
		)))
		if err != nil {
			t.Fatal(err)
		}
		prep := prepared.(system.TransferPrepareView)
		upload := httptest.NewRequest(http.MethodPut, prep.UploadURL, bytes.NewReader(payload))
		upload.Header.Set("Authorization", "Bearer "+prep.Token)
		upload.Header.Set("Content-Type", contentType)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, upload)
		if code := envelopeCode(response.Body.Bytes()); code != 0 {
			t.Fatalf("%s upload code=%d body=%s", name, code, response.Body.String())
		}
		download, err := service.DownloadPrepare(ctxA, json.RawMessage(fmt.Sprintf(`{"id":%q}`, prep.Attachment.ID)))
		if err != nil {
			t.Fatal(err)
		}
		return system.TransferPrepareView{Attachment: download.(system.TransferPrepareView).Attachment}
	}

	videoPrep := uploadFixture(svc, "clip.mp4", "video/mp4", []byte("not-a-real-video"))
	if _, err = svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{AttachmentID: videoPrep.Attachment.ID, AttachmentRevision: videoPrep.Attachment.SHA256}); inspectErrorCategory(err) != "attachment_format_unsupported" {
		t.Fatalf("video inspection category=%q err=%v", inspectErrorCategory(err), err)
	}
	videoAppErr, _ := errs.AsAppError(err)
	if videoAppErr == nil || videoAppErr.Code != errs.CodeValidation || !strings.Contains(videoAppErr.Message, "视频") || !strings.Contains(videoAppErr.Message, "agent-vision") {
		t.Fatalf("video rejection must stay recoverable with actionable guidance, err=%v", err)
	}

	audioPolicy := attachment.DefaultUploadPolicy()
	audioPolicy.AllowedMIME = append(audioPolicy.AllowedMIME, "audio/mpeg")
	audioPolicy.AllowedExt = append(audioPolicy.AllowedExt, ".mp3")
	audioSvc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, attachment.StaticPolicyProvider{Policy: audioPolicy})
	audioPrep := uploadFixture(audioSvc, "voice.mp3", "audio/mpeg", []byte("not-a-real-audio"))
	if _, err = svc.ContentInspect(visionCtx, system.AttachmentContentInspectRequest{AttachmentID: audioPrep.Attachment.ID, AttachmentRevision: audioPrep.Attachment.SHA256}); inspectErrorCategory(err) != "attachment_format_unsupported" {
		t.Fatalf("audio inspection category=%q err=%v", inspectErrorCategory(err), err)
	}
	audioAppErr, _ := errs.AsAppError(err)
	if audioAppErr == nil || audioAppErr.Code != errs.CodeValidation || !strings.Contains(audioAppErr.Message, "音频") || !strings.Contains(audioAppErr.Message, "agent-vision") {
		t.Fatalf("audio rejection must stay recoverable with actionable guidance, err=%v", err)
	}
}

func TestMCPAttachmentUploadTransferContract(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_mcp_attach_" + uuid.NewString()[:8]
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
	for _, row := range []tenant.Tenant{{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}, {ID: "tenant-b", Name: "B", Status: status.ActivationEnabled}} {
		if err := testDB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []model.TenantAccount{{ID: "user-a", TenantID: "tenant-a", Username: "admin-a", PasswordHash: "x", Status: status.ActivationEnabled}, {ID: "user-b", TenantID: "tenant-b", Username: "admin-b", PasswordHash: "x", Status: status.ActivationEnabled}} {
		if err := testDB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	auditor := audit.NewGormRecorder(testDB)
	if err := auditor.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, testDB, auditor, nil)
	attachStorage(t, application)
	if err := application.AttachmentPolicies.Register(attachment.FuncPolicy{Type: "demo.task", Fn: func(context.Context, string, string, string, string) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	svc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Authenticated: true, Permissions: []string{system.ActionAttachmentBind}})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	system.RegisterAttachmentTransferRoutes(router, svc)
	if err := mcpserver.AutoMigrate(testDB); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "mcp-attachment.jsonl")
	logSink := logging.InitConfig(logging.Config{Level: "info", Format: "json", Outputs: []string{"file"}, Service: "api-test", File: logging.FileConfig{Path: logPath, MaxSizeMB: 1}})
	t.Cleanup(func() { _ = logSink.Close(); logging.Init("info", "text") })
	tokens := assertMCPAttachmentUploadLifecycle(t, application, router, ctx)
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(logBytes, []byte(system.ActionAttachmentUploadPrepare)) {
		t.Fatal("Action execution log was not captured")
	}
	for _, token := range tokens {
		if bytes.Contains(logBytes, []byte(token)) {
			t.Fatal("execution log contains a full transfer token")
		}
	}
	var auditRecords []audit.Record
	if err := testDB.Where("action_id = ?", system.ActionAttachmentUploadPrepare).Find(&auditRecords).Error; err != nil {
		t.Fatal(err)
	}
	if len(auditRecords) == 0 {
		t.Fatal("MCP upload_prepare must write its enabled Action audit record")
	}
	for _, record := range auditRecords {
		if strings.Contains(record.Summary, "eyJ") {
			t.Fatalf("audit summary contains a serialized token: %#v", record)
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		for _, token := range tokens {
			if bytes.Contains(encoded, []byte(token)) {
				t.Fatal("Action audit record contains a full transfer token")
			}
		}
	}
	platformCtx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmPlatform, IsSystemOperator: true, PrincipalID: "test"})
	systemDB, err := tenant.SystemDB(platformCtx, testDB)
	if err != nil {
		t.Fatal(err)
	}
	var confirmationCount int64
	if err := systemDB.WithContext(platformCtx).Model(&mcpserver.Confirmation{}).Where("action_id = ?", system.ActionAttachmentUploadPrepare).Count(&confirmationCount).Error; err != nil {
		t.Fatal(err)
	}
	if confirmationCount != 0 {
		t.Fatalf("ordinary write was unexpectedly converted to MCP confirmation: %d", confirmationCount)
	}
}

func TestAttachmentMultipartTransferContract(t *testing.T) {
	svc, router, ctx, tokens := newAttachmentTransferHarness(t)
	payload := []byte("x")
	prepare := func(name string, size int64) system.TransferPrepareView {
		t.Helper()
		prepared, err := svc.UploadPrepare(ctx, json.RawMessage(fmt.Sprintf(
			`{"original_name":%q,"content_type":"text/plain","size":%d,"transport":"multipart"}`, name, size,
		)))
		if err != nil {
			t.Fatal(err)
		}
		return prepared.(system.TransferPrepareView)
	}
	upload := func(prep system.TransferPrepareView, body io.Reader, contentType string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, prep.UploadURL, body)
		req.Header.Set("Authorization", "Bearer "+prep.Token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}

	for _, test := range []struct {
		name         string
		expectedSize int64
		body         func(*testing.T) ([]byte, string)
		messageKey   string
		consumes     bool
	}{
		{
			name:         "missing file",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(*multipart.Writer) {})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "ordinary field",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					if err := writer.WriteField("file", "not-a-file"); err != nil {
						t.Fatal(err)
					}
				})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "wrong file field",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartFileBody(t, "upload", "ignored.txt", "text/plain", payload)
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "duplicate file",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					writeMultipartFilePart(t, writer, "file", "first.txt", "text/plain", payload)
					writeMultipartFilePart(t, writer, "file", "second.txt", "text/plain", payload)
				})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "file plus field",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					writeMultipartFilePart(t, writer, "file", "first.txt", "text/plain", payload)
					if err := writer.WriteField("tenant_id", "untrusted"); err != nil {
						t.Fatal(err)
					}
				})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "nested multipart",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					header := make(textproto.MIMEHeader)
					header.Set("Content-Disposition", `form-data; name="file"; filename="ignored.bin"`)
					header.Set("Content-Type", `multipart/mixed; boundary=nested`)
					part, err := writer.CreatePart(header)
					if err != nil {
						t.Fatal(err)
					}
					_, _ = part.Write(payload)
				})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "content transfer encoding",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					header := make(textproto.MIMEHeader)
					header.Set("Content-Disposition", `form-data; name="file"; filename="ignored.txt"`)
					header.Set("Content-Type", "text/plain")
					header.Set("Content-Transfer-Encoding", "quoted-printable")
					part, err := writer.CreatePart(header)
					if err != nil {
						t.Fatal(err)
					}
					_, _ = part.Write(payload)
				})
			},
			messageKey: "attachment.multipart_invalid", consumes: true,
		},
		{
			name:         "oversized part header",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					header := make(textproto.MIMEHeader)
					header.Set("Content-Disposition", `form-data; name="file"; filename="ignored.txt"`)
					header.Set("Content-Type", "text/plain")
					header.Set("X-Fill", strings.Repeat("a", 17<<10))
					part, err := writer.CreatePart(header)
					if err != nil {
						t.Fatal(err)
					}
					_, _ = part.Write(payload)
				})
			},
			messageKey: "attachment.multipart_limit_exceeded", consumes: true,
		},
		{
			name:         "oversized metadata",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartCustomBody(t, func(writer *multipart.Writer) {
					header := make(textproto.MIMEHeader)
					header.Set("Content-Disposition", `form-data; name="file"; filename="ignored.txt"`)
					header.Set("Content-Type", "text/plain")
					header.Set("X-Fill", strings.Repeat("a", 40<<10))
					part, err := writer.CreatePart(header)
					if err != nil {
						t.Fatal(err)
					}
					_, _ = part.Write(payload)
				})
			},
			messageKey: "attachment.multipart_limit_exceeded", consumes: true,
		},
		{
			name:         "truncated file",
			expectedSize: 2,
			body: func(t *testing.T) ([]byte, string) {
				return multipartFileBody(t, "file", "short.txt", "text/plain", payload)
			},
			messageKey: "attachment.size_mismatch", consumes: true,
		},
		{
			name:         "oversized file",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartFileBody(t, "file", "long.txt", "text/plain", []byte("xx"))
			},
			messageKey: "attachment.size_mismatch", consumes: true,
		},
		{
			name:         "zero byte file",
			expectedSize: 1,
			body: func(t *testing.T) ([]byte, string) {
				return multipartFileBody(t, "file", "empty.txt", "text/plain", nil)
			},
			messageKey: "attachment.size_mismatch", consumes: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			prep := prepare(strings.ReplaceAll(test.name, " ", "-")+".txt", test.expectedSize)
			body, contentType := test.body(t)
			resp := upload(prep, bytes.NewReader(body), contentType)
			if key := envelopeMessageKey(resp.Body.Bytes()); key != test.messageKey {
				t.Fatalf("message_key=%q want=%q body=%s", key, test.messageKey, resp.Body.String())
			}
			if envelopeRequestID(resp.Body.Bytes()) == "" {
				t.Fatalf("missing request_id: %s", resp.Body.String())
			}
			if test.consumes {
				retryBody, retryType := multipartFileBody(t, "file", "retry.txt", "text/plain", bytes.Repeat(payload, int(test.expectedSize)))
				retry := upload(prep, bytes.NewReader(retryBody), retryType)
				if envelopeCode(retry.Body.Bytes()) == 0 {
					t.Fatalf("malformed upload token was reusable: %s", retry.Body.String())
				}
			}
		})
	}

	outerPrep := prepare("outer.txt", 1)
	for _, test := range []struct {
		name        string
		contentType string
		body        []byte
		messageKey  string
	}{
		{name: "wrong content type", contentType: "application/json", body: []byte("{}"), messageKey: "attachment.multipart_invalid"},
		{name: "missing boundary", contentType: "multipart/form-data", body: payload, messageKey: "attachment.multipart_invalid"},
		{name: "invalid boundary", contentType: `multipart/form-data; boundary="bad@boundary"`, body: payload, messageKey: "attachment.multipart_invalid"},
		{name: "long boundary", contentType: "multipart/form-data; boundary=" + strings.Repeat("a", 71), body: payload, messageKey: "attachment.multipart_invalid"},
		{name: "overall body limit", contentType: "multipart/form-data; boundary=valid", body: bytes.Repeat(payload, (64<<10)+2), messageKey: "attachment.multipart_limit_exceeded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			resp := upload(outerPrep, bytes.NewReader(test.body), test.contentType)
			if key := envelopeMessageKey(resp.Body.Bytes()); key != test.messageKey {
				t.Fatalf("message_key=%q want=%q body=%s", key, test.messageKey, resp.Body.String())
			}
		})
	}

	identityPrep := prepare("identity.txt", 1)
	validBody, validType := multipartFileBody(t, "file", "identity.txt", "text/plain", payload)
	wrongIDReq := httptest.NewRequest(http.MethodPost, "/api/v1/attachments/transfer/other-attachment", bytes.NewReader(validBody))
	wrongIDReq.Header.Set("Authorization", "Bearer "+identityPrep.Token)
	wrongIDReq.Header.Set("Content-Type", validType)
	wrongIDResp := httptest.NewRecorder()
	router.ServeHTTP(wrongIDResp, wrongIDReq)
	if envelopeCode(wrongIDResp.Body.Bytes()) == 0 {
		t.Fatalf("attachment id mismatch was accepted: %s", wrongIDResp.Body.String())
	}
	forgedInputs := []attachment.IssueTransferInput{
		{TenantID: "tenant-b", PrincipalID: "user-a", AttachmentID: identityPrep.Attachment.ID, Op: attachment.OpUpload, Transport: attachment.TransferTransportMultipart, Size: 1, TTL: time.Minute},
		{TenantID: "tenant-a", PrincipalID: "other-user", AttachmentID: identityPrep.Attachment.ID, Op: attachment.OpUpload, Transport: attachment.TransferTransportMultipart, Size: 1, TTL: time.Minute},
	}
	for _, input := range forgedInputs {
		forgedToken, _, _, err := tokens.Issue(input)
		if err != nil {
			t.Fatal(err)
		}
		body, contentType := multipartFileBody(t, "file", "identity.txt", "text/plain", payload)
		req := httptest.NewRequest(http.MethodPost, identityPrep.UploadURL, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+forgedToken)
		req.Header.Set("Content-Type", contentType)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if envelopeCode(resp.Body.Bytes()) == 0 {
			t.Fatalf("forged transfer identity was accepted: %s", resp.Body.String())
		}
	}

	for _, test := range []struct {
		name       string
		reader     func([]byte, context.CancelFunc) io.Reader
		messageKey string
	}{
		{
			name: "context cancelled",
			reader: func(body []byte, cancel context.CancelFunc) io.Reader {
				return &cancelAfterReader{r: bytes.NewReader(body), remaining: 1024, cancel: cancel}
			},
			messageKey: "attachment.upload_cancelled",
		},
		{
			name: "body read failure",
			reader: func(body []byte, _ context.CancelFunc) io.Reader {
				return &failAfterReader{r: bytes.NewReader(body), remaining: 1024, err: errors.New("synthetic read failure")}
			},
			messageKey: "attachment.multipart_invalid",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			streamPayload := bytes.Repeat([]byte("a"), 64<<10)
			prep := prepare(strings.ReplaceAll(test.name, " ", "-")+".txt", int64(len(streamPayload)))
			body, contentType := multipartFileBody(t, "file", "stream.txt", "text/plain", streamPayload)
			requestCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodPost, prep.UploadURL, test.reader(body, cancel)).WithContext(requestCtx)
			req.Header.Set("Authorization", "Bearer "+prep.Token)
			req.Header.Set("Content-Type", contentType)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			if key := envelopeMessageKey(resp.Body.Bytes()); key != test.messageKey {
				t.Fatalf("message_key=%q want=%q body=%s", key, test.messageKey, resp.Body.String())
			}
			retryBody, retryType := multipartFileBody(t, "file", "retry.txt", "text/plain", streamPayload)
			retry := upload(prep, bytes.NewReader(retryBody), retryType)
			if envelopeCode(retry.Body.Bytes()) == 0 {
				t.Fatalf("failed stream token was reusable: %s", retry.Body.String())
			}
		})
	}

	const largeSize = int64(2 << 20)
	largePrep := prepare("streamed-large.txt", largeSize)
	pipeReader, pipeWriter := io.Pipe()
	writer := multipart.NewWriter(pipeWriter)
	contentType := writer.FormDataContentType()
	done := make(chan error, 1)
	go func() {
		part, err := writer.CreateFormFile("file", "ignored-client-name.bin")
		if err == nil {
			_, err = io.CopyN(part, repeatedByteReader('a'), largeSize)
		}
		if closeErr := writer.Close(); err == nil {
			err = closeErr
		}
		_ = pipeWriter.CloseWithError(err)
		done <- err
	}()
	streamedResp := upload(largePrep, pipeReader, contentType)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if code := envelopeCode(streamedResp.Body.Bytes()); code != 0 {
		t.Fatalf("streamed multipart upload failed: %s", streamedResp.Body.String())
	}
}

func newAttachmentTransferHarness(t *testing.T) (*system.AttachmentService, *gin.Engine, context.Context, *attachment.TransferTokenService) {
	t.Helper()
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_attach_transfer_" + uuid.NewString()[:8]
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
	svc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true,
		Permissions: []string{system.ActionAttachmentUploadPrepare},
	})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("request_id", "issue-250-contract")
		c.Next()
	})
	system.RegisterAttachmentTransferRoutes(router, svc)
	return svc, router, ctx, application.TransferTokens
}

func TestAttachmentExpiredPendingCleanup(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_attach_clean_" + uuid.NewString()[:8]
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
	svc := system.NewAttachmentService(testDB, application.Storage, application.TransferTokens, application.AttachmentPolicies, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{
		TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true,
		Permissions: []string{system.ActionAttachmentUploadPrepare},
	})
	prepared, err := svc.UploadPrepare(ctx, json.RawMessage(`{"original_name":"old.txt","content_type":"text/plain","size":5}`))
	if err != nil {
		t.Fatal(err)
	}
	id := prepared.(system.TransferPrepareView).Attachment.ID
	past := time.Now().UTC().Add(-time.Hour)
	tenantDB, err := tenant.TenantDB(ctx, testDB)
	if err != nil {
		t.Fatal(err)
	}
	attachments, _ := tenant.NewTenantRepository[model.Attachment](tenantDB)
	if err := attachments.Where("id = ?", id).Updates(map[string]any{"expires_at": past}).Error; err != nil {
		t.Fatal(err)
	}
	cleaned, err := svc.CleanupExpired(ctx, 10)
	if err != nil || cleaned != 1 {
		t.Fatalf("cleanup = %d %v", cleaned, err)
	}
	platformCtx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmPlatform, IsSystemOperator: true})
	systemDB, err := tenant.SystemDB(platformCtx, testDB)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := tenant.SystemRaw[struct{ Count int64 }](systemDB, "SELECT COUNT(*) AS count FROM attachments WHERE id = ? AND deleted_at IS NOT NULL", id)
	if err != nil || len(counts) != 1 || counts[0].Count != 1 {
		t.Fatalf("soft-deleted counts=%v err=%v", counts, err)
	}
}

func assertMCPAttachmentUploadLifecycle(t *testing.T, application *app.App, router http.Handler, base context.Context) []string {
	t.Helper()
	var issuedTokens []string
	identity := *auth.MustFromContext(base)
	identity.Client = "mcp"
	identity.MCPClientID = "attachment-test-client"
	identity.MCPGrantID = "attachment-test-grant"
	identity.ClientSurface = auth.TenantConsoleSurface
	identity.Audience = auth.TenantAudience
	confirmations := mcpserver.NewService(application.DB, application.Authorization, "test-mcp-secret", "ainp", "http://localhost")
	server := mcpserver.NewActionServer(application.Actions, confirmations)
	client := mcp.NewClient(&mcp.Implementation{Name: "attachment-test", Version: "1"}, nil)
	readCtx := auth.WithContext(context.Background(), &identity)
	readCtx = mcpserver.ContextWithPrincipalForTest(readCtx, map[string]bool{mcpserver.ScopeRead: true})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(readCtx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	readSession, err := client.Connect(readCtx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := readSession.ListTools(readCtx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == mcpserver.MCPToolName(system.ActionAttachmentUploadPrepare) {
			t.Fatal("read-only MCP grant must not see upload_prepare")
		}
	}
	denied, err := readSession.CallTool(readCtx, &mcp.CallToolParams{Name: mcpserver.MCPToolName(system.ActionAttachmentUploadPrepare), Arguments: map[string]any{"original_name": "denied.txt", "content_type": "text/plain", "size": 1}})
	if err != nil || !denied.IsError {
		t.Fatalf("read-only MCP grant call must be unavailable: result=%#v err=%v", denied, err)
	}
	_ = readSession.Close()
	_ = serverSession.Close()

	for _, transport := range []string{"raw", "multipart"} {
		arguments := map[string]any{"original_name": "mcp-" + transport + ".txt", "content_type": "text/plain", "size": float64(20)}
		if transport == "multipart" {
			arguments["transport"] = transport
		}
		ctx := auth.WithContext(context.Background(), &identity)
		ctx = mcpserver.ContextWithPrincipalForTest(ctx, map[string]bool{mcpserver.ScopeWrite: true})
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		mcpServerSession, err := server.Connect(ctx, serverTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		session, err := client.Connect(ctx, clientTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := session.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tool := range listed.Tools {
			found = found || tool.Name == mcpserver.MCPToolName(system.ActionAttachmentUploadPrepare)
		}
		if !found {
			t.Fatal("write-scope MCP grant must see upload_prepare")
		}
		prepared, err := session.CallTool(ctx, &mcp.CallToolParams{Name: mcpserver.MCPToolName(system.ActionAttachmentUploadPrepare), Arguments: arguments})
		if err != nil || prepared.IsError {
			t.Fatalf("MCP %s upload prepare failed: result=%#v err=%v", transport, prepared, err)
		}
		encoded, err := json.Marshal(prepared.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var structured struct {
			Result system.TransferPrepareView `json:"result"`
		}
		if err := json.Unmarshal(encoded, &structured); err != nil {
			t.Fatal(err)
		}
		view := structured.Result
		if view.Token == "" || view.UploadURL == "" || view.Method == "" || view.ExpiresAt == "" || view.Attachment.Status != string(status.AttachmentPending) || view.Transport != transport {
			t.Fatalf("MCP %s prepare omitted transfer contract", transport)
		}
		issuedTokens = append(issuedTokens, view.Token)
		payload := []byte("mcp-transfer-payload")
		var body []byte
		contentType := "text/plain"
		if transport == "multipart" {
			body, contentType = multipartFileBody(t, view.FieldName, "client.txt", "text/plain", payload)
		} else {
			body = payload
		}
		crossUserToken, _, _, err := application.TransferTokens.Issue(attachment.IssueTransferInput{TenantID: "tenant-a", PrincipalID: "other-user", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, SourceAudience: auth.TenantAudience, AttachmentID: view.Attachment.ID, Op: attachment.OpUpload, Transport: transport, Size: int64(len(payload)), TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		crossUserReq := httptest.NewRequest(view.Method, view.UploadURL, bytes.NewReader(body))
		crossUserReq.Header.Set("Authorization", "Bearer "+crossUserToken)
		crossUserReq.Header.Set("Content-Type", contentType)
		crossUserResp := httptest.NewRecorder()
		router.ServeHTTP(crossUserResp, crossUserReq)
		if envelopeCode(crossUserResp.Body.Bytes()) == 0 || !strings.Contains(crossUserResp.Body.String(), "forbidden") {
			t.Fatalf("MCP %s cross-user token was not rejected by owner binding: %s", transport, crossUserResp.Body.String())
		}
		claims, err := application.TransferTokens.Parse(view.Token)
		if err != nil {
			t.Fatal(err)
		}
		mismatchedClaims := *claims
		mismatchedClaims.JTI, mismatchedClaims.ID = "already-used-jti", "already-used-jti"
		mismatchedToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, mismatchedClaims).SignedString([]byte("test-secret-for-attachments"))
		if err != nil {
			t.Fatal(err)
		}
		mismatchedReq := httptest.NewRequest(view.Method, view.UploadURL, bytes.NewReader(body))
		mismatchedReq.Header.Set("Authorization", "Bearer "+mismatchedToken)
		mismatchedReq.Header.Set("Content-Type", contentType)
		mismatchedResp := httptest.NewRecorder()
		router.ServeHTTP(mismatchedResp, mismatchedReq)
		if envelopeCode(mismatchedResp.Body.Bytes()) == 0 || envelopeMessageKey(mismatchedResp.Body.Bytes()) != "attachment.token_replay" {
			t.Fatalf("MCP %s JTI mismatch must report token_replay: %s", transport, mismatchedResp.Body.String())
		}
		upload := httptest.NewRequest(view.Method, view.UploadURL, bytes.NewReader(body))
		upload.Header.Set("Authorization", "Bearer "+view.Token)
		upload.Header.Set("Content-Type", contentType)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, upload)
		if envelopeCode(response.Body.Bytes()) != 0 {
			t.Fatalf("MCP %s transfer failed: %s", transport, response.Body.String())
		}
		expiredClaims := *claims
		expiredClaims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		expiredToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, expiredClaims).SignedString([]byte("test-secret-for-attachments"))
		if err != nil {
			t.Fatal(err)
		}
		expiredReq := httptest.NewRequest(view.Method, view.UploadURL, bytes.NewReader(body))
		expiredReq.Header.Set("Authorization", "Bearer "+expiredToken)
		expiredReq.Header.Set("Content-Type", contentType)
		expiredResp := httptest.NewRecorder()
		router.ServeHTTP(expiredResp, expiredReq)
		if envelopeCode(expiredResp.Body.Bytes()) == 0 {
			t.Fatalf("MCP %s expired token was accepted", transport)
		}
		replay := httptest.NewRequest(view.Method, view.UploadURL, bytes.NewReader(body))
		replay.Header.Set("Authorization", "Bearer "+view.Token)
		replay.Header.Set("Content-Type", contentType)
		replayResponse := httptest.NewRecorder()
		router.ServeHTTP(replayResponse, replay)
		if envelopeCode(replayResponse.Body.Bytes()) == 0 || (!strings.Contains(replayResponse.Body.String(), "token_replay") && !strings.Contains(replayResponse.Body.String(), "not_pending")) {
			t.Fatalf("MCP %s token replay must be rejected: %s", transport, replayResponse.Body.String())
		}
		bound, err := session.CallTool(ctx, &mcp.CallToolParams{Name: mcpserver.MCPToolName(system.ActionAttachmentBind), Arguments: map[string]any{"attachment_id": view.Attachment.ID, "resource_type": "demo.task", "resource_id": "task-mcp-" + transport, "field": "file"}})
		if err != nil || bound.IsError {
			t.Fatalf("MCP %s attachment bind failed: result=%#v err=%v", transport, bound, err)
		}
		redacted, _ := aitool.SanitizeData(view, 4096)
		if strings.Contains(fmt.Sprint(redacted), view.Token) || !strings.Contains(fmt.Sprint(redacted), "[REDACTED]") {
			t.Fatal("internal Agent result sanitizer must redact transfer token")
		}
		_ = session.Close()
		_ = mcpServerSession.Close()
	}
	return issuedTokens
}

func envelopeCode(body []byte) int {
	var env struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(body, &env)
	return env.Code
}

func documentErrorCategory(err error) aimodelruntime.DocumentErrorCategory {
	var documentErr *aimodelruntime.DocumentError
	if errors.As(err, &documentErr) {
		return documentErr.Category
	}
	return ""
}

func inspectErrorCategory(err error) string {
	appErr, ok := errs.AsAppError(err)
	if !ok || appErr.Details == nil {
		return ""
	}
	return appErr.Details.Reason
}

type attachmentInspectGenerationRuntime struct {
	request aimodelruntime.GenerateRequest
	err     error
}

func (r *attachmentInspectGenerationRuntime) Generate(_ context.Context, request aimodelruntime.GenerateRequest) (any, error) {
	r.request = request
	if r.err != nil {
		return nil, r.err
	}
	return aimodelruntime.GenerateResponse{
		Output:       []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: "A visible invoice total of 100.00."}},
		FinishReason: aimodelruntime.FinishCompleted,
	}, nil
}

func envelopeMessageKey(body []byte) string {
	var env struct {
		MessageKey string `json:"message_key"`
	}
	_ = json.Unmarshal(body, &env)
	return env.MessageKey
}

func envelopeRequestID(body []byte) string {
	var env struct {
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(body, &env)
	return env.RequestID
}

func multipartFileBody(t *testing.T, fieldName, filename, contentType string, payload []byte) ([]byte, string) {
	t.Helper()
	return multipartCustomBody(t, func(writer *multipart.Writer) {
		writeMultipartFilePart(t, writer, fieldName, filename, contentType, payload)
	})
}

func multipartCustomBody(t *testing.T, build func(*multipart.Writer)) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	build(writer)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func writeMultipartFilePart(t *testing.T, writer *multipart.Writer, fieldName, filename, contentType string, payload []byte) {
	t.Helper()
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fieldName, filename))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
}

type repeatedByteReader byte

func (r repeatedByteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

type cancelAfterReader struct {
	r         io.Reader
	remaining int
	cancel    context.CancelFunc
	cancelled bool
}

func (r *cancelAfterReader) Read(p []byte) (int, error) {
	if !r.cancelled && len(p) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.r.Read(p)
	if !r.cancelled {
		r.remaining -= n
		if r.remaining <= 0 {
			r.cancelled = true
			r.cancel()
		}
	}
	return n, err
}

type failAfterReader struct {
	r         io.Reader
	remaining int
	err       error
}

func (r *failAfterReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, r.err
	}
	if len(p) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.r.Read(p)
	r.remaining -= n
	return n, err
}
