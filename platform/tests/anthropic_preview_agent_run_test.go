package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments"
	systemjobs "github.com/yzxingtu2026/ainp/platform/modules/system/jobs"
)

type previewAnthropicModelFactory struct{ baseURL string }

func (f previewAnthropicModelFactory) NewChatModel(ctx context.Context, alias string, _ ...aimodel.Feature) (einoadapter.ChatModel, error) {
	return (einomodel.Factory{}).New(ctx, einoadapter.ChatModelConfig{ModelAlias: alias, Model: &aimodel.ResolvedModel{
		Protocol: aimodel.ProtocolAnthropic, BaseURL: f.baseURL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat,
		Capabilities: aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, Features: []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling, aimodel.FeatureVision}},
	}})
}

// The helper reopens PostgreSQL and object storage in a separate file or AI
// worker process. It is never invoked during an ordinary test package run.
func TestAnthropicPreviewWorkerProcessHelper(t *testing.T) {
	mode := os.Getenv("AINP_PREVIEW_WORKER_MODE")
	if mode == "" {
		t.Skip("invoked by the preview Agent Run integration test")
	}
	dsn, storeDir := os.Getenv("AINP_PREVIEW_WORKER_DSN"), os.Getenv("AINP_PREVIEW_WORKER_STORE")
	if dsn == "" || storeDir == "" {
		t.Fatal("worker configuration is incomplete")
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: storeDir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "file":
		a := app.New(&config.Config{}, db, nil, nil)
		a.Storage = store
		a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := systemjobs.Register(a); err != nil {
			t.Fatal(err)
		}
		handler, ok := a.Jobs.Registry.Handler(system.TypeGenerateModelPreview)
		if !ok {
			t.Fatal("preview worker handler missing")
		}
		payload, _ := json.Marshal(system.GenerateModelPreviewPayload{AttachmentID: os.Getenv("AINP_PREVIEW_WORKER_ATTACHMENT"), ContentType: "image/png"})
		if err := handler.Handle(context.Background(), job.Envelope{TenantID: "tenant-a", Realm: auth.RealmTenant, ActorID: "user-a"}, payload, thumbTestReporter{}); err != nil {
			t.Fatal(err)
		}
	case "ai":
		if err := prompt.LoadDir("../prompts"); err != nil {
			t.Fatal(err)
		}
		tokens, err := attachment.NewTransferTokenService("0123456789abcdef0123456789abcdef", "ainp-test")
		if err != nil {
			t.Fatal(err)
		}
		assets := attachments.NewAttachmentService(db, store, tokens, attachment.NewPolicyRegistry(), nil)
		resolver := stubVisionModelResolver{visionAliases: map[string]bool{"vision-chat": true}}
		registry := aitool.NewRegistry()
		signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
		if err != nil {
			t.Fatal(err)
		}
		tools := ai.NewToolService(db, registry, signer, nil)
		invocations := ai.NewInvocationService(db, resolver, nil)
		invocations.SetToolProjector(tools)
		invocations.SetAssetResolver(assets)
		conversations := ai.NewConversationService(db, assets)
		compactions := ai.NewContextCompactionService(db, conversations, resolver)
		runtime := ai.NewAgentRuntimeService(db, conversations, invocations, tools, compactions, nil, staticAuthProvider{}, nil, stubRuntimeContextProvider{})
		runtime.SetModelRuntime(previewAnthropicModelFactory{baseURL: os.Getenv("AINP_PREVIEW_WORKER_BASE")})
		contracts, err := ai.NewBuiltinAgentContractRegistry()
		if err != nil {
			t.Fatal(err)
		}
		runtime.SetAgentContracts(contracts)
		ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, SessionID: "session-a", AuthVersion: 1})
		if err := runtime.Execute(ctx, os.Getenv("AINP_PREVIEW_WORKER_RUN"), "independent-ai-worker"); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown worker mode %q", mode)
	}
}

