package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

type processImageAssets struct{ dir string }

func (r processImageAssets) Resolve(ctx context.Context, req aimodelruntime.AssetResolveRequest) (*aimodelruntime.ResolvedImage, error) {
	if filepath.Base(req.AttachmentID) != req.AttachmentID {
		return nil, fmt.Errorf("invalid attachment ID")
	}
	data, err := os.ReadFile(filepath.Join(r.dir, req.AttachmentID))
	if err != nil {
		return nil, err
	}
	return (generatedImageResolver{images: map[string][]byte{req.AttachmentID: data}}).Resolve(ctx, req)
}

func imageProcessRuntime(t *testing.T, db *gorm.DB, dir string) (*ai.AgentRuntimeService, *ai.ConversationService) {
	t.Helper()
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	assets := processImageAssets{dir: dir}
	settings := newImageTestSettings(t)
	registry := aitool.NewRegistry()
	if err := tooling.RegisterBuiltins(registry, imagegeneration.New(settings, assets)); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	resolver := stubVisionModelResolver{visionAliases: map[string]bool{"fake-chat": true}}
	conversations := ai.NewConversationService(db, assets)
	invocations := ai.NewInvocationService(db, resolver, nil)
	invocations.SetToolProjector(tools)
	invocations.SetAssetResolver(assets)
	compactions := ai.NewContextCompactionService(db, conversations, resolver)
	definitions := outbox.NewDefinitionRegistry()
	for _, event := range []string{"ai.agent_run.requested.v1", "ai.agent_run.resume_requested.v1", "ai.agent_run.terminal.v1", "ai.agent_run.confirmation_timeout.v1", "ai.background_task.requested.v1", "ai.background_task.terminal.v1", "notification.requested.v1"} {
		if err := definitions.Register(outbox.Definition{EventType: event, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	runtime := ai.NewAgentRuntimeService(db, conversations, invocations, tools, compactions, outbox.NewWriter(definitions), staticAuthProvider{}, nil, stubRuntimeContextProvider{})
	contracts, err := ai.NewBuiltinAgentContractRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runtime.SetAgentContracts(contracts)
	runtime.SetPageCaptureDependencies(assets, nil)
	tools.SetConfirmationHooks(runtime.OnConfirmationPending, runtime.OnConfirmationDecided)
	tools.SetConfirmationApproveHook(runtime.OnConfirmationApprove)
	tools.SetBackgroundTaskHook(runtime.OnApprovedBackgroundTask)
	executor := imagegeneration.Executor(settings, assets, imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		var output bytes.Buffer
		if err := png.Encode(&output, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
			return nil, err
		}
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: output.Bytes(), MediaType: "image/png"}}}, nil
	}), func(_ context.Context, id, _, _ string, data []byte) (string, string, error) {
		return id, "", os.WriteFile(filepath.Join(dir, id), data, 0600)
	})
	if err := runtime.RegisterLocalTaskExecutor(imagegeneration.TaskType, executor); err != nil {
		t.Fatal(err)
	}
	return runtime, conversations
}

func imageProcessContext() context.Context {
	return auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, SessionID: "session-a", AuthVersion: 1, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience})
}

