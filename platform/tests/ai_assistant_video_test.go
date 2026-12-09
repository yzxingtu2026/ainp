package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/videogeneration"
	systemsettings "github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

type videoTestSettings struct {
	imageAliasStore
	seconds float64
}

func (s *videoTestSettings) Get(ctx context.Context, tenant, key string) (*setting.StoredValue, error) {
	if key == aimodelruntime.VideoTaskTimeoutSettingKey {
		if s.seconds == 0 {
			return nil, nil
		}
		return &setting.StoredValue{SchemaVersion: 1, Revision: 1, Values: map[string]any{"timeout_seconds": s.seconds}}, nil
	}
	return s.imageAliasStore.Get(ctx, tenant, key)
}
func newVideoTestSettings(t *testing.T) (*setting.Provider, *videoTestSettings) {
	t.Helper()
	a := &app.App{Settings: setting.NewRegistry(), SettingValidators: setting.NewValidatorRegistry()}
	if err := systemsettings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	store := &videoTestSettings{imageAliasStore: imageAliasStore{alias: "video-default"}}
	return setting.NewProvider(a.Settings, store), store
}
func videoToolContext() context.Context {
	return aitool.WithScopeID(auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: auth.RealmTenant, Authenticated: true, SessionID: "session-a", AuthVersion: 1}), "scope")
}

func TestAssistantVideoSlotAndExecutor(t *testing.T) {
	settings, store := newVideoTestSettings(t)
	assets := generatedImageResolver{images: map[string][]byte{"frame": testPNG}}
	slot := videogeneration.New(settings, assets, func(ctx context.Context, scope, id, revision string) bool { return scope == "scope" && id == "frame" })
	d := slot.Definition()
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := slot.Metadata().Validate(); err != nil {
		t.Fatal(err)
	}
	if d.ID != "builtin:video.generate" || d.AsyncMode != aitool.AsyncDetached || d.SideEffect != aitool.SideEffectPaid || !d.RequiresConfirmation || !strings.Contains(string(d.InputSchema), "first_frame") {
		t.Fatalf("invalid paid video slot: %s", d.InputSchema)
	}
	ctx := videoToolContext()
	frame, _ := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: "frame"})
	input := videogeneration.Input{Prompt: "背景中一艘纸船", References: []videogeneration.Reference{{Role: aimodelruntime.VideoFirstFrame, AttachmentID: "frame", Revision: frame.Revision}}}
	execute := func(input videogeneration.Input) *aitool.Result {
		payload, _ := json.Marshal(input)
		r, err := slot.Execute(ctx, aitool.LoadedTool{}, payload)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := execute(input)
	request, ok := r.Data.(aitool.BackgroundTaskRequest)
	if !ok || r.Status != aitool.ResultStatusBackgroundTaskRequested || request.TimeoutSeconds != 900 || request.TaskType != videogeneration.TaskType {
		t.Fatalf("unexpected background request: %v", r.Status)
	}
	input.References[0].Revision = "stale"
	if execute(input).ErrorCategory != "attachment_unavailable" {
		t.Fatal("stale frame accepted")
	}
	input.References[0].Role = aimodelruntime.VideoLastFrame
	if execute(input).ErrorCategory != "invalid_request" {
		t.Fatal("standalone last frame accepted")
	}
	input.References = nil
	store.seconds = 3600
	settings.Invalidate("tenant-a", aimodelruntime.VideoTaskTimeoutSettingKey)
	if execute(input).Data.(aitool.BackgroundTaskRequest).TimeoutSeconds != 3600 {
		t.Fatal("configured timeout ignored")
	}

	adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{MediaType: "video/mp4", Data: []byte("fixture video bytes")}}
	parts := map[string]*aimodelruntime.ContentPart{}
	lookup := func(ctx context.Context, id string) (*aimodelruntime.ContentPart, error) { return parts[id], nil }
	save := func(ctx context.Context, id, name, mime string, data []byte) (string, string, error) {
		if name != "generated-video.mp4" || mime != "video/mp4" || string(data) != "fixture video bytes" {
			t.Fatal("video output changed")
		}
		parts[id] = &aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputVideo, VideoAttachmentID: id, AttachmentRevision: "rev", Video: &aimodelruntime.VideoMetadata{MediaType: mime, SizeBytes: int64(len(data))}}
		return id, "rev", nil
	}
	worker := slot.Executor(fakeVideoRuntime{adapter: adapter, model: &aimodel.ResolvedModel{}}, lookup, save)
	run := func(task string) (string, error) {
		ref, _, err := worker(job.WithTaskID(ctx, task), request.Payload, nil)
		return ref, err
	}
	ref, err := run("task-a")
	if err != nil || parts[strings.TrimPrefix(ref, "attachment:")] == nil {
		t.Fatalf("missing video resource %s: %v", ref, err)
	}
	if replay, err := run("task-a"); err != nil || replay != ref || len(adapter.Submissions) != 1 {
		t.Fatal("replay created a second video")
	}
	store.alias = "new-video"
	settings.Invalidate("tenant-a", videogeneration.SettingKey)
	if _, err := run("task-b"); err != nil || len(adapter.Submissions) != 2 || adapter.Submissions[1].Request.ModelAlias != "new-video" {
		t.Fatal("updated tenant alias ignored")
	}
	store.alias = ""
	settings.Invalidate("tenant-a", videogeneration.SettingKey)
	if _, ok, _ := slot.Project(ctx, aitool.RuntimeScope{TenantID: "tenant-a", PrincipalID: "user-a", AgentRunID: "run"}, d); ok {
		t.Fatal("unconfigured video tool projected")
	}
	if _, err := run("task-c"); err == nil || len(adapter.Submissions) != 2 {
		t.Fatal("missing alias did not fail closed")
	}
}

