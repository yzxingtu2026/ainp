package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/permission"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/audiogeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/speechsynthesis"
	systemsettings "github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

type assistantAudioSettings struct{ imageAliasStore }

func (*assistantAudioSettings) Get(_ context.Context, tenant, key string) (*setting.StoredValue, error) {
	values := map[string]any{"model_alias": tenant + "-" + key}
	if key == rt.AudioTimeoutSettingKey {
		values = map[string]any{"timeout_seconds": float64(731)}
	}
	return &setting.StoredValue{SchemaVersion: 1, Revision: 1, Values: values}, nil
}
func assistantSettings(t *testing.T) *setting.Provider {
	t.Helper()
	a := &app.App{Settings: setting.NewRegistry(), SettingValidators: setting.NewValidatorRegistry()}
	if err := systemsettings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	return setting.NewProvider(a.Settings, &assistantAudioSettings{})
}

type assistantAudioRuntime struct {
	aliases []string
	speech  rt.SpeechGenerateRequest
	audio   rt.AudioGenerateRequest
}

func (m *assistantAudioRuntime) GenerateSpeech(ctx context.Context, r rt.SpeechGenerateRequest) (*rt.SpeechGenerateResponse, error) {
	m.speech = r
	if r.Voice == "bad/voice" {
		return rt.NewBailianTTSAdapter(nil).Generate(ctx, rt.SpeechAdapterRequest{Request: r, Model: &aimodel.ResolvedModel{RemoteModelID: "tts", Credential: "fixture", BaseURL: "https://8.8.8.8"}})
	}
	return m.result(r.ModelAlias), nil
}
func (m *assistantAudioRuntime) GenerateAudio(ctx context.Context, r rt.AudioGenerateRequest) (*rt.AudioGenerateResponse, error) {
	m.audio = r
	if r.Voice == "bad/voice" {
		return rt.NewArkAudioAdapter(nil).Generate(ctx, rt.AudioAdapterRequest{Request: r})
	}
	return m.result(r.ModelAlias), nil
}
func (m *assistantAudioRuntime) result(alias string) *rt.AudioGenerateResponse {
	m.aliases = append(m.aliases, alias)
	return &rt.AudioGenerateResponse{GeneratedAudio: rt.GeneratedAudio{Data: []byte(wavFixture), MediaType: "audio/wav", DurationMS: 2300, ProviderRequestID: "private-provider-id"}}
}