// The actual single image Slot runs through ToolService and Agent Runtime in the
// API process. A fresh worker executes generation, delivers media, and resumes.
func TestAssistantImageDeliveryAcrossProcessesPostgres(t *testing.T) {
	db := openOutboxTestDB(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := fixture.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO ai_agents (id,tenant_id,owner_user_id,code,name,source,visibility,status,current_version,revision,contract_key,contract_version,created_at,updated_at) VALUES ('image-agent','tenant-a','user-a','image-agent','Image agent','custom','private','enabled',1,1,'system.operations','1.0.0',now(),now())`,
		`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('image-version','tenant-a','image-agent',1,'release','fake-chat','{}','{}','{}','user-a',now())`,
	} {
		if err := fixture.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	runtime, conversations := imageProcessRuntime(t, db, dir)
	ctx := imageProcessContext()
	fresh := func() *gorm.DB {
		value, err := tenantdata.MigrationDB(db)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	worker := func(taskID, runID string) {
		t.Helper()
		command := exec.Command(os.Args[0], "-test.run=^TestAssistantImageWorkerSubprocess$")
		command.Env = append(os.Environ(), "AINP_IMAGE_TEST_SCHEMA="+schema, "AINP_IMAGE_TEST_TASK="+taskID, "AINP_IMAGE_TEST_RUN="+runID, "AINP_IMAGE_TEST_STORE="+dir)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("image worker failed: %v %s", err, output)
		}
	}
	for _, mode := range []aitool.AsyncMode{aitool.AsyncWait, aitool.AsyncDetached} {
		t.Run(string(mode), func(t *testing.T) {
			conversationID := "image-" + string(mode)
			if err := fresh().Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES (?,'tenant-a','user-a','Image','image-agent','image-version','workspace','private','active',1,now(),now())`, conversationID).Error; err != nil {
				t.Fatal(err)
			}
			actor := *auth.MustFromContext(ctx)
			actor.IdempotencyKey = "message-" + string(mode)
			value, err := conversations.CreateMessage(auth.WithContext(ctx, &actor), ai.MessageCreateRequest{ConversationID: conversationID, Role: "user", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "生成图片"}}})
			if err != nil {
				t.Fatal(err)
			}
			actor.IdempotencyKey = "run-" + string(mode)
			full := aitool.PermissionFull
			started, err := runtime.Start(auth.WithContext(ctx, &actor), ai.AgentRunStartRequest{ConversationID: conversationID, TriggerMessageID: value.(ai.ConversationMessage).ID, ToolPermissionMode: &full})
			if err != nil {
				t.Fatal(err)
			}
			run := started.(ai.AgentRun)
			args := `{"prompt":"red product image"}`
			if mode == aitool.AsyncDetached {
				args = `{"prompt":"red product image","async":true}`
			}
			events := execToolCallEvents("image-call-"+string(mode), args)
			events[1].Item.ToolName = tooling.ModelToolName(imagegeneration.ToolID)
			runtime.SetModelRuntime(migratedRuntimeModelFactory{source: &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{events, execFinalEvents("图片任务已提交")}}})
			if err := runtime.Execute(ctx, run.ID, "image-api"); err != nil {
				t.Fatal(err)
			}
			var task ai.BackgroundTask
			if err := fresh().Where("run_id=?", run.ID).First(&task).Error; err != nil {
				t.Fatal(err)
			}
			if task.DeliveryMode != string(mode) || task.InvocationID == nil {
				t.Fatalf("wrong delivery: %#v", task)
			}
			var inv tooling.ToolInvocation
			if err := fresh().Where("id=?", *task.InvocationID).First(&inv).Error; err != nil {
				t.Fatal(err)
			}
			if err := fresh().Where("id=?", run.ID).First(&run).Error; err != nil {
				t.Fatal(err)
			}
			if mode == aitool.AsyncDetached {
				if inv.Status != tooling.ToolInvocationCompleted || run.Status != "completed" {
					t.Fatal("detached invocation did not complete before generation")
				}
			} else if inv.Status != tooling.ToolInvocationRunning || run.Status != "paused" {
				t.Fatal("wait invocation did not stay running")
			}
			worker(task.ID, "")
			if err := fresh().Where("id=?", task.ID).First(&task).Error; err != nil || task.Status != "completed" || !strings.HasPrefix(task.ResultRef, "attachment:") {
				t.Fatalf("image generation failed: %#v %v", task, err)
			}
			resumeID := run.ID
			if mode == aitool.AsyncDetached {
				var delivered []ai.ConversationMessage
				if err := fresh().Where("idempotency_key=?", "background-task:"+task.ID).Find(&delivered).Error; err != nil || len(delivered) != 1 {
					t.Fatalf("duplicate or missing image message: %v", err)
				}
				var parts []aimodelruntime.ContentPart
				if json.Unmarshal(delivered[0].Content, &parts) != nil || len(parts) != 2 || parts[1].Type != aimodelruntime.PartOutputImage || "attachment:"+parts[1].ImageAttachmentID != task.ResultRef || parts[1].AttachmentRevision == "" {
					t.Fatal("detached image output missing")
				}
				var count int64
				if err := fresh().Table("outbox_events").Where("aggregate_id=? AND event_type=?", task.ID, "notification.requested.v1").Count(&count).Error; err != nil || count != 1 {
					t.Fatalf("notification count=%d err=%v", count, err)
				}
				var followup ai.AgentRun
				if err := fresh().Where("idempotency_key=?", "background-task-followup:"+task.ID).First(&followup).Error; err != nil || followup.Status != "queued" {
					t.Fatalf("missing wakeup: %v", err)
				}
				resumeID = followup.ID
			}
			worker("", resumeID)
			var settled ai.AgentRun
			if err := fresh().Where("id=?", resumeID).First(&settled).Error; err != nil || settled.Status != "completed" {
				t.Fatalf("image run did not resume: %#v %v", settled, err)
			}
			if mode == aitool.AsyncWait {
				if err := fresh().Where("id=?", inv.ID).First(&inv).Error; err != nil || inv.Status != tooling.ToolInvocationCompleted || !bytes.Contains(inv.ResultJSON, []byte(task.ResultRef)) {
					t.Fatalf("wait result lost attachment ID: %#v %v", inv, err)
				}
			}
		})
	}
}