func testVideoPart() aimodelruntime.ContentPart {
	return aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputVideo, VideoAttachmentID: "video-1", AttachmentRevision: "sha256-rev", Video: &aimodelruntime.VideoMetadata{MediaType: "video/mp4", SizeBytes: 50 << 20, DurationMS: 2400, Width: 1280, Height: 720}}
}

func TestAssistantVideoCanonicalValidationAndBudget(t *testing.T) {
	part := testVideoPart()
	msg := aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{part}}
	if err := aimodelruntime.ValidateMessage(msg); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*aimodelruntime.ContentPart){
		func(p *aimodelruntime.ContentPart) { p.Text = "data:video/mp4;base64,AA==" },
		func(p *aimodelruntime.ContentPart) { p.VideoAttachmentID = "data:video/mp4;base64,AA==" },
		func(p *aimodelruntime.ContentPart) {
			p.ResolvedImage = &aimodelruntime.ResolvedImage{Data: []byte("bytes")}
		},
		func(p *aimodelruntime.ContentPart) { p.Arguments = json.RawMessage(`{"url":"https://example.com"}`) },
		func(p *aimodelruntime.ContentPart) { p.AttachmentRevision = "" },
	} {
		invalid := part
		mutate(&invalid)
		if aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: msg.Role, Content: []aimodelruntime.ContentPart{invalid}}) == nil {
			t.Fatal("mixed video part accepted")
		}
	}
	if err := json.Unmarshal([]byte(`{"type":"output_video","video":{"media_type":"video/mp4","data":"bytes"}}`), &aimodelruntime.ContentPart{}); err == nil {
		t.Fatal("inline bytes accepted")
	}
	if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: msg.Content}); err == nil {
		t.Fatal("forged output video")
	}
	service := ai.NewContextCompactionService(nil, nil, nil)
	req := aimodelruntime.GenerateRequest{Messages: []aimodelruntime.Message{msg}, ModelAlias: "chat"}
	req.Normalize()
	if req.Validate(context.Background()) == nil {
		t.Fatal("provider request accepted a canonical video")
	}
	counted, err := service.EstimateRequestTokens(context.Background(), req)
	text, projectErr := part.ProjectOutputVideo()
	if err != nil || projectErr != nil || counted > 220 || msg.Content[0].Type != aimodelruntime.PartOutputVideo {
		t.Fatalf("canonical estimate %d: %v %v", counted, err, projectErr)
	}
	req.Messages[0].Content = []aimodelruntime.ContentPart{text}
	projected, err := service.EstimateRequestTokens(context.Background(), req)
	if err != nil || projected != counted || !strings.Contains(text.Text, "不要声称看过画面") {
		t.Fatal("video estimate differs from its text projection")
	}
}

func TestAssistantVideoWorkingSetAlwaysTextPostgres(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	createConversationDocumentFixture(t, db, []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "生成视频"}})
	part := testVideoPart()
	record, _ := json.Marshal([]aimodelruntime.ContentPart{part})
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.Create(&ai.ConversationMessage{ID: "video-message", TenantID: "tenant-a", ConversationID: "conversation-document", Role: "assistant", Status: "committed", Sequence: 2, Content: record, IdempotencyKey: "video-message"}).Error; err != nil {
		t.Fatal(err)
	}
	assets := &trackingConversationImageResolver{}
	svc := ai.NewConversationService(db, assets)
	for _, trigger := range []string{"video-message", "next-turn", ""} {
		out, err := svc.Assemble(conversationDocumentContext(""), aiconversation.AssemblyRequest{ConversationID: "conversation-document", TriggerMessageID: trigger, MaxNativeImages: 10, MaxBytes: 10000, MaxTokens: 1000})
		if err != nil {
			t.Fatal(err)
		}
		refs := out.AttachmentManifest.Attachments
		if len(refs) != 1 || refs[0].ContentKind != "video" || refs[0].AttachmentID != part.VideoAttachmentID || refs[0].AttachmentRevision != part.AttachmentRevision || len(assets.calls) > 0 {
			t.Fatal("video entered native media working set or lost reference")
		}
		body, _ := json.Marshal(out.Messages)
		if strings.Contains(string(body), "output_video") || strings.Contains(string(body), "data:") || !strings.Contains(string(body), "不要声称看过画面") || out.Budget.EstimatedTokens > 300 {
			t.Fatal("unbounded video projection")
		}
	}
}

