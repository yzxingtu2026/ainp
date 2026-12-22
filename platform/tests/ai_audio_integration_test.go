package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/platformresource"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	attachmentmodel "github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
	"gorm.io/gorm"
)

func TestAudioMigrationPostgres(t *testing.T) {
	up, err := migrations.Find(115)
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../migrations/down/0115_audio_generation.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"0013", "drift"} {
		t.Run(state, func(t *testing.T) {
			db, _, _, _ := protocolFixture(t)
			exec := func(query string) {
				t.Helper()
				if err := db.Exec(query).Error; err != nil {
					t.Fatal(err)
				}
			}
			exec(up.SQL) // Pre-catalog legacy database.
			applyTestMigration(t, db, "0013_ai_model_governance.sql")
			applyTestMigration(t, db, "0015_ai_model_invocations.sql")
			applyTestMigration(t, db, "0082_video_model_invocation.sql")
			applyTestMigration(t, db, "0114_provider_protocols.sql")
			exec(`INSERT INTO ai_providers(id,tenant_id,code,name,protocols_json,credential_ciphertext) VALUES ('p','tenant-a','p','p','["openai"]','fixture')`)
			insert := func(kind string) error {
				return db.Exec(`INSERT INTO ai_model_deployments(id,tenant_id,provider_id,code,remote_model_id,display_name,model_type,protocol,capabilities_json,limits_json)
    VALUES (?,'tenant-a','p',?,?,'test',?,'openai','{}','{}')`, kind, kind, kind, kind).Error
			}
			if state == "drift" {
				exec("ALTER TABLE ai_model_deployments DROP CONSTRAINT ai_model_deployments_model_type_check")
				if err := insert("video"); err != nil {
					t.Fatal(err)
				}
			} else if insert("video") == nil {
				t.Fatal("fixture lacks legacy CHECK")
			}
			exec(up.SQL)
			exec(up.SQL)
			if state == "0013" {
				if err := insert("video"); err != nil {
					t.Fatal(err)
				}
			}
			if insert("invalid") == nil {
				t.Fatal("unknown model accepted")
			}
			exec(string(down))
			if insert("audio") == nil || db.Migrator().HasColumn("ai_model_invocations", "audio_duration_ms") {
				t.Fatal("incomplete rollback")
			}
			exec(up.SQL)
			for _, kind := range []string{"speech", "audio"} {
				if err := insert(kind); err != nil {
					t.Fatal(err)
				}
				if err := db.Exec(`INSERT INTO ai_model_invocations(id,tenant_id,user_id,model_alias,provider_id,deployment_id,remote_model_id,mode,status,started_at)
     VALUES (?,'tenant-a','u','a','p',?,'r',?,'completed',now())`, kind, kind, kind).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, bad := range []string{"audio_duration_ms=-1", "input_characters=-1", "mode='invalid'"} {
				if db.Exec("UPDATE ai_model_invocations SET "+bad).Error == nil {
					t.Fatal("accepted invalid billing or mode")
				}
			}
			exec("UPDATE ai_model_deployments SET model_type='speech' WHERE model_type='audio'")
			sql := strings.TrimSuffix(strings.TrimSpace(strings.Replace(string(down), "BEGIN;", "", 1)), "COMMIT;")
			if err := db.Transaction(func(tx *gorm.DB) error { return tx.Exec(sql).Error }); err == nil || !strings.Contains(err.Error(), "discard audio invocation history") {
				t.Fatal("lossy rollback not refused", err)
			}
		})
	}
}