func TestAssistantImageWorkerSubprocess(t *testing.T) {
	schema := os.Getenv("AINP_IMAGE_TEST_SCHEMA")
	if schema == "" {
		t.Skip("image worker subprocess only")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := imageProcessRuntime(t, db, os.Getenv("AINP_IMAGE_TEST_STORE"))
	ctx := imageProcessContext()
	if runID := os.Getenv("AINP_IMAGE_TEST_RUN"); runID != "" {
		runtime.SetModelRuntime(migratedRuntimeModelFactory{source: &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{execFinalEvents("图片已生成")}}})
		if err := runtime.Execute(ctx, runID, "image-resume-worker"); err != nil {
			t.Fatal(err)
		}
		return
	}
	taskID := os.Getenv("AINP_IMAGE_TEST_TASK")
	for range 2 {
		if err := runtime.ExecuteBackgroundTask(ctx, taskID, testTaskReporter{}); err != nil {
			t.Fatal(err)
		}
	}
	value, err := runtime.GetBackgroundTask(ctx, ai.BackgroundTaskIDRequest{ID: taskID})
	if err != nil {
		t.Fatal(err)
	}
	if value.(ai.BackgroundTask).DeliveryMode == "detached" {
		for range 2 {
			if err := runtime.DeliverDetachedTask(ctx, taskID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAssistantImageLegacyScopeProjectionPostgres(t *testing.T) {
	db := openOutboxTestDB(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	registry := aitool.NewRegistry()
	if err := tooling.RegisterBuiltins(registry, imagegeneration.New(newImageTestSettings(t), nil)); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	runID := "legacy-image-run"
	for _, tc := range []struct {
		name string
		ids  []string
		want string
	}{
		{"legacy", []string{imagegeneration.DetachedToolID}, imagegeneration.DetachedToolID},
		{"both", []string{imagegeneration.DetachedToolID, imagegeneration.ToolID}, imagegeneration.ToolID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, _ := json.Marshal(tc.ids)
			scope := tooling.ToolScope{ID: "scope-" + tc.name, TenantID: "tenant-a", PrincipalID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: "tenant", SessionID: "session-a", AuthVersion: 1, AgentRunID: &runID, AllowedToolsJSON: ids, LoadedToolsJSON: ids, ExpiresAt: time.Now().Add(time.Hour)}
			if err := fixture.Create(&scope).Error; err != nil {
				t.Fatal(err)
			}
			_, projected, err := tools.ProjectModelTools(imageProcessContext(), scope.ID)
			if err != nil || len(projected) != 1 || projected[0].Name != tooling.ModelToolName(tc.want) {
				t.Fatalf("legacy scope projection: %#v %v", projected, err)
			}
			projection, err := tooling.NewEinoProgressiveProjection(imageProcessContext(), tools, scope.ID)
			if err != nil || len(projection.Other) != 1 {
				t.Fatalf("legacy scope cannot run in Eino: %#v %v", projection, err)
			}
		})
	}
}