// Select one configured supplier so the paid integration test generates one clip.
func liveAssistantVideo(t *testing.T) bailianAdapterRuntime {
	t.Helper()
	for _, c := range []struct {
		prefix, protocol, profile string
		adapter                   aimodelruntime.VideoAdapter
	}{
		{"AINP_TEST_VIDEO_BAILIAN_", aimodel.ProtocolDashScopeVideo, "bailian", aimodelruntime.NewDashScopeVideoAdapter(nil)},
		{"AINP_TEST_VIDEO_ARK_", aimodel.ProtocolArkVideo, "ark", aimodelruntime.NewArkVideoAdapter(nil)},
	} {
		cfg, ok := liveLLMFromEnv(c.prefix, c.protocol)
		if ok {
			return bailianAdapterRuntime{adapter: c.adapter, model: &aimodel.ResolvedModel{Protocol: c.protocol, BaseURL: cfg.baseURL, Credential: cfg.apiKey, RemoteModelID: cfg.model, Config: map[string]any{"video_profile": c.profile}}}
		}
	}
	t.Skip("AINP_TEST_VIDEO_BAILIAN_* / AINP_TEST_VIDEO_ARK_* 未配置")
	return bailianAdapterRuntime{}
}

func TestLiveAssistantVideoSlot(t *testing.T) {
	runtime := liveAssistantVideo(t)
	settings, _ := newVideoTestSettings(t)
	slot := videogeneration.New(settings, nil, nil)
	ctx, cancel := context.WithTimeout(videoToolContext(), 15*time.Minute)
	defer cancel()
	result, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(`{"prompt":"一艘红色纸船在平静的蓝色湖面上缓缓漂浮，无人。","duration":4}`))
	if err != nil || result.Status != aitool.ResultStatusBackgroundTaskRequested {
		t.Fatal("video task not started")
	}
	executor := slot.Executor(runtime, func(context.Context, string) (*aimodelruntime.ContentPart, error) { return nil, nil }, func(_ context.Context, id, _, mime string, data []byte) (string, string, error) {
		if mime != "video/mp4" || len(data) < 12 || string(data[4:8]) != "ftyp" {
			t.Fatal("live video container invalid")
		}
		t.Logf("视频附件 %d 字节", len(data))
		return id, "live-revision", nil
	})
	ref, _, err := executor(job.WithTaskID(ctx, "live-video"), result.Data.(aitool.BackgroundTaskRequest).Payload, nil)
	if err != nil || !strings.HasPrefix(ref, "attachment:") {
		t.Fatalf("生成任务未交付附件: %v", err)
	}
}

type ratioGuardVideoRuntime struct{}

func (ratioGuardVideoRuntime) Submit(context.Context, aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "resolve", Message: "Seedance 2.5 首帧/首尾帧生视频仅支持 ratio=adaptive，请移除指定宽高比或设为 adaptive。"}
}
func (ratioGuardVideoRuntime) Poll(context.Context, aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	return aimodelruntime.VideoTaskStatus{}, nil
}
func (ratioGuardVideoRuntime) Fetch(context.Context, aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	return nil, nil
}

func TestVideoExecutorKeepsParameterGuidanceSummary(t *testing.T) {
	settings, _ := newVideoTestSettings(t)
	slot := videogeneration.New(settings, nil, nil)
	ctx := videoToolContext()
	result, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(`{"prompt":"一艘红色纸船在平静的蓝色湖面上缓缓漂浮，无人。","duration":5,"ratio":"16:9"}`))
	if err != nil || result.Status != aitool.ResultStatusBackgroundTaskRequested {
		t.Fatalf("video task not started: %v", err)
	}
	executor := slot.Executor(ratioGuardVideoRuntime{}, func(context.Context, string) (*aimodelruntime.ContentPart, error) { return nil, nil }, func(context.Context, string, string, string, []byte) (string, string, error) {
		return "", "", nil
	})
	_, _, err = executor(job.WithTaskID(ctx, "guard-video"), result.Data.(aitool.BackgroundTaskRequest).Payload, nil)
	category, stage, summary := job.ErrorFacts(err)
	if category != "invalid_request" || stage != "resolve" || summary != "Seedance 2.5 首帧/首尾帧生视频仅支持 ratio=adaptive，请移除指定宽高比或设为 adaptive。" {
		t.Fatalf("parameter guidance lost: category=%s stage=%s summary=%q", category, stage, summary)
	}
}