func addAudioAlias(t *testing.T, ctx context.Context, svc *modelruntime.Service, pid, protocol, alias, remote string, req aimodel.CapabilityRequirements) {
	t.Helper()
	rows, err := svc.ImportDeployments(ctx, modelruntime.ImportRequest{Items: []modelruntime.DeploymentCreateRequest{{
		ProviderID: pid, Protocol: protocol, Code: alias, RemoteModelID: remote, DisplayName: alias, ModelType: req.ModelType,
		Capabilities: aimodel.Capabilities{InputModalities: req.InputModalities, OutputModalities: req.OutputModalities, Features: req.Features},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.UpsertAlias(ctx, modelruntime.AliasUpsertRequest{Code: alias, DeploymentID: rows.([]modelruntime.Deployment)[0].ID}); err != nil {
		t.Fatal(err)
	}
}

func TestAudioInvocationPostgres(t *testing.T) {
	db, svc, _, ctx := protocolFixture(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	defs := outbox.NewDefinitionRegistry()
	if err := defs.Register(outbox.Definition{EventType: modelruntime.InvocationFinishedEvent, SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	inv := modelruntime.NewInvocationService(db, svc, outbox.NewWriter(defs))
	created, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "multi", Name: "Multi", BaseURL: "https://8.8.8.8/api/v3", Protocols: []string{"openai_compatible", "bailian_tts", "ark_audio"}, Credential: "private-key"})
	if err != nil {
		t.Fatal(err)
	}
	pid := created.(modelruntime.Provider).ID
	for _, tc := range []struct {
		kind          aimodel.ModelType
		protocol, key string
	}{
		{"speech", "openai_compatible", "ai.deployment.speech_protocol_required"}, {"audio", "bailian_tts", "ai.deployment.audio_protocol_required"},
		{"speech", "ark_audio", "ai.deployment.audio_capabilities_required"}, {"audio", "ark_audio", "ai.deployment.audio_capabilities_required"},
	} {
		_, err := svc.CreateDeployment(ctx, modelruntime.DeploymentCreateRequest{ProviderID: pid, Code: "bad", Protocol: tc.protocol, ModelType: tc.kind})
		assertAppError(t, err, errs.CodeValidation, tc.key, "")
	}
	_, err = svc.CreateDeployment(ctx, modelruntime.DeploymentCreateRequest{ProviderID: pid, Code: "qwen-audio-3.1-tts-plus", RemoteModelID: "qwen-audio-3.1-tts-plus", Protocol: "bailian_tts", ModelType: aimodel.ModelTypeSpeech})
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.code_invalid", "")
	addAudioAlias(t, ctx, svc, pid, "bailian_tts", "tts", "qwen", aimodel.SpeechRequirements())
	addAudioAlias(t, ctx, svc, pid, "ark_audio", "speaker", "seed-speech", aimodel.SpeechRequirements())
	addAudioAlias(t, ctx, svc, pid, "ark_audio", "audio", "seed-audio", aimodel.AudioRequirements())
	if models, err := svc.GenerationModels(ctx); err != nil || len(models) != 3 {
		t.Fatal("generation catalog", err)
	}
	resolved, err := svc.Resolve(ctx, "tts", aimodel.SpeechRequirements())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertAlias(ctx, modelruntime.AliasUpsertRequest{Code: "Doubao-Seed-Audio-1.5", DeploymentID: resolved.DeploymentID}); err != nil {
		t.Fatalf("uppercase alias with dot rejected: %v", err)
	}
	if _, err := svc.Resolve(ctx, "tts", aimodel.AudioRequirements()); err == nil {
		t.Fatal("wrong model type accepted")
	}
	fail := false
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			resp := discoveryResponse(200, wavFixture)
			resp.Header.Set("Content-Type", "audio/wav")
			return resp, nil
		}
		if fail {
			return discoveryResponse(400, `{"message":"private error body"}`), nil
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path == "/api/v3/contents/generations" {
			if payload["instructions"] != "private instruction" {
				t.Fatal("instruction lost through invocation")
			}
			return discoveryResponse(200, arkAudioResult), nil
		}
		return discoveryResponse(200, bailianAudioResult), nil
	})
	speech, audio := rt.NewSpeechAdapterRegistry(), rt.NewAudioAdapterRegistry()
	if err := speech.Register("bailian_tts", rt.NewBailianTTSAdapter(client)); err != nil {
		t.Fatal(err)
	}
	if err := speech.Register("ark_audio", rt.NewArkSpeechAdapter(client)); err != nil {
		t.Fatal(err)
	}
	if err := audio.Register("ark_audio", rt.NewArkAudioAdapter(client)); err != nil {
		t.Fatal(err)
	}
	inv.SetAudioAdapters(speech, audio, nil)
	for _, alias := range []string{"tts", "speaker"} {
		result, err := inv.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: alias, Text: "private prompt", Voice: "test", Instruction: "private instruction"})
		if err != nil || result.InvocationID == "" || (alias == "tts") != (result.Characters == 2) {
			t.Fatal("speech routing", err)
		}
	}
	result, err := inv.GenerateAudio(ctx, rt.AudioGenerateRequest{ModelAlias: "audio", Prompt: "private prompt", Instruction: "private instruction"})
	if err != nil || result.DurationMS != 5100 || result.InvocationID == "" {
		t.Fatal("audio routing", err)
	}
	fail = true
	if _, err = inv.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: "tts", Text: "private prompt"}); err == nil || !strings.Contains(err.Error(), rt.BailianVoiceList) {
		t.Fatal("unsafe failure", err)
	}
	var rows []modelruntime.ModelInvocation
	if err := tenant.GuardedDB(db).WithContext(ctx).Order("started_at").Find(&rows).Error; err != nil || len(rows) != 4 {
		t.Fatal("missing invocation", err)
	}
	if rows[0].Mode != "speech" || rows[0].ProviderRequestID != "request-1234" || rows[0].InputCharacters == nil || *rows[0].InputCharacters != 2 || rows[0].AudioDurationMS != nil || rows[2].Mode != "audio" || rows[3].Status != "failed" || rows[3].ErrorCategory != string(rt.ErrorInvalidRequest) {
		t.Fatal("wrong invocation facts")
	}
	for _, row := range rows[1:3] {
		if row.Status != "completed" || !row.UsageReported || row.AudioDurationMS == nil || *row.AudioDurationMS != 5100 || row.InputCharacters != nil {
			t.Fatal("wrong Ark usage")
		}
	}
	var events []outbox.Event
	if err := db.Where("event_type=?", modelruntime.InvocationFinishedEvent).Order("created_at").Find(&events).Error; err != nil || len(events) != 4 {
		t.Fatal("missing finished events", err)
	}
	for i, event := range events {
		var fact modelruntime.ModelInvocation
		if err := json.Unmarshal(event.PayloadJSON, &fact); err != nil || fact.Mode != rows[i].Mode || fact.Status != rows[i].Status || i == 0 && (fact.InputCharacters == nil || *fact.InputCharacters != 2) || (i == 1 || i == 2) && (fact.AudioDurationMS == nil || *fact.AudioDurationMS != 5100) {
			t.Fatal("incorrect outbox billing")
		}
		safe, _ := json.Marshal(rows[i])
		for _, secret := range []string{"private prompt", "private instruction", "private-key", "private error body", "signature=", "RIFF"} {
			if bytes.Contains(event.PayloadJSON, []byte(secret)) || bytes.Contains(safe, []byte(secret)) {
				t.Fatal("sensitive data persisted")
			}
		}
	}
}