func TestAssistantAudioSlots(t *testing.T) {
	ctx := videoToolContext()
	settings := assistantSettings(t)
	for _, tc := range []struct {
		slot        aitool.RuntimeSlot
		task, valid string
		invalid     []string
	}{
		{speechsynthesis.New(settings, nil), rt.SpeechGenerationTaskType, `{"voice":"Cherry","text":"` + strings.Repeat("音", 600) + `"}`, []string{`{"text":"你好"}`, `{"text":"  ","voice":"Cherry"}`, `{"text":"` + strings.Repeat("字", 601) + `","voice":"Cherry"}`, `{"text":"ok","voice":"Cherry","output_format":"pcm"}`}},
		{audiogeneration.New(settings, nil), rt.AudioGenerationTaskType, `{"prompt":"` + strings.Repeat("音", 10000) + `"}`, []string{`{"prompt":""}`, `{"prompt":"bad","sample_rate":-1}`, `{"prompt":"` + strings.Repeat("音", 10001) + `"}`, `{"prompt":"ok","reference_audio":"url"}`}},
	} {
		d := tc.slot.Definition()
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
		if tc.slot.Metadata().Validate() != nil || tc.slot.Metadata().MaxCallsPerRun != 4 || d.SideEffect != aitool.SideEffectPaid || d.Risk != aitool.RiskMedium || !d.RequiresConfirmation || d.BindingMode != aitool.BindingForbidden || d.AsyncMode != aitool.AsyncWait {
			t.Fatal("unsafe audio tool", d.ID)
		}
		if ask, approved := aitool.PermissionAsk.Confirmation(d); !ask || approved {
			t.Fatal("ask bypassed")
		}
		if ask, approved := aitool.PermissionAuto.Confirmation(d); ask || !approved {
			t.Fatal("paid auto policy changed")
		}
		for _, url := range []string{rt.ArkVoiceList, rt.BailianVoiceList} {
			if !strings.Contains(string(d.InputSchema), url) {
				t.Fatal("missing provider link")
			}
		}
		if _, ok, err := tc.slot.Project(ctx, aitool.RuntimeScope{TenantID: "tenant-a", PrincipalID: "user-a", AgentRunID: "run"}, d); !ok || err != nil {
			t.Fatal("missing projection", err)
		}
		if _, ok, _ := tc.slot.Project(ctx, aitool.RuntimeScope{TenantID: "tenant-b", PrincipalID: "user-a", AgentRunID: "run"}, d); ok {
			t.Fatal("cross-tenant projection")
		}
		for _, bad := range tc.invalid {
			result, err := tc.slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(bad))
			if err != nil || result.ErrorCategory != "invalid_request" || result.Summary == "" || result.Data != nil {
				t.Fatal("accepted invalid request", d.ID)
			}
		}
		for _, mode := range []aitool.AsyncMode{aitool.AsyncWait, aitool.AsyncDetached} {
			raw := strings.TrimSuffix(tc.valid, "}") + `,"instruction":"请用温柔语气。"}`
			if mode == aitool.AsyncDetached {
				raw = strings.TrimSuffix(raw, "}") + `,"async":true}`
			}
			if err := aitool.ValidateArguments(d.InputSchema, json.RawMessage(raw)); err != nil {
				t.Fatal(err)
			}
			result, err := tc.slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(raw))
			if err != nil {
				t.Fatal(err)
			}
			req, ok := result.Data.(aitool.BackgroundTaskRequest)
			if !strings.Contains(string(req.Payload), `"instruction":"请用温柔语气。"`) {
				t.Fatal("instruction lost from background payload")
			}
			if !ok || result.Status != aitool.ResultStatusBackgroundTaskRequested || req.Mode != mode || req.TaskType != tc.task || req.TimeoutSeconds != 731 {
				t.Fatalf("wrong routing: %s %s %s", d.ID, mode, result.Summary)
			}
		}
	}
	missing, _ := audiogeneration.New(nil, nil).Execute(ctx, aitool.LoadedTool{}, json.RawMessage(`{"prompt":"风声"}`))
	if missing.ErrorCategory != "model_unavailable" || !strings.Contains(missing.Summary, "默认") {
		t.Fatal("missing default not explained")
	}
}

