package tests

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

type einoInvocationResolver struct{ baseURL string }

func (r einoInvocationResolver) Resolve(_ context.Context, alias string, requirements aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	if alias != "tenant-chat" || requirements.ModelType != aimodel.ModelTypeChat {
		return nil, fmt.Errorf("unexpected model resolution")
	}
	return &aimodel.ResolvedModel{
		ProviderID: "provider-fixture", DeploymentID: "deployment-fixture", RemoteModelID: "fixture",
		ModelType: aimodel.ModelTypeChat, Protocol: aimodel.ProtocolOpenAI, BaseURL: r.baseURL,
		Credential: "fixture-secret", Capabilities: aimodel.Capabilities{
			InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText},
			Features: []aimodel.Feature{aimodel.FeatureStreaming},
		},
	}, nil
}

func TestInvocationServiceUsesEinoForGenerateAndStreamPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "eino_invocation_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}

	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"safe answer\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":2,\"output_tokens\":3,\"total_tokens\":5}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	service := ai.NewInvocationService(db, einoInvocationResolver{baseURL: server.URL}, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant})
	request := einoTestRequest()
	generated, err := service.Generate(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	response := generated.(aimodelruntime.GenerateResponse)
	if response.InvocationID == "" || len(response.Output) != 1 || response.Output[0].Text != "safe answer" {
		t.Fatalf("generate response: %+v", response)
	}
	streamed, err := service.Stream(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	streamResponse, err := aimodelruntime.CollectStream(streamed.(aimodelruntime.ResultStream), nil)
	if err != nil {
		t.Fatal(err)
	}
	if streamResponse.InvocationID == "" || len(streamResponse.Output) != 1 || streamResponse.Output[0].Text != "safe answer" {
		t.Fatalf("stream response: %+v", streamResponse)
	}
	if requests != 2 {
		t.Fatalf("provider requests=%d, want 2", requests)
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tenantdata.TenantRaw[ai.ModelInvocation](tdb, `SELECT * FROM ai_model_invocations WHERE tenant_id=? ORDER BY started_at`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Status != "completed" || rows[1].Status != "completed" || rows[0].Mode != "generate" || rows[1].Mode != "stream" {
		t.Fatalf("Eino invocation ledger: %+v", rows)
	}
	for _, row := range rows {
		if !row.UsageReported || row.TotalTokens == nil || *row.TotalTokens != 5 || row.FinishedAt == nil {
			t.Fatalf("incomplete Eino invocation: %+v", row)
		}
	}
}
