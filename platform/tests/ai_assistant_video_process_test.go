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
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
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
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/videogeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/jobs"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
	"gorm.io/gorm"
)

func videoTestWriter(t *testing.T) outbox.Writer {
	t.Helper()
	defs := outbox.NewDefinitionRegistry()
	for _, event := range []string{"ai.background_task.requested.v1", "ai.background_task.terminal.v1", "ai.agent_run.requested.v1", "notification.requested.v1", jobs.EventAttachmentReadyV1, modelruntime.InvocationFinishedEvent} {
		if err := defs.Register(outbox.Definition{EventType: event, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	return outbox.NewWriter(defs)
}

type processVideoResolver struct{ model *aimodel.ResolvedModel }

func (r processVideoResolver) Resolve(_ context.Context, alias string, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	if alias != "video-default" || req.ModelType != aimodel.ModelTypeVideo {
		return nil, fmt.Errorf("unexpected video alias or capability")
	}
	return r.model, nil
}

type liveVideoFollowupChat struct{}

func (liveVideoFollowupChat) NewChatModel(ctx context.Context, alias string, _ ...aimodel.Feature) (einoadapter.ChatModel, error) {
	c, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		return nil, fmt.Errorf("live chat is not configured")
	}
	return (einomodel.Factory{}).New(ctx, einoadapter.ChatModelConfig{ModelAlias: alias, Model: &aimodel.ResolvedModel{ModelType: aimodel.ModelTypeChat, Protocol: c.protocol, BaseURL: c.baseURL, Credential: c.apiKey, RemoteModelID: c.model}})
}

func TestAssistantVideoDeliveryAcrossProcesses(t *testing.T) {
	for _, mode := range []string{"fixture", "live"} {
		t.Run(mode, func(t *testing.T) { testVideoDelivery(t, mode) })
	}
}

func testVideoDelivery(t *testing.T, mode string) {
	db := openOutboxTestDB(t)
	if mode == "live" {
		if _, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible); !ok {
			t.Skip("AINP_TEST_LLM_* 未配置")
		}
		_ = liveAssistantVideo(t)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Attachment{}, &model.AttachmentLink{}); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	var schema string
	if err := fixture.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-a','tenant-a','video-agent','Video agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-a','tenant-a','agent-a',1,'release','fake-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	createConversationDocumentFixture(t, db, []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "请在后台生成一段纸船漂浮的视频。完成后简短通知我。"}})
	source := ai.AgentRun{ID: "source-video-run", TenantID: "tenant-a", UserID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, SessionID: "session-a", AuthVersion: 1, ConversationID: "conversation-document", ConversationRevision: 1, TriggerMessageID: "message-document", AgentVersionID: "version-a", Status: "completed", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "video-source", Revision: 1}
	if err := fixture.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	ctx := videoToolContext()
	settings, _ := newVideoTestSettings(t)
	slot := videogeneration.New(settings, nil, nil)
	conversations := ai.NewConversationService(db, nil)
	service := ai.NewAgentRuntimeService(db, conversations, nil, nil, nil, videoTestWriter(t), testTaskAuthorization{}, nil)
	// The API instance records the request. Only the other process executes it.
	if err := service.RegisterLocalTaskExecutor(videogeneration.TaskType, slot.Executor(nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	result, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(`{"prompt":"一艘红色纸船在平静的蓝色湖面上缓缓漂浮，无人。","duration":4}`))
	if err != nil || result.Status != aitool.ResultStatusBackgroundTaskRequested {
		t.Fatal("video tool did not request a task")
	}
	req := result.Data.(aitool.BackgroundTaskRequest)
	task, err := service.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: req.TaskType, Payload: req.Payload, DeliveryMode: string(slot.Definition().AsyncMode), ConversationID: source.ConversationID, RunID: source.ID, Deadline: time.Now().Add(time.Duration(req.TimeoutSeconds) * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	worker := exec.Command(os.Args[0], "-test.run=^TestAssistantVideoWorkerSubprocess$", "-test.timeout=18m")
	worker.Env = append(os.Environ(), "AINP_VIDEO_TEST_SCHEMA="+schema, "AINP_VIDEO_TEST_TASK="+task.ID, "AINP_VIDEO_TEST_MODE="+mode, "AINP_VIDEO_TEST_STORE="+t.TempDir())
	if out, err := worker.CombinedOutput(); err != nil {
		t.Fatalf("video worker: %v %s", err, out)
	}

	idKey := "background-task:" + task.ID
	var delivered []ai.ConversationMessage
	if err := fixture.Where("conversation_id=? AND idempotency_key=?", source.ConversationID, idKey).Find(&delivered).Error; err != nil || len(delivered) != 1 {
		t.Fatal("expected exactly one delivered video")
	}
	var parts []aimodelruntime.ContentPart
	if err := json.Unmarshal(delivered[0].Content, &parts); err != nil || len(parts) != 2 || parts[1].Type != aimodelruntime.PartOutputVideo || parts[1].Video == nil || parts[1].Video.Width == 0 || parts[1].Video.DurationMS <= 0 {
		t.Fatal("missing measured video metadata")
	}
	ref := parts[1]
	var bound model.AttachmentLink
	if err := fixture.Where("attachment_id=? AND resource_type=?", ref.VideoAttachmentID, "demo.video").First(&bound).Error; err != nil {
		t.Fatal("business attachment binding missing")
	}
	var followup ai.AgentRun
	if err := fixture.Where("idempotency_key=?", "background-task-followup:"+task.ID).First(&followup).Error; err != nil {
		t.Fatal(err)
	}
	assembled, err := conversations.Assemble(ctx, aiconversation.AssemblyRequest{ConversationID: source.ConversationID, TriggerMessageID: followup.TriggerMessageID, MaxTokens: 2000, MaxBytes: 12000})
	if err != nil || len(assembled.AttachmentManifest.Attachments) != 1 || assembled.AttachmentManifest.Attachments[0].ContentKind != "video" {
		t.Fatal("follow-up missing video manifest")
	}
	chatURL := ""
	if mode == "fixture" {
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Contains(body, []byte(ref.VideoAttachmentID)) || !bytes.Contains(body, []byte("不要声称看过画面")) || bytes.Contains(body, []byte("base64")) || bytes.Contains(body, []byte("data:video")) || bytes.Contains(body, []byte("output_video")) {
				t.Error("provider received an invalid video projection")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"followup\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"视频生成完成，可从附件播放。\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		defer provider.Close()
		chatURL = provider.URL
	}
	resume := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	resume.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+task.ID, "AINP_TASK_TEST_TYPE="+videogeneration.TaskType, "AINP_TASK_TEST_RESUME_ONLY=1", "AINP_TASK_TEST_MODEL_URL="+chatURL, "AINP_TASK_TEST_RUN="+followup.ID, "AINP_VIDEO_TEST_MODE="+mode)
	if out, err := resume.CombinedOutput(); err != nil {
		t.Fatalf("follow-up worker: %v %s", err, out)
	}
	if err := fixture.Where("id=?", followup.ID).First(&followup).Error; err != nil || followup.Status != "completed" {
		t.Fatal("video follow-up did not complete")
	}
	var answer ai.ConversationMessage
	if err := fixture.Where("conversation_id=? AND run_id=? AND role=?", source.ConversationID, followup.ID, "assistant").Order("sequence DESC").First(&answer).Error; err != nil || !bytes.Contains(answer.Content, []byte("output_text")) {
		t.Fatal("follow-up did not leave an assistant reply")
	}
}

func TestAssistantVideoWorkerSubprocess(t *testing.T) {
	schema, id := os.Getenv("AINP_VIDEO_TEST_SCHEMA"), os.Getenv("AINP_VIDEO_TEST_TASK")
	if schema == "" || id == "" {
		t.Skip("video worker subprocess only")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("AINP_VIDEO_TEST_STORE")
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	assets := attachments.NewAttachmentService(db, store, nil, nil, nil)
	writer := videoTestWriter(t)
	assets.SetOutboxWriter(writer)
	settings, _ := newVideoTestSettings(t)
	var endpoint bailianAdapterRuntime
	if os.Getenv("AINP_VIDEO_TEST_MODE") == "live" {
		endpoint = liveAssistantVideo(t)
	} else {
		// Keep the fixture independent of a host ffmpeg binary: CI workers may
		// not provide one, while the live mode still covers real supplier bytes.
		data, err := os.ReadFile(filepath.Join("testdata", "video-fixture.mp4"))
		if err != nil {
			t.Fatal(err)
		}
		endpoint = bailianAdapterRuntime{model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolDashScopeVideo, Config: map[string]any{"video_profile": "bailian"}, RemoteModelID: "fixture-video"}, adapter: &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: data, MediaType: "video/mp4"}, Statuses: []aimodelruntime.VideoTaskStatus{{State: aimodelruntime.VideoRunning}, {State: aimodelruntime.VideoSucceeded}}}}
	}
	endpoint.model.ProviderID = "video-provider"
	endpoint.model.DeploymentID = "video-deployment"
	endpoint.model.ModelType = aimodel.ModelTypeVideo
	adapters := aimodelruntime.NewVideoAdapterRegistry()
	if err := adapters.Register(endpoint.model.Protocol, endpoint.adapter); err != nil {
		t.Fatal(err)
	}
	invocations := ai.NewInvocationService(db, processVideoResolver{endpoint.model}, writer)
	invocations.SetVideoAdapters(adapters)
	runtime := modelruntime.VideoRuntime{Invocations: invocations}
	slot := videogeneration.New(settings, assets, nil)
	worker := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, assets), nil, nil, nil, writer, testTaskAuthorization{}, nil)
	worker.SetGeneratedVideoLookup(assets.LookupGeneratedVideo)
	save := func(ctx context.Context, id, name, mime string, data []byte) (string, string, error) {
		row, err := assets.CreateGenerated(ctx, id, name, mime, bytes.NewReader(data), int64(len(data)))
		return row.ID, row.SHA256, err
	}
	if err := worker.RegisterLocalTaskExecutor(videogeneration.TaskType, slot.Executor(runtime, assets.LookupGeneratedVideo, save)); err != nil {
		t.Fatal(err)
	}
	ctx := videoToolContext()
	if err := worker.ExecuteBackgroundTask(ctx, id, testTaskReporter{}); err != nil {
		t.Fatal(err)
	}
	task, err := worker.GetBackgroundTask(ctx, ai.BackgroundTaskIDRequest{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	attID := strings.TrimPrefix(task.(ai.BackgroundTask).ResultRef, "attachment:")
	a := app.New(&config.Config{}, db, nil, nil)
	a.Storage = store
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Register(a); err != nil {
		t.Fatal(err)
	}
	handler, _ := a.Jobs.Registry.Handler(jobs.TypeGenerateThumb)
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	var ready outbox.Event
	if err := fixture.Where("event_type=? AND aggregate_id=?", jobs.EventAttachmentReadyV1, attID).First(&ready).Error; err != nil {
		t.Fatal(err)
	}
	if err := handler.Handle(ctx, job.Envelope{TenantID: "tenant-a", ActorID: "user-a", Realm: auth.RealmTenant}, ready.PayloadJSON, testTaskReporter{}); err != nil {
		t.Fatal(err)
	}
	var billing []ai.ModelInvocation
	if err := fixture.Where("mode=?", "video").Find(&billing).Error; err != nil || len(billing) != 1 || billing[0].Status != "completed" || billing[0].ProviderRequestID == "" {
		t.Fatal("video invocation did not settle exactly once")
	}
	var row model.Attachment
	if err := fixture.Where("id=?", attID).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	wantThumb := status.AttachmentThumbSkipped
	if attachment.FFmpegAvailable() {
		wantThumb = status.AttachmentThumbReady
	}
	if row.GetThumbStatus() != wantThumb {
		t.Fatalf("video thumbnail status = %s, want %s", row.GetThumbStatus(), wantThumb)
	}
	for range 2 {
		if err := worker.DeliverDetachedTask(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	// The mock downstream tool receives only the resource ID from the terminal
	// tool result, then binds through the regular transactional resource linker.
	var followup ai.ConversationMessage
	if err := fixture.Where("idempotency_key=?", "background-task-followup:"+id).First(&followup).Error; err != nil {
		t.Fatal(err)
	}
	var parts []aimodelruntime.ContentPart
	if err := json.Unmarshal(followup.Content, &parts); err != nil || len(parts) != 1 {
		t.Fatal("missing follow-up facts")
	}
	var facts struct {
		Result aitool.Result `json:"tool_result"`
	}
	_, payload, ok := strings.Cut(parts[0].Text, "：")
	if !ok || json.Unmarshal([]byte(payload), &facts) != nil || len(facts.Result.ResourceRefs) != 1 || facts.Result.ResourceRefs[0] != "attachment:"+attID {
		t.Fatal("missing tool result resource reference")
	}
	data, ok := facts.Result.Data.(map[string]any)
	if !ok || data["attachment_id"] != attID {
		t.Fatal("missing attachment ID")
	}
	if err := assets.Policies().Register(attachment.FuncPolicy{Type: "demo.video", Fn: func(_ context.Context, tenant, user, resource, field string) error {
		if tenant != "tenant-a" || user != "user-a" || resource != "record-1" || field != "clip" {
			return fmt.Errorf("denied")
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := assets.BindResource(ctx, tx, attachment.ResourceLinkRequest{AttachmentID: data["attachment_id"].(string), ResourceType: "demo.video", ResourceID: "record-1", Field: "clip"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
