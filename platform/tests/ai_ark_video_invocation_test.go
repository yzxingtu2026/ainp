package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

func TestArkVideoAliasInvocationAndFailureSummaryPostgres(t *testing.T) {
	db := openOutboxTestDB(t)
	if err := db.Exec(`CREATE TABLE tenants(id varchar(64) PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants(id) VALUES ('video-tenant')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	definitions := outbox.NewDefinitionRegistry()
	if err := definitions.Register(outbox.Definition{EventType: modelruntime.InvocationFinishedEvent, SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	types := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(types); err != nil {
		t.Fatal(err)
	}
	cipher, err := aimodel.NewAESGCMCredentialCipher(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	catalog := ai.NewService(db, types, cipher)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "video-tenant", PrincipalID: "video-user", Realm: auth.RealmTenant})
	created, err := catalog.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "ark-video", Name: "Ark video", Protocols: []string{aimodel.ProtocolArkVideo}, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Credential: "fixture-secret", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	provider := created.(ai.Provider)
	created, err = catalog.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "seedance", RemoteModelID: "doubao-seedance-2-5-261000", DisplayName: "Seedance", ModelType: aimodel.ModelTypeVideo, Status: "enabled", Capabilities: aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityVideo}, Features: []aimodel.Feature{aimodel.FeatureVideoGeneration}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.UpsertAlias(ctx, ai.AliasUpsertRequest{Code: "video-default", DeploymentID: created.(ai.Deployment).ID}); err != nil {
		t.Fatal(err)
	}
	fail := false
	submissions := 0
	client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		if req.Method == "POST" {
			submissions++
			return arkVideoBody(`{"id":"task-1"}`), nil
		}
		if fail {
			return arkVideoBody(`{"id":"task-1","status":"failed","error":{"code":"ModelNotOpen","message":"fixture-secret private-provider-diagnostic"}}`), nil
		}
		if req.URL.Host == "8.8.8.8" {
			return arkVideoBody("\x00\x00\x00\x18ftypisomfixture-video-bytes"), nil
		}
		return arkVideoBody(`{"id":"task-1","status":"succeeded","output_format":"mp4","content":{"video_url":"https://8.8.8.8/video?signature=private"},"usage":{"completion_tokens":54321,"total_tokens":54321}}`), nil
	})
	adapters := aimodelruntime.NewVideoAdapterRegistry()
	if err := adapters.Register(aimodel.ProtocolArkVideo, aimodelruntime.NewArkVideoAdapter(client)); err != nil {
		t.Fatal(err)
	}
	invocations := ai.NewInvocationService(db, catalog, outbox.NewWriter(definitions))
	invocations.SetVideoAdapters(adapters)
	runtime := modelruntime.VideoRuntime{Invocations: invocations}
	request := aimodelruntime.VideoGenerateRequest{ModelAlias: "video-default", Prompt: "private-prompt", Duration: 4}
	response, err := aimodelruntime.RunVideoTask(ctx, runtime, request, time.Minute, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if response.InvocationID == "" || response.Model.Alias != "video-default" || *response.Usage.OutputTokens != 54321 {
		t.Fatal("alias invocation lost identity or usage")
	}
	fail = true
	if _, err = aimodelruntime.RunVideoTask(ctx, runtime, request, time.Minute, time.Millisecond); err == nil {
		t.Fatal("failed task succeeded")
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tenantdata.TenantRaw[ai.ModelInvocation](tdb, `SELECT * FROM ai_model_invocations WHERE tenant_id=? ORDER BY started_at`)
	if err != nil || len(rows) != 2 {
		t.Fatalf("video invocation rows: count=%d err=%v", len(rows), err)
	}
	if rows[0].Status != "completed" || rows[0].Mode != "video" || rows[0].TotalTokens == nil || *rows[0].TotalTokens != 54321 || rows[0].VideoSeconds != nil {
		t.Fatal("successful invocation billing incorrect")
	}
	if rows[1].Status != "failed" || rows[1].ErrorCategory != "permission_denied" || !strings.Contains(rows[1].SafeSummary, ">200") || rows[1].ProviderRequestID != "task-1" {
		t.Fatal("failure state/summary/task id incorrect")
	}
	var events []outbox.Event
	if err := db.Where("event_type=?", modelruntime.InvocationFinishedEvent).Order("created_at").Find(&events).Error; err != nil || len(events) != 2 {
		t.Fatal("video finished events missing")
	}
	encoded, _ := json.Marshal(struct {
		Rows   []ai.ModelInvocation
		Events []outbox.Event
	}{rows, events})
	for _, secret := range []string{"fixture-secret", "private-provider-diagnostic", "private-prompt", "signature=", "fixture-video-bytes", "video_url"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatal("sensitive video content entered invocation/outbox")
		}
	}
	// Replacement workers reuse a persisted provider task after lease loss.
	fail = false
	taskCtx := job.WithTaskID(ctx, "same-paid-task")
	handle, err := runtime.Submit(taskCtx, request)
	if err != nil {
		t.Fatal(err)
	}
	before := submissions
	replay, err := runtime.Submit(taskCtx, request)
	if err != nil || replay != handle || submissions != before {
		t.Fatal("recovery resubmitted a paid task")
	}
	if _, err := runtime.Fetch(taskCtx, handle); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Submit(taskCtx, request); err == nil || submissions != before {
		t.Fatal("terminal paid task was replayed")
	}

}