func testAudioPart(id string) *rt.ContentPart {
	return &rt.ContentPart{Type: rt.PartOutputAudio, AudioAttachmentID: id, AttachmentRevision: "revision", Audio: &rt.AudioMetadata{MediaType: "audio/wav", SizeBytes: int64(len(wavFixture))}}
}
func TestAssistantAudioRecoveryAndGuidance(t *testing.T) {
	settings := assistantSettings(t)
	runtime := &assistantAudioRuntime{}
	items := map[string]*rt.ContentPart{}
	lookup := func(_ context.Context, id string) (*rt.ContentPart, error) { return items[id], nil }
	save := func(_ context.Context, id, name, mime string, b []byte) (string, string, error) {
		if !strings.HasSuffix(name, ".wav") || mime != "audio/wav" || string(b) != wavFixture {
			t.Fatal("unexpected output")
		}
		items[id] = testAudioPart(id)
		return id, "revision", nil
	}
	persisted := 0
	persist := func(_ context.Context, task string, result *aitool.Result) error {
		if task != "task" || result.Data.(map[string]any)["duration_ms"] != int64(2300) {
			t.Fatal("lost duration")
		}
		persisted++
		return nil
	}
	speech, audio := speechsynthesis.New(settings, runtime), audiogeneration.New(settings, runtime)
	for _, tc := range []struct {
		exec              job.TaskExecutor
		task, valid, link string
	}{
		{speech.Executor(lookup, save, persist), speechsynthesis.TaskType, `{"text":"你好","voice":"Cherry","language":"Chinese","instruction":"请用温柔语气。"}`, rt.BailianVoiceList},
		{audio.Executor(lookup, save, persist), audiogeneration.TaskType, `{"prompt":"风","voice":"speaker://hello","sample_rate":44100,"instruction":"请保持轻柔风格。"}`, rt.ArkVoiceList},
	} {
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(tc.task+":task")).String()
		for attempt := 1; attempt <= 2; attempt++ {
			ref, _, err := tc.exec(job.WithTaskAttempt(job.WithTaskID(videoToolContext(), "task"), attempt), json.RawMessage(tc.valid), nil)
			if err != nil || ref != "attachment:"+id {
				t.Fatal("task output", ref, err)
			}
		}
		_, unknown, interrupted := tc.exec(job.WithTaskAttempt(job.WithTaskID(videoToolContext(), "unknown"), 2), json.RawMessage(tc.valid), nil)
		if !job.IsPermanent(interrupted) || !strings.Contains(unknown, "请核对结果") {
			t.Fatal("ambiguous call reissued")
		}
		bad := strings.NewReplacer("Cherry", "bad/voice", "speaker://hello", "bad/voice").Replace(tc.valid)
		_, summary, err := tc.exec(job.WithTaskID(videoToolContext(), "bad"), json.RawMessage(bad), nil)
		category, _, safe := job.ErrorFacts(err)
		if !job.IsPermanent(err) || category != "invalid_request" || !strings.Contains(summary, tc.link) || summary != safe || strings.Contains(summary, "bad/voice") {
			t.Fatalf("lost voice guidance %q %v", summary, err)
		}
	}
	if runtime.speech.Instruction != "请用温柔语气。" || runtime.audio.Instruction != "请保持轻柔风格。" {
		t.Fatal("instruction lost in worker executor")
	}
	if len(runtime.aliases) != 2 || persisted != 2 || runtime.aliases[0] != "tenant-a-"+speechsynthesis.SettingKey || runtime.aliases[1] != "tenant-a-"+audiogeneration.SettingKey {
		t.Fatal("charged twice or wrong model", runtime.aliases)
	}
	failSave := func(context.Context, string, string, string, []byte) (string, string, error) {
		return "", "", errors.New("private storage details")
	}
	_, summary, err := audio.Executor(lookup, failSave, nil)(job.WithTaskID(videoToolContext(), "partial"), json.RawMessage(`{"prompt":"风"}`), nil)
	if !job.IsPermanent(err) || !strings.Contains(summary, "请核对结果") || strings.Contains(summary, "private") {
		t.Fatal("uncertain paid outcome", summary)
	}
}

func TestAssistantAudioCanonicalProjection(t *testing.T) {
	p := testAudioPart("audio-id")
	p.Audio.DurationMS = 2300
	msg := rt.Message{Role: rt.RoleAssistant, Content: []rt.ContentPart{*p}}
	if err := rt.ValidateMessage(msg); err != nil {
		t.Fatal(err)
	}
	if rt.ValidateMessage(rt.Message{Role: rt.RoleUser, Content: msg.Content}) == nil {
		t.Fatal("user forged audio")
	}
	if json.Unmarshal([]byte(`{"type":"output_audio","audio":{"url":"private"}}`), &rt.ContentPart{}) == nil {
		t.Fatal("inline media accepted")
	}
	req := rt.GenerateRequest{Messages: []rt.Message{msg}, ModelAlias: "chat"}
	req.Normalize()
	if req.Validate(t.Context()) == nil {
		t.Fatal("canonical audio entered chat request")
	}
	svc := ai.NewContextCompactionService(nil, nil, nil)
	n, err := svc.EstimateRequestTokens(t.Context(), req)
	text, e := p.ProjectOutputAudio()
	if err != nil || e != nil || msg.Content[0].Type != rt.PartOutputAudio || !strings.Contains(text.Text, "2300") || !strings.Contains(text.Text, "audio-id") {
		t.Fatal("metadata projection", err, e)
	}
	req.Messages[0].Content = []rt.ContentPart{text}
	projected, err := svc.EstimateRequestTokens(t.Context(), req)
	if err != nil || n != projected {
		t.Fatal("inconsistent budget")
	}
	p.AttachmentRevision = ""
	if _, err = p.ProjectOutputAudio(); err == nil {
		t.Fatal("missing revision accepted")
	}
}