func TestBailianQwenAudioTTSRoutingPostgres(t *testing.T) {
	db, svc, _, ctx := protocolFixture(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	defs := outbox.NewDefinitionRegistry()
	if err := defs.Register(outbox.Definition{EventType: modelruntime.InvocationFinishedEvent, SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	inv := modelruntime.NewInvocationService(db, svc, outbox.NewWriter(defs))
	created, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "qwen-audio", Name: "Qwen Audio", BaseURL: "https://8.8.8.8/api/v1", Protocols: []string{"bailian_qwen_audio_tts", "bailian_tts"}, Credential: "private-key"})
	if err != nil {
		t.Fatal(err)
	}
	pid := created.(modelruntime.Provider).ID
	addAudioAlias(t, ctx, svc, pid, "bailian_qwen_audio_tts", "qa-tts", "qwen-audio-3.1-tts-plus", aimodel.SpeechRequirements())
	addAudioAlias(t, ctx, svc, pid, "bailian_tts", "qa-legacy", "qwen-audio-3.1-tts-flash", aimodel.SpeechRequirements())
	var models []string
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			resp := discoveryResponse(200, wavFixture)
			resp.Header.Set("Content-Type", "audio/wav")
			return resp, nil
		}
		var body struct {
			Model string         `json:"model"`
			Input map[string]any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/api/v1/services/audio/tts/SpeechSynthesizer" || body.Input["format"] != "wav" || body.Input["sample_rate"] != float64(24000) || body.Input["voice"] != "longanhuan_v3.1" || body.Input["instruction"] != "private instruction" {
			t.Errorf("wrong qwen-audio contract: path=%s input=%v", r.URL.Path, body.Input)
		}
		models = append(models, body.Model)
		return discoveryResponse(200, bailianAudioResult), nil
	})
	speech, audio := rt.NewSpeechAdapterRegistry(), rt.NewAudioAdapterRegistry()
	if err := speech.Register("bailian_qwen_audio_tts", rt.NewBailianQwenAudioTTSAdapter(client)); err != nil {
		t.Fatal(err)
	}
	if err := speech.Register("bailian_tts", rt.NewBailianTTSAdapter(client)); err != nil {
		t.Fatal(err)
	}
	inv.SetAudioAdapters(speech, audio, nil)
	for _, alias := range []string{"qa-tts", "qa-legacy"} {
		result, err := inv.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: alias, Text: "你好", Instruction: "private instruction"})
		if err != nil || result.InvocationID == "" || result.Characters != 2 {
			t.Fatal("qwen-audio speech routing", alias, err)
		}
	}
	if len(models) != 2 || models[0] != "qwen-audio-3.1-tts-plus" || models[1] != "qwen-audio-3.1-tts-flash" {
		t.Fatalf("prefix routing missed: %v", models)
	}
}

