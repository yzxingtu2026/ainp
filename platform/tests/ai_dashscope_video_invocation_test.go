package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

func TestDashScopeVideoAliasInvocationPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN not set; alias/Invocation integration requires PostgreSQL")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "video_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err = admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`CREATE TABLE tenants(id varchar(64) PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO tenants(id) VALUES ('t1'),('t2')`).Error; err != nil {
		t.Fatal(err)
	}
	if err = ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err = outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	events, err := outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err = events.RegisterDefinition(outbox.Definition{EventType: "ai.model_invocation.finished.v1", SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	cipher, err := aimodel.NewAESGCMCredentialCipher(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	types := aimodel.NewProviderTypeRegistry()
	if err = aimodel.RegisterBuiltinProviderTypes(types); err != nil {
		t.Fatal(err)
	}
	svc := ai.NewService(db, types, cipher)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "t1", PrincipalID: "u1", SessionID: "s1", Realm: auth.RealmTenant})
	value, err := svc.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "bailian-video", Name: "Bailian", Protocols: []string{aimodel.ProtocolDashScopeVideo}, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Credential: "DO-NOT-PERSIST-RAW", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	provider := value.(ai.Provider)
	pt, _ := types.Get(aimodel.ProtocolDashScopeVideo)
	value, err = svc.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "wan-t2v", DisplayName: "Wan video", RemoteModelID: "wan2.7-t2v", ModelType: aimodel.ModelTypeVideo, Capabilities: pt.Capabilities, Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	deployment := value.(ai.Deployment)
	if _, err = svc.UpsertAlias(ctx, ai.AliasUpsertRequest{Code: "video-test", DeploymentID: deployment.ID}); err != nil {
		t.Fatal(err)
	}
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodPost:
			return videoJSONResponse(r, `{"output":{"task_id":"video-task-1","task_status":"PENDING"}}`), nil
		case r.URL.Path == "/api/v1/tasks/video-task-1":
			return videoJSONResponse(r, `{"output":{"task_id":"video-task-1","task_status":"SUCCEEDED","video_url":"https://example.com/DO-NOT-PERSIST-URL"},"usage":{"duration":5,"SR":1080,"video_count":1}}`), nil
		default:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("\x00\x00\x00\x18ftypmp42DO-NOT-PERSIST-BYTES")), Request: r}, nil
		}
	})
	adapters := aimodelruntime.NewVideoAdapterRegistry()
	if err = adapters.Register(aimodel.ProtocolDashScopeVideo, aimodelruntime.NewDashScopeVideoAdapter(client)); err != nil {
		t.Fatal(err)
	}
	invocations := ai.NewInvocationService(db, svc, events.Writer)
	invocations.SetVideoAdapters(adapters)
	runtime := modelruntime.VideoRuntime{Invocations: invocations}
	req := bailianVideoRequest()
	req.Prompt = "DO-NOT-PERSIST-PROMPT"
	response, err := aimodelruntime.RunVideoTask(ctx, runtime, req, time.Minute, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if response.InvocationID == "" || response.Model.Alias != "video-test" {
		t.Fatal("alias or invocation ID missing")
	}
	scoped, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tenantdata.TenantRaw[ai.ModelInvocation](scoped, "SELECT * FROM ai_model_invocations WHERE tenant_id=? AND id=?", response.InvocationID)
	if err != nil || len(rows) != 1 {
		t.Fatal("missing persisted video invocation")
	}
	row := rows[0]
	if row.Mode != "video" || row.Status != "completed" || row.VideoSeconds == nil || *row.VideoSeconds != 5 || row.TotalTokens != nil {
		t.Fatal("video seconds not persisted independently of tokens")
	}
	var finished []outbox.Event
	if err = db.Where("event_type=?", "ai.model_invocation.finished.v1").Find(&finished).Error; err != nil || len(finished) != 1 {
		t.Fatal("expected exactly one finished event")
	}
	var payload struct {
		VideoSeconds *int64 `json:"video_seconds"`
	}
	if err = json.Unmarshal(finished[0].PayloadJSON, &payload); err != nil || payload.VideoSeconds == nil || *payload.VideoSeconds != 5 {
		t.Fatal("finished event lost video seconds")
	}
	encoded, _ := json.Marshal(row)
	if bytes.Contains(encoded, []byte("DO-NOT-PERSIST")) || bytes.Contains(finished[0].PayloadJSON, []byte("DO-NOT-PERSIST")) {
		t.Fatal("sensitive video data persisted")
	}
	other := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "t2", PrincipalID: "u2", Realm: auth.RealmTenant})
	if _, err = runtime.Submit(other, req); err == nil {
		t.Fatal("another tenant resolved private video alias")
	}
}