type paidAudioAuth struct{ staticAuthProvider }

func (a paidAudioAuth) LoadAuthorization(ctx context.Context, r auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	result, err := a.staticAuthProvider.LoadAuthorization(ctx, r)
	if r.PrincipalID != "denied" {
		result.Permissions = []string{speechsynthesis.ActionID, audiogeneration.ActionID}
	}
	return result, err
}
func TestAssistantAudioHTTPActions(t *testing.T) {
	runtime := &assistantAudioRuntime{}
	settings := assistantSettings(t)
	registry := action.NewRegistry(permission.NewChecker(), nil)
	tenants := map[string]string{}
	save := func(ctx context.Context, id, name, mime string, b []byte) (string, string, error) {
		tenants[id] = auth.MustFromContext(ctx).TenantID
		return id, "revision", nil
	}
	actions := []action.Action{speechsynthesis.New(settings, runtime).Action(save), audiogeneration.New(settings, runtime).Action(save)}
	for _, a := range actions {
		if a.Meta.AI.ExposeTool || a.Meta.AI.SideEffect != "paid" || a.Meta.Idempotency.Mode != "required" || !strings.Contains(string(a.Meta.AI.InputSchema), rt.ArkVoiceList) || !strings.Contains(string(a.Meta.AI.InputSchema), rt.BailianVoiceList) {
			t.Fatal("invalid action contract", a.ID)
		}
		if err := registry.Register(a); err != nil {
			t.Fatal(err)
		}
	}
	tokens, err := auth.NewTokenService("audio-action-test-secret", "ainp-test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	installed := true
	router := httpserver.New(httpserver.Options{Mode: "test", Installed: &installed, Tokens: tokens, Authorization: paidAudioAuth{}, Actions: registry})
	post := func(a action.Action, tenant, user, body string) (int, string) {
		token, _, err := tokens.Issue(tenant, user, "session", 1)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, a.Meta.HTTP.Path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", uuid.NewString())
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		var result struct {
			Code int `json:"code"`
			Data struct {
				ID       string `json:"attachment_id"`
				Revision string `json:"revision"`
				Duration int64  `json:"duration_ms"`
			} `json:"data"`
		}
		if json.Unmarshal(resp.Body.Bytes(), &result) != nil || strings.Contains(resp.Body.String(), "private-provider-id") {
			t.Fatal("invalid response", resp.Code)
		}
		if result.Code == 0 && (result.Data.Revision != "revision" || result.Data.Duration != 2300 || tenants[result.Data.ID] != tenant) {
			t.Fatal("invalid tenant output", resp.Code)
		}
		return result.Code, result.Data.ID
	}
	for i, a := range actions {
		raw := []string{`{"text":"你好","voice":"Cherry","instruction":"请用温柔语气。"`, `{"prompt":"风声","sample_rate":44100,"instruction":"请保持轻柔风格。"`}[i]
		for _, suffix := range []string{`}`, `,"waive_confirmation":false}`, `,"waive_confirmation":true,"tenant_id":"other"}`} {
			if code, _ := post(a, "tenant-a", "actor", raw+suffix); code != errs.CodeValidation {
				t.Fatalf("waiver or tenant guard: %d", code)
			}
		}
		raw += `,"waive_confirmation":true}`
		if code, _ := post(a, "tenant-a", "denied", raw); code != errs.CodeForbidden {
			t.Fatal("permission guard", code)
		}
		for _, tenant := range []string{"tenant-a", "tenant-b"} {
			code, id := post(a, tenant, "actor", raw)
			if code != 0 || id == "" || !strings.HasPrefix(runtime.aliases[len(runtime.aliases)-1], tenant+"-") {
				t.Fatal("tenant scope", code)
			}
		}
	}
	if len(tenants) != 4 || len(runtime.aliases) != 4 || runtime.speech.Voice != "Cherry" || runtime.audio.SampleRate != 44100 || runtime.speech.Instruction != "请用温柔语气。" || runtime.audio.Instruction != "请保持轻柔风格。" {
		t.Fatal("unexpected paid call or parameter loss")
	}
}