func audioTestHost(t *testing.T) (*app.App, context.Context) {
	t.Helper()
	h := openRegisteredTestHost(t)
	if err := h.DB.Create(&tenant.Tenant{ID: "audio-tenant", Name: "Audio fixture", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	return h.App, platformResourceContext("audio-tenant", "actor-a")
}

func verifyAudioAttachment(t *testing.T, a *app.App, ctx context.Context, typ string, data []byte) {
	t.Helper()
	id := uuid.NewString()
	name := "audio.wav"
	if typ == "audio/mpeg" {
		name = "audio.mp3"
	}
	saved, digest, err := a.CreateGeneratedAudio(ctx, id, name, typ, data)
	if err != nil || saved != id || digest == "" {
		t.Fatal("save generated audio", err)
	}
	part, err := a.LookupGeneratedAudio(ctx, id)
	if err != nil || part == nil || part.AudioAttachmentID != id || part.AttachmentRevision != digest || part.Audio == nil || part.Audio.MediaType != typ || part.Audio.SizeBytes != int64(len(data)) {
		t.Fatal("audio lookup", err)
	}
	for _, foreign := range []context.Context{platformResourceContext("audio-tenant", "other"), platformResourceContext("other-tenant", "actor-a")} {
		if other, _ := a.LookupGeneratedAudio(foreign, id); other != nil {
			t.Fatal("foreign audio visible")
		}
	}
	if _, replay, err := a.CreateGeneratedAudio(ctx, id, name, typ, data); err != nil || replay != digest {
		t.Fatal("replay", err)
	}
	if _, _, err := a.CreateGeneratedAudio(platformResourceContext("audio-tenant", "other"), id, name, typ, data); err == nil {
		t.Fatal("foreign replay")
	}
	file, err := a.PlatformResources.Attachments.OpenOwnedUpload(ctx, platformresource.OwnedUploadOpenRequest{AttachmentID: id, MaxBytes: attachment.DefaultAudioSizeBytes})
	if err != nil {
		t.Fatal(err)
	}
	defer file.Reader.Close()
	got, err := io.ReadAll(file.Reader)
	if err != nil || !bytes.Equal(got, data) || file.Metadata.ContentType != typ {
		t.Fatal("audio readback", err)
	}
	var row attachmentmodel.Attachment
	if err := tenant.GuardedDB(a.DB).WithContext(ctx).Where("id=?", id).First(&row).Error; err != nil || row.ThumbStatus == nil || *row.ThumbStatus != status.AttachmentThumbSkipped {
		t.Fatal("unexpected thumbnail", err)
	}
}

func TestAudioAttachmentPostgres(t *testing.T) {
	a, ctx := audioTestHost(t)
	verifyAudioAttachment(t, a, ctx, "audio/wav", []byte(wavFixture))
	if _, _, err := a.CreateGeneratedAudio(ctx, uuid.NewString(), "bad.mp3", "audio/mpeg", []byte(wavFixture)); err == nil {
		t.Fatal("MIME mismatch accepted")
	}
}

func TestLiveAudioInstructionPostgres(t *testing.T) {
	for _, tc := range []struct {
		env, protocol, remote string
		requirements          aimodel.CapabilityRequirements
	}{
		{"BAILIAN", "bailian_qwen_audio_tts", "qwen-audio-3.1-tts-plus", aimodel.SpeechRequirements()},
		{"ARK", "ark_audio", "doubao-seed-audio-1-5-261128", aimodel.AudioRequirements()},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			prefix := "AINP_TEST_VIDEO_" + tc.env
			base, key := os.Getenv(prefix+"_BASE_URL"), os.Getenv(prefix+"_API_KEY")
			if base == "" || key == "" {
				t.Skip("missing existing audio provider base URL or key")
			}
			a, ctx := audioTestHost(t)
			svc := a.ModelResolver.(*modelruntime.Service)
			p, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "instruction-live", Name: "Instruction", BaseURL: base, Credential: key, Protocols: []string{tc.protocol}})
			if err != nil {
				t.Fatal("cannot configure live provider")
			}
			alias := "instruction-live"
			addAudioAlias(t, ctx, svc, p.(modelruntime.Provider).ID, tc.protocol, alias, tc.remote, tc.requirements)
			started := time.Now()
			var out *rt.AudioGenerateResponse
			if tc.requirements.ModelType == aimodel.ModelTypeSpeech {
				out, err = a.SpeechRuntime.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: alias, Text: "你好，欢迎参加今天的产品演示。", Voice: "longanhuan_v3.1", Language: "Chinese", Instruction: "请用上海话，语气亲切并稍慢地说。"})
			} else {
				out, err = a.AudioRuntime.GenerateAudio(ctx, rt.AudioGenerateRequest{ModelAlias: alias, Prompt: "生成平静轻柔的海浪声，不要人声。", OutputFormat: "mp3", Instruction: "整体保持平静、轻柔的情绪。"})
			}
			if err != nil {
				t.Fatal("live instruction generation failed")
			}
			if out.InvocationID == "" || out.ProviderRequestID == "" || len(out.Data) == 0 || tc.requirements.ModelType == aimodel.ModelTypeSpeech && out.Characters <= 0 || tc.requirements.ModelType == aimodel.ModelTypeAudio && out.DurationMS <= 0 {
				t.Fatal("missing safe media or billing facts")
			}
			verifyAudioAttachment(t, a, ctx, out.MediaType, out.Data)
			t.Logf("invocation=%s type=%s bytes=%d characters=%d duration_ms=%d elapsed=%s attachment readback OK", out.InvocationID, out.MediaType, len(out.Data), out.Characters, out.DurationMS, time.Since(started))
		})
	}
}