// Upload and Run creation use the API services. Both workers must reconstruct
// state from PostgreSQL and the shared object store before Anthropic sees the
// revision-matched JPEG and the trusted attachment manifest.
func TestAnthropicPreviewAgentRunAcrossProcessesPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_anthropic_preview_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	workerDSN := dsn + " search_path=" + schema
	db, err := database.Open(workerDSN)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO tenants (id,name,status,created_at,updated_at) VALUES ('tenant-a','Tenant A','enabled',now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,owner_user_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-preview','tenant-a','user-a','preview-agent','Preview agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-preview','tenant-a','agent-preview',1,'release','vision-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	storeDir := t.TempDir()
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: storeDir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := attachment.NewTransferTokenService("0123456789abcdef0123456789abcdef", "ainp-test")
	if err != nil {
		t.Fatal(err)
	}
	assets := attachments.NewAttachmentService(db, store, tokens, attachment.NewPolicyRegistry(), nil)
	actor := &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, SessionID: "session-a", AuthVersion: 1}
	ownerCtx := auth.WithContext(context.Background(), actor)
	pngBytes := mustPNG(t, 256, 128)
	prepareInput, _ := json.Marshal(map[string]any{"original_name": "preview.png", "content_type": "image/png", "size": len(pngBytes)})
	prepared, err := assets.UploadPrepare(ownerCtx, prepareInput)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := assets.ParseTransferToken(prepared.(attachments.TransferPrepareView).Token)
	if err != nil {
		t.Fatal(err)
	}
	imageRow, err := assets.CompleteUpload(ownerCtx, claims, bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	worker := func(mode, baseURL, runID string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAnthropicPreviewWorkerProcessHelper$")
		command.Env = append(os.Environ(), "AINP_PREVIEW_WORKER_MODE="+mode, "AINP_PREVIEW_WORKER_DSN="+workerDSN, "AINP_PREVIEW_WORKER_STORE="+storeDir, "AINP_PREVIEW_WORKER_ATTACHMENT="+imageRow.ID, "AINP_PREVIEW_WORKER_BASE="+baseURL, "AINP_PREVIEW_WORKER_RUN="+runID)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s worker failed: %v %s", mode, err, output)
		}
	}
	worker("file", "", "")
	resolved, err := assets.Resolve(ownerCtx, aimodelruntime.AssetResolveRequest{AttachmentID: imageRow.ID, Purpose: "model_input"})
	if err != nil || resolved.MIME != "image/jpeg" || resolved.Revision != imageRow.SHA256 {
		t.Fatalf("file worker did not produce a revision-matched JPEG: %v", err)
	}
	previewBytes := append([]byte(nil), resolved.Data...)
	clear(resolved.Data)
	resolver := stubVisionModelResolver{visionAliases: map[string]bool{"vision-chat": true}}
	registry := aitool.NewRegistry()
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	invocations := ai.NewInvocationService(db, resolver, nil)
	invocations.SetToolProjector(tools)
	invocations.SetAssetResolver(assets)
	conversations := ai.NewConversationService(db, assets)
	compactions := ai.NewContextCompactionService(db, conversations, resolver)
	runtime := ai.NewAgentRuntimeService(db, conversations, invocations, tools, compactions, nil, staticAuthProvider{}, nil, stubRuntimeContextProvider{})
	if err := fixture.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES ('conversation-preview','tenant-a','user-a','Preview','agent-preview','version-preview','workspace','private','active',1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	messageActor := *actor
	messageActor.IdempotencyKey = "message-preview"
	message, err := conversations.CreateMessage(auth.WithContext(context.Background(), &messageActor), ai.MessageCreateRequest{ConversationID: "conversation-preview", Role: "user", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Describe this image."}, {Type: aimodelruntime.PartInputImage, ImageAttachmentID: imageRow.ID, AttachmentRevision: imageRow.SHA256}}})
	if err != nil {
		t.Fatal(err)
	}
	runActor := *actor
	runActor.IdempotencyKey = "run-preview"
	runValue, err := runtime.Start(auth.WithContext(context.Background(), &runActor), ai.AgentRunStartRequest{ConversationID: "conversation-preview", TriggerMessageID: message.(ai.ConversationMessage).ID})
	if err != nil {
		t.Fatal(err)
	}
	run := runValue.(ai.AgentRun)
	received := make(chan bool, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			System []struct {
				Text string `json:"text"`
			} `json:"system"`
			Messages []struct {
				Content []struct {
					Type   string `json:"type"`
					Source struct {
						MediaType string `json:"media_type"`
						Data      string `json:"data"`
					} `json:"source"`
				} `json:"content"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		manifest := false
		for _, part := range body.System {
			manifest = manifest || strings.Contains(part.Text, imageRow.ID)
		}
		imageOK := false
		for _, message := range body.Messages {
			for _, part := range message.Content {
				if part.Type == "image" {
					data, err := base64.StdEncoding.DecodeString(part.Source.Data)
					imageOK = err == nil && part.Source.MediaType == "image/jpeg" && bytes.Equal(data, previewBytes)
				}
			}
		}
		if !manifest || !imageOK {
			w.WriteHeader(http.StatusBadRequest)
			received <- false
			return
		}
		received <- true
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"green image\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer provider.Close()
	worker("ai", provider.URL, run.ID)
	select {
	case ok := <-received:
		if !ok {
			t.Fatal("Anthropic request did not contain the preview and trusted manifest")
		}
	default:
		t.Fatal("AI worker did not call Anthropic")
	}
	var final ai.AgentRun
	if err := fixture.Where("id=?", run.ID).First(&final).Error; err != nil || final.Status != "completed" {
		t.Fatalf("image Agent Run did not complete: status=%q err=%v", final.Status, err)
	}
}