func TestLiveAudioGenerationPostgres(t *testing.T) {
	for _, tc := range []struct {
		env, protocol, remote string
		req                   aimodel.CapabilityRequirements
	}{
		{"BAILIAN", "bailian_tts", "qwen3-tts-flash", aimodel.SpeechRequirements()},
		{"ARK", "ark_audio", "doubao-seed-audio-1-5-261128", aimodel.AudioRequirements()},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			prefix := "AINP_TEST_VIDEO_" + tc.env
			base, key := os.Getenv(prefix+"_BASE_URL"), os.Getenv(prefix+"_API_KEY")
			if base == "" || key == "" {
				t.Skip("missing existing video provider base URL or key")
			}
			a, ctx := audioTestHost(t)
			svc := a.ModelResolver.(*modelruntime.Service)
			p, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "live", Name: "Audio", BaseURL: base, Credential: key, Protocols: []string{tc.protocol}})
			if err != nil {
				t.Fatal("cannot configure live provider")
			}
			addAudioAlias(t, ctx, svc, p.(modelruntime.Provider).ID, tc.protocol, "audio-live", tc.remote, tc.req)
			started := time.Now()
			var out *rt.AudioGenerateResponse
			if tc.req.ModelType == aimodel.ModelTypeSpeech {
				out, err = a.SpeechRuntime.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: "audio-live", Text: "你好，今天阳光明媚。", Voice: "Cherry", Language: "Chinese"})
			} else {
				out, err = a.AudioRuntime.GenerateAudio(ctx, rt.AudioGenerateRequest{ModelAlias: "audio-live", Prompt: "五秒钟的海浪声，无人声。", OutputFormat: "mp3"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if out.InvocationID == "" || out.ProviderRequestID == "" || tc.req.ModelType == aimodel.ModelTypeSpeech && out.Characters <= 0 || tc.req.ModelType == aimodel.ModelTypeAudio && out.DurationMS <= 0 {
				t.Fatal("missing provider usage")
			}
			verifyAudioAttachment(t, a, ctx, out.MediaType, out.Data)
			t.Logf("invocation=%s type=%s bytes=%d characters=%d duration_ms=%d elapsed=%s attachment readback OK", out.InvocationID, out.MediaType, len(out.Data), out.Characters, out.DurationMS, time.Since(started))
		})
	}
}
